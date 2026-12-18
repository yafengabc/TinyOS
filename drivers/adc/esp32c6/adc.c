#include "platform.h"
#include "board.h"
#include "board_internal.h"

/* ADC1 on the ESP32-C6.
 *
 * One 12-bit SAR ADC, 7 channels on GPIO0..GPIO6 (soc/adc_channel.h).  The
 * APB_SARADC block is at 0x6000e000; on the C6 its clock/reset gating moved
 * from the old SYSTEM block to PCR (PCR_SARADC_CONF +0x80 and
 * PCR_SARADC_CLKM_CONF +0x84), and the one-shot path uses ONETIME_SAMPLE:
 *
 *   CTRL (+0x00)           XPD_SAR_FORCE=3, SAR_CLK_GATED=1, SAR_CLK_DIV=1
 *   ONETIME_SAMPLE (+0x20) atten [24:23], channel [28:25], start bit29,
 *                          ADC1_ONETIME bit31
 *   SAR1DATA_STATUS (+0x2C) 12-bit result in [11:0]
 *   INT_RAW/CLR (+0x44/+0x4C) ADC1_DONE bit31
 *
 * Several bring-up details are C6-specific and are not optional:
 *
 * - The analog front end lives in the modem power domain.  The modem APB /
 *   I2C-master / LP-APB clock gates are closed out of reset in PMU_ACTIVE, so
 *   the PMU ICG code/maps have to be programmed and latched (IMM update) and
 *   the FE_APB/FE_80M clocks enabled.
 * - The SAR front end and its regulator are clocked from PLL_F80M.  The
 *   board platform brings the 480 MHz BBPLL up at boot for the 160 MHz CPU
 *   clock via c6_pll_enable() (platform.c), which also hands the HP active
 *   regulator/bias to the PMU and powers the internal regI2C master; the ADC
 *   reuses that PLL and only configures its own SARADC clock mux.
 * - SAR power must be forced by software (XPD_SAR_FORCE=3) with
 *   saradc2_pwdet_drv (CTRL bit29) left clear.  Routing SAR power through
 *   PWDET left every conversion railed at 4081 even with PWDET forced on
 *   (measured on this board).
 * - The offset trim (INITIAL_CODE) lives in the internal I2C SAR registers,
 *   not eFuse.  Self-calibration shorts the input to ground (ENCAL_GND) and
 *   sweeps the 12-bit code; the calibration channel is 0xF (all pads
 *   deselected), not channel 0. */

#define SARADC_BASE        0x6000E000u
#define SARADC_CTRL        (SARADC_BASE + 0x00u)
#define SARADC_ONETIME     (SARADC_BASE + 0x20u)
#define SARADC_DATA        (SARADC_BASE + 0x2Cu)
#define SARADC_INT_RAW     (SARADC_BASE + 0x44u)
#define SARADC_INT_CLR     (SARADC_BASE + 0x4Cu)

#define MODEM_SYSCON_BASE  0x600A9800u
#define I2C_ANA_SLAVE_SAR  0x69u

#define CTRL_SAR_CLK_GATED (1u << 6)
#define CTRL_SAR_CLK_DIV_S 7
#define CTRL_XPD_FORCE_S   27
#define CTRL_XPD_FORCE_M   (3u << CTRL_XPD_FORCE_S)

#define ONETIME_EN1        (1u << 31)
#define ONETIME_START      (1u << 29)
#define ONETIME_CHAN_S     25
#define ONETIME_ATTEN_S    23
#define ONETIME_CAL_CHAN   0xFu

#define INT_ADC1_DONE      (1u << 31)

/* 12 dB attenuation: ~0..3.3 V range. */
#define ATTEN_12DB         3u

static int adc_ready;

/* ---- SAR trim registers (regI2C) ------------------------------------- */

/* The SAR trim registers live behind the analog I2C master (I2C_ANA_MST),
 * which platform.c powers and selects through c6_pll_enable(); the SAR
 * slave is 0x69 and its read enable is ANA_CONF1 bit9=0. */
