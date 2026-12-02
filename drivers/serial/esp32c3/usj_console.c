/* ESP32-C3 USB-Serial/JTAG console (hardware CDC).
 *
 * The C3 has a fixed-function USB CDC device (the same block the ROM download
 * mode uses): no descriptors to serve, no protocol stack to write - enabling
 * the PHY pads and the D+ pull-up makes the host enumerate a COM port, and
 * the console then just moves bytes through the EP1 FIFO.
 *
 * Register layout from esp-idf soc/usb_serial_jtag_reg.h (Apache-2.0):
 *   +0x00 EP1        TX/RX FIFO (low 8 bits)
 *   +0x04 EP1_CONF   WR_DONE=0, SERIAL_IN_EP_DATA_FREE=1,
 *                    SERIAL_OUT_EP_DATA_AVAIL=2
 *   +0x08/10/14      INT_RAW / INT_ENA / INT_CLR
 *                    SERIAL_OUT_RECV_PKT=2 (packet arrived),
 *                    SERIAL_IN_EMPTY=3 (host took the packet)
 *   +0x18 CONF0      PHY_SEL=0 (internal), DP_PULLUP=9, USB_PAD_ENABLE=14
 *
 * Both directions are interrupt driven.
 *
 * RX: SERIAL_OUT_RECV_PKT fires the moment a packet lands in the FIFO; the
 * trap handler drains it and wakes the blocked reader.  While the FIFO
 * holds an undrained packet the hardware NAKs the next OUT token, so a
 * fast host is throttled by the wire instead of losing bytes.
 *
 * TX: a 4 KiB ring filled by usj_putc() and drained by the SERIAL_IN_EMPTY
 * interrupt.  This used to be a blocking write with a 40000-iteration
 * timeout per byte, and with nothing plugged into the native USB port that
 * timeout *always* expired: every console byte burned microseconds with
 * interrupts off, which starved the UART0 receive drain and truncated
 * every incoming burst (measured: a 692-character line lost its tail, and
 * a transfer could not get past its first chunk).  Now the console never
 * waits for USB; with no host the ring fills up and drops, exactly like a
 * UART with a full transmitter.
 */

#include "board.h"              /* mmio_read32 / mmio_write32 */
#include "platform.h"           /* plat_irq_save / restore     */

#define USJ_BASE 0x60043000u

#define USJ_EP1         0x00u   /* FIFO: write byte, read byte            */
#define USJ_EP1_CONF    0x04u
#define USJ_WR_DONE        (1u << 0)
#define USJ_IN_DATA_FREE   (1u << 1)   /* TX FIFO has room (before flush) */
#define USJ_OUT_DATA_AVAIL (1u << 2)   /* RX FIFO holds a packet          */
#define USJ_INT_RAW     0x08u
#define USJ_INT_ENA     0x10u
#define USJ_INT_CLR     0x14u
#define USJ_INT_RECV_PKT   (1u << 2)   /* a packet arrived in the RX FIFO */
#define USJ_INT_IN_EMPTY   (1u << 3)   /* the host took our TX packet     */
#define USJ_CONF0       0x18u
#define USJ_DP_PULLUP      (1u << 9)
#define USJ_USB_PAD_ENABLE (1u << 14)

/* One USB packet's worth of payload: the FIFO takes 64 bytes, WR_DONE
 * commits them, and the next write has to wait for the host. */
#define USJ_PACKET 64

/* Transmit ring.  A power of two so the indices wrap with a mask.  It only
 * has to bridge the gap between a program printing and the IN_EMPTY
 * interrupt draining the FIFO, i.e. a few console lines - the 4 KiB it
 * started with was sized for the case where nobody is plugged into the
 * USB port, where the ring is a lost-cause holding area anyway. */
#define USJ_TXQ 1024
#define USJ_TXQ_MASK (USJ_TXQ - 1)

static char txq[USJ_TXQ];
static volatile unsigned tx_head, tx_tail;   /* producer / consumer */

void usj_init(void)
{
    uint32_t conf0 = mmio_read32(USJ_BASE + USJ_CONF0);
    conf0 |= USJ_DP_PULLUP | USJ_USB_PAD_ENABLE;
    mmio_write32(USJ_BASE + USJ_CONF0, conf0);
}

/* Move up to one packet from the ring into the TX FIFO.  Both the interrupt
 * handler and usj_putc() use this, so a byte queued from task context (or
 * from the RX trap, where the trap handler drains and acks *before* echo is
 * produced) reaches the FIFO even if the IN_EMPTY latch was cleared in the
 * meantime.  Returns the number of bytes committed. */
static unsigned usj_tx_drain(void)
{
    /* Two callers can touch the tail: the IN_EMPTY handler, and usj_putc()
     * from task context.  The interrupt can land between the FIFO write and
     * the tail update above, and then both advance the same index - a
     * duplicated or skipped byte on a console that a CRC-checked transfer
     * would report.  Mask for the loop: it is bounded by one packet and
     * never waits for the host, so this cannot stall anything. */
    uint32_t irq = plat_irq_save();
    unsigned n = 0;

    while (tx_tail != tx_head && n < USJ_PACKET &&
           (mmio_read32(USJ_BASE + USJ_EP1_CONF) & USJ_IN_DATA_FREE)) {
        mmio_write32(USJ_BASE + USJ_EP1, (uint32_t)(uint8_t)txq[tx_tail]);
        tx_tail = (tx_tail + 1) & USJ_TXQ_MASK;
        n++;
    }
    if (n > 0)
        mmio_write32(USJ_BASE + USJ_EP1_CONF, USJ_WR_DONE);
    plat_irq_restore(irq);
    return n;
}

