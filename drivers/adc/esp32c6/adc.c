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
 * - The SAR front end and its regulator are clocked from PLL_F80M.  The ROM
 *   leaves the chip on XTAL/40 MHz with BBPLL off; the driver brings BBPLL
 *   (480 MHz) up through the analog I2C master and hands the HP active
 *   regulator/bias over to the PMU (the regulator defaults work unconfigured
 *   but XPD_BIAS is 0 out of reset).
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
#define MODEM_LPCON_BASE   0x600AF000u
#define I2C_ANA_MST_BASE   0x600AF800u
#define PMU_BASE           0x600B0000u
#define PMU_RF_PWC_REG     (PMU_BASE + 0x154u)

#define I2C_ANA_CTRL0      (I2C_ANA_MST_BASE + 0x00u)
#define I2C_ANA_CTRL1      (I2C_ANA_MST_BASE + 0x04u)
#define I2C_ANA_CONF0      (I2C_ANA_MST_BASE + 0x18u)
#define I2C_ANA_CONF1      (I2C_ANA_MST_BASE + 0x1Cu)
#define I2C_ANA_CONF2      (I2C_ANA_MST_BASE + 0x20u)

#define I2C_ANA_BUSY       (1u << 25)
#define I2C_ANA_WRITE      (1u << 24)
#define I2C_ANA_SLAVE_SAR  0x69u
#define I2C_ANA_SLAVE_BBPLL 0x66u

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

/* ---- analog I2C master (regI2C) -------------------------------------- */

/* The HP analog I2C master (I2C_ANA_MST) is the one the C6 SAR ADC trim
 * registers live behind; ANA_CONF2 bit11 selects I2C0 vs I2C1 (reset 0 ->
 * I2C1) and ANA_CONF1 bit9 is the SAR read enable (0 = enabled).  Command
 * layout matches ESP-IDF regi2c_impl: [7:0] slave, [15:8] reg, [23:16]
 * data, bit24 write, bit25 busy; read data returns in [23:16]. */
static uint32_t regi2c_select(uint32_t slave)
{
    uint32_t sel_bit = (slave == I2C_ANA_SLAVE_BBPLL) ? (1u << 9) : (1u << 11);
    uint32_t conf1 = (slave == I2C_ANA_SLAVE_BBPLL) ? 0x00FFFF7Fu
                                                    : 0x00FFFDFFu;

    mmio_write32(I2C_ANA_CONF1, conf1);
    return (mmio_read32(I2C_ANA_CONF2) & sel_bit) ? I2C_ANA_CTRL0
                                                  : I2C_ANA_CTRL1;
}

static void regi2c_wait(uint32_t ctrl)
{
    for (uint32_t i = 0; i < 100000u; i++)
        if (!(mmio_read32(ctrl) & I2C_ANA_BUSY))
            break;
}

static uint32_t regi2c_read_byte(uint32_t slave, uint32_t reg)
{
    uint32_t ctrl = regi2c_select(slave);

    regi2c_wait(ctrl);
    mmio_write32(ctrl, slave | (reg << 8));
    regi2c_wait(ctrl);
    return (mmio_read32(ctrl) >> 16) & 0xFFu;
}

static void regi2c_write_byte(uint32_t slave, uint32_t reg, uint32_t data)
{
    uint32_t ctrl = regi2c_select(slave);

    regi2c_wait(ctrl);
    mmio_write32(ctrl, slave | (reg << 8) | I2C_ANA_WRITE |
                      ((data & 0xFFu) << 16));
    regi2c_wait(ctrl);
}

static void regi2c_write_mask(uint32_t slave, uint32_t reg,
                              unsigned msb, unsigned lsb, uint32_t data)
{
    uint32_t cur = regi2c_read_byte(slave, reg);
    uint32_t mask = ((1u << (msb - lsb + 1u)) - 1u) << lsb;

    cur = (cur & ~mask) | ((data << lsb) & mask);
    regi2c_write_byte(slave, reg, cur);
}

static void regi2c_enable(void)
{
    mmio_write32(MODEM_LPCON_BASE + 0x10u,
                 mmio_read32(MODEM_LPCON_BASE + 0x10u) | 1u);
    mmio_write32(MODEM_LPCON_BASE + 0x18u,
                 mmio_read32(MODEM_LPCON_BASE + 0x18u) | (1u << 2));
    mmio_write32(I2C_ANA_CONF1, 0x00FFFDFFu);   /* bit9=0: SAR read on */
}

static void adc_set_cal_code(uint32_t code)
{
    regi2c_write_mask(I2C_ANA_SLAVE_SAR, 0x01, 3, 0, (code >> 8) & 0xFu);
    regi2c_write_mask(I2C_ANA_SLAVE_SAR, 0x00, 7, 0, code & 0xFFu);
}

/* Bring the 480 MHz BBPLL up so PLL_F80M (the SAR analog clock) exists.
 * Sequence from ESP-IDF/esp-hal enable_pll_clk_impl. */
