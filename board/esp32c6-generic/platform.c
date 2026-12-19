#include "platform.h"
#include "board.h"
#include "board_config.h"
#include "board_internal.h"
#include "console.h"
#include "console_sink.h"
#include "uart_rx_ring.h"
#include "usj.h"

/* Board: ESP32-C6 (generic 8 MiB module, CH343 UART0 console).
 *
 * The C6 is a standard RISC-V part with a PLIC + CLINT, unlike the C3's
 * custom interrupt matrix CPU-line reporting.  Peripheral sources are still
 * mapped onto CPU lines 0..31 through INTMTX (base 0x60010000); the PLIC
 * then delivers the chosen line as machine external interrupt (mcause 11).
 * Our trap dispatcher asks plat_irq_claim() for the line and the board
 * completes it after service.
 *
 * Register addresses are from the ESP-IDF soc/esp32c6 register headers
 * (fetched for this bring-up) and were cross-checked against the live chip
 * with esptool read-mem before the port was written.
 */

#define UART0_BASE      0x60000000u
#define TIMG0_BASE      0x60008000u
#define INTMTX_BASE     0x60010000u
#define PLIC_BASE       0x20001000u
#define SYSTIMER_BASE   0x6000A000u
#define PCR_BASE        0x60096000u
#define LP_WDT_BASE     0x600B1C00u
#define LP_AON_BASE     0x600B1000u
#define USJ_BASE        0x6000F000u

/* Shared USB-Serial/JTAG driver: see drivers/serial/usj/usj.h.  C6 uses
 * interrupt mode like the C3: source 48 -> CPU line 4 -> PLIC. */
static const usj_cfg_t c6_usj_cfg = {
    USJ_BASE,
    USJ_CFG_DP_PULLUP | USJ_CFG_PAD_ENABLE,
    1,
};

/* ---- UART0 ----------------------------------------------------------- */

#define UART_FIFO_REG        0x00u
#define UART_INT_RAW_REG     0x04u
#define UART_INT_ENA_REG     0x0Cu
#define UART_INT_CLR_REG     0x10u
#define UART_CLKDIV_REG      0x14u
#define UART_STATUS_REG      0x1Cu
#define UART_CONF0_REG       0x20u
#define UART_CONF1_REG       0x24u
#define UART_TOUT_CONF_REG   0x64u

#define UART_TXFIFO_CNT_V    0xFFu
#define UART_TXFIFO_CNT_S    16
#define UART_RXFIFO_CNT_V    0xFFu
#define UART_RXFIFO_CNT_S    0

#define UART_INT_RXFIFO_FULL (1u << 0)
#define UART_INT_RXFIFO_OVF  (1u << 4)
#define UART_INT_RXFIFO_TOUT (1u << 8)
#define UART_CONF0_RXFIFO_RST (1u << 22)
#define UART_RX_FULL_THRHD   30u
#define UART_RX_TOUT_THRHD   10u
#define UART_TX_KEEP         100u

#define UART_BAUD_DEFAULT    115200u
#ifndef TOS_UART_BAUD
#define UART_BAUD UART_BAUD_DEFAULT
#else
#define UART_BAUD ((uint32_t)TOS_UART_BAUD)
#endif

static int uart_tx_count(void)
{
    return (int)((mmio_read32(UART0_BASE + UART_STATUS_REG) >> UART_TXFIFO_CNT_S)
                 & UART_TXFIFO_CNT_V);
}

static int uart_rx_count(void)
{
    return (int)((mmio_read32(UART0_BASE + UART_STATUS_REG) >> UART_RXFIFO_CNT_S)
                 & UART_RXFIFO_CNT_V);
}

static struct uart_rx_ring uart_rxq;    /* BSS zero is the empty state */

static void uart0_rx_drain(void)
{
    uint32_t irq = plat_irq_save();
    int got = 0;

    while (uart_rx_count() > 0) {
        uart_rx_ring_push(&uart_rxq,
                          (uint8_t)mmio_read32(UART0_BASE + UART_FIFO_REG));
        got = 1;
    }
    plat_irq_restore(irq);
    if (got)
        c6_led_activity();
}

void plat_console_init(void)
{
    console_sink_reset();
    /* Bring up the native USB-Serial/JTAG pads. */
    usj_init(&c6_usj_cfg);

    /* The ROM already configured UART0 for 115200 8N1 on XTAL (40 MHz).
     * Drop any stale receive data and mask interrupts until the timer init
     * routes the console line. */
    mmio_write32(UART0_BASE + UART_INT_ENA_REG, 0);
    mmio_write32(UART0_BASE + UART_INT_CLR_REG, 0xFFFu);
    while (uart_rx_count() > 0)
        (void)mmio_read32(UART0_BASE + UART_FIFO_REG);
}

void plat_console_primary_putc(char c)
{
    uint32_t spins;

    for (spins = 0; spins < 100000u; spins++) {
        if (uart_tx_count() < (int)UART_TX_KEEP)
            break;
    }
    mmio_write32(UART0_BASE + UART_FIFO_REG, (uint8_t)c);
    c6_led_activity();
}

