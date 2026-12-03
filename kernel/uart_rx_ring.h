/*
 * Byte ring between a UART receive interrupt and tty_poll().
 *
 * The RP2 console ports all have the same problem: the PL011 FIFO is 32
 * bytes, one byte arrives every 5 us at 2 Mbaud, and tty_poll() (line
 * editing, echo, history, waking the reader) is far too slow to run per byte
 * inside the interrupt.  The handler therefore does one thing - move DR into
 * this ring - and the tick/PendSV path pops from it later.
 *
 * This is the one implementation.  Before it, the RP2350 ARM and RV32 boards
 * carried identical private copies and the RP2040 port had a third variant
 * with a different full/empty rule, so a fix could land in one port and not
 * the others.
 *
 * Contract:
 *   - UART_RX_RING_BYTES is a power of two; the two indices are free-running
 *     uint16_t, so `head - tail` is the occupancy and wraps correctly;
 *   - push() appends and returns 0 when full, dropping the *newest* byte and
 *     counting it - the consumer's backlog is never disturbed;
 *   - pop() returns the oldest byte or -1;
 *   - single producer / single consumer: the producer is the RX interrupt (or
 *     the polled harvest on ports that do not use the interrupt yet), the
 *     consumer is tty_poll() with interrupts masked.  A port with several
 *     producer contexts (RP2040's tick, SVC and panic poll) masks around
 *     push(); the ring itself takes no lock;
 *   - the fence publishes the byte before the index.  Both RP ISAs are
 *     in-order, so only the compiler barrier is required there.
 */
#ifndef TINYOS_UART_RX_RING_H
#define TINYOS_UART_RX_RING_H

#include <stdint.h>

/* One tick of wire time at 2 Mbaud is ~200 bytes; 256 covers it with a
 * little slack.  A board may override this before including the header. */
#ifndef UART_RX_RING_BYTES
#define UART_RX_RING_BYTES 256u
#endif

#if (UART_RX_RING_BYTES & (UART_RX_RING_BYTES - 1u)) != 0
#error "UART_RX_RING_BYTES must be a power of two"
#endif

struct uart_rx_ring {
    volatile uint8_t  buf[UART_RX_RING_BYTES];
    volatile uint16_t head;     /* next write, producer                 */
    volatile uint16_t tail;     /* next read, consumer                  */
    volatile uint32_t drops;    /* newest byte dropped because full     */
};

#if defined(__arm__)
#define uart_rx_ring_fence() __asm__ volatile("dmb" ::: "memory")
#else
#define uart_rx_ring_fence() __asm__ volatile("" ::: "memory")
#endif

static inline void uart_rx_ring_init(struct uart_rx_ring *r)
{
    r->head = 0;
    r->tail = 0;
    r->drops = 0;
}

static inline unsigned uart_rx_ring_count(const struct uart_rx_ring *r)
{
    return (unsigned)(uint16_t)(r->head - r->tail);
}

/* 1 = stored, 0 = full (the byte was dropped and counted). */
static inline int uart_rx_ring_push(struct uart_rx_ring *r, uint8_t c)
{
    uint16_t h = r->head;

    if ((uint16_t)(h - r->tail) >= UART_RX_RING_BYTES) {
        r->drops++;
        return 0;
    }
    r->buf[h & (UART_RX_RING_BYTES - 1u)] = c;
    uart_rx_ring_fence();           /* the byte before the new head */
    r->head = (uint16_t)(h + 1u);
    return 1;
}

/* The oldest byte, or -1 when empty. */
static inline int uart_rx_ring_pop(struct uart_rx_ring *r)
{
    uint16_t t = r->tail;
    int c;

    if (t == r->head)
        return -1;
    c = (int)r->buf[t & (UART_RX_RING_BYTES - 1u)];
    uart_rx_ring_fence();           /* the byte before the new tail */
    r->tail = (uint16_t)(t + 1u);
    return c;
}

#endif /* TINYOS_UART_RX_RING_H */
