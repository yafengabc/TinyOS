/*
 * Board: ESP32-P4 devkit, first kernel step (P3).
 *
 * Bring-up scope: USB-Serial/JTAG console (polled, the same block the ROM
 * leaves configured), the ROM's flash-boot watchdog cleared, and a tick
 * counter with no interrupt yet.  Timer/CLIC/PMP and the flash block device
 * come in the next steps; until then the image is a RAM-disk build so the
 * kernel can reach kmain without touching SPI flash.
 */

#include "platform.h"
#include "board_config.h"
#include "board.h"
#include "console.h"
#include "console_sink.h"
#include "cpu.h"
#include "string.h"
#include "usj.h"

extern void process_snapshot(void);
extern volatile uint32_t g_ps_n;
extern volatile int cpu_count;          /* kernel/cpu.c: online harts */
static void mbox_flash_save(void);
static volatile int mbox_saved;
#if TOS_HAS_FLASH
static void mbox_flash_report(void);
#endif

extern uint8_t __ramdisk_start[];
extern uint8_t __ramdisk_end[];

typedef unsigned int u32;

#define USJ_BASE        0x500D2000u
#define USJ_EP1_CONF    0x04u
#define USJ_IN_DATA_FREE (1u << 1)
#define USJ_INT_ENA     0x10u
#define USJ_INT_CLR     0x14u
#define USJ_DTR_LEVEL    (1u << 1)

/* Interrupt matrix: one 32-bit map register per source.  The USB-Serial/JTAG
 * (source 22) is deliberately NOT routed: the console polls it (see the
 * console note below), so the CPU line has no owner.  Only the systimer
 * (source 53 -> line 22) and the machine timer's line 7 are programmed. */
#define INTMTX_BASE      0x500D6000u
#define USJ_LINE         21u            /* only to keep the line disabled */
#define USJ_CONF0       0x18u
#define USJ_DP_PULLUP    (1u << 9)
#define USJ_USB_PAD_EN   (1u << 14)
#define USJ_PAD_OVERRIDE (1u << 8)
#define USJ_CHIP_RST    0x4Cu
#define USJ_CHIP_RST_DIS (1u << 2)
#define USJ_CFG_UPDATE  0x60u

#define TIMG0_BASE        0x500C2000u
#define TIMG_WDTCONFIG0   0x48u
#define TIMG_WDTWPROTECT  0x64u
#define WDT_WKEY          0x50D83AA1u

#define LP_WDT_BASE       0x50116000u
#define LP_WDT_CONFIG0    0x00u
#define LP_WDT_WPROTECT   0x18u
#define LP_WDT_SWD_CONFIG 0x1Cu
#define LP_WDT_SWD_WPROT  0x20u

static volatile u32 *reg(u32 addr) { return (volatile u32 *)addr; }

/* ---- L1 D-cache arbiter workaround ----------------------------------
 *
 * ESP32-P4 has a documented hardware bug in the L1 data cache arbiter
 * (Espressif IDFGH-18624, confirmed by their engineers): when
 * l1_dcache_undef_op is 1/2/3 - i.e. "release the bus after the request is
 * issued" or random arbitration - a hart that keeps touching the same
 * cacheable line (a spin loop, the idle poll, a spinlock) can starve the
 * other hart's cache misses indefinitely.  The visible result here is a
 * load/store access fault at a valid address, or - with the ROM "All"
 * cache maintenance running on one hart - a corrupted frame.
 *
 * Only the D-cache field is affected; L1 I-cache and L2 may stay at 2.
 * Writing 0 selects round-robin holding the bus until the fetch completes,
 * which is the reset default and the mode Espressif says to use.  It costs
 * some preload throughput and buys a machine that cannot livelock.
 *
 * Must run before the second hart starts: once it is spinning, the value
 * in the field decides whether this boot survives.  The register is in the
 * HP CPU peripheral window and is the same from either hart. */
#define P4_CACHE_L1_DCACHE_CTRL 0x3FF10004u

static void p4_cache_arbiter_fix(void)
{
    /* bits [15:8] = l1_dcache_undef_op; keep the shut/clock-gate bits. */
    *reg(P4_CACHE_L1_DCACHE_CTRL) &= ~0x0000FF00u;
}

/* ---- console transport: UART0 primary, USB-Serial/JTAG polled ----------
 * Bring-up runs one console and it is the wired one.  The ROM leaves UART0
 * at 115200 8N1 on GPIO37/38 (it prints its own banner there), so nothing
 * has to be programmed - only the 128-byte TX FIFO written and its fill
 * polled.  A polled transmitter cannot starve the machine: the wait here is
 * bounded and a byte that does not fit is dropped, which is diagnosable,
 * where a silent board is not.
 *
 * The USB-Serial/JTAG console is the second sink (P4_CONSOLE_USJ 1) and is
 * polled too: no INTMTX route, no CLIC line, USJ_INT_ENA = 0.  Its interrupt
 * path was the source of §40/§44/§45: source 22 -> line 21 is level-fed, and
 * the peripheral's token/SOF bits latch even when masked, so INT_ST reads 0
 * while the CLIC ip stays set and the trap re-enters for ever (measured on
 * the P4 as an infinite `S0x...s` loop right after `plat_irq_enable()`).
 * Nothing here needs it: input is the OUT fifo read from tty_poll() at
 * 1 kHz, and output is a ring drained by the write path, the idle poll and
 * the wedge check - the same latency as the wired console.  The UART stays
 * primary, so boot, reset evidence and the acceptance scripts still work
 * with no USB host attached. */
#define P4_CONSOLE_USJ   1

#define UART0_BASE        0x500CA000u   /* HP_UART0 (esptool: DATE at +0x8C) */
#define UART_FIFO_REG     0x00u
#define UART_STATUS_REG   0x1Cu
#define UART_TXFIFO_CNT_S 16
#define UART_TXFIFO_CNT_V 0x3FFu
#define UART_RXFIFO_CNT_S 0
#define UART_RXFIFO_CNT_V 0x3FFu
/* Fill the transmitter to 100 of 128: the remaining 28 bytes cover the
 * CRLF pairs console.c emits, so a full fifo is never written past its
 * depth (a write there would be silently lost, not blocked). */
#define UART_TX_KEEP      100u

static int uart0_tx_count(void)
{
    return (int)((*reg(UART0_BASE + UART_STATUS_REG) >> UART_TXFIFO_CNT_S)
                 & UART_TXFIFO_CNT_V);
}

static int uart0_rx_count(void)
{
    return (int)((*reg(UART0_BASE + UART_STATUS_REG) >> UART_RXFIFO_CNT_S)
                 & UART_RXFIFO_CNT_V);
}

static u32 tick_hz = 1000u;
static u32 tick_count;
/* Host-readable liveness: if this advances, the kernel is running and ticking
 * no matter what the USB-Serial/JTAG endpoint is doing.  "No output" has been
 * misread as "hung" at least twice. */
volatile uint32_t g_alive_mtime;
static u32 tick_reload;

static void wdt_flashboot_off(void)
{
    u32 v;

    *reg(TIMG0_BASE + TIMG_WDTWPROTECT) = WDT_WKEY;
    v = *reg(TIMG0_BASE + TIMG_WDTCONFIG0);
    v &= ~((1u << 31) | (1u << 14));
    v |= (1u << 22);
    *reg(TIMG0_BASE + TIMG_WDTCONFIG0) = v;
    *reg(TIMG0_BASE + TIMG_WDTWPROTECT) = 0;

    /* The ROM also leaves LP_WDT running; its interrupt is matrix line 1
     * (observed as mcause 0x08000001) and it would reset us later.  The
     * config0 layout differs from TIMG: flashboot is bit 12, no update bit. */
    *reg(LP_WDT_BASE + LP_WDT_WPROTECT) = WDT_WKEY;
    v = *reg(LP_WDT_BASE + LP_WDT_CONFIG0);
    v &= ~((1u << 31) | (1u << 12));
    *reg(LP_WDT_BASE + LP_WDT_CONFIG0) = v;
    *reg(LP_WDT_BASE + LP_WDT_WPROTECT) = 0;

    /* SuperWDT is a separate counter gated by swd_wprotect.  Auto-feed is
     * what the IDF bootloader does; disabling it has inverted semantics on
     * this chip. */
    *reg(LP_WDT_BASE + LP_WDT_SWD_WPROT) = WDT_WKEY;
    v = *reg(LP_WDT_BASE + LP_WDT_SWD_CONFIG);
    v |= (1u << 18);
    *reg(LP_WDT_BASE + LP_WDT_SWD_CONFIG) = v;
    *reg(LP_WDT_BASE + LP_WDT_SWD_WPROT) = 0;
}

#if P4_CONSOLE_USJ
/* Shared USB-Serial/JTAG driver (drivers/serial/usj).  The P4 polls it: its
 * interrupt line latches IN_TOKEN/SOF even when masked (OPEN-ITEMS §46.1),
 * so irq_mode stays 0.  USJ_DP_PULLUP/USJ_USB_PAD_EN are the CONF0 bits. */
static const usj_cfg_t p4_usj_cfg = {
    USJ_BASE,
    USJ_DP_PULLUP | USJ_USB_PAD_EN,
    0,                                      /* polled */
};
#endif

/* The CDC IN endpoint can come out of a reset with IN_DATA_FREE stuck at 0
 * and an empty fifo, and it then NAKs every IN token for ever (ESP-IDF
 * GH #19509: EP1_CONF reads 0 in that state; Zephyr's serial_esp32_usb
 * recommits the same way).  A single WR_DONE re-commits the packet and
 * releases the endpoint.  We could never recover because WR_DONE was only
 * written together with a byte, and a byte was only written when the
 * endpoint already said it was free. */
volatile uint32_t g_usj_recover;
volatile uint32_t g_usj_recover_ok;

/* Survives the core reset that closing the CDC port causes (see the .noinit
 * section in kernel.ld).  g_mbox is this boot's live state; plat_board_early
 * copies the previous boot's copy into g_mbox_prev before touching it. */
#define MBOX_MAGIC 0x50424d58u
extern uint32_t __noinit_start[];
/* Published by process.c / syscall.c. */
extern volatile uint32_t g_wr_in_n, g_wr_in_len;
extern volatile uint32_t g_usj_busy, g_room_n;
extern volatile uint32_t g_ps_n;
__attribute__((section(".noinit"))) volatile uint32_t g_mbox[16];
__attribute__((section(".noinit"))) volatile uint32_t g_mbox_prev[16];
/* The longest run seen so far: several resets in a row (port close, then the
 * JTAG attach) each start a boot of a few ticks, so "previous" is not the
 * interesting one.  Keep the record with the highest tick_count. */
__attribute__((section(".noinit"))) volatile uint32_t g_mbox_best[16];

static void mbox_update(void);

static int usj_free(void)
{
    return (*reg(USJ_BASE + USJ_EP1_CONF) & USJ_IN_DATA_FREE) != 0;
}

static void usj_unwedge(void)
{
    /* Device-level recovery is available from either hart; the driver's
     * latch clear and WR_DONE recommit are what release a stranded IN
     * fifo (IDF GH #19509: EP1_CONF reads 0). */
    if (usj_free())
        return;
    usj_clear_latches();
    usj_recommit();
    g_usj_recover = g_usj_recover + 1u;
}

/* Stage bytes in the 64-byte IN fifo and send the packet on flush.  This is
 * the vendor pattern (fill the fifo, then one WR_DONE) and it removes the
 * per-byte spin from the syscall path: the old 2,000,000-iteration wait cost
 * ~200 ms per byte with interrupts masked, which froze the tick outright
 * (OPEN-ITEMS §40).  A byte that does not fit is dropped and counted, never
 * stored into a full fifo.
 *
 * g_usj_* are permanent diagnostics: the console cannot be its own judge, so
 * these plus g_alive_mtime answer "is the host reading" over JTAG. */
volatile uint32_t g_usj_rx;          /* bytes received from the host */
volatile uint32_t g_usj_ctx[5];      /* {flag, syscall, pid, tick, wr} first drop */
volatile int      g_usj_first;
volatile uint32_t g_last_nr;