void plat_console_primary_tryc(char c)
{
    if (uart_tx_count() < (int)UART_TX_KEEP) {
        mmio_write32(UART0_BASE + UART_FIFO_REG, (uint8_t)c);
        c6_led_activity();
    }
}

void plat_console_secondary_putc(char c)
{
    usj_putc(c);
    c6_led_activity();
}

int plat_console_secondary_ready(void)
{
    return 1;       /* the USJ is always there; no host means the ring drops */
}

int plat_console_secondary_room(void)
{
    return usj_tx_room();
}

void plat_console_putc(char c)
{
    console_sink_putc(c);
}

void plat_console_flush(void)
{
    uint32_t spins;

    for (spins = 0; spins < 200000u; spins++) {
        if (uart_tx_count() == 0)
            break;
    }
    /* Drain the USB packet only while USB is the active console, so a
     * UART0-only session with no USB host never stalls. */
    if (console_sink_room() >= 0)
        usj_flush();
}

int plat_console_tx_room(void)
{
    int used = uart_tx_count();

    return used >= (int)UART_TX_KEEP ? 0 : (int)UART_TX_KEEP - used;
}

int plat_console_getchar(void)
{
    int c;

    uart0_rx_drain();
    c = uart_rx_ring_pop(&uart_rxq);
    if (c >= 0) {
        console_sink_note(0);        /* somebody is typing on the UART */
        return c;
    }
    c = usj_getchar();
    if (c >= 0) {
        console_sink_note(1);        /* the host on USB is the reader */
        c6_led_activity();
    }
    return c;
}

/* ---- UART clock / baud ----------------------------------------------- */

static uint32_t uart_source_hz(void)
{
    uint32_t conf = mmio_read32(PCR_BASE + 0x04u);   /* PCR_UART0_SCLK_CONF */
    uint32_t sel = (conf >> 20) & 3u;

    if (sel == 1u)
        return 80000000u;           /* 80 MHz peripheral clock */
    if (sel == 3u) {
        uint32_t sysclk = mmio_read32(PCR_BASE + 0x110u);
        uint32_t mhz = (sysclk >> 24) & 0x7Fu;

        return (mhz ? mhz : 40u) * 1000000u;
    }
    if (sel == 2u) {
        uint32_t q = mmio_read32(PCR_BASE + 0x124u);
        uint32_t mhz = q & 0xFFu;

        return (mhz ? mhz : 20u) * 1000000u;
    }
    return 40000000u;
}

static void uart_set_baud_at(uint32_t src_hz, uint32_t baud)
{
    uint32_t div = (src_hz << 4) / baud;
    uint32_t reg = ((div >> 4) & 0x0FFFu) | ((div & 0xFu) << 16);

    mmio_write32(UART0_BASE + UART_CLKDIV_REG, reg);
}

int plat_console_set_baud(uint32_t baud)
{
    if (baud < 1200u || baud > 5000000u)
        return -1;
    plat_console_flush();
    {
        uint32_t t = plat_uptime_ms();

        while ((uint32_t)(plat_uptime_ms() - t) < 2u)
            ;
    }
    uart_set_baud_at(uart_source_hz(), baud);
    return (int)baud;
}

/* ---- analog clock: BBPLL + regI2C + 160 MHz switch ------------------- */

/* The C6 SAR ADC and the CPU/SPLL clock root share the analog front end.
 * Keep the BBPLL bring-up and the internal regI2C master in one place so
 * platform.c can switch the CPU to 160 MHz at boot and the ADC driver can
 * reuse the same powered/calibrated PLL for PLL_F80M without touching the
 * analog registers a second time. */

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

static int g_c6_pll_ready;

/* The HP analog I2C master (I2C_ANA_MST) is the one the C6 BBPLL/SAR trim
 * registers live behind; ANA_CONF2 bit11 selects I2C0 vs I2C1 (0 -> I2C1)
 * and ANA_CONF1 holds the per-slave read enables.  Command layout matches
 * ESP-IDF regi2c_impl: [7:0] slave, [15:8] reg, [23:16] data, bit24 write,
 * bit25 busy; read data returns in [23:16]. */
static uint32_t c6_regi2c_select(uint32_t slave)
{
    uint32_t sel_bit = (slave == I2C_ANA_SLAVE_BBPLL) ? (1u << 9) : (1u << 11);
    uint32_t conf1 = (slave == I2C_ANA_SLAVE_BBPLL) ? 0x00FFFF7Fu
                                                    : 0x00FFFDFFu;

    mmio_write32(I2C_ANA_CONF1, conf1);
    return (mmio_read32(I2C_ANA_CONF2) & sel_bit) ? I2C_ANA_CTRL0
                                                  : I2C_ANA_CTRL1;
}

static void c6_regi2c_wait(uint32_t ctrl)
{
    for (uint32_t i = 0; i < 200000u; i++)
        if (!(mmio_read32(ctrl) & I2C_ANA_BUSY))
            break;
}

