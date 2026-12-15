#include "platform.h"
#include "board.h"
#include "board_internal.h"
#include "console.h"
#include "console_sink.h"
#include "uart_rx_ring.h"
#include "usj.h"

/* Board: ESP32-C3.
 *
 * Espressif UART0 (not 16550), TIMG0 for the tick, INTMTX to route it to
 * the CPU, and the TG0 watchdog that the ROM leaves running and that we
 * switch off before it resets us one second in (verified on the real
 * chip: a probe that just spins gets TG0WDT_SYS_RST every ~1 s).
 *
 * Register addresses and bit positions are from the esp32c3 register
 * headers vendored in third_party/esp32c3-soc/ (Apache-2.0, Espressif);
 * the UART bits were additionally exercised on the real chip by the
 * probe under scripts/esp-c3/. */

#define UART0_BASE   0x60000000u
#define TIMG0_BASE   0x6001F000u
#define INTMTX_BASE  0x600C2000u

/* ---- UART0 ----------------------------------------------------------- */

#define UART_FIFO_REG   0x00
#define UART_STATUS_REG 0x1C
#define UART_TXFIFO_CNT_V 0x3FF
#define UART_TXFIFO_CNT_S 16
#define UART_RXFIFO_CNT_V 0x3FF
#define UART_RXFIFO_CNT_S 0

/* The ROM configures UART0 for the console at 115200 8N1 before it jumps
 * to the image, so there is nothing to programme - just drain the FIFO
 * and go. */

static int uart_tx_count(void)
{
    return (mmio_read32(UART0_BASE + UART_STATUS_REG) >> UART_TXFIFO_CNT_S)
           & UART_TXFIFO_CNT_V;
}

static int uart_rx_count(void)
{
    return (mmio_read32(UART0_BASE + UART_STATUS_REG) >> UART_RXFIFO_CNT_S)
           & UART_RXFIFO_CNT_V;
}

/* UART0 RX ring (the same kernel/uart_rx_ring.h the RP ports use).  The
 * interrupt and the polled console read both move the 128-byte FIFO into
 * this ring; tty_poll() on the tick pops and cooks.  At 2 Mbaud the FIFO
 * holds 512 us of wire, while tty_char() costs more than the 5 us between
 * bytes, so cooking must not happen in the trap. */
static struct uart_rx_ring uart_rxq;    /* BSS zero is the empty state */

static void uart0_rx_drain(void)
{
    uint32_t irq = plat_irq_save();

    while (uart_rx_count() > 0)
        uart_rx_ring_push(&uart_rxq,
                          (uint8_t)mmio_read32(UART0_BASE + UART_FIFO_REG));
    plat_irq_restore(irq);
}

/* Dual console: UART0 (CH343 on GPIO20/21) and the hardware USB-Serial/JTAG
 * CDC (native USB connector).  Output goes to both, input is accepted from
 * whichever has data, so the board stays reachable over the wired line while
 * the USB port is being exercised.  The USJ path drops bytes when no host is
 * reading; the UART keeps everything. */

/* Shared USB-Serial/JTAG driver: see drivers/serial/usj/usj.h. */
static const usj_cfg_t c3_usj_cfg = {
    0x60043000u,                            /* USB_SERIAL_JTAG base */
    USJ_CFG_DP_PULLUP | USJ_CFG_PAD_ENABLE,
    1,                                      /* interrupt driven */
};

void plat_console_init(void)
{
    console_sink_reset();
    /* The ROM already left UART0 up; just bring up the USB CDC pads. */
    usj_init(&c3_usj_cfg);
}

/* Two consoles: UART0 (115200, 128-byte FIFO) and the native USB-Serial/JTAG
 * CDC.  The policy - which one paces output - is console_sink.c; this is only
 * the hardware. */
void plat_console_primary_putc(char c)
{
    uint32_t spins;

    /* The FIFO is 128 deep; 100 leaves headroom for our own CRLF pairs.
     * The wait is bounded on purpose (kernel/platform.h, console lower
     * half): TX_COUNT is a hardware counter that a wedged UART pin, a
     * stopped APB clock or an overflowing FIFO can hold at its limit, and
     * an unbounded loop here runs with the console lock held - one dead
     * transmitter would take the whole board's output with it.  Write
     * anyway when the bound expires: a dropped byte is diagnosable, a
     * silent board is not. */
    for (spins = 0; spins < 100000u; spins++) {
        if (uart_tx_count() < 100)
            break;
    }
    mmio_write32(UART0_BASE + UART_FIFO_REG, (uint8_t)c);
}

/* Best effort, used while the host is on USB: one character that does not
 * fit the transmitter is dropped, never waited for. */
void plat_console_primary_tryc(char c)
{
    if (uart_tx_count() < 100)
        mmio_write32(UART0_BASE + UART_FIFO_REG, (uint8_t)c);
}

void plat_console_secondary_putc(char c)
{
    usj_putc(c);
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

    for (spins = 0; spins < 100000u; spins++) {
        if (uart_tx_count() == 0)
            break;
    }
    /* Wait for the USJ packet only when USB is the active console (the
     * policy console_sink applies to output).  Calling usj_flush()
     * unconditionally stalls every UART0-session write for ~300k MMIO
     * polls while nobody reads COM10, with interrupts off, so the UART RX
     * FIFO overruns and an xfer line loses its prefix right after ACK/NAK
     * (measured 2026-12-15: first 159-317 bytes gone at 115200/1M).  On a
     * USB session the host is reading, so the flush is quick and keeps the
     * reboot/panic tail from being cut off. */
    if (console_sink_room() >= 0)
        usj_flush();
}

/* Echo paces itself against this instead of blocking in putc(): the drain
 * loop above would otherwise stop us from reading the 128-byte receive FIFO
 * for as long as the echo takes, which is longer than a tick for any burst
 * over ~100 characters. */
int plat_console_tx_room(void)
{
    int used = uart_tx_count();

    return used >= 100 ? 0 : 100 - used;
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
    }
    return c;
}


/* ---- TIMG0 tick + INTMTX --------------------------------------------- */

/* Timer input clock, divided down to 1 MHz; 1000 counts per tick at the
 * 1 kHz scheduler rate.
 *
 * The input is the APB clock, and which APB this is depends on whether
 * plat_clock_init() got the PLL up (see "CPU clock" below): 80 MHz at
 * 160 MHz CPU, 20 MHz when it falls back to the ROM's XTAL/2.  The count
 * rate is held at 1 MHz either way, so the reload value is clock-agnostic.
 * This timer is ONLY the scheduler tick; the wall clock is the SYSTIMER
 * below, which does not lose ticks in an interrupts-off window.
 *
 * History, because the numbers are not arbitrary: the tick used to fire at
 * 25 Hz because the divider was computed for 80 MHz APB while the chip was
 * still on the ROM's 20 MHz.  Three instruments agreed on the 20 MHz - the
 * 10 000-count alarm firing every 39.5 ms (253 kHz), 640 bytes of wire time
 * (55.5 ms at 115200) ticking the counter 15013 times, and 200 000 NOPs
 * (~10.4 ms) - and 253 kHz * 80 = 20.2 MHz.  A second bug hid behind the
 * first: T0_DIVIDER holds the divisor itself, not divisor-1. */