/* Console rescue state: see usj_rescue_start() below.  Declared here because
 * plat_console_stats() reports the count. */
static uint32_t g_usj_rescue_n;
#if P4_CONSOLE_USJ
static int g_usj_rescue;
static uint32_t g_usj_rescue_tick;
static uint32_t g_usj_rescue_conf;
#endif

static void mbox_update(void)
{
    g_mbox[0] = MBOX_MAGIC;
    g_mbox[1] = tick_count;
    g_mbox[2] = g_last_nr;
    g_mbox[3] = *reg(USJ_BASE + USJ_EP1_CONF);
    g_mbox[4] = *reg(USJ_BASE + USJ_INT_ENA - 8u);   /* INT_RAW  (0x08)   */
    g_mbox[5] = *reg(USJ_BASE + USJ_INT_ENA - 4u);   /* INT_ST   (0x0c)   */
    g_mbox[6] = usj_written();
    g_mbox[7] = usj_packets();
    g_mbox[8] = usj_dropped();
    g_mbox[9] = g_usj_busy;
    g_mbox[10] = g_usj_recover;
    g_mbox[11] = g_usj_recover_ok;
    g_mbox[12] = g_room_n;
    g_mbox[13] = g_wr_in_n;
    g_mbox[14] = g_wr_in_len;
    g_mbox[15] = g_ps_n;
}
/* §40: the timer stopped arriving while the CPU was healthy, and the state
 * that can do that is CLIC's: the line's pending/enable/level word, plus
 * mcause.MPIL (the level an mret would pop back to).  Both are invisible over
 * JTAG while the core is halted - and mintstatus (CSR 0x346) is not even
 * implemented here (reading it takes an illegal-instruction trap, measured
 * 2026-12-06).  So snapshot the readable pair at every trap.  The ring is
 * read from the host; it is not printed, because the console cannot be its
 * own judge. */
#define CLIC_BASE        0x20800000u
/* Line words live in a core-local CLIC block: each hart addresses its own at
 * the same place, and one hart's write is invisible to the other (the same
 * per-core decode the machine-timer comparator has).  Hart 1 writes the same
 * address hart 0 does. */
#define CLIC_LINE(n)     (CLIC_BASE + 0x1000u + 4u * (n))
#define CLIC_TIMER_LINE  7u
#define CLINT_MTIMECMP   0x20004000u
#define CLINT_MTIME      0x2000BFF8u

/* SYSTIMER (0x500E2000).  The tick source: unit0 is a 52-bit up counter on
 * XTAL, independent of the CPU PLL, so its frequency does not move when the
 * core clock is changed.  It has one target comparator per HP hart
 * (TARGET0/TARGET1), which is exactly what an SMP tick needs; the machine
 * timer (CLINT) is clocked from the CPU on this part (mtime follows mcycle
 * 1:1), so it is parked and never used as the tick. */
#define SYST_BASE        0x500E2000u
#define SYST_CONF        (SYST_BASE + 0x00u)
#define SYST_UNIT0_OP    (SYST_BASE + 0x04u)
#define SYST_TARGET0_HI  (SYST_BASE + 0x1Cu)
#define SYST_TARGET0_LO  (SYST_BASE + 0x20u)
#define SYST_TARGET1_HI  (SYST_BASE + 0x24u)
#define SYST_TARGET1_LO  (SYST_BASE + 0x28u)
#define SYST_UNIT0_HI    (SYST_BASE + 0x40u)
#define SYST_UNIT0_LO    (SYST_BASE + 0x44u)
#define SYST_INT_ENA     (SYST_BASE + 0x64u)
#define SYST_INT_RAW     (SYST_BASE + 0x68u)
#define SYST_INT_CLR     (SYST_BASE + 0x6Cu)
#define SYST_COMP0_LOAD  (SYST_BASE + 0x50u)
#define SYST_COMP1_LOAD  (SYST_BASE + 0x54u)
#define SYST_UNIT0_UPDATE (1u << 30)
#define SYST_UNIT0_VALID  (1u << 29)
#define SYST_CLK_EN      (1u << 31)
#define SYST_UNIT0_EN    (1u << 30)
#define SYST_TARGET1_EN  (1u << 23)
#define SYST_TARGET0_EN  (1u << 24)
/* The systimer's own clock: fixed, XTAL-derived, independent of the CPU PLL.
 * Measured 16.0003 MHz here by timing its counter against a 10 ms mtime
 * window; hard-coded so the tick does not inherit any assumption about the
 * CPU/mtime rate at all (the 400 M mtime constant was a 10x error that made
 * the tick 100 Hz).  If a future part runs it at another rate, this is the
 * one number to change. */
#define SYST_HZ          16000000u
#define SYST_SRC0        53u    /* ETS_SYSTIMER_TARGET0_INTR_SOURCE */
#define SYST_SRC1        54u    /* ETS_SYSTIMER_TARGET1_INTR_SOURCE */
/* The tick line.  Line 7 is the machine timer's own cause and an external
 * source mapped there is not delivered on this CLIC, so the systimer gets a
 * plain peripheral line instead; the trap handler treats it as the tick. */
#define SYST_LINE        22u
#define INTMTX_CORE1     (INTMTX_BASE + 0x800u)

/* Systimer counts per tick and its measured clock.  0 until plat_timer_init
 * has calibrated it. */
static uint32_t syst_reload;
static uint32_t syst_hz;

/* The value registers are a snapshot, not a live read: write UPDATE and wait
 * for VALUE_VALID, or they stay at their reset value (0).  The first version
 * of this read polled the snapshot registers and measured a clock of 0 Hz. */
/* Last counter value the handshake actually delivered, and how often it
 * failed.  A failed handshake used to return whatever the snapshot
 * registers held (0 out of reset), and a target computed from 0 is a target
 * in the past - which is the storm, not a bad tick. */
static uint64_t g_syst_last;
static uint32_t g_syst_bad;

static uint64_t syst_read64(void)
{
    uint32_t spin = 1000u;
    uint64_t v;

    *reg(SYST_UNIT0_OP) = SYST_UNIT0_UPDATE;
    while ((*reg(SYST_UNIT0_OP) & SYST_UNIT0_VALID) == 0 && --spin)
        ;
    if (spin == 0u) {
        g_syst_bad = g_syst_bad + 1u;
        return g_syst_last;             /* never report a jump back to 0 */
    }
    v = ((uint64_t)(*reg(SYST_UNIT0_HI) & 0xFFFFFu) << 32) |
        *reg(SYST_UNIT0_LO);
    g_syst_last = v;
    return v;
}

/* Hand a systimer comparator a target that is strictly in the future.
 *
 * The comparator is level-triggered: RAW stays up until the target is moved
 * past the counter, so a target computed from a stale or lost reading
 * re-fires the instant mret restores MIE - an endless trap loop, not a slow
 * handler (OPEN-ITEMS §44: mcause 22, SYST_INT_RAW=1, MIE 0, no console).
 * Two defences: the counter read never goes backwards (syst_read64 above),
 * and the target comes from a high-water mark per comparator, so even a
 * value that somehow lagged cannot land behind what is already programmed. */
static void syst_target_write(int t, uint64_t v)
{
    uint32_t lo = (uint32_t)v;
    uint32_t hi = (uint32_t)(v >> 32) & 0xFFFFFu;

    if (t == 0) {
        *reg(SYST_TARGET0_HI) = hi;
        *reg(SYST_TARGET0_LO) = lo;
        *reg(SYST_COMP0_LOAD) = 1u;     /* sync the comparator, or it never fires */
    } else {
        *reg(SYST_TARGET1_HI) = hi;
        *reg(SYST_TARGET1_LO) = lo;
        *reg(SYST_COMP1_LOAD) = 1u;
    }
}

static uint64_t s_tgt_floor[2];

static void syst_rearm(int t)
{
    uint64_t now;
    uint64_t tgt;

    t &= 1;
    now = syst_read64();
    if ((int64_t)(now - s_tgt_floor[t]) < 0)
        now = s_tgt_floor[t];
    tgt = now + (syst_reload ? syst_reload : 1u);
    s_tgt_floor[t] = tgt;
    syst_target_write(t, tgt);
}

extern uint8_t __app_base[];        /* the user window (linker script)    */

volatile uint32_t g_tr_n[8];        /* traps by (raw mcause & 7)          */
volatile uint32_t g_tr_mpil_last;   /* mcause[23:16] at the last trap     */
volatile uint32_t g_tr_clic_last;   /* CLIC word for the tick line        */
volatile uint32_t g_tr_ring[16][4]; /* {raw mcause, clic word, mepc, mstatus} */
volatile uint32_t g_tr_ring_n;
/* The privilege the hardware saw, not the one start.S infers from sp.
 * mcause[29:28] mirrors MPP on CLIC.  g_tr_m_userpc counts traps taken from
 * M-mode while mepc was inside the user window - a task running user code
 * privileged, which is the one state where a level-31 tick line can be
 * starved (OPEN-ITEMS §40). */
volatile uint32_t g_tr_mpp_m;
volatile uint32_t g_tr_mpp_u;
volatile uint32_t g_tr_m_userpc;
volatile uint32_t g_tick_clic7;     /* line word inside the tick handler  */
volatile uint32_t g_tick_mpil;
/* What level the interrupted context was running at, bucketed: 0, 1..30,
 * 31.  A user task should always be in bucket 0; a large 31 bucket means
 * the task is running at the timer's own level and the tick is suppressed
 * (OPEN-ITEMS 40).  Exposed through /proc/console. */
volatile uint32_t g_mpil_hist[3];
volatile uint32_t g_tick_dt;        /* mtime since the previous tick      */
volatile uint32_t g_tick_dt_max;    /* worst interval seen                */
volatile uint32_t g_tick_arm;       /* comparator - now after re-arming   */
volatile uint64_t g_tick_last;
volatile uint32_t g_clic7_now;      /* line word, sampled outside a trap  */

/* SMP bring-up: what each hart actually sees, readable from CPU 0 through
 * /proc/console.  A secondary that never wakes is otherwise indistinguishable
 * from one that wakes and finds nothing to run, and the console cannot be
 * used to tell them apart (it is the thing a wedged secondary would print
 * on).  These are written by the hart itself, so they are evidence, not a
 * reconstruction from the boot CPU's side. */
volatile uint32_t g_p4_hart_ticks[2];  /* timer interrupts taken, by hart */
volatile uint32_t g_p4_hart_clic[2];   /* that hart's own line-7 word     */
volatile uint32_t g_p4_hart_mpil[2];   /* mcause MPIL seen in its tick    */
volatile uint32_t g_sync_n;            /* plat_cache_sync_user() calls    */
volatile uint32_t g_sync_wb_dt;        /* mtime ticks spent writing back  */
volatile uint32_t g_sync_inv_dt;       /* ... and invalidating I-caches   */
volatile uint32_t g_sync_wb_max, g_sync_inv_max;

static uint32_t clic7_read(void)
{
    return *reg(CLIC_LINE(SYST_LINE));
}

void plat_note_trap(uint32_t cause, uint32_t mepc)
{
    uint32_t clic = clic7_read();
    uint32_t i = g_tr_ring_n & 15u;
    uint32_t mstatus;
    uint32_t mpp;

    /* Still the trap-entry value: trap_handler() calls this before anything
     * else looks at the frame. */
    __asm__ volatile("csrr %0, mstatus" : "=r"(mstatus));
    mpp = (cause >> 28) & 3u;

    g_tr_n[cause & 7u] = g_tr_n[cause & 7u] + 1u;
    g_tr_mpil_last = (cause >> 16) & 0xFFu;
    g_tr_clic_last = clic;
    if (mpp == 3u) {
        g_tr_mpp_m = g_tr_mpp_m + 1u;
        if (mepc >= (uint32_t)__app_base)
            g_tr_m_userpc = g_tr_m_userpc + 1u;
    } else if (mpp == 0u) {
        g_tr_mpp_u = g_tr_mpp_u + 1u;
    }
    g_tr_ring[i][0] = cause;
    g_tr_ring[i][1] = clic;
    g_tr_ring[i][2] = mepc;
    g_tr_ring[i][3] = mstatus;
    g_tr_ring_n = g_tr_ring_n + 1u;
}