static uint32_t c6_regi2c_read_byte(uint32_t slave, uint32_t reg)
{
    uint32_t ctrl = c6_regi2c_select(slave);

    c6_regi2c_wait(ctrl);
    mmio_write32(ctrl, slave | (reg << 8));
    c6_regi2c_wait(ctrl);
    return (mmio_read32(ctrl) >> 16) & 0xFFu;
}

static void c6_regi2c_write_byte(uint32_t slave, uint32_t reg, uint32_t data)
{
    uint32_t ctrl = c6_regi2c_select(slave);

    c6_regi2c_wait(ctrl);
    mmio_write32(ctrl, slave | (reg << 8) | I2C_ANA_WRITE |
                      ((data & 0xFFu) << 16));
    c6_regi2c_wait(ctrl);
}

void c6_regi2c_write_mask(uint32_t slave, uint32_t reg,
                          unsigned msb, unsigned lsb, uint32_t data)
{
    uint32_t cur = c6_regi2c_read_byte(slave, reg);
    uint32_t mask = ((1u << (msb - lsb + 1u)) - 1u) << lsb;

    cur = (cur & ~mask) | ((data << lsb) & mask);
    c6_regi2c_write_byte(slave, reg, cur);
}

/* Power and calibrate the 480 MHz BBPLL.  Returns 1 on success; safe to call
 * from both early boot (CPU/SPLL root) and the ADC driver (PLL_F80M). */
int c6_pll_enable(void)
{
    uint32_t v;
    int locked = 0;

    if (g_c6_pll_ready)
        return 1;

    /* Modem APB / I2C-master / LP-APB clock gates are closed in PMU_ACTIVE
     * out of reset; programme their ICG maps and latch them (rtc_clk_init). */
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

    /* Power the internal regI2C bus (SAR/TSENS/BBPLL). */
    v = mmio_read32(PMU_RF_PWC_REG);
    v &= ~(1u << 26);                          /* PERIF_I2C_RSTB = 0 */
    v |= (1u << 27);                           /* XPD_PERIF_I2C = 1 */
    mmio_write32(PMU_RF_PWC_REG, v);
    for (volatile uint32_t i = 0; i < 400u; i++)
        ;
    v |= (1u << 26);                           /* release reset */
    mmio_write32(PMU_RF_PWC_REG, v);

    /* Enable the analog I2C mastership clocks. */
    mmio_write32(MODEM_LPCON_BASE + 0x10u,
                 mmio_read32(MODEM_LPCON_BASE + 0x10u) | 1u);
    mmio_write32(MODEM_LPCON_BASE + 0x18u,
                 mmio_read32(MODEM_LPCON_BASE + 0x18u) | (1u << 2));
    mmio_write32(I2C_ANA_CONF1, 0x00FFFDFFu);

    /* Power up BBPLL: global BBPLL ICG + XPD_BB_I2C / BBPLL_I2C / BBPLL. */
    mmio_write32(PMU_BASE + 0xCCu,
                 (1u << 25) | (1u << 28) | (1u << 29) | (1u << 30));

    /* Start BBPLL self-calibration. */
    v = mmio_read32(I2C_ANA_CONF0);
    v = (v & ~(1u << 2)) | (1u << 3);
    mmio_write32(I2C_ANA_CONF0, v);

    /* 480 MHz from the 40 MHz XTAL (ESP-IDF/esp-hal BBPLL table). */
    c6_regi2c_write_byte(I2C_ANA_SLAVE_BBPLL, 2, 0x50);
    c6_regi2c_write_byte(I2C_ANA_SLAVE_BBPLL, 3, 8);
    c6_regi2c_write_mask(I2C_ANA_SLAVE_BBPLL, 5, 6, 4, 0);
    c6_regi2c_write_mask(I2C_ANA_SLAVE_BBPLL, 5, 2, 0, 0);
    c6_regi2c_write_byte(I2C_ANA_SLAVE_BBPLL, 6, 0x73);
    c6_regi2c_write_mask(I2C_ANA_SLAVE_BBPLL, 9, 1, 0, 2);

    for (uint32_t i = 0; i < 200000u; i++) {
        if (mmio_read32(I2C_ANA_CONF0) & (1u << 24)) {
            locked = 1;
            break;
        }
    }
    for (volatile uint32_t i = 0; i < 2000u; i++)
        ;

    /* Stop calibration (workaround: calibration can report done early). */
    v = mmio_read32(I2C_ANA_CONF0);
    v = (v & ~(1u << 3)) | (1u << 2);
    mmio_write32(I2C_ANA_CONF0, v);
    mmio_write32(I2C_ANA_CONF1, 0x00FFFDFFu);

    if (!locked)
        return 0;
    g_c6_pll_ready = 1;
    return 1;
}

/* ---- clock reporting -------------------------------------------------- */

static uint32_t cpu_hz = 40000000u;
static uint32_t apb_hz = 40000000u;