/* Queue one byte.  Never blocks: when the host is absent (or slower than
 * the program) the ring fills and the byte is dropped, the same trade the
 * UART transmitter makes when it is full.  Called from task context and
 * from the receive interrupt (keystroke echo), never from both at once -
 * interrupts are off inside a trap, and the ring is single-producer as
 * long as the byte is stored before the index moves. */
void usj_putc(char c)
{
    unsigned next = (tx_head + 1) & USJ_TXQ_MASK;

    if (next == tx_tail)
        return;                       /* nobody is draining: drop */
    txq[tx_head] = c;
    __sync_synchronize();             /* byte visible before the index */
    tx_head = next;

    /* Do not rely solely on IN_EMPTY to wake up.  SERIAL_IN_EMPTY is
     * latched when the host takes a packet; on the RX path the trap handler
     * drains and acks the source *before* console_echo_tick() produces the
     * echo byte, so a clear in that window loses the only wake-up and the
     * byte waits in the ring until an unrelated command interrupts again -
     * measured as every second console command returning zero bytes.  Push
     * the first packet synchronously here (bounded, never waits for the
     * host); IN_EMPTY still drives any packets beyond the first. */
    usj_tx_drain();

    /* Ask for a transmit interrupt for the rest.  With no host the FIFO
     * never frees, no interrupt arrives, and nothing spins. */
    mmio_write32(USJ_BASE + USJ_INT_ENA, USJ_INT_RECV_PKT | USJ_INT_IN_EMPTY);
}

int usj_getchar(void)
{
    if (!(mmio_read32(USJ_BASE + USJ_EP1_CONF) & USJ_OUT_DATA_AVAIL))
        return -1;
    return (int)(mmio_read32(USJ_BASE + USJ_EP1) & 0xFFu);
}

/* Bytes that fit in the transmit ring right now.  The console write() path
 * paces on this: with no room it reports a short count, write_all() yields,
 * and the IN_EMPTY interrupt drains a packet.  Before this the only pacing
 * was the 115200 UART FIFO, which is also why the UART wait could not be
 * removed on its own. */
int usj_tx_room(void)
{
    return (int)(USJ_TXQ - 1u - ((tx_head - tx_tail) & USJ_TXQ_MASK));
}

/* ---- interrupts ------------------------------------------------------- */

/* Enable the receive interrupt.  Called from plat_timer_init(), after the
 * INTMTX has routed source 26 to its CPU line.  Only the packet bit goes
 * on here: INT_RAW's SERIAL_IN_EMPTY bit powers up set, and enabling that
 * one at boot would storm before a single byte is queued. */
void usj_irq_init(void)
{
    mmio_write32(USJ_BASE + USJ_INT_CLR, USJ_INT_RECV_PKT | USJ_INT_IN_EMPTY);
    mmio_write32(USJ_BASE + USJ_INT_ENA, USJ_INT_RECV_PKT);
}

/* Service one interrupt: move queued output into the FIFO, then
 * acknowledge.  The trap handler has already drained the receive side
 * through plat_console_getchar() before calling this, so nothing is left
 * to do for RECV_PKT but clear it - and a packet that lands between the
 * drain and this write re-latches the bit and fires again. */
void usj_irq_service(void)
{
    usj_tx_drain();

    /* Ring empty: stop asking for transmit interrupts.  Leaving the bit
     * on would re-enter this handler for every idle USB frame. */
    if (tx_tail == tx_head)
        mmio_write32(USJ_BASE + USJ_INT_ENA, USJ_INT_RECV_PKT);

    mmio_write32(USJ_BASE + USJ_INT_CLR, USJ_INT_RECV_PKT | USJ_INT_IN_EMPTY);
}

/* Push what is queued straight at the FIFO, bounded: used on the way down
 * (panic, reboot, shutdown) where the interrupt may not get another turn.
 * With no host this gives up quickly instead of hanging the halt. */
void usj_flush(void)
{
    int spin = 200000;

    while (tx_tail != tx_head) {
        if (!(mmio_read32(USJ_BASE + USJ_EP1_CONF) & USJ_IN_DATA_FREE)) {
            if (--spin == 0)
                return;
            continue;
        }
        unsigned n = 0;
        while (tx_tail != tx_head && n < USJ_PACKET) {
            mmio_write32(USJ_BASE + USJ_EP1, (uint32_t)(uint8_t)txq[tx_tail]);
            tx_tail = (tx_tail + 1) & USJ_TXQ_MASK;
            n++;
        }
        mmio_write32(USJ_BASE + USJ_EP1_CONF, USJ_WR_DONE);
    }
    /* Last packet: give the host a moment to take it. */
    for (spin = 100000; spin > 0; spin--)
        if (mmio_read32(USJ_BASE + USJ_EP1_CONF) & USJ_IN_DATA_FREE)
            break;
}