void plat_note_syscall(uint32_t nr)
{
    extern void process_snapshot(void);

    g_last_nr = nr;
    /* First system call after the host has sent anything: flash the
     * counters so the next boot can print what happened (the port close
     * resets the chip, so RAM cannot keep them).  A ROM flash erase+write
     * from a trap is only safe while this is the only hart: on SMP the
     * other hart may be inside a littlefs write and the SPI controller is
     * shared (OPEN-ITEMS §47 P1-b), so skip the record there. */
    if (cpu_count <= 1 && g_usj_rx && !mbox_saved)
        mbox_flash_save();
    /* Refresh the thread snapshot from a path that survives the tick: every
     * system call does.  Without this the snapshot froze with the clock and
     * showed the table as it was before the run. */
    process_snapshot();
}

/* A dropped output byte: count it, snapshot the first one, and try to
 * release the endpoint.  Called from the shared driver's usj_putc(). */
volatile uint32_t g_usj_busy;
#if P4_CONSOLE_USJ
static volatile uint32_t g_last_unwedge;
static volatile uint32_t g_last_flush_seen;
#endif

static void usj_ctx_timeout(void)
{
    extern int process_current_pid(void);

    if (g_usj_first)
        return;
    g_usj_first = 1;
    g_usj_ctx[0] = 1;
    g_usj_ctx[1] = g_last_nr;
    g_usj_ctx[2] = (uint32_t)process_current_pid();
    g_usj_ctx[3] = tick_count;
    g_usj_ctx[4] = usj_written();
}

void usj_on_drop(void)
{
    g_usj_busy = g_usj_busy + 1u;
    usj_ctx_timeout();
    usj_unwedge();
}





void plat_console_primary_putc(char c)
{
    uint32_t spins;

    /* Bounded on purpose: TX_COUNT is a hardware counter that a gated clock or
     * a dead pad can hold at its limit, and this runs with the console lock
     * held.  The bound is not a guess: 28 free slots (128-deep fifo, KEEP
     * headroom) at 115200 is 2.4 ms, measured as ~3 cycles per spin on the
     * 400 MHz HP core, so 2e6 spins is ~15 ms - five times the worst real
     * wait.  Anything beyond that means the transmitter is gone and the byte
     * is dropped rather than the console being held. */
    for (spins = 0; spins < 2000000u; spins++) {
        if (uart0_tx_count() < (int)UART_TX_KEEP)
            break;
    }
    if (spins < 2000000u)
        *reg(UART0_BASE + UART_FIFO_REG) = (u32)(unsigned char)c;
}

void plat_console_primary_tryc(char c)
{
    if (uart0_tx_count() < (int)UART_TX_KEEP)
        *reg(UART0_BASE + UART_FIFO_REG) = (u32)(unsigned char)c;
}

/* The USB-Serial/JTAG sink.  Never ready while P4_CONSOLE_USJ is 0: the
 * policy layer then skips it entirely (console_sink.c), and the code stays
 * linked and referenced instead of rotting behind an #if. */
void plat_console_secondary_putc(char c) { usj_putc(c); }
int  plat_console_secondary_ready(void) { return P4_CONSOLE_USJ; }
int  plat_console_secondary_room(void) { return (int)usj_tx_room(); }

void plat_console_putc(char c) { console_sink_putc(c); }

void plat_console_flush(void)
{
    uint32_t spins;

    /* Same arithmetic as the putc bound, for a full fifo: 128 bytes at
     * 115200 is 11 ms, so ~3e6 spins is a 2x margin.  Used by /proc dumps and
     * by plat_reboot(); a shorter bound truncated the tail of both. */
    for (spins = 0; spins < 6000000u; spins++) {
        if (uart0_tx_count() == 0)
            break;
    }
}

volatile uint32_t g_room_ep1_conf;
volatile uint32_t g_room_n;

/* Snapshot for /proc/console: tick, last_nr, ps_n, wr, flush, drop, busy,
 * recover, recover_ok, wr_in, wr_in_len, room_n, ep1_conf, int_raw, int_st,
 * then the interrupted-level histogram {0, 31, other}, dt, dt_max, the
 * per-hart SMP view (ticks, line-7 word, MPIL), the core-1 launch state, the
 * exec cache-sync numbers and the console-rescue count. */
static uint32_t console_stats[34];

const uint32_t *plat_console_stats(void)
{
    console_stats[0] = tick_count;
    console_stats[1] = g_last_nr;
    console_stats[2] = g_ps_n;
    console_stats[3] = usj_written();
    console_stats[4] = usj_packets();
    console_stats[5] = usj_dropped();
    console_stats[6] = g_usj_busy;
    console_stats[7] = g_usj_recover;
    console_stats[8] = g_usj_recover_ok;
    console_stats[9] = g_wr_in_n;
    console_stats[10] = g_wr_in_len;
    console_stats[11] = g_room_n;
    console_stats[12] = g_room_ep1_conf;
    console_stats[13] = *reg(USJ_BASE + 0x08u);   /* INT_RAW */
    console_stats[14] = *reg(USJ_BASE + 0x0Cu);   /* INT_ST  */
    console_stats[15] = g_mpil_hist[0];
    console_stats[16] = g_mpil_hist[1];
    console_stats[17] = g_mpil_hist[2];
    console_stats[18] = g_tick_dt;
    console_stats[19] = g_tick_dt_max;
    console_stats[20] = g_p4_hart_ticks[0];
    console_stats[21] = g_p4_hart_ticks[1];
    console_stats[22] = g_p4_hart_clic[0];
    console_stats[23] = g_p4_hart_clic[1];
    console_stats[24] = g_p4_hart_mpil[0];
    console_stats[25] = g_p4_hart_mpil[1];
    console_stats[26] = *reg(0x50110164u);         /* core-1 boot register   */
    console_stats[27] = (uint32_t)cpu_count;
    console_stats[28] = g_sync_n;
    console_stats[29] = g_sync_wb_dt;
    console_stats[30] = g_sync_inv_dt;
    console_stats[31] = g_sync_wb_max;
    console_stats[32] = g_sync_inv_max;
    console_stats[33] = g_usj_rescue_n;
    return console_stats;
}

int plat_console_tx_room(void)
{
    int n = uart0_tx_count();
    int room = (int)UART_TX_KEEP - n;

    g_room_ep1_conf = *reg(UART0_BASE + UART_STATUS_REG);
    g_room_n = g_room_n + 1u;
    /* Pacing comes from the UART's own fill level (128 bytes at 115200 is
     * ~11 ms of wire), not from the USB endpoint.  Under the old primary the
     * fifo that stalled was the USJ one and this reported its EP1_CONF; with
     * the wired console there is nothing to unrecover - a byte that does not
     * fit is dropped, and the count says so. */
#if P4_CONSOLE_USJ
    /* Secondary sink active: keep the IN endpoint's slow recovery. */
    if (usj_tx_pending() && !usj_free() &&
        usj_packets() == g_last_flush_seen &&
        (uint32_t)(tick_count - g_last_unwedge) >= 1000u) {
        g_last_unwedge = tick_count;
        usj_recommit();
    }
    g_last_flush_seen = usj_packets();
#endif
    return room > 0 ? room : 0;
}

/* The UART paces itself in plat_console_primary_putc() (bounded wait, then
 * drop), so a full transmitter must read as "can take" here.  The alternative
 * turns a slow line into a stalled writer, and console_write_some()'s
 * quarter-second cut-off then reports a whole-block failure for what is
 * merely back-pressure. */
int plat_console_can_take(int need)
{
    (void)need;
    return 1;
}

/* The host asks for the ROM download mode with esptool's reset sequence: DTR
 * goes low while RTS stays high and, when the hardware reset path is off
 * (USB_UART_CHIP_RST_DIS, see plat_board_early), esptool follows with its
 * SYNC frame, whose first byte on the wire is the SLIP delimiter 0xC0.
 * Recognise the pair - a terminal close only produces the first half - and
 * take the chip to the ROM in software.  Like the USB-JTAG reset, this is
 * the download request; the flasher clears FORCE_DOWNLOAD_BOOT afterwards
 * (the bit lives in the always-on domain and survives a chip reset). */
#define LP_SYS_SYS_CTRL  0x50110008u
#define LP_SYS_SW_RST    (1u << 1)
#define LP_SYS_FORCE_DL  (1u << 2)

#if P4_CONSOLE_USJ
static volatile uint32_t g_usj_dtr_low_tick;
static volatile int g_usj_dtr_low_seen;

static void usj_enter_download(void)
{
    uint32_t v = *reg(LP_SYS_SYS_CTRL) & ~(LP_SYS_SW_RST | LP_SYS_FORCE_DL);

    *reg(LP_SYS_SYS_CTRL) = v | LP_SYS_FORCE_DL;
    *reg(LP_SYS_SYS_CTRL) = v | LP_SYS_FORCE_DL | LP_SYS_SW_RST;
    for (;;)
        ;
}
#endif

/* ---- console rescue ----------------------------------------------------
 * The IN endpoint can stop delivering while the host still ACKs it, and the
 * USJ registers then look identical to a healthy idle port (OPEN-ITEMS
 * section 40), so the device cannot detect it.  The OUT path keeps working,
 * so the host asks instead: 0x1C (Ctrl-\) drops D+ for 50 ms and the host
 * reloads the CDC interface, which resets the endpoint state.  The kernel
 * keeps running; only the serial connection blinks.  The USB-JTAG bridge
 * shares the PHY, so an active debug session dies with it - that is why the
 * toggle must live here and not in a debugger session. */
/* 0 idle, 1 waiting for the host to close, 2 grace after the close,
 * 3 D+ is low, 4 done.  The host must let go of the port before the device
 * disappears: a removal with an open handle leaves the Windows serial
 * driver wedged, and a reopen then blocks until the device is restarted. */
#if P4_CONSOLE_USJ
static void usj_rescue_start(void)
{
    if (g_usj_rescue)
        return;
    g_usj_rescue_conf = *reg(USJ_BASE + USJ_CONF0);
    g_usj_rescue = 1;
    g_usj_rescue_tick = tick_count;
    g_usj_rescue_n = g_usj_rescue_n + 1u;
}

static void usj_rescue_drop(void)
{
    *reg(USJ_BASE + USJ_CONF0) =
            (g_usj_rescue_conf | USJ_PAD_OVERRIDE) & ~USJ_DP_PULLUP;
    *reg(USJ_BASE + USJ_CFG_UPDATE) = 1u;
    g_usj_rescue = 3;
    g_usj_rescue_tick = tick_count;
}

/* Tick, CPU 0.  A terminal close lowers DTR; give the host 100 ms after that
 * before pulling D+ (and 3 s in total if it never lets go). */
static void usj_rescue_poll(void)
{
    uint32_t dt = (uint32_t)tick_count - g_usj_rescue_tick;

    if (!g_usj_rescue)
        return;
    if (g_usj_rescue == 1) {
        if (!(*reg(USJ_BASE + USJ_CHIP_RST) & USJ_DTR_LEVEL) || dt >= 3000u) {
            g_usj_rescue = 2;
            g_usj_rescue_tick = tick_count;
        }
        return;
    }
    if (g_usj_rescue == 2) {
        if (dt >= 100u)
            usj_rescue_drop();
        return;
    }
    if (g_usj_rescue == 3) {
        if (dt < 50u)
            return;
        *reg(USJ_BASE + USJ_CONF0) = g_usj_rescue_conf;
        *reg(USJ_BASE + USJ_CHIP_RST) &= ~USJ_CHIP_RST_DIS;   /* official reset */
        *reg(USJ_BASE + USJ_CFG_UPDATE) = 1u;
        usj_drop_queued();              /* the old connection's packet died */
        *reg(USJ_BASE + USJ_INT_CLR) = 0xFFFFFFFFu;
        *reg(USJ_BASE + USJ_INT_ENA) = 0;   /* polled console: no interrupts */
        g_usj_rescue = 0;
    }
}
#endif  /* P4_CONSOLE_USJ */