static void clock_read_frequencies(void)
{
    uint32_t sys = mmio_read32(PCR_BASE + 0x110u);
    uint32_t xtal_mhz = (sys >> 24) & 0x7Fu;
    uint32_t sel = (sys >> 16) & 3u;
    uint32_t hproot;

    if (!xtal_mhz)
        xtal_mhz = 40u;

    if (sel == 1u) {
        uint32_t q = mmio_read32(PCR_BASE + 0x124u);
        uint32_t pll_mhz = (q >> 8) & 0x3FFu;
        uint32_t hs = (sys >> 8) & 0xFFu;

        if (!pll_mhz)
            pll_mhz = 480u;
        hproot = (pll_mhz * 1000000u) / (hs + 1u);
    } else {
        uint32_t ls = sys & 0xFFu;

        hproot = (xtal_mhz * 1000000u) / (ls + 1u);
    }

    {
        uint32_t cf = mmio_read32(PCR_BASE + 0x118u);
        uint32_t cd = (sel == 1u) ? ((cf >> 8) & 0xFFu) : (cf & 0xFFu);

        cpu_hz = hproot / (cd + 1u);
    }
    {
        uint32_t af = mmio_read32(PCR_BASE + 0x11Cu);
        uint32_t ad = (sel == 1u) ? ((af >> 8) & 0xFFu) : (af & 0xFFu);
        uint32_t ahb = hproot / (ad + 1u);
        uint32_t apbf = mmio_read32(PCR_BASE + 0x120u);
        uint32_t apbd = (apbf >> 8) & 0xFFu;

        apb_hz = ahb / (apbd + 1u);
    }

    if (cpu_hz == 0u || cpu_hz > 400000000u)
        cpu_hz = 40000000u;
    if (apb_hz == 0u || apb_hz > 200000000u)
        apb_hz = 40000000u;
}

uint32_t plat_apb_hz(void)
{
    return apb_hz;
}

uint32_t plat_cpu_hz(void)
{
    return cpu_hz;
}

/* Switch the C6 from the ROM's XTAL (40 MHz) to 160 MHz CPU with 40 MHz
 * AHB/APB.  The 480 MHz SPLL is divided by the fixed /3 HP_ROOT divider;
 * CPU_HS_DIV_NUM = 0 gives div1, AHB_HS_DIV_NUM = 3 gives div4 (40 MHz),
 * APB_DIV_NUM = 0 gives div1 (40 MHz).  MSPI_FAST_CLK follows SOC_ROOT_CLK,
 * so its HS divider must be set to /6 (80 MHz) before the root mux moves:
 * the reset value /4 would put flash at 120 MHz without timing tuning. */
static void clock_init_160m(void)
{
    uint32_t v;

    if (!c6_pll_enable())
        return;

    /* MSPI fast HS divider: field 5 = /6 = 480/6 = 80 MHz. */
    v = mmio_read32(PCR_BASE + 0x1Cu);
    v = (v & ~0xFF00u) | (5u << 8);
    mmio_write32(PCR_BASE + 0x1Cu, v);

    /* CPU = HP_ROOT / 1; clear the 120 MHz force bit. */
    v = mmio_read32(PCR_BASE + 0x118u);
    v &= ~0x0000FF00u;                          /* CPU_HS_DIV_NUM = 0 */
    v &= ~(1u << 16);                           /* CPU_HS_120M_FORCE = 0 */
    mmio_write32(PCR_BASE + 0x118u, v);

    /* AHB = HP_ROOT / 4 (field 3) = 40 MHz. */
    v = mmio_read32(PCR_BASE + 0x11Cu);
    v = (v & ~0xFF00u) | (3u << 8);
    mmio_write32(PCR_BASE + 0x11Cu, v);

    /* APB = AHB / 1 (field 0) = 40 MHz; disable auto decrease. */
    v = mmio_read32(PCR_BASE + 0x120u);
    v &= ~0x0000FFFFu;                          /* APB_DECREASE=0, APB_DIV=0 */
    mmio_write32(PCR_BASE + 0x120u, v);

    /* Move the root mux last.  RMW keeps LS_DIV_NUM and the read-only
     * XTAL-frequency field in bits 30:24. */
    v = mmio_read32(PCR_BASE + 0x110u);
    v &= ~(0xFF00u | (3u << 16));
    v |= (2u << 8) | (1u << 16);                /* HS_DIV=2, source=SPLL */
    mmio_write32(PCR_BASE + 0x110u, v);

    if (((mmio_read32(PCR_BASE + 0x110u) >> 16) & 3u) == 1u) {
        /* Keep the ROM's cycle-based delay calibrated for its flash helpers. */
        ((void (*)(uint32_t))0x40000048u)(160u);
    }
    clock_read_frequencies();
    kprintf("[clk] CPU %u MHz, APB %u MHz (SPLL)\n",
            (unsigned)(cpu_hz / 1000000u), (unsigned)(apb_hz / 1000000u));
}

/* ---- watchdogs -------------------------------------------------------- */

#define WDT_WKEY 0x50D83AA1u

