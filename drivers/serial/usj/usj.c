/* USB-Serial/JTAG console driver.
 *
 * The block is the fixed-function USB CDC device the ROM download mode uses:
 * no descriptors and no protocol stack, just the EP1 FIFO and the packet
 * handshake.  Enabling the PHY pad and the D+ pull-up makes the host
 * enumerate a COM port; the console then moves bytes through EP1.
 *
 * Register layout (esp-idf soc/usb_serial_jtag_reg.h, Apache-2.0):
 *   +0x00 EP1        TX/RX FIFO (low 8 bits)
 *   +0x04 EP1_CONF   WR_DONE=0, IN_DATA_FREE=1, OUT_DATA_AVAIL=2
 *   +0x08/10/14      INT_RAW / INT_ENA / INT_CLR
 *                    OUT_RECV_PKT=2, IN_EMPTY=3
 *   +0x18 CONF0      DP_PULLUP=9, USB_PAD_ENABLE=14
 * Chips with the same block differ only in the base address; the P4 adds
 * DTR/chip-reset registers that its board file handles.
 *
 * TX is a 1 KiB ring drained by usj_tx_drain(): from usj_putc(), from the
 * idle poll, and (C3) from the IN_EMPTY interrupt.  A byte that does not fit
 * is dropped, never waited for - a console that blocks on a missing host is
 * the failure mode this driver exists to avoid.
 *
 * RX is the OUT FIFO.  In irq_mode the board routes OUT_RECV_PKT and the
 * trap path calls usj_irq_service(); in polled mode the board's tty_poll
 * reads usj_getchar() at the tick rate.
 */

#include "platform.h"
#include "cpu.h"
#include "usj.h"

#define USJ_EP1           0x00u
#define USJ_EP1_CONF      0x04u
#define USJ_WR_DONE       (1u << 0)
#define USJ_IN_DATA_FREE  (1u << 1)
#define USJ_OUT_DATA_AVAIL (1u << 2)
#define USJ_INT_RAW       0x08u
#define USJ_INT_ENA       0x10u
#define USJ_INT_CLR       0x14u
#define USJ_INT_RECV_PKT  (1u << 2)
#define USJ_INT_IN_EMPTY  (1u << 3)
#define USJ_CONF0         0x18u

/* One USB packet's worth of payload: the FIFO takes 64 bytes, WR_DONE
 * commits them, and the next write waits for the host.  63 keeps every
 * packet short (a full 64-byte packet is an unfinished transfer the host
 * buffers until the next one). */
#define USJ_PACKET 63u

#define USJ_TXQ      1024u
#define USJ_TXQ_MASK (USJ_TXQ - 1u)

static char txq[USJ_TXQ];
static volatile unsigned tx_head, tx_tail;
static spin_t tx_lock = SPIN_INIT;

static volatile uint32_t n_written;
static volatile uint32_t n_moved;
static volatile uint32_t n_dropped;
static volatile uint32_t n_packets;

static uint32_t g_base;
static int g_irq;

static uint32_t rd(uint32_t off)
{
    return *(volatile uint32_t *)(g_base + off);
}

static void wr(uint32_t off, uint32_t v)
{
    *(volatile uint32_t *)(g_base + off) = v;
}

void usj_init(const usj_cfg_t *cfg)
{
    g_base = cfg->base;
    g_irq = cfg->irq_mode != 0;
    if (cfg->conf0_set)
        wr(USJ_CONF0, rd(USJ_CONF0) | cfg->conf0_set);
}

unsigned usj_tx_drain(void)
{
    uint32_t irq;
    unsigned n = 0;

    if (!g_base)
        return 0;
    /* Either hart may produce and either may drain (the console layer is
     * shared), and the C3's IN_EMPTY interrupt can land inside this loop, so
     * the ring and the FIFO handshake need one lock. */
    irq = plat_spin_lock_irqsave(&tx_lock);
    while (tx_tail != tx_head && n < USJ_PACKET &&
           (rd(USJ_EP1_CONF) & USJ_IN_DATA_FREE)) {
        wr(USJ_EP1, (uint32_t)(unsigned char)txq[tx_tail]);
        tx_tail = (tx_tail + 1u) & USJ_TXQ_MASK;
        n++;
    }
    if (n) {
        wr(USJ_EP1_CONF, USJ_WR_DONE);
        n_packets = n_packets + 1u;
        n_moved = n_moved + n;
    }
    plat_spin_unlock_irqrestore(&tx_lock, irq);
    return n;
}

