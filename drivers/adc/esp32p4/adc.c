#include "platform.h"
#include "board.h"
#include "board_internal.h"

/* ADC on the ESP32-P4: ADC1 one-shot on the LP (RTC) controller.
 *
 * The P4 has two 12-bit SAR ADCs behind one analog front end.  ADC1 is the
 * unit wired to the left header (GPIO16..GPIO23 = ADC1 channels 0..7); ADC2
 * shares GPIO49..GPIO54 with the WS2812 pad and is not offered.
 *
 * Unlike the C3's digital SARADC pattern-table controller, one-shot
 * conversion on the P4 is driven by the LP_ADC block at 0x50127000: power
 * the SAR, select the pad bitmap and start bit in MEAS1_CTRL2, then poll
 * MEAS1_CTRL2.MEAS1_DONE_SAR and read the 12-bit data field.  Register
 * offsets and field positions are the ESP32-P4 PAC/TRM layout (hw_ver3).
 *
 * Attenuation is 12 dB (full-scale nominally 3.9 V, limited by the 3.3 V
 * supply), matching the C3 driver's choice of the full input range.  The
 * factory eFuse offset/curve calibration is not loaded; raw counts are
 * reported as the platform API requires. */

#define LP_ADC_READER1_CTRL  (P4_LP_ADC_BASE + 0x00u)
#define LP_ADC_MEAS1_CTRL2   (P4_LP_ADC_BASE + 0x0Cu)
#define LP_ADC_MEAS1_MUX     (P4_LP_ADC_BASE + 0x10u)
#define LP_ADC_ATTEN1        (P4_LP_ADC_BASE + 0x14u)
#define LP_ADC_FORCE_WPD_SAR (P4_LP_ADC_BASE + 0x3Cu)

#define ADC_CTRL             (P4_ADC_BASE + 0x00u)
#define ADC_XPD_SAR1_FORCE_S 26u

#define MEAS1_START_SAR      (1u << 17)
#define MEAS1_START_FORCE    (1u << 18)
#define MEAS1_EN_PAD_S       19u
#define MEAS1_DONE_SAR       (1u << 16)
#define SAR1_EN_PAD_FORCE    (1u << 31)
#define SAR1_DIG_FORCE       (1u << 31)
#define SAR_CLK_DIV          1u
#define ATTEN_12DB           3u

#define LP_PERI_CLK_EN       (P4_LP_PERI_BASE + 0x00u)
#define LP_PERI_RESET_EN     (P4_LP_PERI_BASE + 0x08u)
#define LP_ADC_CHANNELS      8
#define ADC_FIRST_GPIO       TOS_ADC_FIRST_GPIO

static int g_ready;
static uint8_t g_pad_ready[LP_ADC_CHANNELS];

static void adc_init_hw(void)
{
    uint32_t v;

    if (g_ready)
        return;

    /* ADC APB clock, ADC function clock, LP ADC clock. */
    mmio_write32(P4_SOC_CLK_CTRL2,
                 mmio_read32(P4_SOC_CLK_CTRL2) | (1u << 5));
    mmio_write32(P4_PERI_CLK_CTRL23,
                 mmio_read32(P4_PERI_CLK_CTRL23) | (1u << 0));
    mmio_write32(LP_PERI_CLK_EN,
                 mmio_read32(LP_PERI_CLK_EN) | (1u << 23));

    /* Pulse both resets: HP ADC controller and LP ADC block. */
    v = mmio_read32(P4_HP_RST_EN2);
    mmio_write32(P4_HP_RST_EN2, v | (1u << 10));
    mmio_write32(P4_HP_RST_EN2, v & ~(1u << 10));
    v = mmio_read32(LP_PERI_RESET_EN);
    mmio_write32(LP_PERI_RESET_EN, v | (1u << 24));
    mmio_write32(LP_PERI_RESET_EN, v & ~(1u << 24));

    g_ready = 1;
}

static void adc_pad_init(int chan)
{
    int pin = ADC_FIRST_GPIO + chan;
    uint32_t mux;

    /* Leave the pad analog: GPIO function, input buffer off, no pulls,
     * output driver off. */
    if (pin < 32)
        mmio_write32(P4_GPIO_ENABLE_W1TC, 1u << pin);
    else
        mmio_write32(P4_GPIO_ENABLE1_W1TC, 1u << (pin - 32));
    mux = mmio_read32(P4_IO_MUX(pin));
    mux &= ~((7u << 12) | (1u << 9) | (1u << 8) | (1u << 7));
    mux |= (1u << 12);                  /* MCU_SEL = GPIO */
    mmio_write32(P4_IO_MUX(pin), mux);
}

int plat_adc_count(void)
{
    return LP_ADC_CHANNELS;
}

int plat_adc_bits(void)
{
    return 12;
}

int plat_adc_vref_mv(void)
{
    /* 12 dB attenuation: nominal full scale ~3.9 V (capped by VDD). */
    return 3900;
}

int plat_adc_read(int chan)
{
    uint32_t v;
    int done = 0;

    if (chan < 0 || chan >= LP_ADC_CHANNELS)
        return -1;

    adc_init_hw();
    if (!g_pad_ready[chan]) {
        adc_pad_init(chan);
        g_pad_ready[chan] = 1;
    }

    /* Power SAR1 in both the LP and HP views. */
    v = mmio_read32(LP_ADC_FORCE_WPD_SAR);
    mmio_write32(LP_ADC_FORCE_WPD_SAR, (v & ~3u) | 3u);
    v = mmio_read32(ADC_CTRL);
    mmio_write32(ADC_CTRL,
                 (v & ~(3u << ADC_XPD_SAR1_FORCE_S)) |
                 (3u << ADC_XPD_SAR1_FORCE_S));

    /* 12 dB attenuation for this channel. */
    v = mmio_read32(LP_ADC_ATTEN1);
    v &= ~(3u << (2 * chan));
    v |= (uint32_t)ATTEN_12DB << (2 * chan);
    mmio_write32(LP_ADC_ATTEN1, v);

    /* The LP (RTC) controller owns SAR1: clear DIG_FORCE. */
    v = mmio_read32(LP_ADC_MEAS1_MUX);
    mmio_write32(LP_ADC_MEAS1_MUX, v & ~SAR1_DIG_FORCE);

    v = mmio_read32(LP_ADC_READER1_CTRL);
    v &= ~0xFFu;
    v |= SAR_CLK_DIV;
    mmio_write32(LP_ADC_READER1_CTRL, v);

    v = mmio_read32(LP_ADC_MEAS1_CTRL2);
    v &= ~(MEAS1_START_SAR | (0xFFFu << MEAS1_EN_PAD_S));
    v |= MEAS1_START_FORCE | SAR1_EN_PAD_FORCE |
         ((uint32_t)1u << (MEAS1_EN_PAD_S + (uint32_t)chan));
    mmio_write32(LP_ADC_MEAS1_CTRL2, v);

    /* ONETIME_START-style pulse: clear, then set the start bit. */
    mmio_write32(LP_ADC_MEAS1_CTRL2, v | MEAS1_START_SAR);

    for (uint32_t i = 0; i < 100000u; i++) {
        if (mmio_read32(LP_ADC_MEAS1_CTRL2) & MEAS1_DONE_SAR) {
            done = 1;
            break;
        }
    }
    if (!done)
        return -1;
    return (int)(mmio_read32(LP_ADC_MEAS1_CTRL2) & 0x0FFFu);
}