static void watchdogs_disable(void)
{
    uint32_t v;

    /* TIMG0 watchdog: unlock, clear config0 (EN + flashboot + reset enables),
     * lock again. */
    mmio_write32(TIMG0_BASE + 0x64u, WDT_WKEY);
    mmio_write32(TIMG0_BASE + 0x48u, 0);
    mmio_write32(TIMG0_BASE + 0x64u, 0);

    /* LP_WDT: config0 bit31 EN, bit12 flashboot mode. */
    mmio_write32(LP_WDT_BASE + 0x18u, WDT_WKEY);
    v = mmio_read32(LP_WDT_BASE + 0x00u);
    v &= ~((1u << 31) | (1u << 12));
    mmio_write32(LP_WDT_BASE + 0x00u, v);
    mmio_write32(LP_WDT_BASE + 0x18u, 0);

    /* Super watchdog: auto-feed it so it never resets a running kernel. */
    mmio_write32(LP_WDT_BASE + 0x20u, WDT_WKEY);
    v = mmio_read32(LP_WDT_BASE + 0x1Cu);
    v |= (1u << 18);
    mmio_write32(LP_WDT_BASE + 0x1Cu, v);
    mmio_write32(LP_WDT_BASE + 0x20u, 0);
}

/* ---- PLIC + INTMTX ---------------------------------------------------- */

#define PLIC_ENABLE_REG    (PLIC_BASE + 0x00u)
#define PLIC_TYPE_REG      (PLIC_BASE + 0x04u)
#define PLIC_PRI_REG(n)    (PLIC_BASE + 0x10u + 4u * (n))
#define PLIC_THRESH_REG    (PLIC_BASE + 0x90u)

/* C6 interrupt sources (soc/interrupts.h): UART0=43, USJ=48,
 * SYSTIMER target0=57. */
#define UART0_SRC          43u
#define USJ_SRC            48u
#define SYSTIMER_TARGET0_SRC 57u
#define CPU_LINE_TICK      2u
#define CPU_LINE_UART      3u
#define CPU_LINE_USJ       4u

#define INTMTX_SRC_REG(s)  (INTMTX_BASE + 4u * (s))

static void plic_set_line(uint32_t line)
{
    mmio_write32(PLIC_PRI_REG(line), 1u);
    mmio_write32(PLIC_TYPE_REG,
                 mmio_read32(PLIC_TYPE_REG) & ~(1u << line));
    mmio_write32(PLIC_ENABLE_REG,
                 mmio_read32(PLIC_ENABLE_REG) | (1u << line));
}

/* ---- SYSTIMER tick + PLIC --------------------------------------------- */

/* SYSTIMER counts the 40 MHz XTAL through its fixed /2.5 divider = 16 MHz.
 * Target0 runs in period mode on unit0 (the same counter behind
 * plat_now_ns()), auto-reloading its match, and raises INTMTX source 57.
 * The handler only clears the pending bit; no TIMG0 timer setup remains. */
#define SYSTIMER_HZ           16000000u
#define SYSTIMER_PERIOD_M     0x03FFFFFFu

#define SYSTIMER_CONF_REG         (SYSTIMER_BASE + 0x00u)
#define SYSTIMER_UNIT0_OP_REG     (SYSTIMER_BASE + 0x04u)
#define SYSTIMER_TARGET0_CONF_REG (SYSTIMER_BASE + 0x34u)
#define SYSTIMER_UNIT0_HI_REG     (SYSTIMER_BASE + 0x40u)
#define SYSTIMER_UNIT0_LO_REG     (SYSTIMER_BASE + 0x44u)
#define SYSTIMER_COMP0_LOAD_REG   (SYSTIMER_BASE + 0x50u)
#define SYSTIMER_INT_ENA_REG      (SYSTIMER_BASE + 0x64u)
#define SYSTIMER_INT_CLR_REG      (SYSTIMER_BASE + 0x6Cu)

#define SYSTIMER_CLK_FO             (1u << 0)
#define SYSTIMER_TARGET0_WORK_EN    (1u << 24)
#define SYSTIMER_UNIT0_WORK_EN      (1u << 30)
#define SYSTIMER_CLK_EN             (1u << 31)
#define SYSTIMER_TARGET0_PERIOD_MODE (1u << 30)
#define SYSTIMER_UNIT0_UPDATE       (1u << 30)
#define SYSTIMER_UNIT0_VALID        (1u << 29)
#define SYSTIMER_COMP0_LOAD         (1u << 0)
#define SYSTIMER_INT_TARGET0        (1u << 0)

static uint32_t cfg_tick_hz = 100u;

static uint64_t systimer_read(void)
{
    mmio_write32(SYSTIMER_UNIT0_OP_REG, SYSTIMER_UNIT0_UPDATE);
    for (uint32_t spin = 0; spin < 1000u; spin++) {
        if (mmio_read32(SYSTIMER_UNIT0_OP_REG) & SYSTIMER_UNIT0_VALID)
            break;
    }
    uint32_t hi = mmio_read32(SYSTIMER_UNIT0_HI_REG) & 0xFFFFFu;
    uint32_t lo = mmio_read32(SYSTIMER_UNIT0_LO_REG);
    return ((uint64_t)hi << 32) | lo;
}

static uint64_t systimer_zero;