#define APB_CLK_FALLBACK_HZ   20000000u
#define TIMG_COUNT_HZ         1000000u

/* What the SoC clock actually came up as.  The TIMG divider above is derived
 * from it at run time, because plat_clock_init() may or may not get the PLL
 * up; see "CPU clock" near the bottom of this file. */
static uint32_t apb_hz = APB_CLK_FALLBACK_HZ;
/* CPU clock separately from APB: the C3 runs APB at 80 MHz at both the
 * 80 and 160 MHz CPU rates, so apb_hz*2 is only right when the divider
 * write is confirmed.  Reset value is XTAL/2 = 20 MHz. */
static uint32_t cpu_hz = APB_CLK_FALLBACK_HZ;

#define T0CONFIG_REG   (TIMG0_BASE + 0x00)
#define T0ALARMLO_REG  (TIMG0_BASE + 0x10)
#define T0ALARMHI_REG  (TIMG0_BASE + 0x14)
#define T0LOADLO_REG   (TIMG0_BASE + 0x18)
#define T0LOADHI_REG   (TIMG0_BASE + 0x1C)
#define T0LOAD_REG     (TIMG0_BASE + 0x20)
#define WDTCONFIG0_REG (TIMG0_BASE + 0x48)
#define WDTFEED_REG    (TIMG0_BASE + 0x60)
#define WDTWPROTECT_REG (TIMG0_BASE + 0x64)
#define INT_ENA_REG    (TIMG0_BASE + 0x70)
#define INT_CLR_REG    (TIMG0_BASE + 0x7C)
#define REGCLK_REG     (TIMG0_BASE + 0xFC)

#define REGCLK_CLK_EN       (1u << 31)  /* 0 = registers R/W disabled */
#define REGCLK_TIMER_ACTIVE (1u << 30)  /* default 1 */
#define REGCLK_WDT_ACTIVE   (1u << 29)  /* default 1 */

#define T0_EN          (1u << 31)
#define T0_INCREASE    (1u << 30)
#define T0_AUTORELOAD  (1u << 29)
#define T0_ALARM_EN    (1u << 10)   /* self-clearing on alarm */
#define T0_DIVIDER_S   13
#define T0_DIVIDER_M   0xFFFFu

#define WDT_WKEY       0x50D83AA1u
#define WDT_EN         (1u << 31)

/* ---- SYSTIMER: the 52-bit 16 MHz timebase ---------------------------- *
 *
 * T0 above is the scheduler tick, not the clock.  It reloads every 1 ms and
 * g_ticks counts the wraps, so every tick that lands in an interrupts-off
 * window is lost forever: a 10 min soak ended 56 s behind the host, and a
 * 256 KiB flash write lost 2.4 s in one go.  The SYSTIMER is the chip's
 * dedicated timebase: unit 0 is a 52-bit counter at a fixed 16 MHz from
 * XTAL, independent of CPU/APB and of interrupts, and it does not stall with
 * the core (CORE0_STALL_EN defaults off).  Read it instead; T0 keeps doing
 * the only job it is good at, firing the tick.
 *
 * UNIT0_OP.UPDATE latches the value registers; HI/LO are then a stable
 * snapshot.  The low 20 bits of HI are the upper half of the 52-bit count,
 * so the pair wraps only after 2^52 / 16e6 = 8.9 years. */
#define SYSTIMER_BASE          0x60023000u
#define SYSTIMER_CONF_REG      (SYSTIMER_BASE + 0x00)
#define SYSTIMER_UNIT0_OP_REG  (SYSTIMER_BASE + 0x04)
#define SYSTIMER_UNIT0_HI_REG  (SYSTIMER_BASE + 0x40)
#define SYSTIMER_UNIT0_LO_REG  (SYSTIMER_BASE + 0x44)

#define SYSTIMER_CLK_FO        (1u << 0)    /* force the counter clock on */
#define SYSTIMER_UNIT0_WORK_EN (1u << 30)
#define SYSTIMER_CLK_EN        (1u << 31)   /* register-file clock gate */
#define SYSTIMER_UNIT0_UPDATE  (1u << 30)
#define SYSTIMER_UNIT0_VALID   (1u << 29)

/* RTC_CNTL watchdog (the "super watchdog" esptool leaves armed). */
#define RTC_WDT_BASE            0x60008000u
#define RTC_WDT_CONFIG0_REG     0x90u
#define RTC_WDT_WPROTECT_REG    0xA8u

/* The SUPER watchdog on top of those: it fires ~3 s after boot
 * (rst SUPER_WDT_RST) even with the two watchdogs above off. */
#define RTC_SWD_CONF_REG        0xACu
#define RTC_SWD_WPROTECT_REG    0xB0u
#define RTC_SWD_DISABLE         (1u << 30)
#define RTC_SWD_WKEY            0x8F1D312Au

/* Software system reset.  OPTIONS0 bit 31 is write-only: setting it resets
 * the digital domain (the RTC domain survives) and the CPU restarts at the
 * ROM, which boots whatever sits at flash offset 0 - the same path esptool
 * takes after flashing.  Nothing to unlock, nothing to acknowledge: the
 * write either resets the chip or, if the bit were wrong, does nothing at
 * all and plat_panic_halt() keeps the machine stopped. */
#define RTC_CNTL_OPTIONS0_REG   0x000u
#define RTC_CNTL_SW_SYS_RST     (1u << 31)

/* INTMTX (interrupt matrix).  Source 32 is TG0 timer 0
 * (ETS_TG0_T0_LEVEL_INTR_SOURCE); every source has a MAP register at
 * base + 4*source holding the CPU line it feeds.  Lines 1 (WiFi) and 6
 * (permanently disabled) are unusable; we take 2.  TYPE is one bit per
 * line (0 = level, 1 = edge) and level is the reset default.  All routed
 * lines surface in RISC-V terms as mcause 0x80000000 | line - the esp-riscv
 * core reports the routed CPU LINE, not machine-external cause 11 (the tick
 * on line 2 arrives as 0x80000002, verified on the real chip). */
#define TG0_T0_SRC       32u
#define UART0_SRC        21u   /* ETS_UART0_INTR_SOURCE */
#define USJ_SRC          26u   /* ETS_USB_SERIAL_JTAG_INTR_SOURCE */
#define CPU_LINE_TICK    2u
#define CPU_LINE_UART    3u
#define CPU_LINE_USJ     4u
/* NB: third_party/esp32c3-soc/interrupts.h is NOT the C3's table - it is
 * missing the Bluetooth sources and numbers everything six lower (its
 * UART0 reads 15).  The numbers here are the real C3 ones: 21 and 32 are
 * verified on the chip, and 26 follows the same esp-idf file USJ shares
 * that spacing with (UART0, UART1, LEDC, EFUSE, TWAI, USJ). */
#define INT_ENABLE_REG   (INTMTX_BASE + 0x104)
#define INT_PRI_REG(n)   (INTMTX_BASE + 0x114 + 4 * (n))
#define INT_THRESH_REG   (INTMTX_BASE + 0x194)
#define TG_T0_MAP_REG    (INTMTX_BASE + 4 * TG0_T0_SRC)
#define UART0_MAP_REG    (INTMTX_BASE + 4 * UART0_SRC)

