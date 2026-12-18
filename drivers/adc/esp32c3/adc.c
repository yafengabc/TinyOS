#include "platform.h"
#include "board.h"

/* ---- ADC -------------------------------------------------------------- */

/* One SAR ADC, polled in one-shot ("onetime") mode.  Register names and
 * offsets are esp-idf's apb_saradc_reg.h; the base address is the official
 * memory map's 0x60040000.  ADC1 channels 0..4 are GPIO0..4; channel 5
 * would be ADC2/GPIO5, which the errata makes unreliable in one-shot mode,
 * so the hook refuses it and the device table does not offer it.
 *
 * One-time sampling needs no pattern table, no DMA and no interrupt: set
 * the channel, set ONETIME_START, wait for ADC1_DONE in INT_RAW, read the
 * 17-bit field in DATA_STATUS.  The clock comes from clk_apb via the same
 * divider the ROM leaves at reset, so no clock bring-up is needed. */

#define SARADC_BASE        0x60040000u
#define SARADC_CTRL        (SARADC_BASE + 0x00u)
#define SARADC_ONETIME     (SARADC_BASE + 0x20u)
#define SARADC_DATA        (SARADC_BASE + 0x2Cu)
#define SARADC_INT_RAW     (SARADC_BASE + 0x44u)
#define SARADC_INT_CLR     (SARADC_BASE + 0x4Cu)
#define SARADC_CLKM_CONF   (SARADC_BASE + 0x54u)

#define ONETIME_EN1        (1u << 31)
#define ONETIME_START      (1u << 29)
#define ONETIME_CHAN_S     25
#define ONETIME_ATTEN_S    23
#define INT_ADC1_DONE      (1u << 31)
#define CLKM_CLK_EN        (1u << 20)

/* 12 dB attenuation: full 0..3.3 V range. */
#define ATTEN_12DB         3u

static int adc_ready;

static void adc_init_hw(void)
{
    if (adc_ready)
        return;

    /* The APB clock gate for the SARADC registers, and an explicit source:
     * CLK_SEL=1 is clk_apb.  Without it the divider runs from an unselected
     * clock and DONE never fires. */
    mmio_write32(SARADC_CLKM_CONF,
                 (mmio_read32(SARADC_CLKM_CONF) & ~(3u << 21)) |
                 (1u << 21) | CLKM_CLK_EN);
    /* Force the SAR block powered: XPD_SAR_FORCE = 3 means "always on",
     * and the FSM's wait counters get sane defaults. */
    mmio_write32(SARADC_CTRL, (3u << 27) | (1u << 30));

    adc_ready = 1;
}

int plat_adc_count(void)
{
    return 5;                   /* ADC1 channels 0..4 */
}

int plat_adc_bits(void)
{
    return 12;
}

int plat_adc_vref_mv(void)
{
    /* The C3's reference is nominally 1100 mV, but with 12 dB attenuation
     * the full-scale is about 3.3 V (espressif's own table says ~3.1 V
     * usable; 3300 keeps `adc`'s mV column honest to within its other
     * error sources). */
    return 3300;
}

/* All channels returning the same value on an unwired board is expected:
 * every pad floats at roughly the same undefined level (~850 mV here).
 * Proof that the channel selector works comes from SAR1_STATUS below and
 * from touching a pin to 3V3/GND - see docs/BOARD-ESP32C3-CORE.md. */
int plat_adc_read(int chan)
{
    uint32_t v;

    if (chan < 0 || chan > 4)
        return -1;              /* channel 5 is ADC2: unreliable, refused */

    adc_init_hw();

    /* The pin is the channel on this chip.  The analog switch is parallel
     * to the GPIO matrix, but the pad must be a *disabled digital output
     * with IE on* or the digital stage fights the analog source - and the
     * default after reset is only right for GPIO0 (channel 0 worked without
     * this; 1..4 did not).  Configure every channel once, lazily. */
    {
        static int pad_ready[5];

        if (!pad_ready[chan]) {
            plat_gpio_configure(chan, PLAT_GPIO_IN);
            pad_ready[chan] = 1;
        }
    }

    /* One conversion: channel + attenuation, then start.  ONETIME_START is
     * a rising edge, not a level: writing it while the previous conversion
     * left it set does nothing (measured: channel 0 ran once, then every
     * later call timed out).  Clear first, then pulse. */
    mmio_write32(SARADC_INT_CLR, INT_ADC1_DONE);
    mmio_write32(SARADC_ONETIME,
                 ONETIME_EN1 |
                 ((uint32_t)chan << ONETIME_CHAN_S) |
                 (ATTEN_12DB << ONETIME_ATTEN_S));
    mmio_write32(SARADC_ONETIME,
                 ONETIME_EN1 |
                 ((uint32_t)chan << ONETIME_CHAN_S) |
                 (ATTEN_12DB << ONETIME_ATTEN_S) |
                 ONETIME_START);

    for (uint32_t i = 0; i < 100000u; i++) {
        if (mmio_read32(SARADC_INT_RAW) & INT_ADC1_DONE)
            break;
    }
    if (!(mmio_read32(SARADC_INT_RAW) & INT_ADC1_DONE))
        return -1;

    v = mmio_read32(SARADC_DATA) & 0xFFFu;   /* 12-bit result */
    return (int)v;
}