static void uart_rx_irq_setup(void)
{
    uint32_t v;

    mmio_write32(UART0_BASE + UART_INT_CLR_REG,
                 UART_INT_RXFIFO_FULL | UART_INT_RXFIFO_TOUT |
                 UART_INT_RXFIFO_OVF);
    v = mmio_read32(UART0_BASE + UART_CONF1_REG);
    mmio_write32(UART0_BASE + UART_CONF1_REG,
                 (v & ~0xFFu) | UART_RX_FULL_THRHD);
    v = mmio_read32(UART0_BASE + UART_TOUT_CONF_REG);
    v &= ~(0x3FFu << 2);
    v |= (UART_RX_TOUT_THRHD << 2) | 1u;   /* RX_TOUT_EN bit 0 */
    mmio_write32(UART0_BASE + UART_TOUT_CONF_REG, v);
    v = mmio_read32(UART0_BASE + UART_INT_ENA_REG);
    mmio_write32(UART0_BASE + UART_INT_ENA_REG,
                 v | UART_INT_RXFIFO_FULL | UART_INT_RXFIFO_TOUT |
                 UART_INT_RXFIFO_OVF);
}

unsigned uart_rx_ovf_count;

static void uart_rx_ovf_check(void)
{
    if (!(mmio_read32(UART0_BASE + UART_INT_RAW_REG) & UART_INT_RXFIFO_OVF))
        return;
    uart_rx_ovf_count++;
    mmio_write32(UART0_BASE + UART_INT_CLR_REG, UART_INT_RXFIFO_OVF);

    uint32_t conf0 = mmio_read32(UART0_BASE + UART_CONF0_REG);
    mmio_write32(UART0_BASE + UART_CONF0_REG, conf0 | UART_CONF0_RXFIFO_RST);
    mmio_write32(UART0_BASE + UART_CONF0_REG, conf0 & ~UART_CONF0_RXFIFO_RST);
}

void plat_timer_init(uint32_t hz)
{
    uint32_t period;

    cfg_tick_hz = hz ? hz : 1000u;
    period = SYSTIMER_HZ / cfg_tick_hz;
    if (period == 0u)
        period = 1u;
    if (period > SYSTIMER_PERIOD_M)
        period = SYSTIMER_PERIOD_M;

    /* Enable the 16 MHz timebase and unit0 first; target0 is released only
     * after its period has been applied (same order as ESP-IDF's HAL). */
    mmio_write32(SYSTIMER_CONF_REG,
                 SYSTIMER_CLK_FO | SYSTIMER_UNIT0_WORK_EN | SYSTIMER_CLK_EN);
    systimer_zero = systimer_read();

    /* Reset the PLIC enable/type state the ROM may have left, then route
     * the timer and UART sources onto our CPU lines. */
    mmio_write32(PLIC_ENABLE_REG, 0);
    mmio_write32(PLIC_TYPE_REG, 0);
    mmio_write32(PLIC_THRESH_REG, 1);

    mmio_write32(INTMTX_SRC_REG(SYSTIMER_TARGET0_SRC), CPU_LINE_TICK);
    plic_set_line(CPU_LINE_TICK);

    mmio_write32(INTMTX_SRC_REG(UART0_SRC), CPU_LINE_UART);
    plic_set_line(CPU_LINE_UART);
    uart_rx_irq_setup();

    mmio_write32(INTMTX_SRC_REG(USJ_SRC), CPU_LINE_USJ);
    plic_set_line(CPU_LINE_USJ);
    usj_irq_enable();

    /* Target0 in period mode on unit0: every period ticks the interrupt
     * and the compare advances itself; apply the period, then unmask and
     * only then enable the target itself. */
    mmio_write32(SYSTIMER_INT_ENA_REG, 0);
    mmio_write32(SYSTIMER_INT_CLR_REG, SYSTIMER_INT_TARGET0);
    mmio_write32(SYSTIMER_TARGET0_CONF_REG,
                 SYSTIMER_TARGET0_PERIOD_MODE |
                 (period & SYSTIMER_PERIOD_M));
    mmio_write32(SYSTIMER_COMP0_LOAD_REG, SYSTIMER_COMP0_LOAD);
    mmio_write32(SYSTIMER_INT_CLR_REG, SYSTIMER_INT_TARGET0);
    mmio_write32(SYSTIMER_INT_ENA_REG, SYSTIMER_INT_TARGET0);
    mmio_write32(SYSTIMER_CONF_REG,
                 SYSTIMER_CLK_FO | SYSTIMER_UNIT0_WORK_EN |
                 SYSTIMER_TARGET0_WORK_EN | SYSTIMER_CLK_EN);

    /* The C6 delivers each routed CPU line as its own interrupt number;
     * enable the three lines in mie. */
    __asm__ volatile("csrs mie, %0" : : "r"((1u << CPU_LINE_TICK) |
                                             (1u << CPU_LINE_UART) |
                                             (1u << CPU_LINE_USJ)));
}

static volatile uint64_t g_ticks;

void plat_timer_tick(void)
{
    uart_rx_ovf_check();
    g_ticks++;
    mmio_write32(SYSTIMER_INT_CLR_REG, SYSTIMER_INT_TARGET0);
    c6_led_tick();
}