int plat_console_getchar(void)
{
#if P4_CONSOLE_USJ
    /* The USB-Serial/JTAG OUT endpoint first (the host that is typing on
     * USB is the reader), then the wired UART as a fallback.  Note which
     * sink the keystroke came from: console_sink_note() is what makes the
     * active console the one somebody is actually using. */
    {
        int c = usj_getchar();

        if (c >= 0) {
            g_usj_rx = g_usj_rx + 1u;
            /* No DTR_CHG interrupt (the console is polled): read the level.
             * A SYNC byte right after the host lowered DTR is esptool asking
             * for download mode; a terminal close never sends one. */
            if (!(*reg(USJ_BASE + USJ_CHIP_RST) & USJ_DTR_LEVEL)) {
                g_usj_dtr_low_seen = 1;
                g_usj_dtr_low_tick = tick_count;
            }
            if (c == 0x1Cu) {               /* Ctrl-\: rescue the console */
                usj_rescue_start();
                return -1;
            }
            if (c == 0xC0u && g_usj_dtr_low_seen &&
                (uint32_t)tick_count - g_usj_dtr_low_tick <= 5000u)
                usj_enter_download();
            console_sink_note(1);           /* the host on USB is the reader */
            return c;
        }
    }
#endif
    /* Polled RX.  tty_poll() runs off the tick, so input is served once a
     * millisecond; the 128-byte fifo is 11 ms of wire at 115200, which
     * covers that without an RX interrupt.  The wired console has no DTR,
     * so no software download request. */
    if (uart0_rx_count() <= 0)
        return -1;
    g_usj_rx = g_usj_rx + 1u;               /* the "bytes from host" counter */
    console_sink_note(0);                   /* somebody is typing on the UART */
    return (int)(*reg(UART0_BASE + UART_FIFO_REG) & 0xFFu);
}

int plat_console_set_baud(uint32_t baud)
{
    (void)baud;
    return 0;
}

void plat_console_irq_enable(void) { }

/* mtime rate.  mtime is 1:1 with mcycle on this part (the B-5a probe and the
 * mtime/mcycle pair printed at boot), so this is the CPU clock: 40 MHz on
 * XTAL, 320 MHz after p4_cpu_to_cpll().  The tick itself is the SYSTIMER
 * (XTAL), so this constant only serves the mtime timebase and diagnostics.
 * TIMG0 never counted on this chip (its gates and reset read back as
 * programmed, but T0 stayed 0), which is why the tick never used it. */
#define P4_TIMER_HZ      40000000u

/* The measured mtime rate: P4_TIMER_HZ is only the fallback for a boot where
 * the measurement window cannot be taken.  Everything that converts mtime
 * counts to time (SRAM bandwidth, tick_dt, /proc/cpuinfo) reads this, so a
 * wrong CPU clock shows up as a number instead of a silent 10x. */
static u32 g_p4_mtime_hz = P4_TIMER_HZ;

static uint64_t mtime_read(void)
{
    u32 hi1, lo, hi2;

    do {
        hi1 = *reg(CLINT_MTIME + 4u);
        lo  = *reg(CLINT_MTIME);
        hi2 = *reg(CLINT_MTIME + 4u);
    } while (hi1 != hi2);
    return ((uint64_t)hi1 << 32) | lo;
}

/* The cycle counter is the CPU clock, independent of mtime's wiring, and is
 * what proves the switch actually moved the core. */
static u32 mcycle_read(void)
{
    u32 v;

    __asm__ volatile("csrr %0, 0xB00" : "=r"(v));
    return v;
}

/* CLINT mtimecmp: the ESP32-P4 maps the machine timer core-locally, so each
 * hart sees its own comparator at the same address (writing hart 1's at
 * 0x20004008 read back on hart 1 but stayed 0 for hart 0, and never fired).
 * The single-core build and hart 0 both use 0x20004000. */
static u32 mtimecmp_addr(void)
{
    return CLINT_MTIMECMP;
}


#define HP_SYS_CLKRST_BASE 0x500E6000u

static void p4_cpll_cfg(u32 div7_0);

/* LP_AON_CLKRST.hp_clk_ctrl (0x50111040) = LP_CLKRST base + 0x40.
 * hp_root_clk_src_sel bits[1:0]: 0 = XTAL, 1 = CPLL, 2 = FOSC.  The field
 * reads back as 0x1ffffffc/0x1ffffffd because the other enables in that
 * register default to 1, not because the address is wrong.  IDF:
 * clk_ll_cpu_set_src(). */
#define LP_AON_HP_CLK_CTRL 0x50111040u
#define HP_ROOT_SEL_MASK   0x3u
#define HP_ROOT_SEL_CPLL   1u

/* PMU_IMM_HP_CK_POWER (+0xCC): tie-high bits for the CPLL supply and its
 * I2C block.  IDF: clk_ll_cpll_enable(), also a read-modify-write. */
#define PMU_IMM_HP_CK_POWER 0x501150CCu
#define PMU_CPLL_XPD        (1u << 27)
#define PMU_CPLL_XPD_I2C    (1u << 23)
#define PMU_CPLL_GLOBAL_ICG (1u << 17)

/* HP_SYS_CLKRST_ANA_PLL_CTRL0 (+0xBC): CPLL self-calibration. */
#define HP_ANA_PLL_CTRL0   (HP_SYS_CLKRST_BASE + 0xBCu)
#define PLL_CAL_END        (1u << 2)
#define PLL_CAL_STOP       (1u << 3)

/* HP_SYS_CLKRST root dividers: [div-1] fields, and the update trigger that
 * makes a written divider visible. */
#define HP_ROOT_CLK_CTRL0  (HP_SYS_CLKRST_BASE + 0x04u)
#define HP_ROOT_CLK_CTRL1  (HP_SYS_CLKRST_BASE + 0x08u)
#define HP_ROOT_CLK_CTRL2  (HP_SYS_CLKRST_BASE + 0x0Cu)
#define CPU_DIV_SHIFT      5u      /* root_clk_ctrl0 [12:5]  */
#define MEM_DIV_SHIFT      0u      /* root_clk_ctrl1 [7:0]   */
#define SYS_DIV_SHIFT      24u     /* root_clk_ctrl1 [31:24] */
#define APB_DIV_SHIFT      16u     /* root_clk_ctrl2 [23:16] */
#define SOC_DIV_UPDATE     (1u << 4)

/* LP_SYS lp_store0 (always-on): the "an attempt is in flight" marker.  A HP
 * watchdog reset keeps the LP domain, so a boot that dies between setting
 * the marker and printing the result is not repeated. */
#define LP_STORE0          0x5011002Cu
#define P4_CPLL_TRY        0x50344C31u

/* ------------------------------------------------ CPU clock (CPLL) -----
 * After a USB-serial/JTAG reset (what the flasher and `reboot` use) the ROM
 * leaves the HP root mux on XTAL and the core runs at 40 MHz; a power-on
 * reset leaves it on the CPLL (hp reads 0x1ffffffd) at 320/2 = 160 MHz.  The
 * port therefore raises the core itself, once, in IDF's order:
 *
 *   power up CPLL -> start self-calibration -> program the analog divider
 *   -> wait for cal_end -> stop calibration -> APB/SYS/MEM/CPU dividers
 *   (upscale order, each with its own bus update) -> select CPLL last.
 *
 * The target is 320 MHz, the CPLL's reset value (div7_0 = 8, 40 MHz x 8):
 * CPU /1 = 320, MEM /2 = 160, SYS /1 = 160, APB /2 = 80.  The analog
 * registers are written explicitly so the rate does not depend on what a
 * previous boot left there (div7_0 = 10 would be 400 MHz).
 *
 * Calibration is *checked* before the mux moves: switching to an unlocked
 * PLL is exactly the HP watchdog reset loop of 2026-12-14 (rst:0x7).  And
 * the LP_STORE0 marker makes a hang cost one reboot, not a dead image: on
 * the next boot the attempt is skipped and logged.
 */

/* reg_soc_clk_div_update is a write trigger that self-clears.  IDF waits for
 * it after every divider because an intermediate state where APB/MEM are
 * faster than their limit can wedge a peripheral access. */
static void p4_bus_update(void)
{
    u32 spins = 0;

    *reg(HP_ROOT_CLK_CTRL0) = *reg(HP_ROOT_CLK_CTRL0) | SOC_DIV_UPDATE;
    while ((*reg(HP_ROOT_CLK_CTRL0) & SOC_DIV_UPDATE) && spins++ < 100000u)
        ;
}

static void p4_div_set(u32 root_reg, u32 shift, u32 div)
{
    u32 v = *reg(root_reg);

    v = (v & ~(0xFFu << shift)) | ((div - 1u) << shift);
    *reg(root_reg) = v;
    p4_bus_update();
}

/* Power up the CPLL and run its self-calibration.  Returns 1 only when the
 * hardware reports cal_end.  The analog divider is programmed *during* the
 * calibration, matching clk_ll_cpll_calibration_start() followed by
 * clk_ll_cpll_set_config() in IDF. */
static int p4_cpll_lock(void)
{
    u32 spins = 0;
    int done;

    *reg(PMU_IMM_HP_CK_POWER) |= PMU_CPLL_XPD | PMU_CPLL_XPD_I2C |
                                 PMU_CPLL_GLOBAL_ICG;
    *reg(HP_ANA_PLL_CTRL0) &= ~PLL_CAL_STOP;     /* start */
    p4_cpll_cfg(8u);                             /* 40 x 8 = 320 MHz */
    while (!(*reg(HP_ANA_PLL_CTRL0) & PLL_CAL_END) && spins++ < 1000000u)
        ;
    done = (*reg(HP_ANA_PLL_CTRL0) & PLL_CAL_END) != 0;
    *reg(HP_ANA_PLL_CTRL0) |= PLL_CAL_STOP;      /* stop */
    return done;
}

/* Move the core onto the CPLL at 320 MHz.  Returns 0 without touching the
 * mux when the CPLL did not calibrate. */
static int p4_cpu_to_cpll(void)
{
    u32 sel = *reg(LP_AON_HP_CLK_CTRL) & HP_ROOT_SEL_MASK;

    if (sel != HP_ROOT_SEL_CPLL && !p4_cpll_lock())
        return 0;

    /* 320 MHz: APB 80, SYS 160, MEM 160, CPU 320.  Upscaling, so the
     * divider closest to the peripherals goes first. */
    p4_div_set(HP_ROOT_CLK_CTRL2, APB_DIV_SHIFT, 2u);
    p4_div_set(HP_ROOT_CLK_CTRL1, SYS_DIV_SHIFT, 1u);
    p4_div_set(HP_ROOT_CLK_CTRL1, MEM_DIV_SHIFT, 2u);
    p4_div_set(HP_ROOT_CLK_CTRL0, CPU_DIV_SHIFT, 1u);

    if (sel != HP_ROOT_SEL_CPLL) {
        u32 hp = *reg(LP_AON_HP_CLK_CTRL);

        *reg(LP_AON_HP_CLK_CTRL) =
                (hp & ~HP_ROOT_SEL_MASK) | HP_ROOT_SEL_CPLL;
    }
    return 1;
}

/* Measure mtime and mcycle against the systimer's fixed clock (SYST_HZ,
 * 16 MHz): a 10 ms window is 160000 systimer counts, so counts/10000 is the
 * rate in MHz.  mtime is 1:1 with mcycle on this part (B-5a probe), and both
 * follow the CPU, so the two numbers should agree; printing both is what
 * settles the CPU rate instead of a constant.  A bounded fallback on mtime
 * keeps a dead systimer from spinning here for ever. */
static u32 g_p4_cycle_hz = P4_TIMER_HZ;