/* UART0 receive interrupts.  Polling the 128-byte receive FIFO from the tick
 * is not enough: a tick is 10 ms, which at 115200 baud is 115 bytes, so a
 * burst has only 13 bytes of headroom before the FIFO overruns and drops
 * characters (measured on the board: a 132-byte line arrives intact, 137
 * loses its tail).  Typing by hand never gets close; pasting a command does.
 *
 * Two sources, exactly like the vendor examples: "the FIFO is 30 bytes
 * full" for a stream, and "the receiver went quiet for 10 bit times" so a
 * single hand-typed character is picked up immediately rather than at the
 * next tick. */
#define UART_INT_ENA_REG     (UART0_BASE + 0x0C)
#define UART_INT_CLR_REG     (UART0_BASE + 0x10)
#define UART_CONF1_REG       (UART0_BASE + 0x24)
#define UART_MEM_CONF_REG    (UART0_BASE + 0x60)

#define UART_INT_RXFIFO_FULL  (1u << 0)
#define UART_INT_RXFIFO_TOUT  (1u << 8)
#define UART_CONF1_RX_TOUT_EN (1u << 21)
#define UART_RX_FULL_THRHD    30u
#define UART_RX_TOUT_THRHD    10u

/* ---- receive overrun --------------------------------------------------
 * The console is drained from an interrupt, but the kernel still runs with
 * interrupts off: an exec, a flash write or a long print keeps the FIFO
 * unread for milliseconds, and a 128-byte FIFO at 115200 holds 11 ms.  A
 * burst longer than that (a 24-line paste was enough) overflows it - and
 * this UART does not merely lose the extra bytes, it stops delivering and
 * raises nothing afterwards.  Symptom: the paste runs 20 commands and then
 * the console is deaf while the tick and every task keep running, until
 * the board is reset.  Resetting the receive FIFO is what brings it back.
 * Whatever was still queued is dropped, but at that point it is stale
 * input anyway. */
#define UART_INT_RAW_REG      (UART0_BASE + 0x04)
#define UART_CONF0_REG        (UART0_BASE + 0x20)
#define UART_INT_RXFIFO_OVF   (1u << 4)
#define UART_CONF0_RXFIFO_RST (1u << 17)

unsigned uart_rx_ovf_count;

static void uart_rx_ovf_check(void)
{
    if (!(mmio_read32(UART_INT_RAW_REG) & UART_INT_RXFIFO_OVF))
        return;
    uart_rx_ovf_count++;
    mmio_write32(UART_INT_CLR_REG, UART_INT_RXFIFO_OVF);

    uint32_t conf0 = mmio_read32(UART_CONF0_REG);
    mmio_write32(UART_CONF0_REG, conf0 | UART_CONF0_RXFIFO_RST);
    mmio_write32(UART_CONF0_REG, conf0 & ~UART_CONF0_RXFIFO_RST);
}


static uint32_t tick_reload;
static uint32_t tick_config;
static uint32_t cfg_tick_hz = 100u;   /* what plat_timer_init was asked for */

/* SYSTIMER unit 0, latched read.  Called from plat_now_ns() and once from
 * plat_timer_init() to record the zero. */