uint64_t plat_ticks(void)
{
    return g_ticks;
}

uint32_t plat_tick_hz(void)
{
    return cfg_tick_hz;
}

int plat_irq_is_tick(uint32_t line)
{
    return line == CPU_LINE_TICK;
}

int plat_irq_foreign(uint32_t line)
{
    if (line == CPU_LINE_UART) {
        uart0_rx_drain();
        mmio_write32(UART0_BASE + UART_INT_CLR_REG,
                     UART_INT_RXFIFO_FULL | UART_INT_RXFIFO_TOUT);
        uart_rx_ovf_check();
        return 1;
    }
    /* USJ stays on the generic trap path: tty_poll() drains the packet and
     * plat_irq_service() acks it. */
    return 0;
}

void plat_irq_service(uint32_t line)
{
    if (line == CPU_LINE_USJ)
        usj_irq_service();
}

uint32_t plat_uptime_ms(void)
{
    return (uint32_t)(plat_now_ns() / 1000000ull);
}

uint64_t plat_now_ns(void)
{
    uint64_t ticks = systimer_read();

    if (ticks < systimer_zero)
        return 0;
    return ((ticks - systimer_zero) * 125ull) >> 1;   /* 16 MHz -> ns */
}

/* ---- flash block device ---------------------------------------------- */

/* ESP32-C6 ROM flash entry points (esp32c6.rom.ld).  Unlike the C3, the C6
 * ROM's esp_rom_spiflash_erase_sector() really erases (verified on hardware
 * with the flash probe: it takes the 4 KiB sector index and returns 0). */
#define ROM_SPIFLASH_WRITE        0x4000014Cu
#define ROM_SPIFLASH_READ         0x40000150u
#define ROM_SPIFLASH_CONFIG_PARAM 0x40000160u
#define ROM_SPIFLASH_ERASE_SECTOR 0x40000144u

typedef int (*rom_spiflash_read_t)(uint32_t addr, uint32_t *dest, int len);
typedef int (*rom_spiflash_write_t)(uint32_t addr, const uint32_t *src, int len);
typedef int (*rom_config_param_t)(uint32_t device_id, uint32_t chip_size,
                                  uint32_t block_size, uint32_t sector_size,
                                  uint32_t page_size, uint32_t status_mask);
typedef int (*rom_spiflash_erase_sector_t)(uint32_t sector_num);

#define FLASH_CHIP_SIZE   ((uint32_t)TOS_FLASH_BYTES)
#define FLASH_BLOCK_SIZE  0x10000u
#define FLASH_SECTOR_SIZE 0x1000u
#define FLASH_PAGE_SIZE   0x100u
#define NOR_SECTOR        4096u

static rom_spiflash_read_t   rom_flash_read   = (rom_spiflash_read_t)ROM_SPIFLASH_READ;
static rom_spiflash_write_t  rom_flash_write  = (rom_spiflash_write_t)ROM_SPIFLASH_WRITE;
static rom_config_param_t    rom_config_param = (rom_config_param_t)ROM_SPIFLASH_CONFIG_PARAM;
static rom_spiflash_erase_sector_t rom_flash_erase_sector =
    (rom_spiflash_erase_sector_t)ROM_SPIFLASH_ERASE_SECTOR;

static uint32_t g_flash_detected;

/* The ROM keeps its legacy flash record behind the pointer at
 * 0x4087ffec (esp32c6.rom.ld: rom_spiflash_legacy_data).  The record starts
 * with the JEDEC ID read by the ROM; its low byte is the capacity exponent
 * (bytes = 1 << code), e.g. 0x17 = 8 MiB, 0x16 = 4 MiB.  Read it before
 * config_param() rewrites the record with device_id = 0. */
#define ROM_FLASH_LEGACY_DATA_PTR 0x4087ffecu

static uint32_t flash_detect_from_rom(void)
{
    uint32_t raw = *(volatile uint32_t *)ROM_FLASH_LEGACY_DATA_PTR;
    uint32_t base = (raw >= 0x40800000u && raw < 0x40880000u)
                        ? raw
                        : ROM_FLASH_LEGACY_DATA_PTR;
    uint32_t id = *(volatile uint32_t *)base;
    uint32_t code = id & 0xffu;

    /* Only 1/2/4/8/16 MiB are valid JEDEC capacity codes, and a missing or
     * floating bus reads 0 or all ones. */
    if (id == 0u || id == 0xffffffffu || code < 20u || code > 24u)
        return 0;
    return 1u << code;
}

static void rom_flash_set_chip_size(void)
{
    uint32_t bytes = g_flash_detected ? g_flash_detected : FLASH_CHIP_SIZE;

    rom_config_param(0, bytes, FLASH_BLOCK_SIZE,
                     FLASH_SECTOR_SIZE, FLASH_PAGE_SIZE, 0xFFFFu);
}

static uint32_t flash_irq_off(void)
{
    uint32_t m;

    __asm__ volatile("csrr %0, mstatus" : "=r"(m));
    plat_irq_disable();
    return m & 8u;
}