void usj_putc(char c)
{
    unsigned next;

    if (!g_base)
        return;
    n_written = n_written + 1u;

    next = (tx_head + 1u) & USJ_TXQ_MASK;
    if (next == tx_tail) {
        /* Nobody is draining: drop, count, and let the board look at the
         * endpoint (the P4 uses this to notice a wedged host). */
        n_dropped = n_dropped + 1u;
        usj_on_drop();
        return;
    }
    txq[tx_head] = c;
    __sync_synchronize();               /* byte visible before the index */
    tx_head = next;

    usj_tx_drain();                     /* first packet synchronously */
    if (g_irq)
        wr(USJ_INT_ENA, USJ_INT_RECV_PKT | USJ_INT_IN_EMPTY);
}

int usj_getchar(void)
{
    if (!g_base || !(rd(USJ_EP1_CONF) & USJ_OUT_DATA_AVAIL))
        return -1;
    return (int)(rd(USJ_EP1) & 0xFFu);
}

int usj_tx_room(void)
{
    if (!g_base)
        return 0;
    return (int)(USJ_TXQ - 1u - ((tx_head - tx_tail) & USJ_TXQ_MASK));
}

int usj_tx_pending(void)
{
    return g_base && tx_head != tx_tail;
}

void usj_irq_enable(void)
{
    if (!g_base || !g_irq)
        return;
    /* Only the packet bit: IN_EMPTY can power up set and would storm before
     * anything is queued. */
    wr(USJ_INT_CLR, USJ_INT_RECV_PKT | USJ_INT_IN_EMPTY);
    wr(USJ_INT_ENA, USJ_INT_RECV_PKT);
}

void usj_irq_service(void)
{
    if (!g_base || !g_irq)
        return;
    usj_tx_drain();
    /* Ring empty: stop asking for transmit interrupts, or the handler
     * re-enters for every idle USB frame. */
    if (tx_tail == tx_head)
        wr(USJ_INT_ENA, USJ_INT_RECV_PKT);
    wr(USJ_INT_CLR, USJ_INT_RECV_PKT | USJ_INT_IN_EMPTY);
}

void usj_recommit(void)
{
    if (!g_base)
        return;
    wr(USJ_INT_CLR, USJ_INT_IN_EMPTY);
    wr(USJ_EP1_CONF, USJ_WR_DONE);
    if (g_irq)
        wr(USJ_INT_ENA, USJ_INT_RECV_PKT | USJ_INT_IN_EMPTY);
}

void usj_clear_latches(void)
{
    if (g_base)
        wr(USJ_INT_CLR, 0xFFFFFFFFu);
}

void usj_drop_queued(void)
{
    uint32_t irq = plat_irq_save();

    tx_tail = tx_head;
    plat_irq_restore(irq);
}

void usj_flush(void)
{
    int spin = 200000;

    if (!g_base)
        return;
    while (tx_tail != tx_head) {
        if (!(rd(USJ_EP1_CONF) & USJ_IN_DATA_FREE)) {
            if (--spin == 0)
                return;
            continue;
        }
        unsigned n = 0;

        while (tx_tail != tx_head && n < USJ_PACKET) {
            wr(USJ_EP1, (uint32_t)(unsigned char)txq[tx_tail]);
            tx_tail = (tx_tail + 1u) & USJ_TXQ_MASK;
            n++;
        }
        wr(USJ_EP1_CONF, USJ_WR_DONE);
    }
    /* Last packet: give the host a moment to take it. */
    for (spin = 100000; spin > 0; spin--)
        if (rd(USJ_EP1_CONF) & USJ_IN_DATA_FREE)
            break;
}

uint32_t usj_written(void) { return n_written; }
uint32_t usj_moved(void)   { return n_moved; }
uint32_t usj_dropped(void) { return n_dropped; }
uint32_t usj_packets(void) { return n_packets; }

__attribute__((weak)) void usj_on_drop(void)
{
}