static uint64_t systimer_read(void)
{
    /* UPDATE latches the counter, but the first HI/LO read can still return
     * the previous snapshot: a 3 s busy loop once read as 1 ms because the
     * code did not wait for VALUE_VALID.  Poll it (bounded - a wedged
     * handshake must not take the whole kernel with it), then read. */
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

void plat_timer_init(uint32_t hz)
{
    /* Start the independent timebase before anything can ask for the clock.
     * T0 below is only the scheduler tick; plat_now_ns() reads this. */
    mmio_write32(SYSTIMER_CONF_REG,
                 SYSTIMER_CLK_FO | SYSTIMER_UNIT0_WORK_EN | SYSTIMER_CLK_EN);
    systimer_zero = systimer_read();

    /* 1 MHz count rate whatever the APB is; the field holds the divisor. */
    uint32_t timg_div = apb_hz / TIMG_COUNT_HZ;

    /* Remember the rate rather than a constant: process_tick() divides it
     * to account CPU time and uptime() reports it, so a board that answers
     * from a #define would lie the moment the rate changed. */
    cfg_tick_hz = hz;
    tick_reload = TIMG_COUNT_HZ / hz;

    /* Register clock gate comes first: bit31 defaults to 0 ("registers
     * can not be read or written by software") while bits 30/29 default
     * to 1.  Writing bit31 ALONE wipes the two default-1 bits and with
     * them the timer's functional clock (verified on the real chip) -
     * all three always go together. */
    mmio_write32(REGCLK_REG,
                 REGCLK_CLK_EN | REGCLK_TIMER_ACTIVE | REGCLK_WDT_ACTIVE);

    /* Route TG0 T0 to CPU line 2 (level type is the reset default of the
     * 1-bit-per-line TYPE register; priority 1), then enable it. */
    mmio_write32(TG_T0_MAP_REG, CPU_LINE_TICK);
    mmio_write32(INT_PRI_REG(CPU_LINE_TICK), 1);
    mmio_write32(INT_THRESH_REG, 1);
    mmio_write32(INT_ENABLE_REG, mmio_read32(INT_ENABLE_REG) | (1u << CPU_LINE_TICK));

    /* Console input on its own line, see the UART_INT_* comment above.
     * The USB-Serial/JTAG takes a third line for the same reason: its RX
     * is one 64-byte USB packet per interrupt, and picking that up at the
     * next tick (64 B/tick = 6.4 KiB/s) was what pinned the file transfer
     * to 1 KiB/s.  Line 4, like the others - level type is the reset
     * default of the TYPE register, priority 1. */
    mmio_write32(UART0_MAP_REG, CPU_LINE_UART);
    mmio_write32(INT_PRI_REG(CPU_LINE_UART), 1);
    mmio_write32(INT_ENABLE_REG, mmio_read32(INT_ENABLE_REG) | (1u << CPU_LINE_UART));

    mmio_write32(INTMTX_BASE + 4 * USJ_SRC, CPU_LINE_USJ);
    mmio_write32(INT_PRI_REG(CPU_LINE_USJ), 1);
    mmio_write32(INT_ENABLE_REG, mmio_read32(INT_ENABLE_REG) | (1u << CPU_LINE_USJ));
    usj_irq_enable();             /* route first, then enable the source */

    mmio_write32(UART_CONF1_REG,
                 (mmio_read32(UART_CONF1_REG) & ~0x1FFu) | UART_RX_FULL_THRHD);
    mmio_write32(UART_CONF1_REG,
                 mmio_read32(UART_CONF1_REG) | UART_CONF1_RX_TOUT_EN);
    mmio_write32(UART_MEM_CONF_REG,
                 (mmio_read32(UART_MEM_CONF_REG) & ~(0x3FFu << 16))
                 | (UART_RX_TOUT_THRHD << 16));
    /* Overrun is enabled as well: it is the one condition that leaves the
     * receiver deaf, so it must interrupt rather than wait for the next
     * tick to notice. */
    mmio_write32(UART_INT_ENA_REG,
                 mmio_read32(UART_INT_ENA_REG)
                 | UART_INT_RXFIFO_FULL | UART_INT_RXFIFO_TOUT
                 | UART_INT_RXFIFO_OVF);

    /* Timer: APB / timg_div = 1 MHz, counts up from 0 to the reload value
     * (10000 counts = 10 ms), alarm fires, counter reloads.  The divider
     * field holds the divisor itself, not divisor-1 (0 would mean 65536):
     * writing 79 gave 20 MHz/79 = 253 kHz and 19 gave 1.052 MHz, a ratio of
     * 79/19 - that is how the encoding was pinned down on the real chip.
     * Register readbacks are truthful
     * (ALARMLO reads 0x2710, CONFIG reads back bit-exact) - earlier probe
     * notes claiming otherwise were an artifact of a broken hex-print
     * loop in the probe, not a chip property. */
    mmio_write32(T0LOADLO_REG, 0);
    mmio_write32(T0LOADHI_REG, 0);
    mmio_write32(T0ALARMLO_REG, tick_reload);
    mmio_write32(T0ALARMHI_REG, 0);
    tick_config = T0_EN | T0_INCREASE | T0_AUTORELOAD | T0_ALARM_EN |
                  ((timg_div & T0_DIVIDER_M) << T0_DIVIDER_S);
    mmio_write32(T0CONFIG_REG, tick_config);
    mmio_write32(T0LOAD_REG, 1);          /* any write reloads to 0 */

    mmio_write32(INT_ENA_REG, 1u);        /* T0 interrupt enable */

    /* No mie here: the esp-riscv core has no such CSR.  A routed line is
     * enabled by INTMTX alone and gated by mstatus.MIE, which
     * plat_irq_enable() switches on. */
}

static volatile uint64_t g_ticks;

void plat_timer_tick(void)
{
    /* Cheap insurance for the deaf-receiver case: even if the overrun
     * interrupt is masked by the very interrupts-off window that caused
     * it, the next tick brings the console back. */
    uart_rx_ovf_check();
    g_ticks++;
    mmio_write32(INT_CLR_REG, 1u);        /* clear T0 level interrupt */
    /* ALARM_EN self-clears when the alarm fires and AUTORELOAD does not
     * restore it - every tick must re-arm or the heartbeat stops after a
     * single beat (verified on the real chip).  The fully silent handler
     * (no UART access, no readbacks) sustains this indefinitely. */
    mmio_write32(T0CONFIG_REG, tick_config);
}

uint64_t plat_ticks(void)
{
    return g_ticks;
}

uint32_t plat_tick_hz(void)
{
    return cfg_tick_hz;
}

/* Which routed line is the clock.  Everything else the board wires up is
 * housekeeping and must not run the scheduler's tick path (that would spend
 * a time slice and advance the clock once per received byte). */
int plat_irq_is_tick(uint32_t line)
{
    return line == CPU_LINE_TICK;
}

/* Lines this board owns for console input; everything else that is routed
 * belongs to a driver (the WiFi MAC registered through the OSI table).
 *
 * UART is claimed here: drain the 128-byte FIFO into the ring and ack, so
 * arch/rv32's generic path does not run tty_poll() (the line editor) inside
 * the trap.  The USJ stays on the generic path - its FIFO is one 64-byte USB
 * packet with the host's flow control, and usj_irq_service() owns the ack
 * after that drain. */
extern int wifi_irq_dispatch(uint32_t line) __attribute__((weak));

int plat_irq_foreign(uint32_t line)
{
    if (line == CPU_LINE_UART) {
        uart0_rx_drain();
        mmio_write32(UART_INT_CLR_REG,
                     UART_INT_RXFIFO_FULL | UART_INT_RXFIFO_TOUT);
        uart_rx_ovf_check();
        return 1;
    }
    if (line == CPU_LINE_USJ)
        return 0;
    return wifi_irq_dispatch ? wifi_irq_dispatch(line) : 0;
}

/* The receive-timeout bit is a latch, not a level: it stays set until it is
 * written back, so the interrupt would re-fire immediately on return and
 * starve every task (symptom: keystrokes echo but nothing executes).  The
 * USJ packet bit behaves the same from the software side - the trap
 * handler's generic tty_poll drains it, then acks here, so a packet arriving
 * in between re-latches and fires again.  UART is drained and acked in
 * plat_irq_foreign() instead. */
void plat_irq_service(uint32_t line)
{
    if (line == CPU_LINE_USJ)
        usj_irq_service();
}

uint32_t plat_uptime_ms(void)
{
    /* From the clock, not from the tick count: the tick is a scheduling
     * knob, the clock is what the user asked for. */
    return (uint32_t)(plat_now_ns() / 1000000ull);
}

/* The clock is the 52-bit SYSTIMER, not g_ticks: at 16 MHz one count is
 * 62.5 ns, and because the counter is free-running it keeps counting while
 * interrupts are off (flash erase, exec, a long syscall).  Subtracting the
 * zero recorded in plat_timer_init makes uptime start at 0 even if the ROM
 * left the counter somewhere. */
uint64_t plat_now_ns(void)
{
    uint64_t ticks = systimer_read();

    if (ticks < systimer_zero) {
        /* The counter only wraps after 8.9 years; a smaller value means the
         * first read raced the start.  Treat it as zero rather than a huge
         * jump backwards. */
        return 0;
    }
    return ((ticks - systimer_zero) * 125ull) >> 1;   /* 16 MHz -> ns */
}

/* ---- flash block device ---------------------------------------------- */

/* The cache window at 0x3C000000 does not answer guest reads (verified by
 * scripts/esp-c3/drom.S), so the partition is served through the ROM's SPI
 * flash routines instead.  The second-stage bootloader has already probed
 * the chip and loaded this image with them, so no controller setup is
 * needed on our side (verified on the real chip by
 * scripts/esp-c3/flashread.S: flash 0x0 reads back the 0xE9 image header
 * and 0x100000 the littlefs superblock).
 *
 * Addresses are the ROM entry points from esp-idf's esp32c3.rom.ld:
 *   esp_rom_spiflash_read(src_addr, dest, len)   = 0x40000130
 *   esp_rom_spiflash_write(dest_addr, src, len)  = 0x4000012c
 * len is in bytes, dest/src must be word aligned, 0 == success.
 *
 * NOR constraints shape the write path: programming can only clear bits,
 * so a prog is a minimal-change write (words that already hold the wanted
 * value are skipped, a word needing 1->0 conversion is an error).
 *
 * Erase CANNOT use the ROM: all three ROM variants
 * (esp_rom_spiflash_erase_sector 0x40000128, high-level
 * spi_flash_erase_sector 0x40000188, old SPI_sector_erase 0x4000020c)
 * either return 0 without erasing or fail outright - verified on the real
 * chip by a written pattern surviving both calls and a reset
 * (scripts/esp-c3/flasher2.S, flasher3.S, flashcfg.S).  The erase goes
 * through the SPI1 flash controller (SPI_MEM #1, 0x60002000) hardware
 * command bits instead: write 1 to fire, the bit reads back 0 when done,
 * and the controller polls the chip busy flag before finishing
 * (scripts/esp-c3/flashspi.S proved a real erase this way). */

#define ROM_SPIFLASH_WRITE        0x4000012cu
#define ROM_SPIFLASH_READ         0x40000130u

#define SPI1_BASE                 0x60002000u
#define SPI1_CMD_REG              0x00u   /* R/W/SC command bits */
#define SPI1_CMD_FLASH_WREN       (1u << 30)
#define SPI1_CMD_FLASH_SE         (1u << 24)
#define SPI1_ADDR_REG             0x04u   /* address for SE/PP */

typedef int (*rom_spiflash_read_t)(uint32_t addr, uint32_t *dest, int len);
typedef int (*rom_spiflash_write_t)(uint32_t addr, const uint32_t *src, int len);
typedef int (*rom_config_param_t)(uint32_t device_id, uint32_t chip_size,
                                  uint32_t block_size, uint32_t sector_size,
                                  uint32_t page_size, uint32_t status_mask);

#define ROM_SPIFLASH_CONFIG_PARAM 0x40000134u
#define FLASH_CHIP_SIZE   0x400000u   /* 4 MiB */
#define FLASH_BLOCK_SIZE  0x10000u    /* 64 KiB */
#define FLASH_SECTOR_SIZE 0x1000u     /* 4 KiB */
#define FLASH_PAGE_SIZE   0x100u      /* 256 B */
typedef int (*rom_spiflash_erase_t)(uint32_t sector);

#define LFS_LBA_START  PLAT_LFS_LBA           /* 1024 = flash 0x80000 */
#define NOR_SECTOR     4096u

static rom_spiflash_read_t   rom_flash_read   = (rom_spiflash_read_t)ROM_SPIFLASH_READ;
static rom_spiflash_write_t  rom_flash_write  = (rom_spiflash_write_t)ROM_SPIFLASH_WRITE;
static rom_config_param_t    rom_config_param = (rom_config_param_t)ROM_SPIFLASH_CONFIG_PARAM;

/* JEDEC capacity read from the ROM's boot-loader record, 0 if unknown. */
static uint32_t g_flash_detected;

/* The ROM's chip record says 2 MiB after boot, and every ROM flash call
 * range-checks against it (reads past 0x200000 fail: flashsz.S).  Tell
 * the truth: the boot loader's JEDEC ID when it is readable, otherwise this
 * board's 4 MiB.  Must happen before any ROM flash call; verified by
 * flashcfg.S (config returns 0, 0x3FC000 readable). */
static void rom_flash_set_chip_size(void)
{
    uint32_t bytes = g_flash_detected ? g_flash_detected : FLASH_CHIP_SIZE;

    rom_config_param(0, bytes, FLASH_BLOCK_SIZE,
                     FLASH_SECTOR_SIZE, FLASH_PAGE_SIZE, 0xFFFFu);
}

/* Fire one SPI1 hardware command bit and wait for it to self-clear. */
static void spi1_command(uint32_t bit)
{
    mmio_write32(SPI1_BASE + SPI1_CMD_REG, bit);
    while (mmio_read32(SPI1_BASE + SPI1_CMD_REG) & bit)
        ;
}

/* Erase one 4 KiB NOR sector by byte offset from the flash base. */
static int spi1_erase_sector_at(uint32_t flash_addr)
{
    mmio_write32(SPI1_BASE + SPI1_ADDR_REG, flash_addr);
    spi1_command(SPI1_CMD_FLASH_WREN);
    spi1_command(SPI1_CMD_FLASH_SE);
    return 0;
}

/* Program and erase must not be interrupted.
 *
 * The erase path busy-waits on the SPI controller from code the icache already
 * holds - a fetch through a cold line while the flash is erasing stalls until
 * the operation ends, which is only slow - but a handler that runs between two
 * ROM flash calls races the controller the ROM is driving directly.  Masking
 * for the tens of milliseconds an erase takes is much cheaper than that race.
 * The state is put back exactly: this also runs during boot, before interrupts
 * are enabled at all. */
static uint32_t flash_irq_off(void)
{
    uint32_t m;

    __asm__ volatile("csrr %0, mstatus" : "=r"(m));
    plat_irq_disable();
    return m & 8u;                      /* mstatus.MIE */
}

static void flash_irq_restore(uint32_t mie)
{
    if (mie)
        plat_irq_enable();
}

/* One word-aligned staging sector for the ROM's flash calls, shared by the
 * read and write fallbacks: littlefs reaches the block device under fs_lock,
 * so a read and a write can never be in flight at the same time.  Two 512 B
 * buffers cost 1 KiB of .bss for a case that never happens. */
static uint32_t g_flash_stage[512 / 4];

int plat_block_read(uint32_t lba, uint32_t count, void *buf)
{
    uint8_t *dst = buf;
    uint32_t addr = lba * 512u;   /* lba is GLOBAL (the partition starts at
                                   * PLAT_LFS_LBA = flash 0x100000); callers
                                   * pass PLAT_LFS_LBA + first, so the flash
                                   * address is simply lba * sector_size */

    /* The ROM wants a word-aligned destination.  Sector-sized staging
     * keeps the special case small. */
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

    /* Write straight through.  This used to read each sector back first and
     * program only the words that differed ("minimal-change prog"), which is
     * safe on NOR but doubles the ROM calls and adds a word-by-word compare
     * in the middle: 44 KiB/s measured, against 88 KiB/s for the same bytes
     * written once.  The only caller that matters is littlefs, which
     * programs blocks it has just erased - every bit it writes is already 1,
     * so there is nothing to check.  A caller that writes over live data
     * still gets NOR semantics (1->0 only); plat_block_erase is the way
     * back. */
    for (; count > 0; count--, addr += 512u, src += 512u) {
        if (((uint32_t)src & 3u) == 0) {
            if (rom_flash_write(addr, (const uint32_t *)src, 512) != 0) {
                rc = -1;
                break;
            }
        } else {
            /* The ROM wants word-aligned source data. */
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
        if (spi1_erase_sector_at(first * NOR_SECTOR) != 0) {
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

/* The ROM keeps a legacy flash-chip record at ROM_SPIFLASH_LEGACY_DATA.  Its
 * device_id is the JEDEC ID read by the boot loader; the low byte is the
 * capacity code (bytes = 1 << code).  chip_size is the ROM's conservative
 * 2 MiB default, so it cannot be used for detection - the ID can. */
#define ROM_SPIFLASH_LEGACY_DATA 0x3fcdfff0u

/* Read the JEDEC ID before esp_rom_spiflash_config_param() rewrites the
 * record: that call stores deviceId (we pass 0), so afterwards the field no
 * longer identifies the part. */
static uint32_t flash_detect_from_rom(void)
{
    uint32_t raw = *(volatile uint32_t *)ROM_SPIFLASH_LEGACY_DATA;
    uint32_t base = (raw >= 0x3fc00000u && raw < 0x3fcf0000u)
                        ? raw
                        : ROM_SPIFLASH_LEGACY_DATA;
    uint32_t id = *(volatile uint32_t *)base;
    uint32_t code = id & 0xffu;

    /* Only 1/2/4/8/16 MiB are valid JEDEC capacity codes, and a missing or
     * floating bus reads 0 or all ones. */
    if (id == 0u || id == 0xffffffffu || code < 20u || code > 24u)
        return 0;
    return 1u << code;
}

uint32_t plat_flash_detected_bytes(void)
{
    return g_flash_detected;
}

uint32_t plat_block_count(void)
{
    return plat_lfs_blocks() * 8u;
}

/* ---- CPU clock: XTAL/2 (20 MHz) -> PLL (160 MHz CPU, 80 MHz APB) -----
 *
 * The ROM hands the image a CPU clocked from XTAL divided by two; the
 * 160 MHz esp-idf runs at is set up by its second-stage bootloader, which a
 * flash-loaded image never sees.  Bringing the PLL up here is what makes the
 * APB 80 MHz instead of 20, and the core eight times faster.
 *
 * The sequence is esp-idf's rtc_clk_bbpll_enable -> configure ->
 * cpu_freq_to_pll_mhz for the C3, in the same order: power the PLL up, tell
 * the digital side which frequency to expect, let the internal I2C reach the
 * BBPLL and start its calibration, write the analog configuration, then move
 * the CPU clock mux.  Two things are checked before anything is used:
 *
 *   - the SoC state, because the register offsets are only trusted once they
 *     describe the XTAL/2 the board measurably runs at today (SOC_CLK_SEL =
 *     XTAL, PRE_DIV_CNT = 1; the board reads sysclk=000a8001 per=00000040
 *     before the switch, per being CPUPERIOD_SEL = PLL/6 at +0x000).  If it
 *     does not look like that, nothing is touched and the tick keeps working
 *     off the 20 MHz fallback.
 *   - the BBPLL lock bit, before the mux is moved.  Moving a mux onto a PLL
 *     that never locked leaves the chip with no clock at all, so a failed
 *     calibration is not fatal here: the board simply stays at 20 MHz.
 *
 * The BBPLL has no memory-mapped register file; its registers live on the
 * RTC's internal I2C bus and are reached through the ROM helpers that
 * esp-idf's own PHY code uses (esp32c3.rom.ld: rom_i2c_writeReg 0x4000195c,
 * rom_i2c_writeReg_Mask 0x40001960, rom_i2c_readReg 0x40001954).
 *
 * The console survives because it is not clocked from the APB: the ROM
 * leaves UART_SCLK_SEL on XTAL (3), and the divisor it programmed (347,
 * i.e. 40 MHz / 115200) keeps dividing the 40 MHz crystal whatever the CPU
 * mux does - measured on the board: sclk_sel=3 cdiv=347 before the switch,
 * console untouched after it.  A console that had been put on the APB
 * source would need its divisor recomputed instead, so that case is handled
 * too, just in case a future ROM differs.
 *
 * What the switch is worth, verified on the real chip: TIMG divides the APB
 * by 80 for a 1 MHz count rate, and `uptime` advanced 6.652 s over 6.652 s
 * of host time, so APB really is 80 MHz; a filesystem write of 100 KiB went
 * from 7.2 KiB/s to 85 KiB/s with it.  This does NOT identify the CPU rate:
 * the C3 runs APB at 80 MHz for both the 80 and 160 MHz CPU divider, so the
 * core's own rate needs a throughput check (a 100M-nop loop reads ~80 or
 * ~160 Mnop/s) and the divider register has to be read back.  See the
 * +0x008 note below. */

#define SYSTEM_BASE           0x600C0000u
/* C3 puts CPU_PER_CONF at +0x008, not +0x000 (that offset is a different
 * register on this chip).  With the wrong offset the CPUPERIOD_SEL and
 * PLL_FREQ_SEL writes were dropped on the floor and the core stayed at
 * PLL/6 = 80 MHz while this file printed 160: CoreMark measured ~170
 * instead of ~350, and a 100M-nop loop ran at 77 Mnop/s. */
#define SYSTEM_CPU_PER_CONF   (SYSTEM_BASE + 0x008)
#define SYSTEM_SYSCLK_CONF    (SYSTEM_BASE + 0x058)

#define CPUPERIOD_SEL_M       0x3u          /* 0 = PLL/6 (80), 1 = PLL/3 (160) */
#define PLL_FREQ_SEL          (1u << 2)     /* 1 = 480 MHz VCO */
#define SOC_CLK_SEL_S         10
#define SOC_CLK_SEL_M         (0x3u << SOC_CLK_SEL_S)
#define PRE_DIV_CNT_M         0x3FFu        /* field holds divider-1 */

#define RTC_PLL_OPTIONS0      (RTC_WDT_BASE + RTC_CNTL_OPTIONS0_REG)
#define PLL_FORCE_PD_BITS     ((1u << 6) | (1u << 8) | (1u << 10))
                                            /* BB_I2C, BBPLL_I2C, BBPLL */

#define ANA_CONF_REG          0x6000E044u
#define ANA_I2C_BBPLL         (1u << 17)    /* clear to let I2C reach BBPLL */
#define I2C_MST_ANA_CONF0     0x6000E040u
#define BBPLL_STOP_FORCE_HIGH (1u << 2)
#define BBPLL_STOP_FORCE_LOW  (1u << 3)

/* BBPLL register file: block 0x66, host 0, one byte per register. */
#define BBPLL_BLOCK           0x66
#define BBPLL_HOST            0
#define BBPLL_MODE_HF         4
#define BBPLL_OC_REF_DIV      2
#define BBPLL_OC_DIV_7_0      3
#define BBPLL_OC_DR1          5             /* bits 2:0 */
#define BBPLL_OC_DR3          5             /* bits 6:4 */
#define BBPLL_OC_DCUR         6
#define BBPLL_OC_VCO_DBIAS    9
#define BBPLL_OR_LOCK         8
#define BBPLL_LOCK            (1u << 7)

#define ROM_I2C_WRITE      ((void (*)(uint8_t, uint8_t, uint8_t, uint8_t)) \
                            0x4000195Cu)
#define ROM_I2C_WRITE_MASK ((void (*)(uint8_t, uint8_t, uint8_t, uint8_t, \
                                      uint8_t, uint8_t))0x40001960u)
#define ROM_I2C_READ       ((uint8_t (*)(uint8_t, uint8_t, uint8_t)) \
                            0x40001954u)