static void flash_irq_restore(uint32_t mie)
{
    if (mie)
        plat_irq_enable();
}

static uint32_t g_flash_stage[512 / 4];

int plat_block_read(uint32_t lba, uint32_t count, void *buf)
{
    uint8_t *dst = buf;
    uint32_t addr = lba * 512u;

    for (; count > 0; count--, addr += 512u, dst += 512u) {
        if (((uint32_t)dst & 3u) == 0) {
            if (rom_flash_read(addr, (uint32_t *)dst, 512) != 0)
                return -1;
        } else {
            uint32_t i;
            if (rom_flash_read(addr, g_flash_stage, 512) != 0)
                return -1;
            for (i = 0; i < 512 / 4; i++)
                ((uint32_t *)dst)[i] = g_flash_stage[i];
        }
    }
    return 0;
}

int plat_block_write(uint32_t lba, uint32_t count, const void *buf)
{
    const uint8_t *src = buf;
    uint32_t addr = lba * 512u;
    uint32_t mie = flash_irq_off();
    int rc = 0;

    for (; count > 0; count--, addr += 512u, src += 512u) {
        if (((uint32_t)src & 3u) == 0) {
            if (rom_flash_write(addr, (const uint32_t *)src, 512) != 0) {
                rc = -1;
                break;
            }
        } else {
            uint32_t i;
            for (i = 0; i < 512 / 4; i++)
                g_flash_stage[i] = ((const uint32_t *)src)[i];
            if (rom_flash_write(addr, g_flash_stage, 512) != 0) {
                rc = -1;
                break;
            }
        }
    }
    flash_irq_restore(mie);
    return rc;
}

int plat_block_erase(uint32_t lba, uint32_t count)
{
    uint32_t first = (lba * 512u) / NOR_SECTOR;
    uint32_t last = (lba * 512u + count * 512u - 1) / NOR_SECTOR;
    uint32_t mie = flash_irq_off();
    int rc = 0;

    for (; first <= last; first++)
        if (rom_flash_erase_sector(first) != 0) {
            rc = -1;
            break;
        }
    flash_irq_restore(mie);
    return rc;
}

uint32_t plat_block_size(void)
{
    return 512;
}

uint32_t plat_flash_detected_bytes(void)
{
    return g_flash_detected;
}

uint32_t plat_block_count(void)
{
    return plat_lfs_blocks() * 8u;
}

/* ---- boot / power ----------------------------------------------------- */

#if TOS_XIP_CODE_OFFSET
static void xip_report(void)
{
    /* SPI0 MMU item 0: index at 0x380, content at 0x37c; valid is bit 9. */
    mmio_write32(0x60002380u, 0);
    uint32_t e0 = mmio_read32(0x6000237Cu);
    uint32_t want = (uint32_t)(TOS_XIP_MAP_BASE >> 16) | 0x200u;
    const volatile uint8_t *p = (const volatile uint8_t *)0x42000000u;

    kprintf("[xip] mmu[0]=%x want %x, window: %x %x %x %x\n",
            (unsigned)e0, (unsigned)want,
            (unsigned)p[0], (unsigned)p[1],
            (unsigned)p[2], (unsigned)p[3]);
}
#endif

void plat_board_early(void)
{
    plat_console_init();
    /* Bring the CPU up to 160 MHz before any timing-sensitive work; UART0
     * stays on the 40 MHz XTAL source, so the console is unaffected. */
    clock_init_160m();
#if TOS_XIP_CODE_OFFSET
    xip_report();
#endif
}

extern char trap_vectors[];

void plat_board_init(void)
{
    /* The C6 hard-wires the interrupt vector base to 256-byte alignment and
     * dispatches interrupts vectorially: mtvec must carry mode 1
     * (base | 1), or the core never takes an external interrupt. */
    uint32_t tv = (uint32_t)(uintptr_t)trap_vectors;
    __asm__ volatile("csrw mtvec, %0" : : "r"(tv | 1u));
    __asm__ volatile("csrw mideleg, zero");

    clock_read_frequencies();
    watchdogs_disable();

    /* Read the JEDEC ID before config_param() rewrites the ROM's record;
     * then tell the ROM the real chip size so its flash range checks use
     * the part actually fitted (4 MiB module or the 8 MiB reference). */
    g_flash_detected = flash_detect_from_rom();
#if TOS_BOOT_TRACE
    kprintf("[flash] detected %u bytes\n", (unsigned)g_flash_detected);
#endif
    rom_flash_set_chip_size();
}

void plat_shutdown(void)
{
    console_shutdown();
    plat_panic_halt();
}

void plat_reboot(void)
{
    console_shutdown();

    for (volatile int i = 0; i < 200000; i++)
        ;

    /* LP_AON_SYS_CFG bit31: HPSYS software reset. */
    mmio_write32(LP_AON_BASE + 0x34u,
                 mmio_read32(LP_AON_BASE + 0x34u) | (1u << 31));

    plat_panic_halt();
}

const char *plat_cpu_model(void)
{
    return "ESP32-C6";
}

int plat_window_needs_stack_alignment(void)
{
    return 0;
}