static void adc_pll_enable(void)
{
    uint32_t v;

    mmio_write32(PMU_BASE + 0xCCu,
                 (1u << 25) | (1u << 28) | (1u << 29) | (1u << 30));

    v = mmio_read32(I2C_ANA_CONF0);
    v = (v & ~(1u << 2)) | (1u << 3);
    mmio_write32(I2C_ANA_CONF0, v);

    regi2c_write_byte(I2C_ANA_SLAVE_BBPLL, 2, 0x50);  /* DCHGP=5, div_ref=0 */
    regi2c_write_byte(I2C_ANA_SLAVE_BBPLL, 3, 8);     /* x(8+4) = 480 MHz */
    regi2c_write_mask(I2C_ANA_SLAVE_BBPLL, 5, 6, 4, 0);
    regi2c_write_mask(I2C_ANA_SLAVE_BBPLL, 5, 2, 0, 0);
    regi2c_write_byte(I2C_ANA_SLAVE_BBPLL, 6, 0x73);
    regi2c_write_mask(I2C_ANA_SLAVE_BBPLL, 9, 1, 0, 2);

    for (uint32_t i = 0; i < 100000u; i++) {
        if (mmio_read32(I2C_ANA_CONF0) & (1u << 24))
            break;
    }
    for (volatile uint32_t i = 0; i < 2000u; i++)
        ;

    v = mmio_read32(I2C_ANA_CONF0);
    v = (v & ~(1u << 3)) | (1u << 2);
    mmio_write32(I2C_ANA_CONF0, v);

    mmio_write32(I2C_ANA_CONF1, 0x00FFFDFFu);
}

/* ---- one-shot conversion --------------------------------------------- */

/* Short busy wait, >= 50 us at the CPU clock. */
static void adc_delay_50us(void)
{
    for (volatile uint32_t i = 0; i < 2000u; i++)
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
    regi2c_write_mask(I2C_ANA_SLAVE_SAR, 0x02, 6, 4, 1);
    regi2c_write_mask(I2C_ANA_SLAVE_SAR, 0x07, 5, 5, 1);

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
    regi2c_write_mask(I2C_ANA_SLAVE_SAR, 0x07, 5, 5, 0);
}

static void adc_init_hw(void)
{
    uint32_t v;

    if (adc_ready)
        return;

    /* Modem ICG maps: open the modem APB / I2C master / LP APB gates and
     * latch the ACTIVE modem ICG code, as rtc_clk_init does. */
    v = mmio_read32(PMU_BASE + 0x0Cu);          /* HP_ACTIVE_ICG_MODEM */
    v = (v & ~(3u << 30)) | (2u << 30);         /* ICG code = ACTIVE */
    mmio_write32(PMU_BASE + 0x0Cu, v);

    v = mmio_read32(MODEM_SYSCON_BASE + 0x0Cu);
    v |= (6u << 28) | (4u << 24) | (6u << 20) |
         (4u << 16) | (6u << 12) | (4u << 8);
    mmio_write32(MODEM_SYSCON_BASE + 0x0Cu, v);

    v = mmio_read32(MODEM_LPCON_BASE + 0x20u);
    v |= (6u << 28) | (6u << 24) | (6u << 20) | (6u << 16);
    mmio_write32(MODEM_LPCON_BASE + 0x20u, v);

    mmio_write32(PMU_BASE + 0xDCu, 1u << 31);   /* UPDATE_DIG_ICG_MODEM_EN */
    mmio_write32(PMU_BASE + 0xD0u, 1u << 28);   /* UPDATE_DIG_ICG_SWITCH */

    /* HP active analog: power the bandgap/bias generator and hand the core
     * regulator to the PMU with the default dbias (pmu_init defaults). */
    v = mmio_read32(PMU_BASE + 0x18u);
    v |= (1u << 25);                            /* XPD_BIAS */
    v &= ~((0xFu << 26) | (1u << 30) | (1u << 31));
    mmio_write32(PMU_BASE + 0x18u, v);

    v = mmio_read32(PMU_BASE + 0x28u);
    v &= ~((0x1Fu << 4) | (0x1Fu << 9) | (1u << 14) | (1u << 15) |
           (1u << 16) | (1u << 17) | (1u << 18) | (0xFu << 19) |
           (0xFu << 23) | (0x1Fu << 27));
    v |= (0xDu << 4) | (0x1Cu << 9) | (1u << 14) | (1u << 15) |
         (1u << 18) | (25u << 27);
    mmio_write32(PMU_BASE + 0x28u, v);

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

    /* Power the internal regI2C bus (SAR/TSENS). */
    v = mmio_read32(PMU_RF_PWC_REG);
    v &= ~(1u << 26);                          /* PERIF_I2C_RSTB = 0 */
    v |= (1u << 27);                           /* XPD_PERIF_I2C = 1 */
    mmio_write32(PMU_RF_PWC_REG, v);
    for (volatile uint32_t i = 0; i < 100u; i++)
        ;
    v |= (1u << 26);                           /* release reset */
    mmio_write32(PMU_RF_PWC_REG, v);

    regi2c_enable();
    adc_pll_enable();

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

    adc_init_hw();
    if (!pad_ready[chan]) {
        adc_pad_config(chan);
        pad_ready[chan] = 1;
    }

    return adc_sample_raw(chan);
}