#define UART_CLKDIV_REG       0x14u
#define UART_CLK_CONF_REG     0x78u
#define UART_SCLK_SEL_S       20
#ifndef TOS_UART_BAUD
#define UART_BAUD             115200u
#else
#define UART_BAUD ((uint32_t)TOS_UART_BAUD)
#endif

uint32_t plat_apb_hz(void)
{
    return apb_hz;
}

/* CLKDIV = int<<0 | frac<<20; the fraction is 1/16ths, so the exact divisor
 * is (apb*16)/baud with the low four bits becoming the fraction.  Only the
 * two fields are written - the rest of the register is reserved. */

static void uart_set_baud(uint32_t apb, uint32_t baud)
{
    /* CLKDIV packs the integer divisor in [11:0] and the 1/16 fraction in
     * [19:16]; the usual formula gives them packed as int<<4 | frac, so the
     * two halves must be split.  Writing the packed value (what this did
     * before) put the fraction bits into the integer field - harmless only
     * because the ROM's XTAL clock meant this function was never called. */
    uint32_t div = (apb << 4) / baud;
    uint32_t reg = ((div >> 4) & 0x0FFFu) | ((div & 0xFu) << 16);

    mmio_write32(UART0_BASE + UART_CLKDIV_REG, reg);
}

/* ioctl(CONSOLE_OP_BAUD): the shell prints its ack at the old rate, then
 * this drains the transmitter and re-divides.  APB is fixed at 80 MHz after
 * plat_clock_init() and UART0 was moved onto it there. */