static u32 p4_measure_cpu_hz(void)
{
    uint64_t m0, m1, limit;
    uint32_t s0, s, c0, c1;

    *reg(SYST_CONF) |= SYST_CLK_EN | SYST_UNIT0_EN;
    m0 = mtime_read();
    c0 = mcycle_read();
    s0 = (uint32_t)syst_read64();
    limit = m0 + 80000000ull;       /* 200 ms at 40 MHz, 25 ms at 320 */
    do {
        s = (uint32_t)syst_read64();
        if ((uint32_t)(s - s0) >= 160000u)
            break;
    } while (mtime_read() - m0 < limit);
    m1 = mtime_read();
    c1 = mcycle_read();
    if ((uint32_t)(s - s0) >= 160000u) {
        u32 hz = (u32)((m1 - m0) / 10000u) * 1000000u;

        if (hz >= 1000000u) {
            g_p4_mtime_hz = hz;
            g_p4_cycle_hz = (u32)((c1 - c0) / 10000u) * 1000000u;
            return hz;
        }
    }
    return g_p4_mtime_hz;           /* keep the previous value */
}

/* Raise the core once per power cycle, with a one-shot fallback: the marker
 * is set before the mux can hang and cleared only after the post-switch
 * banner is on the wire. */
static void p4_cpu_clock_init(void)
{
    u32 mark = *reg(LP_STORE0);
    int up = 0;

    if (mark == P4_CPLL_TRY) {
        /* Last boot died between the marker and the banner: keep XTAL. */
        *reg(LP_STORE0) = 0;
        (void)p4_measure_cpu_hz();
        kprintf("p4 cpu: %u MHz (mtime), %u MHz (mcycle), hp=%08x "
                "(cpll: skipped, previous attempt did not return)\n",
                (unsigned)(g_p4_mtime_hz / 1000000u),
                (unsigned)(g_p4_cycle_hz / 1000000u),
                (unsigned)*reg(LP_AON_HP_CLK_CTRL));
        return;
    }

    *reg(LP_STORE0) = P4_CPLL_TRY;
    up = p4_cpu_to_cpll();
    (void)p4_measure_cpu_hz();
    kprintf("p4 cpu: %u MHz (mtime), %u MHz (mcycle), hp=%08x c0=%08x%s\n",
            (unsigned)(g_p4_mtime_hz / 1000000u),
            (unsigned)(g_p4_cycle_hz / 1000000u),
            (unsigned)*reg(LP_AON_HP_CLK_CTRL),
            (unsigned)*reg(HP_ROOT_CLK_CTRL0),
            up ? "" : " (cpll: no cal_end, staying on XTAL)");
    plat_console_flush();
    *reg(LP_STORE0) = 0;
}

/* Read bandwidth over a working set larger than the L1 D-cache (64 KiB)
 * and the L2 (128 KiB), with the L2 on and off.  The region sits above the
 * cache, so it is SRAM in both cases; this answers whether the P4's L2
 * caches SRAM at all.  Measured 2026-12-06: 276 MB/s both ways, so the L2
 * is not in the SRAM path and freeing its 128 KiB costs nothing for SRAM.
 * PSRAM is a different story, but the image has no IDF bootloader and the
 * AP-Hex PSRAM on MSPI3 is uninitialised: a read at 0x48000000 hangs the
 * MSPI, so that needs a driver port before it can be measured. */
static volatile uint32_t g_sram_on_mbs;

static uint32_t sram_read_mbs(uint8_t *base, uint32_t bytes, int reps)
{
    volatile uint32_t *p = (volatile uint32_t *)base;
    uint32_t n = bytes / 4u;
    uint32_t sum = 0;
    uint64_t t0, t1;

    for (uint32_t i = 0; i < n; i++)
        p[i] = i * 2654435761u;          /* dirty the lines first */
    __sync_synchronize();

    t0 = mtime_read();
    for (int r = 0; r < reps; r++)
        for (uint32_t i = 0; i < n; i++)
            sum += p[i];
    t1 = mtime_read();
    __sync_synchronize();

    if (!sum)
        return 0;
    /* mtime runs at the measured CPU rate, not at the 1 kHz tick rate. */
    return (uint32_t)(((uint64_t)bytes * (uint64_t)reps * g_p4_mtime_hz) /
                      ((t1 - t0) * 1000000ull));
}

/* ---- CPLL (CPU PLL) analog config --------------------------------------
 * The CPLL frequency is set only through the analog block: the digital
 * clk_ll_cpll_set_freq_mhz() is a no-op on this chip.  Three registers of
 * block 0x67 over the LP I2C "ANA MST" bus (values from esp-idf
 * clk_ll_cpll_set_config(), rev > 1):
 *
 *   OC_REF_DIV   = (dchgp << 4) | div_ref   = 0x50
 *   OC_DIV_7_0   = div7_0                   = 8 at 320 MHz (f = 40 x div7_0)
 *   OC_DCUR      = 0x73
 *
 * div7_0 is 8 at reset, so 320 MHz needs no analog write at all; it is
 * written anyway to overwrite whatever a previous boot left (10 = 400).
 * The read path is validated on this part: OC_REF_DIV reads 0x50 and
 * OC_DIV_7_0 reads 8 at reset.  The MSPI clock does not follow the CPLL, so
 * flash and littlefs keep working across the switch. */
#define MST_BASE 0x50124000u
#define LPP_BASE 0x50120000u

static int p4_ana_wait_idle(void)
{
    for (uint32_t i = 0; i < 200000u; i++) {
        if (!(*reg(MST_BASE) & (1u << 25)))
            return 0;
    }
    return -1;
}

static int p4_ana_write(uint32_t block, uint32_t addr, uint32_t data)
{
    if (p4_ana_wait_idle() < 0)
        return -1;
    *reg(MST_BASE) = (block & 0xFFu) | ((addr & 0xFFu) << 8) |
                     (1u << 24) | ((data & 0xFFu) << 16);
    return p4_ana_wait_idle();
}

static void p4_cpll_cfg(u32 div7_0)
{
    *reg(LPP_BASE) |= 1u << 27;              /* LP I2C MST clock        */
    *reg(MST_BASE + 0x34u) |= 1u;            /* clk160m select          */
    *reg(MST_BASE + 0x1Cu) = 0;              /* ana_conf1               */
    *reg(MST_BASE + 0x20u) = 0;              /* ana_conf2               */
    *reg(MST_BASE + 0x20u) = 1u << 11;       /* select CPU_PLL (0x67)   */

    p4_ana_write(0x67u, 2u, 0x50u);          /* ref div 0, dchgp 5      */
    p4_ana_write(0x67u, 3u, div7_0);         /* 40 MHz x div7_0         */
    p4_ana_write(0x67u, 6u, 0x73u);          /* dcur / ref sel          */
}

void plat_timer_init(uint32_t hz)
{
    uint8_t *bench = (uint8_t *)0x4FF20000u;   /* SRAM above the L2 cache */
    uint32_t off;

    /* Clock first: dividers + CPLL, then (only if still on XTAL) select the
     * CPLL.  The function measures mtime against the fixed systimer, so the
     * boot log states the real CPU frequency instead of a constant. */
    p4_cpu_clock_init();

    tick_hz = hz ? hz : 1000u;
    tick_reload = g_p4_mtime_hz / tick_hz;
    tick_count = 0;
    g_tick_dt_max = 0;
    g_tick_last = mtime_read();

    /* The tick is on the systimer's own fixed clock: no CPU-frequency term
     * anywhere.  Only the counter is started here; the target comparators are
     * armed below (hart 0) and in plat_timer_start_cpu() (hart 1). */
    *reg(SYST_CONF) |= SYST_CLK_EN | SYST_UNIT0_EN | SYST_TARGET0_EN;
    syst_hz = SYST_HZ;
    syst_reload = syst_hz / tick_hz;
    if (!syst_reload)
        syst_reload = 1u;

    *reg(SYST_INT_CLR) = 0x7u;
    *reg(SYST_INT_ENA) = 1u;        /* target0 */
    syst_target_write(0, syst_read64() + syst_reload);

    /* The machine timer stays off.  Its MTIP is a second source of the same
     * cause 7, so leaving it armed would double-tick, and it is the thing
     * that keeps stopping after a ROM call (and its rate follows the CPU
     * clock, unlike this XTAL counter).  mtime remains the timebase. */
    {
        volatile u32 *cmp = reg(mtimecmp_addr());

        cmp[1] = 0xFFFFFFFFu;
        cmp[0] = 0xFFFFFFFFu;
    }

    /* No `mie` write: on this core mie reads constant 0 and writes do not
     * stick, so a read-modify-write would hand a fake old value back.  The
     * real gate is the CLIC line's own ie bit, set below. */

    /* Point mclicbase at the memory-mapped block and enable line 7 as an
     * M-mode level interrupt, priority 1.  One 32-bit word per line:
     * ip | ie<<8 | attr<<16 | ctl<<24. */
    __asm__ volatile("csrw 0x3a0, %0" : : "r"(CLIC_BASE));
    *reg(CLIC_BASE + 0x1000u + 4u * 7u) = 0x01C00100u;

    /* Systimer target0 is what raises the tick line (the machine timer above
     * does not).  Source 53 -> SYST_LINE. */
    *reg(INTMTX_BASE + 4u * SYST_SRC0) = SYST_LINE;
    *reg(CLIC_LINE(SYST_LINE)) = 0x01C00100u;

    /* USB-Serial/JTAG: polled, no interrupt source.
     *
     * This was the last piece of the console that kept breaking (§40/§44/
     * §45): source 22 -> line 21 is a level-triggered CLIC line fed by a
     * peripheral whose IN_TOKEN/SOF bits are latched even when masked
     * (INT_ST reads 0, ip stays set, and the trap re-enters for ever).  The
     * console does not need it: RX is the OUT fifo (polled from tty_poll at
     * 1 kHz) and TX is a ring drained by the write path, the idle poll and
     * the wedge check.  No line, no CLIC state, no storm.  Input latency is
     * one tick, the same as the wired console. */
    *reg(CLIC_BASE + 0x1000u + 4u * USJ_LINE) = 0u;   /* line off */
    *reg(USJ_BASE + USJ_INT_CLR) = 0xFFFFFFFFu;
    *reg(USJ_BASE + USJ_INT_ENA) = 0;

    *(volatile uint32_t *)0x4FF00000u = 0x5A5AA5A5u;
    *(volatile uint32_t *)0x4FF1FFF8u = 0xC3C33C3Cu;
    off = sram_read_mbs(bench, 384u * 1024u, 4);
    kprintf("p4 sram: cache-on %u MB/s, cache-off %u MB/s (384 KiB x4)\n",
            (unsigned)g_sram_on_mbs, (unsigned)off);
    kprintf("p4 cache: size=%08x mem=%08x/%08x arb=%08x\n",
            (unsigned)*reg(0x3FF10278u),
            (unsigned)*(volatile uint32_t *)0x4FF00000u,
            (unsigned)*(volatile uint32_t *)0x4FF1FFF8u,
            (unsigned)*reg(P4_CACHE_L1_DCACHE_CTRL));
    kprintf("p4 clk: hp=%08x c0=%08x c1=%08x c2=%08x stat=%08x freq=%u\n",
            (unsigned)*reg(0x50111040u), (unsigned)*reg(0x500E6004u),
            (unsigned)*reg(0x500E6008u), (unsigned)*reg(0x500E600Cu),
            (unsigned)*reg(HP_SYS_CLKRST_BASE + 0xE0u),
            (unsigned)*reg(HP_SYS_CLKRST_BASE + 0xDCu));
    kprintf("p4 timer: mtime=%u reload=%u syst=%u Hz/%u clic7=%08x\n",
            (unsigned)mtime_read(), (unsigned)tick_reload,
            (unsigned)syst_hz, (unsigned)syst_reload,
            (unsigned)*reg(CLIC_LINE(SYST_LINE)));
    /* What the ROM left for core 1, sampled before cpu_init kicks it: the
     * boot register is in the always-on domain, so a value from the previous
     * boot can survive a chip reset and send the hart into a half-loaded
     * image.  The clk/rst/PMU words say whether the hart was ever allowed to
     * run at all. */
    kprintf("p4 core1: boot=%08x clk=%08x rst=%08x pmu=%08x\n",
            (unsigned)*reg(0x50110164u),
            (unsigned)*reg(HP_SYS_CLKRST_BASE + 0x14u),
            (unsigned)*reg(HP_SYS_CLKRST_BASE + 0xC0u),
            (unsigned)*reg(0x50115200u));

    mbox_flash_report();

    plat_irq_enable();
}