static void adc_set_cal_code(uint32_t code)
{
    c6_regi2c_write_mask(I2C_ANA_SLAVE_SAR, 0x01, 3, 0, (code >> 8) & 0xFu);
    c6_regi2c_write_mask(I2C_ANA_SLAVE_SAR, 0x00, 7, 0, code & 0xFFu);
}

/* ---- one-shot conversion --------------------------------------------- */

/* Short busy wait, >= 50 us at the current CPU clock. */
static void adc_delay_50us(void)
{
    uint32_t n = plat_cpu_hz() / 20000u;

    if (n < 2000u)
        n = 2000u;
    for (volatile uint32_t i = 0; i < n; i++)
        ;
}

static void adc_force_sar_power(void)
{
    uint32_t v = mmio_read32(SARADC_CTRL);

    v &= ~CTRL_XPD_FORCE_M;
    v |= (3u << CTRL_XPD_FORCE_S) | CTRL_SAR_CLK_GATED;
    mmio_write32(SARADC_CTRL, v);
}

static int adc_sample_raw(int chan)
{
    uint32_t v, sample;

    adc_force_sar_power();
    mmio_write32(SARADC_INT_CLR, INT_ADC1_DONE);

    sample = mmio_read32(SARADC_ONETIME);
    sample &= ~(ONETIME_EN1 | ONETIME_START | (0xFu << ONETIME_CHAN_S) |
                (3u << ONETIME_ATTEN_S));
    sample |= ((uint32_t)chan << ONETIME_CHAN_S) |
              (ATTEN_12DB << ONETIME_ATTEN_S);
    mmio_write32(SARADC_ONETIME, sample);
    mmio_write32(SARADC_ONETIME, sample | ONETIME_EN1);
    adc_delay_50us();

    /* Pulse START (held at least three controller clocks), then poll DONE. */
    mmio_write32(SARADC_ONETIME, sample | ONETIME_EN1);
    mmio_write32(SARADC_ONETIME, sample | ONETIME_EN1 | ONETIME_START);

    for (uint32_t i = 0; i < 200000u; i++) {
        if (mmio_read32(SARADC_INT_RAW) & INT_ADC1_DONE)
            break;
    }
    if (!(mmio_read32(SARADC_INT_RAW) & INT_ADC1_DONE)) {
        mmio_write32(SARADC_ONETIME, sample);
        return -1;
    }

    v = mmio_read32(SARADC_DATA) & 0xFFFu;
    mmio_write32(SARADC_ONETIME, (sample | ONETIME_EN1) & ~ONETIME_START);
    mmio_write32(SARADC_ONETIME, sample);
    return (int)v;
}

static void adc_calibrate(void)
{
    uint32_t codes[10];
    uint32_t sum = 0, min, max, final;

    /* DREF = 1, ENCAL_GND = 1 (internal ground while searching). */
    c6_regi2c_write_mask(I2C_ANA_SLAVE_SAR, 0x02, 6, 4, 1);
    c6_regi2c_write_mask(I2C_ANA_SLAVE_SAR, 0x07, 5, 5, 1);

    for (int rpt = 0; rpt < 10; rpt++) {
        uint32_t hi = 4096u, lo = 0, chk = (hi + lo) / 2u;
        int self_cal;

        adc_set_cal_code(chk);
        self_cal = adc_sample_raw(ONETIME_CAL_CHAN);

        while (hi - lo > 1u) {
            if (self_cal == 0)
                hi = chk;
            else
                lo = chk;
            chk = (hi + lo) / 2u;
            adc_set_cal_code(chk);
            self_cal = adc_sample_raw(ONETIME_CAL_CHAN);
            if (hi - lo == 1u) {
                chk++;
                adc_set_cal_code(chk);
                self_cal = adc_sample_raw(ONETIME_CAL_CHAN);
            }
        }
        codes[rpt] = chk;
        sum += chk;
    }

    min = max = codes[0];
    for (int i = 1; i < 10; i++) {
        if (codes[i] < min)
            min = codes[i];
        if (codes[i] > max)
            max = codes[i];
    }
    final = (sum - min - max) / 8u;
    if ((sum - min - max) % 8u >= 4u)
        final++;
    if (final < 1000u)
        final = 1000u;
    if (final > 4095u)
        final = 4095u;

    adc_set_cal_code(final);
    c6_regi2c_write_mask(I2C_ANA_SLAVE_SAR, 0x07, 5, 5, 0);
}