int plat_console_set_baud(uint32_t baud)
{
    if (baud < 1200u || baud > 6000000u)
        return -1;
    plat_console_flush();
    {
        /* The FIFO count does not include the shift register: one character
         * at 115200 is 87 us, so wait two milliseconds before re-dividing,
         * or the ack's last byte is cut in half. */
        uint32_t t = plat_uptime_ms();

        while ((uint32_t)(plat_uptime_ms() - t) < 2u)
            ;
    }
    uart_set_baud(apb_hz, baud);
    return (int)baud;
}

/* UART_SCLK_SEL values (soc_periph_uart_clk_src_legacy_t): 1 = APB,
 * 2 = RC_FAST (~17.5 MHz), 3 = XTAL (40 MHz).  The ROM console runs on
 * XTAL, so its divisor survives an APB change; only an APB-clocked console
 * has to be re-divided afterwards. */
#define UART_SCLK_APB         1u

static void plat_clock_init(void)
{
    uint32_t sysclk = mmio_read32(SYSTEM_SYSCLK_CONF);
    uint32_t per = mmio_read32(SYSTEM_CPU_PER_CONF);
    uint32_t clkconf = mmio_read32(UART0_BASE + UART_CLK_CONF_REG);
    uint32_t i, locked = 0;

    if (((sysclk >> SOC_CLK_SEL_S) & 3u) != 0u || (sysclk & PRE_DIV_CNT_M) != 1u) {
        kprintf("[clk] not on XTAL/2 (sysclk=%08x per=%08x), staying at 20 MHz\n",
                (unsigned)sysclk, (unsigned)per);
        return;
    }

    /* 1. Power the PLL up: the three force-power-down bits are active high. */
    mmio_write32(RTC_PLL_OPTIONS0, mmio_read32(RTC_PLL_OPTIONS0) & ~PLL_FORCE_PD_BITS);

    /* 2. Digital side: a 480 MHz VCO feeding a 160 MHz CPU divider. */
    mmio_write32(SYSTEM_CPU_PER_CONF, (per & ~CPUPERIOD_SEL_M) | 1u);
    mmio_write32(SYSTEM_CPU_PER_CONF, mmio_read32(SYSTEM_CPU_PER_CONF) | PLL_FREQ_SEL);

    /* 3. Analog side reachable, calibration started. */
    mmio_write32(ANA_CONF_REG, mmio_read32(ANA_CONF_REG) & ~ANA_I2C_BBPLL);
    mmio_write32(I2C_MST_ANA_CONF0,
                 (mmio_read32(I2C_MST_ANA_CONF0) & ~BBPLL_STOP_FORCE_HIGH)
                 | BBPLL_STOP_FORCE_LOW);

    /* 4. BBPLL configuration for 480 MHz out of a 40 MHz crystal
     * (esp-idf's table for RTC_XTAL_FREQ_40M). */
    ROM_I2C_WRITE(BBPLL_BLOCK, BBPLL_HOST, BBPLL_MODE_HF, 0x6B);
    ROM_I2C_WRITE(BBPLL_BLOCK, BBPLL_HOST, BBPLL_OC_REF_DIV, 5u << 4);
    ROM_I2C_WRITE(BBPLL_BLOCK, BBPLL_HOST, BBPLL_OC_DIV_7_0, 8);
    ROM_I2C_WRITE_MASK(BBPLL_BLOCK, BBPLL_HOST, BBPLL_OC_DR1, 2, 0, 0);
    ROM_I2C_WRITE_MASK(BBPLL_BLOCK, BBPLL_HOST, BBPLL_OC_DR3, 6, 4, 0);
    ROM_I2C_WRITE(BBPLL_BLOCK, BBPLL_HOST, BBPLL_OC_DCUR, (2u << 6) | (1u << 4) | 3u);
    ROM_I2C_WRITE_MASK(BBPLL_BLOCK, BBPLL_HOST, BBPLL_OC_VCO_DBIAS, 1, 0, 2);
    ROM_I2C_WRITE_MASK(BBPLL_BLOCK, BBPLL_HOST, BBPLL_OC_DCUR, 5, 4, 2);
    ROM_I2C_WRITE_MASK(BBPLL_BLOCK, BBPLL_HOST, BBPLL_OC_DCUR, 7, 6, 1);

    /* 5. Only a locked PLL may feed the CPU. */
    for (i = 0; i < 200000u; i++) {
        if (ROM_I2C_READ(BBPLL_BLOCK, BBPLL_HOST, BBPLL_OR_LOCK) & BBPLL_LOCK) {
            locked = 1;
            break;
        }
    }
    if (!locked) {
        kprintf("[clk] BBPLL did not lock, staying at 20 MHz\n");
        return;
    }

    /* 6. Move the mux: divider 1 (PRE_DIV_CNT = 0), source = PLL.  One write,
     * so the divider and the source never disagree for a cycle. */
    mmio_write32(SYSTEM_SYSCLK_CONF,
                 (sysclk & ~PRE_DIV_CNT_M & ~SOC_CLK_SEL_M)
                 | (1u << SOC_CLK_SEL_S));

    /* The tick's divider comes from apb_hz, so it may only follow a mux that
     * really moved - otherwise the count rate would be four times off. */
    if (((mmio_read32(SYSTEM_SYSCLK_CONF) >> SOC_CLK_SEL_S) & 3u) != 1u) {
        kprintf("[clk] clock mux did not move, staying at 20 MHz\n");
        return;
    }
    apb_hz = 80000000u;
    /* APB is 80 MHz at either CPU divider; only the readback below says
     * which one the core actually got. */
    cpu_hz = 80000000u;

    /* 7. The console: move UART0 onto APB before programming the divisor.
     * The ROM leaves it on XTAL (or RC_FAST), so a divisor written for APB
     * would mean a different rate - and the old code only re-divided when
     * the source already was APB, which silently kept the ROM's 115200.  APB
     * is the clock this driver owns (80 MHz at either CPU divider), so the
     * rate is deterministic from here on.  At the default 115200 this
     * reproduces the ROM's rate; a 2 M experiment needs the explicit mux. */
    mmio_write32(UART0_BASE + UART_CLK_CONF_REG,
                 (clkconf & ~(3u << UART_SCLK_SEL_S)) |
                 (UART_SCLK_APB << UART_SCLK_SEL_S));
    uart_set_baud(apb_hz, UART_BAUD);

    /* The divider write is only trustworthy after a readback: a wrong
     * register offset once left it at PLL/6 (80 MHz) while this line
     * claimed 160.  Say what the hardware says, not what was asked for. */
    if ((mmio_read32(SYSTEM_CPU_PER_CONF) & CPUPERIOD_SEL_M) == 1u) {
        cpu_hz = 160000000u;
        kprintf("[clk] CPU 160 MHz, APB 80 MHz (PLL up from the ROM's XTAL/2)\n");
    } else {
        kprintf("[clk] CPU 80 MHz, APB 80 MHz (CPU divider did not take, per=%08x)\n",
                (unsigned)mmio_read32(SYSTEM_CPU_PER_CONF));
    }
}