/* Called on a secondary hart after it has joined.  Each hart has its own
 * systimer target (target0 for hart 0, target1 for hart 1) and its own
 * interrupt matrix, so both raise SYST_LINE on the hart that owns them. */
void plat_timer_start_cpu(void)
{
    uint32_t h = (uint32_t)plat_cpu_id() & 1u;
    uint32_t mtx = h ? INTMTX_CORE1 : INTMTX_BASE;

    if (!tick_reload)
        return;
    __asm__ volatile("csrw 0x3a0, %0" : : "r"(CLIC_BASE));
    *reg(CLIC_LINE(SYST_LINE)) = 0x01C00100u;
    if (h) {
        *reg(SYST_CONF) |= SYST_TARGET1_EN;
        *reg(SYST_INT_CLR) = 2u;
        *reg(SYST_INT_ENA) |= 2u;
        *reg(mtx + 4u * SYST_SRC1) = SYST_LINE;
        syst_rearm(1);
    } else {
        syst_rearm(0);
    }
}

void plat_timer_tick(void)
{
    uint32_t cause;
    uint32_t periods;
    uint64_t now;
    uint64_t elapsed;
    uint32_t h = (uint32_t)plat_cpu_id() & 1u;

    __asm__ volatile("csrr %0, mcause" : "=r"(cause));
    g_p4_hart_ticks[h] = g_p4_hart_ticks[h] + 1u;
    g_p4_hart_mpil[h] = (cause >> 16) & 0xFFu;
    g_p4_hart_clic[h] = *reg(CLIC_LINE(SYST_LINE));

    if (h != 0u) {
        /* Secondary hart: re-arm its own systimer target and leave.  The
         * wall clock and the tick counters belong to hart 0; this handler
         * exists to preempt whatever this hart is running. */
        syst_rearm(1);
        *reg(SYST_INT_CLR) = 2u;
        return;
    }

    now = mtime_read();
    g_tick_mpil = (cause >> 16) & 0xFFu;
    g_mpil_hist[g_tick_mpil == 0u ? 0 : (g_tick_mpil >= 31u ? 1 : 2)]++;
    g_tick_clic7 = clic7_read();
    elapsed = now - g_tick_last;
    g_tick_dt = (uint32_t)elapsed;
    if (g_tick_dt > g_tick_dt_max)
        g_tick_dt_max = g_tick_dt;
    g_tick_last = now;
    g_alive_mtime = (uint32_t)now;

    /* Account for wall time, not handler entries.  An exec reads the program
     * from SPI flash inside a long critical section (dt_max measured 42 ms),
     * and re-arming from 'now' made every such gap a permanent loss: a
     * help loop ran the clock at 882 Hz while echo x (no exec) stayed at
     * 1002 Hz.  Adding the elapsed periods keeps uptime and every
     * plat_ticks() deadline on wall time; the scheduler still runs once per
     * entry, which is all it can do while interrupts were off. */
    periods = (uint32_t)(elapsed / tick_reload);
    if (periods == 0u)
        periods = 1u;
    if (periods > 60000u)
        periods = 60000u;       /* 60 s: covers the longest flash write */
    /* Every hart needs its own tick (that is what preempts it), but the
     * shared counter is a wall clock: incrementing it on both harts makes
     * time run at 2x.  Only the boot CPU counts, as on qemu-virt. */
    tick_count += periods;
    /* One period from now.  A target left in the past is a level-triggered
     * interrupt that re-enters for ever, so the systimer rearm uses its
     * high-water mark; the wall clock above already counted the missed
     * periods. */
    syst_rearm(0);
    *reg(SYST_INT_CLR) = 1u;
    g_tick_arm = syst_reload;
    mbox_update();
#if P4_CONSOLE_USJ
    /* A pending console rescue is the one peripheral access this handler
     * makes; it is a branch when no rescue is in progress.  It sits after
     * the ack so it cannot delay the rearm. */
    usj_rescue_poll();
#endif
}

/* Put the timer back the way plat_timer_init() left it.  Every ROM entry
 * point this board calls - the cache routines and the SPI-flash ones - runs
 * with the interrupt sources masked and does not restore them, and it also
 * leaves the CLINT comparator in the past.  The tick then stops for good:
 * measured over JTAG after the first directory read, mie=0 and mip=0 while
 * the kernel sat in the idle loop (OPEN-ITEMS §39).  Nothing here touches
 * mstatus.MIE, so it is safe under a caller's critical section. */
static void p4_timer_reready(void)
{
    /* Called during boot too (the first block read is the littlefs mount,
     * before plat_timer_init).  Arming the comparator with a zero reload
     * there is a tick storm, so leave the timer alone until it exists. */
    if (!tick_reload)
        return;
    /* Re-arm the sources as well as the compare.  Every ROM flash/cache entry
     * point runs with interrupts masked and can leave the CLIC line words
     * cleared; the systimer target lives in the peripheral domain and normally
     * survives, but re-arming it costs one compare write and makes the
     * recovery unconditional.  The USJ has no CLIC line (it is polled). */
    *reg(CLIC_LINE(SYST_LINE)) = 0x01C00100u;
    if (plat_cpu_id() & 1u) {
        syst_rearm(1);
        *reg(SYST_INT_CLR) = 2u;
    } else {
        syst_rearm(0);
        *reg(SYST_INT_CLR) = 1u;
    }
}


/* Polled message: the idle loop does not sleep on this port.  When the CLIC
 * stops delivering (OPEN-ITEMS 40) the hart would otherwise sit in wfi for
 * ever with the systimer raw pending; polling keeps the console alive:
 * tty_poll() in sched_idle() reads the OUT fifo, this hook pushes the TX ring
 * into the IN fifo, acknowledges the USB latches (otherwise the host's next
 * packet is NAKed) and wakes whoever is waiting for a line. */
extern void process_console_kick(void);

/* When the idle poll first saw the IN fifo stuck with bytes still queued, in
 * systimer counts; 0 when it is moving.  g_usj_in_taken is set once the host
 * has taken a packet since the last rescue: with no reader the fifo is busy
 * from the first flush for ever, and that is not a wedge. */
#if P4_CONSOLE_USJ
static uint32_t g_poll_stuck_at;
static uint32_t g_usj_in_taken;
#endif

void plat_flash_park_poll(void)
{
#if P4_CONSOLE_USJ
    uint32_t now;

    /* Polled console: push whatever the ring holds.  No interrupt tells us
     * the fifo freed, so the idle round is the retry point.  Either hart may
     * have produced the bytes (a task on hart 1 writes through the same
     * console layer); usj_tx_drain() takes the ring/fifo lock. */
    usj_tx_drain();
    if (plat_cpu_id() != 0)
        return;
    process_console_kick();

    /* The endpoint can wedge with a packet committed and the host no longer
     * polling (OPEN-ITEMS 40).  Nothing in the fifo path clears that; only a
     * re-enumeration does.  The idle poll is the one context that still runs
     * when the interrupts are gone, so do the D+ drop here: the host sees a
     * disconnect/reconnect and reopens, instead of the board staying dead
     * until somebody runs rescue.py.
     *
     * It must not fire when nobody is reading: a busy IN fifo is then the
     * normal state, and dropping D+ every window made a board with only the
     * wired console re-enumerate every 15 s (OPEN-ITEMS 49).  So the rescue
     * needs a host that is engaged - DTR asserted (the port is open) - and a
     * fifo that was actually taken at least once since the last rescue.  The
     * window is still counted from the first stuck poll, and it is longer
     * than a legitimate flash write (a 64 KiB dd masks interrupts for ~8.6 s
     * at 40 MHz, ~1 s at 320). */
    if (!usj_free() && syst_reload && g_usj_in_taken &&
        (*reg(USJ_BASE + USJ_CHIP_RST) & USJ_DTR_LEVEL)) {
        now = (uint32_t)syst_read64();
        if (!g_poll_stuck_at)
            g_poll_stuck_at = now ? now : 1u;
        if ((uint32_t)(now - g_poll_stuck_at) >
            15000u * (uint32_t)syst_reload) {
            uint32_t conf = *reg(USJ_BASE + USJ_CONF0);
            uint32_t t0;

            g_poll_stuck_at = 0;
            g_usj_in_taken = 0;
            *reg(USJ_BASE + USJ_CONF0) =
                (conf | USJ_PAD_OVERRIDE) & ~USJ_DP_PULLUP;
            *reg(USJ_BASE + USJ_CFG_UPDATE) = 1u;
            t0 = (uint32_t)syst_read64();
            while ((uint32_t)((uint32_t)syst_read64() - t0) <
                   50u * (uint32_t)syst_reload)
                ;
            *reg(USJ_BASE + USJ_CONF0) = conf;
            *reg(USJ_BASE + USJ_CHIP_RST) &= ~USJ_CHIP_RST_DIS;   /* official reset */
            *reg(USJ_BASE + USJ_CFG_UPDATE) = 1u;
            usj_drop_queued();
            *reg(USJ_BASE + USJ_INT_CLR) = 0xFFFFFFFFu;
            *reg(USJ_BASE + USJ_INT_ENA) = 0;   /* polled console */
            g_usj_rescue_n = g_usj_rescue_n + 1u;
        }
    } else {
        g_poll_stuck_at = 0;
        if (usj_free())
            g_usj_in_taken = 1;
    }
#else
    /* Wired console: there is no endpoint to poll and no fifo to unwedge.
     * The kick still runs - it is what wakes a reader blocked in read(). */
    if (plat_cpu_id() != 0)
        return;
    process_console_kick();
#endif
}

int plat_idle_spin(void) { return 1; }

/* The idle loop may not spin on the shared run queue: the P4's L1 D-cache
 * arbiter can livelock when one hart keeps touching the same cacheable line
 * while the other misses (IDFGH-18624), and the run queue scan does exactly
 * that.  A short register loop is the pause - deliberately not mtime, which
 * has stopped on this part (OPEN-ITEMS 39/40) and would turn the pause into
 * a hang.  ~4000 iterations is about 30 us at 400 MHz (the console code
 * measures ~3 cycles per spin here), two orders of magnitude below the 1 ms
 * tick and far below any scheduler deadline; a task made ready during the
 * pause is picked up when it ends. */
void plat_idle_backoff(void)
{
    for (volatile uint32_t i = 0; i < 4000u; i++)
        ;
}

uint64_t plat_ticks(void) { return tick_count; }

uint32_t plat_tick_hz(void) { return tick_hz; }

uint32_t plat_uptime_ms(void)
{
    return (uint32_t)((uint64_t)tick_count * 1000u / tick_hz);
}

uint64_t plat_now_ns(void)
{
    return (uint64_t)tick_count * 1000000000ull / tick_hz;
}

/* The ROM parks core 1 in a loop that polls 0x50110164 and jumps to the
 * value once it is non-zero (ROM 0x4FC06018 -> lw 356(0x50110); 0x4FC02938
 * waits for it and jalr's).  Writing the kernel entry address is the whole
 * kick - provided the hart is actually running.  After reset it is not:
 * the core-1 CPU clock is off (HP_SYS_CLKRST_SOC_CLK_CTRL0 bit 4, default
 * 0) and core 1 is held in global reset (HP_SYS_CLKRST_HP_RST_EN0 bit 8,
 * default 1).  The ESP-IDF start_other_core() sequence is exactly these
 * four steps: unstall, clock on, reset released, boot address. */
#define HP_SYS_SOC_CLK_CTRL0 (HP_SYS_CLKRST_BASE + 0x14u)
#define HP_SYS_HP_RST_EN0    (HP_SYS_CLKRST_BASE + 0xC0u)
#define CORE1_CPU_CLK_EN     (1u << 4)
#define CORE1_GLOBAL_RST_EN  (1u << 8)
#define PMU_CPU_SW_STALL     0x50115200u
#define PMU_STALL_CORE1(code) (((u32)(code) & 0xFFu) << 16)