static int adc_init_hw(void)
{
    uint32_t v;

    if (adc_ready)
        return 0;

    /* BBPLL 480 MHz, PMU HP active bias/regulator and the regI2C master
     * are already up from boot (platform.c); reuse them for PLL_F80M. */
    if (!c6_pll_enable())
        return -1;

    /* PCR: APB clock on, pulse both resets, then function clock from
     * PLL_F80M with the one-shot divider defaults. */
    v = mmio_read32(C6_PCR_SARADC_CONF);
    v |= (1u << 0) | (1u << 2);                /* CLK_EN | REG_CLK_EN */
    mmio_write32(C6_PCR_SARADC_CONF, v);
    mmio_write32(C6_PCR_SARADC_CONF, v | (1u << 1) | (1u << 3));
    mmio_write32(C6_PCR_SARADC_CONF, v & ~((1u << 1) | (1u << 3)));

    v = mmio_read32(C6_PCR_SARADC_CLKM);
    v &= ~((0x3Fu << 0) | (0x3Fu << 6) | (0xFFu << 12) | (3u << 20));
    v |= (1u << 6);                            /* DIV_B = 1 */
    v |= (15u << 12);                          /* DIV_NUM = 15 */
    v |= (1u << 20);                           /* source 1 = PLL_F80M */
    v |= (1u << 22);                           /* CLKM_EN */
    mmio_write32(C6_PCR_SARADC_CLKM, v);

    v = mmio_read32(MODEM_SYSCON_BASE + 0x14u);
    v |= (1u << 13) | (1u << 16);              /* FE_80M_EN | FE_APB_EN */
    mmio_write32(MODEM_SYSCON_BASE + 0x14u, v);

    /* Force SAR power by software (XPD_SAR_FORCE=3), clock gate on, PWDET
     * not driving SAR power. */
    v = mmio_read32(SARADC_CTRL);
    v &= ~CTRL_XPD_FORCE_M;
    v |= (3u << CTRL_XPD_FORCE_S) | CTRL_SAR_CLK_GATED;
    v &= ~(1u << 29);
    v &= ~(0xFFu << CTRL_SAR_CLK_DIV_S);
    v |= (1u << CTRL_SAR_CLK_DIV_S);
    mmio_write32(SARADC_CTRL, v);

    adc_calibrate();
    adc_ready = 1;
    return 0;
}

/* An ADC pad must be high-Z: GPIO function 1, input buffer disabled
 * (FUN_IE=0), no pulls, output driver off. */
static void adc_pad_config(int pin)
{
    uint32_t mux = C6_IO_MUX_BASE + 0x04u + 4u * (uint32_t)pin;
    uint32_t v = mmio_read32(mux);

    v &= ~((7u << 12) | (1u << 9) | (1u << 8) | (1u << 7));
    v |= (1u << 12);                    /* MCU_SEL = 1 (GPIO/analog) */
    mmio_write32(mux, v);
    mmio_write32(C6_GPIO_FUNC_OUT(pin), C6_GPIO_OUT_GPIO);
    mmio_write32(C6_GPIO_BASE + 0x28u, 1u << pin);   /* ENABLE_W1TC */
}

int plat_adc_count(void)
{
    return 7;                   /* ADC1 channels 0..6 = GPIO0..6 */
}

int plat_adc_bits(void)
{
    return 12;
}

int plat_adc_vref_mv(void)
{
    /* With 12 dB attenuation the full-scale input is about 3.3 V. */
    return 3300;
}

int plat_adc_read(int chan)
{
    static int pad_ready[7];

    if (chan < 0 || chan > 6)
        return -1;

    if (adc_init_hw() != 0)
        return -1;
    if (!pad_ready[chan]) {
        adc_pad_config(chan);
        pad_ready[chan] = 1;
    }

    return adc_sample_raw(chan);
}