/* ---- flash XIP ------------------------------------------------------- */

/* The flash windows (IROM 0x42000000, DROM 0x3C000000) are pure MMU:
 * everything the CPU sees there comes from the table at 0x600C5000, one
 * 4-byte entry per 64 KiB page, entry value = physical address, 0x100 means
 * "not mapped".
 *
 * The ROM's own helpers cannot be used to change it on this chip: measured
 * on hardware, Cache_Ibus_MMU_Set / Cache_Dbus_MMU_Set / spi_flash_enable_cache
 * all return 0 and the window keeps serving whatever the ROM mapped (the app
 * partition at flash 0x10000), because those reads are satisfied by cache
 * lines that were filled before the call.  Writing the table directly and
 * then invalidating the cache does work - verified by reading the image
 * header back through 0x42000000.
 *
 * What the entry holds is the physical address divided by the page size, not
 * the address itself: writing the byte address makes the window resolve to a
 * page number far past the end of the chip and the first fetch never
 * completes.  The boot stub (arch/rv32/start.S) writes page
 * TOS_XIP_MAP_BASE / 64 KiB into entry 0 and so on, so the code half of the
 * image - linked at 0x42000000 + (TOS_XIP_CODE_OFFSET - TOS_XIP_MAP_BASE)
 * and flashed at TOS_XIP_CODE_OFFSET - is what the window serves. */