extern void _start(void);

int plat_start_cpu(int id)
{
    u32 v;

    if (id != 1)
        return 0;

    /* Re-assert the L1 D-cache arbiter workaround: this is the last point
     * before the second hart exists, and a stray ROM cache call since boot
     * must not be allowed to put the field back into the livelocking mode
     * (see p4_cache_arbiter_fix()). */
    p4_cache_arbiter_fix();

    /* 1. Unstall: PMU CPU_SW_STALL holds a per-core code, 0xFF = run. */
    v = *reg(PMU_CPU_SW_STALL);
    *reg(PMU_CPU_SW_STALL) = (v & ~PMU_STALL_CORE1(0xFF)) |
                             PMU_STALL_CORE1(0xFF);

    /* 2. Give core 1 its CPU clock. */
    v = *reg(HP_SYS_SOC_CLK_CTRL0);
    *reg(HP_SYS_SOC_CLK_CTRL0) = v | CORE1_CPU_CLK_EN;

    /* 3. Drop any stale address before the hart is let out, then release
     *    its global reset.  Order matters: the reset release can put the
     *    hart on the ROM's poll loop immediately, and it must not find an
     *    address left over from the previous boot. */
    *reg(0x50110164u) = 0u;
    v = *reg(HP_SYS_HP_RST_EN0);
    *reg(HP_SYS_HP_RST_EN0) = v & ~CORE1_GLOBAL_RST_EN;

    /* 4. Hand it the entry point.  The ROM's core-1 loop reads this until
     *    it is non-zero, then jalr's to it; the kernel is up by now, so the
     *    hart needs no RAM flag (start.S skips that wait when the build
     *    says the board launches its secondaries - TOS_SECONDARY_LAUNCHED). */
    *reg(0x50110164u) = (u32)(unsigned long)&_start;
    __sync_synchronize();
    return 1;
}

int plat_irq_is_tick(uint32_t line) { return line == SYST_LINE; }

int plat_irq_foreign(uint32_t line)
{
    /* The console and its tty are owned by the boot CPU: tty_poll(),
     * console_echo_tick() and process_console_kick() are single-threaded and
     * must not run on a secondary hart.  If a non-tick line ever reaches
     * core 1 it is acknowledged and disabled there, and reported as handled
     * so the generic path does not enter tty_poll() on this hart.  Measured
     * on the P4 SMP image before the console moved: a console line delivered
     * to core 1 ran that path concurrently with core 0 and corrupted the
     * process/tty state (zeroed saved frame -> mepc 0, or a wild pointer).
     * The console is polled now, so no line should arrive; this stays as the
     * guard for any board interrupt a future driver routes to both harts. */
    if (plat_cpu_id() != 0) {
        *reg(USJ_BASE + USJ_INT_CLR) = 0xFFFFFFFFu;
        *reg(CLIC_LINE(line)) = 0u;
        return 1;
    }
    return 0;
}

/* Any foreign line is acknowledged here.  The only peripheral that can
 * still raise one is the USB-Serial/JTAG block (its ROM interrupt enable
 * may survive a soft reboot); clear its latches unconditionally so a stray
 * packet cannot turn into an interrupt storm. */
/* Timer state taken from a context that still runs when the tick does not:
 * the diagnostic hook (once the USJ receive interrupt; now only a foreign
 * line a driver might route).  {mtime lo, systimer target0 lo, systimer
 * counter - target0, CLIC line 22 word, tick_count at the sample, samples}.
 * A negative systimer-target difference means the comparator is still in the
 * future; a comparator far in the past with the line enabled and no tick
 * means the interrupt is not being delivered.
 *
 * This used to read the CLINT comparator.  Since the tick moved to the
 * systimer, plat_timer_init() parks that comparator at 0xFFFFFFFF, so the
 * difference was a constant and the read cost a bus access per interrupt for
 * a number that could not change. */
volatile uint32_t g_diag[8];
volatile uint32_t g_diag_n;

void plat_irq_service(uint32_t line)
{
    uint32_t now = (uint32_t)mtime_read();
    uint32_t tgt = *reg(SYST_TARGET0_LO);

    (void)line;
    g_diag[0] = now;
    g_diag[1] = tgt;
    g_diag[2] = (uint32_t)syst_read64() - tgt;
    g_diag[3] = clic7_read();
    g_diag[4] = tick_count;
    g_diag_n = g_diag_n + 1u;

    /* The console is polled (see plat_timer_init), so no foreign line should
     * reach this hook.  If one does, the counters above say when; the line
     * itself is cleared by the trap path. */
    (void)g_diag_n;
}

#if TOS_HAS_FLASH
static void plat_flash_init(void);
#endif

void plat_board_early(void)
{
    /* Before anything else, and long before CPU1 is started: see the
     * comment on p4_cache_arbiter_fix(). */
    p4_cache_arbiter_fix();

    if (g_mbox[0] == MBOX_MAGIC) {
        for (int i = 0; i < 16; i++)
            g_mbox_prev[i] = g_mbox[i];
        g_mbox_prev[0] = MBOX_MAGIC;
        if (g_mbox_best[0] != MBOX_MAGIC || g_mbox[1] > g_mbox_best[1]) {
            for (int i = 0; i < 16; i++)
                g_mbox_best[i] = g_mbox[i];
            g_mbox_best[0] = MBOX_MAGIC;
        }
    }
    mbox_update();

    /* Measure SRAM with the L2 on before turning it off.  The region is
     * above the 128 KiB cache, so it is SRAM either way; the number answers
     * "does the L2 cache SRAM at all" (measured 2026-12-06: 276 MB/s both
     * ways, so it does not).  Then free the 128 KiB: ROM_Boot_Cache_Init
     * wrote 0x200 (one-hot bit 9 = 128k); zero means no L2.  This must
     * happen before the filesystem mount and before any task window. */
    g_sram_on_mbs = sram_read_mbs((uint8_t *)0x4FF20000u, 384u * 1024u, 4);
    *reg(0x3FF10278u) = 0;

    wdt_flashboot_off();
#if P4_CONSOLE_USJ
    usj_init(&p4_usj_cfg);              /* shared driver, polled mode */
    usj_unwedge();
#endif

    /* CDC-ACM chip-reset control (USJ + 0x4c, bit2).  It is enabled by
     * default on this part: a DTR/RTS transition on the USB serial channel
     * resets the whole chip (rst:0x17 CHIP_USB_UART_RESET).
     *
     * v1 cleared this bit so that closing a terminal would not reboot the
     * board.  That also removed the only reset the host can pull without a
     * body in front of the board: with bit2 set, esptool's DTR/RTS sequence
     * cannot get the chip into ROM download mode, and the board had to be
     * unplugged and re-plugged with BOOT held.  The official behaviour is
     * worth more than the convenience - keep the bit clear, so
     * `esptool --before default_reset` (and therefore flash.py without
     * --openocd, and any IDE) works the way it does on every other part.
     *
     * The control registers live in the APB clock domain; the 48 MHz USB
     * domain keeps its own copy until CONFIG_UPDATE (USJ + 0x60) is written.
     * Writing bit2 alone reads back changed over APB and changes nothing, so
     * the commit below is not optional. */
    *reg(USJ_BASE + USJ_CHIP_RST) &= ~USJ_CHIP_RST_DIS;
    *reg(USJ_BASE + USJ_CFG_UPDATE) = 1u;

    /* The ROM leaves the USB-Serial/JTAG packet interrupts enabled and routes
     * them through INTMTX/CLIC.  There is no ack handler for them here, so
     * the first packet would latch and re-enter the trap for ever.  RX is
     * polled, so mask every USJ interrupt and drop the latches.  This used to
     * live in a plat_console_init() that nothing called. */
    *reg(USJ_BASE + USJ_INT_ENA) = 0;
    *reg(USJ_BASE + USJ_INT_CLR) = 0xFFFFFFFFu;
#if TOS_HAS_FLASH
    /* Point the ROM's flash record at the real 16 MiB part before
     * ramdisk_init() mounts the littlefs partition. */
    plat_flash_init();
#endif
    /* No timer/CLIC driver yet: keep every interrupt source masked so the
     * ROM's leftover enables cannot arrive as an unknown cause. */
    __asm__ volatile("csrw mie, zero");
}

void plat_board_init(void)
{
}

/* ROM cache entry points (components/esp_rom/esp32p4/ld/esp32p4.rom.ld).
 * The user window is rewritten in place by exec(), and the two L1 I-caches
 * are per core: after the loader's stores, the window has to be written back
 * from the D-cache and both I-caches invalidated for that range.  The
 * "All"-cache variants are not usable here on the P4: with the second hart
 * running they never return (the core-local flush waits for a handshake this
 * kernel does not service), which is how exec first wedged the console.  The
 * per-address API is what the ROM header recommends on this part and it does
 * the whole map in one call. */
#define ROM_Cache_WriteBack_Addr      0x4FC003F4u
#define ROM_Cache_Invalidate_Addr     0x4FC003E4u
#define CACHE_MAP_L1_ICACHE_0 0x01u
#define CACHE_MAP_L1_ICACHE_1 0x02u
#define CACHE_MAP_L1_DCACHE   0x10u

void plat_cache_sync_user(void)
{
    uint32_t base = (uint32_t)__app_base;
    uint32_t size = (uint32_t)PLAT_APP_MAX - base;
    uint64_t t0 = mtime_read();

    /* 1. Push the loader's stores out of the D-cache so the other hart can
     *    read the image from SRAM. */
    ((int (*)(uint32_t, uint32_t, uint32_t))ROM_Cache_WriteBack_Addr)
        (CACHE_MAP_L1_DCACHE, base, size);
    {
        uint64_t t1 = mtime_read();

        g_sync_wb_dt = (uint32_t)(t1 - t0);
        if (g_sync_wb_dt > g_sync_wb_max)
            g_sync_wb_max = g_sync_wb_dt;
        /* 2. Drop both cores' I-cache lines for the window: a task may run on
         *    either hart, and the old image is exactly what a stale line
         *    holds. */
        ((int (*)(uint32_t, uint32_t, uint32_t))ROM_Cache_Invalidate_Addr)
            (CACHE_MAP_L1_ICACHE_0 | CACHE_MAP_L1_ICACHE_1, base, size);
        g_sync_inv_dt = (uint32_t)(mtime_read() - t1);
        if (g_sync_inv_dt > g_sync_inv_max)
            g_sync_inv_max = g_sync_inv_dt;
        g_sync_n = g_sync_n + 1u;
    }
    /* The ROM cache routines disturb the timer path: after the first exec
     * tick_count froze, the CLIC line was enabled with ip=0 and mtimecmp was
     * in the past (JTAG mailbox).  Re-arm the comparator and the source
     * after the cache work so the next tick still arrives. */
    p4_timer_reready();
}

void plat_shutdown(void)
{
    for (;;)
        ;
}

/* A real reboot: pulse SYS_SW_RST in the always-on system control register.
 * The ROM then boots the image again.  Wait for the console ring to drain
 * first (bounded): "reboot: resetting the machine" is only useful if the
 * host sees it, and the reset tears the USB side down. */
void plat_reboot(void)
{
    uint64_t t0;

    plat_console_flush();
    t0 = mtime_read();
    /* 200 ms at whatever the core actually runs at; the old fixed 40 MHz
     * constant became 25 ms once the CPLL was selected. */
    while ((uint32_t)(mtime_read() - t0) < 200u * (g_p4_mtime_hz / 1000u))
        ;
    *reg(LP_SYS_SYS_CTRL) =
            (*reg(LP_SYS_SYS_CTRL) & ~LP_SYS_SW_RST) | LP_SYS_SW_RST;
    for (;;)
        ;
}

const char *plat_cpu_model(void) { return "ESP32-P4"; }

/* plat_board_name() now lives in board_devs.c: the carrier board is known
 * (WT9932P4-TINY-1V2), so the boot banner prints the real board, not just
 * the chip. */

uint32_t plat_cpu_hz(void) { return g_p4_mtime_hz; }
uint32_t plat_apb_hz(void) { return 200000000u; }

int plat_window_needs_stack_alignment(void) { return 1; }

/* PMP G=5: the data entry's top is a 128-byte TOR bound, so the heap break
 * has to stay on that grain.  Otherwise the last block of a grown heap falls
 * outside the rounded top (wheap/bench took a store access fault on their
 * first store past the 128-byte boundary). */
uint32_t plat_sbrk_grain(void) { return 128; }

/* Task PMP.  The generic TOR split in arch/rv32 uses entries 0..4, but the
 * P4 ROM leaves entries 2 and 3 locked (pmpcfg0 reads back 0x80 / 0x20 and
 * their addresses cannot be written), so the data and guard entries there
 * are ignored and the stack entry's TOR chain starts at pmpaddr3 = 0 -
 * which maps the whole address space below the stack as RW, making the heap
 * and stack guard holes writable.  Program the same five TOR entries in
 * 6..10 instead; entry 5 stays the trap vector and 2/3 stay as the ROM left
 * them.  Values are the generic ones: entry 6 is the lower bound (A=OFF),
 * then code (RX), data (RW), a disabled gap and the stack (RW).
 *
 * The G=5 grain (128 bytes: pmpaddr bits [4:0] read as zero) is why
 * user/user.ld aligns the writable split to 128; every segment top here is
 * 128-aligned, so the rounded TOR bounds do not clip a segment. */
#define PMP_R 0x01u
#define PMP_W 0x02u
#define PMP_X 0x04u
#define PMP_TOR 0x08u

int plat_board_task_protect(const plat_seg_t *segs, int n)
{
    uint32_t addr[5] = { 0, 0, 0, 0, 0 };
    uint32_t cfg[5] = { 0, 0, 0, 0, 0 };
    uint32_t c1, c2;
    int k = 0;

    if (n <= 0)
        return 0;

    /* Same TOR walk as arch/rv32: a gap closes the piece below with a
     * disabled entry, so the hole is not covered by either neighbour. */
    addr[0] = segs[0].base >> 2;
    for (int i = 0; i < n; i++) {
        if (i > 0 && segs[i].base > segs[i - 1].top) {
            if (k + 1 >= 5)
                break;
            addr[++k] = segs[i].base >> 2;
        }
        if (k + 1 >= 5)
            break;
        addr[++k] = (segs[i].top & ~3u) >> 2;
        cfg[k] = PMP_TOR | PMP_R |
                 ((segs[i].attr == PLAT_SEG_CODE) ? PMP_X : PMP_W);
    }

    __asm__ volatile("csrw pmpaddr6,  %0" : : "r"(addr[0]));
    __asm__ volatile("csrw pmpaddr7,  %0" : : "r"(addr[1]));
    __asm__ volatile("csrw pmpaddr8,  %0" : : "r"(addr[2]));
    __asm__ volatile("csrw pmpaddr9,  %0" : : "r"(addr[3]));
    __asm__ volatile("csrw pmpaddr10, %0" : : "r"(addr[4]));

    /* Entries 6/7 live in pmpcfg1 bytes 2/3, entries 8/9/10 in pmpcfg2
     * bytes 0/1/2.  Preserve everything else (entry 5 is the trap vector,
     * 4 is unused, 11 shares pmpcfg2's top byte). */
    __asm__ volatile("csrr %0, pmpcfg1" : "=r"(c1));
    c1 &= ~(0xFFu << 16) & ~(0xFFu << 24);
    c1 |= (cfg[0] << 16) | (cfg[1] << 24);
    __asm__ volatile("csrw pmpcfg1, %0" : : "r"(c1));

    __asm__ volatile("csrr %0, pmpcfg2" : "=r"(c2));
    c2 &= ~0x00FFFFFFu;
    c2 |= cfg[2] | (cfg[3] << 8) | (cfg[4] << 16);
    __asm__ volatile("csrw pmpcfg2, %0" : : "r"(c2));

    return 1;
}


#if TOS_HAS_FLASH
/* ---- SPI flash block device (P5) ------------------------------------
 *
 * Board facts: ESP32-P4, 16 MiB flash, littlefs at the shared 0x80000
 * offset.  The ROM's second-stage loader already probed the part, so the
 * legacy ROM entry points are usable (esp32p4.rom.ld, ROM eco >= 5):
 *   esp_rom_spiflash_read(addr, dest, len)     0x4FC00158
 *   esp_rom_spiflash_write(addr, src, len)     0x4FC00154
 *   esp_rom_spiflash_erase_sector(sector)      0x4FC0014C
 *   esp_rom_spiflash_config_param(...)         0x4FC00168
 * Addresses are byte offsets from the flash base; the ROM wants word-aligned
 * buffers and returns 0 on success.  The ROM's chip-size record says 2 MiB
 * after boot and its calls range-check against it, so tell it the real 16 MiB
 * before the first call (plat_flash_init, from plat_board_early).
 */
#define ROM_FLASH_READ          0x4FC00158u
#define ROM_FLASH_WRITE         0x4FC00154u
#define ROM_FLASH_ERASE_SECTOR  0x4FC0014Cu
#define ROM_FLASH_CONFIG_PARAM  0x4FC00168u

#define P4_FLASH_BYTES    (16u * 1024u * 1024u)
#define P4_FLASH_BLOCK    0x10000u
#define P4_FLASH_SECTOR   0x1000u
#define P4_FLASH_PAGE     0x100u

typedef int (*rom_flash_read_t)(uint32_t addr, uint32_t *dest, int len);
typedef int (*rom_flash_write_t)(uint32_t addr, const uint32_t *src, int len);
typedef int (*rom_flash_erase_t)(uint32_t sector);

static rom_flash_read_t  rom_flash_read  = (rom_flash_read_t)ROM_FLASH_READ;
static rom_flash_write_t rom_flash_write = (rom_flash_write_t)ROM_FLASH_WRITE;
static rom_flash_erase_t rom_flash_erase = (rom_flash_erase_t)ROM_FLASH_ERASE_SECTOR;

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

/* One word-aligned staging sector, shared by reads and writes (littlefs
 * reaches the block device under fs_lock, so they never overlap). */
static uint32_t g_flash_stage[512 / 4];

static void plat_flash_init(void)
{
    ((int (*)(uint32_t, uint32_t, uint32_t, uint32_t, uint32_t, uint32_t))
        ROM_FLASH_CONFIG_PARAM)(0, P4_FLASH_BYTES, P4_FLASH_BLOCK,
                               P4_FLASH_SECTOR, P4_FLASH_PAGE, 0xFFFFu);
}

int plat_block_read(uint32_t lba, uint32_t count, void *buf)
{
    uint8_t *dst = buf;
    uint32_t addr = lba * 512u;

    for (; count > 0; count--, addr += 512u, dst += 512u) {
        if (((uint32_t)dst & 3u) == 0) {
            if (rom_flash_read(addr, (uint32_t *)dst, 512) != 0)
                goto out;
        } else {
            uint32_t i;
            if (rom_flash_read(addr, g_flash_stage, 512) != 0)
                goto out;
            for (i = 0; i < 512 / 4; i++)
                ((uint32_t *)dst)[i] = g_flash_stage[i];
        }
    }
    p4_timer_reready();
    return 0;
out:
    p4_timer_reready();
    return -1;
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
    p4_timer_reready();
    flash_irq_restore(mie);
    return rc;
}

int plat_block_erase(uint32_t lba, uint32_t count)
{
    uint32_t first = (lba * 512u) / P4_FLASH_SECTOR;
    uint32_t last = (lba * 512u + count * 512u - 1) / P4_FLASH_SECTOR;
    uint32_t mie = flash_irq_off();
    int rc = 0;

    for (; first <= last; first++)
        if (rom_flash_erase(first) != 0) {
            rc = -1;
            break;
        }
    p4_timer_reready();
    flash_irq_restore(mie);
    return rc;
}

/* Post-mortem mailbox in the flash gap before the littlefs partition
 * (lfs_offset = 512 KiB).  DRAM and LP SRAM both lose it across the chip
 * reset that closing the CDC port causes, and the console cannot report a
 * console that is wedged - but flash keeps it until the next boot prints
 * it. */
#define MBOX_FLASH_ADDR 0x60000u
static void mbox_flash_save(void)
{
    static uint32_t buf[128];
    uint32_t mie;

    if (mbox_saved)
        return;
    mbox_saved = 1;

    for (int i = 0; i < 128; i++)
        buf[i] = 0;
    buf[0] = 0x50424d58u;                 /* "PBMX"                    */
    buf[1] = tick_count;
    buf[2] = g_last_nr;
    buf[3] = usj_written();
    buf[4] = usj_packets();
    buf[5] = usj_dropped();
    buf[6] = usj_moved();
    buf[7] = g_usj_rx;
    buf[8] = g_ps_n;
    buf[9] = *reg(USJ_BASE + USJ_EP1_CONF);
    buf[10] = *reg(USJ_BASE + 0x08u);     /* INT_RAW                   */
    buf[11] = *reg(USJ_BASE + 0x0Cu);     /* INT_ST                    */
    buf[12] = g_tick_dt;
    buf[13] = g_tick_arm;
    buf[14] = g_usj_busy;
    buf[15] = g_usj_recover;

    mie = flash_irq_off();
    rom_flash_erase(MBOX_FLASH_ADDR / P4_FLASH_SECTOR);
    rom_flash_write(MBOX_FLASH_ADDR, buf, 512);
    p4_timer_reready();
    flash_irq_restore(mie);
}

static void mbox_flash_report(void)
{
    static uint32_t buf[128];

    if (rom_flash_read(MBOX_FLASH_ADDR, buf, 512) != 0)
        return;
    if (buf[0] != 0x50424d58u)
        return;
    kprintf("p4 last: tick=%u nr=%u ps=%u rx=%u wr=%u flush=%u drop=%u free=%u\n",
            buf[1], buf[2], buf[8], buf[7], buf[3], buf[4], buf[5], buf[6]);
    kprintf("p4 last: ep1=%08x raw=%08x st=%08x dt=%u arm=%u busy=%u rec=%u\n",
            buf[9], buf[10], buf[11], buf[12], buf[13], buf[14], buf[15]);
}

uint32_t plat_block_size(void)
{
    return 512;
}

uint32_t plat_block_count(void)
{
    return plat_lfs_blocks() * 8u;
}

uint32_t plat_flash_detected_bytes(void)
{
    return P4_FLASH_BYTES;
}
#else
int plat_block_read(uint32_t lba, uint32_t count, void *buf)
{
    uint32_t off = lba * 512u;
    uint32_t len = count * 512u;
    if (lba != 0 && off < lba)
        return -1;
    if (off + len < off ||
        off + len > (uint32_t)(__ramdisk_end - __ramdisk_start))
        return -1;
    memcpy(buf, __ramdisk_start + off, len);
    return 0;
}

int plat_block_write(uint32_t lba, uint32_t count, const void *buf)
{
    uint32_t off = lba * 512u;
    uint32_t len = count * 512u;
    if (lba != 0 && off < lba)
        return -1;
    if (off + len < off ||
        off + len > (uint32_t)(__ramdisk_end - __ramdisk_start))
        return -1;
    memcpy(__ramdisk_start + off, buf, len);
    return 0;
}

int plat_block_erase(uint32_t lba, uint32_t count)
{
    for (uint32_t i = 0; i < count; i++) {
        uint32_t off = (lba + i) * 512u;
        if (off + 512u > (uint32_t)(__ramdisk_end - __ramdisk_start))
            return -1;
        memset(__ramdisk_start + off, 0xFF, 512);
    }
    return 0;
}

uint32_t plat_block_size(void) { return 512; }

uint32_t plat_block_count(void)
{
    return (uint32_t)(__ramdisk_end - __ramdisk_start) / 512u;
}

uint32_t plat_flash_detected_bytes(void) { return 0; }
#endif