#define MMU_TABLE      0x600C5000u
#define MMU_PAGE       0x10000u
#define MMU_PAGES      64u             /* 4 MiB part */
#define CACHE_INV_ALL  0x400004d8u     /* Cache_Invalidate_ICache_All */

/* Where the code half of the kernel lives in flash.  The boot stub in
 * arch/rv32/start.S maps the window to exactly this offset before the first
 * fetch; getting the base wrong here would remap the running kernel out from
 * under itself (measured: fetching flash 0 instead of the code, trap, hang). */
#ifndef TOS_XIP_CODE_OFFSET
#define TOS_XIP_CODE_OFFSET 0u
#endif
#ifndef TOS_XIP_MAP_BASE
#define TOS_XIP_MAP_BASE 0u
#endif

/* A plain #ifdef would always be true: the fallback above defines the macro
 * to 0 for all-RAM builds.  In that build there is no MMU mapping to report
 * and reading 0x42000000 (an unmapped flash window) is not harmless. */
#if TOS_XIP_CODE_OFFSET
/* The boot stub (arch/rv32/start.S) owns the mapping: it writes the MMU table
 * at 0x600C5000 - one 4-byte entry per 64 KiB page, entry = physical address
 * / 64 KiB, 0x100 = unmapped - and invalidates the cache before the first
 * fetch through the window.
 *
 * Nothing here may write that table again.  The kernel is already running out
 * of the window by the time this code executes, so rewriting an entry remaps
 * the floor out from under the CPU; the first measured symptom was an illegal
 * instruction inside the writer itself.  This only reports. */
static void xip_report(void)
{
    const volatile uint32_t *tbl = (const volatile uint32_t *)MMU_TABLE;
    const volatile uint8_t  *p   = (const volatile uint8_t *)0x42000000u;
    uint32_t want = (uint32_t)(TOS_XIP_MAP_BASE / MMU_PAGE);

    kprintf("[xip] mmu[0]=%u want %u, window: %x %x %x %x\n",
            (unsigned)tbl[0], (unsigned)want,
            (unsigned)p[0], (unsigned)p[1],
            (unsigned)p[2], (unsigned)p[3]);
}
#endif  /* TOS_XIP_CODE_OFFSET */

/* ---- boot ------------------------------------------------------------ */

void plat_board_early(void)
{
    plat_console_init();

#if TOS_XIP_CODE_OFFSET
    /* The stub mapped the window; just say what it ended up serving. */
    xip_report();
#endif
}

void plat_board_init(void)
{
    /* The ROM leaves TG0's watchdog armed: about one second after boot it
     * resets the chip (rst:0x7 TG0WDT_SYS_RST).  Unlock the write
     * protection, then zero the whole config register - the exact probe
     * verified on the real chip.  esptool --after no-reset also leaves
     * the RTC watchdog armed (rst:0x10 RTCWDT_RTC_RST), so it goes too. */
    mmio_write32(WDTWPROTECT_REG, WDT_WKEY);
    mmio_write32(WDTCONFIG0_REG, 0);

    mmio_write32(RTC_WDT_BASE + RTC_WDT_WPROTECT_REG, WDT_WKEY);
    mmio_write32(RTC_WDT_BASE + RTC_WDT_CONFIG0_REG, 0);

    /* And the super watchdog on top of them (own key, own config). */
    mmio_write32(RTC_WDT_BASE + RTC_SWD_WPROTECT_REG, RTC_SWD_WKEY);
    mmio_write32(RTC_WDT_BASE + RTC_SWD_CONF_REG, RTC_SWD_DISABLE);

    /* Read the JEDEC ID before config_param() rewrites the ROM's record. */
    g_flash_detected = flash_detect_from_rom();

    /* Fix the ROM's 2 MiB chip-size record before any ROM flash call
     * (the littlefs partition at 0x100000 fits in 2 MiB, but the record
     * should describe the real 4 MiB chip). */
    rom_flash_set_chip_size();

    /* Watchdogs are off first, so a clock switch that turns out to be wrong
     * cannot be overtaken by the ROM's one-second reset timer. */
    plat_clock_init();
}

/* ---- power ------------------------------------------------------------ */

void plat_shutdown(void)
{
    console_shutdown();
    plat_panic_halt();
}

void plat_reboot(void)
{
    console_shutdown();

    /* console_shutdown() waits for the FIFO to drain, not for the shift
     * register: up to one character (87 us at 115200 baud) is still on the
     * wire, and resetting mid-character makes the host print a broken last
     * line.  A few milliseconds of margin is free next to the reset itself. */
    for (volatile int i = 0; i < 200000; i++)
        ;

    mmio_write32(RTC_WDT_BASE + RTC_CNTL_OPTIONS0_REG, RTC_CNTL_SW_SYS_RST);

    /* Only reached if the reset never happened. */
    plat_panic_halt();
}

/* Reported, not derived: APB stays 80 MHz at both 80 and 160 MHz CPU, so
 * the old apb_hz*2 was a guess.  plat_clock_init() sets this only after the
 * divider readback confirms it. */
const char *plat_cpu_model(void)
{
    return "ESP32-C3";
}

uint32_t plat_cpu_hz(void)
{
    return cpu_hz;
}

/* Peripheral bus clock (see board_internal.h).  UART baud, the SPI divider
 * and the I2C bit timing all come from here rather than from the CPU rate. */
uint32_t c3_apb_hz(void)
{
    return apb_hz;
}

/* This PMP has TOR matching (entry 1..4 in arch/rv32/platform.c), so the
 * stack is its own region and a window may be any multiple of the page: the
 * 4 KiB grain is what lets a 10 KiB image take 24 KiB instead of 32. */
int plat_window_needs_stack_alignment(void)
{
    return 0;
}

