/*
 * Shared completed-byte RX queue for the RP2 CDC console ports.
 *
 * The console read path must not enter TinyUSB: it runs with interrupts
 * masked, sometimes from the tick, and TinyUSB's state machine belongs to
 * CPU 0.  The pump moves bytes out of TinyUSB into this queue on CPU 0, and
 * the reader only pops a byte - so the two never touch the same structure at
 * the same time.  A full queue leaves the remaining bytes in TinyUSB, where
 * the next pump pass picks them up; nothing is dropped on this path.
 *
 * Same story as the TX ring next door: the ARM and RP2040 ports carried
 * identical copies of this code, and the RV32 port reads TinyUSB directly,
 * so a port could silently grow a different rule.  The two ports that buffer
 * now share this one, pinned by internal/build/testdata/cdc_ring_harness.c.
 */
#ifndef TINYOS_DRIVERS_USB_CDC_RX_RING_H
#define TINYOS_DRIVERS_USB_CDC_RX_RING_H

#include <stdint.h>

#define CDC_RX_RING_BYTES  256u
#define CDC_RX_RING_USABLE (CDC_RX_RING_BYTES - 1u)

struct cdc_rx_ring {
    volatile uint8_t  buf[CDC_RX_RING_BYTES];
    volatile uint16_t head;     /* next write, producer (CPU 0 pump)     */
    volatile uint16_t tail;     /* next read, consumer (masked reader)   */
};

static inline void cdc_rx_ring_init(struct cdc_rx_ring *r)
{
    r->head = 0;
    r->tail = 0;
}

static inline unsigned cdc_rx_ring_count(const struct cdc_rx_ring *r)
{
    return (unsigned)((r->head + CDC_RX_RING_BYTES - r->tail) %
                      CDC_RX_RING_BYTES);
}

static inline unsigned cdc_rx_ring_room(const struct cdc_rx_ring *r)
{
    return (unsigned)(CDC_RX_RING_USABLE - cdc_rx_ring_count(r));
}

/* 1 = stored, 0 = full (the caller must leave the byte in TinyUSB). */
static inline int cdc_rx_ring_put(struct cdc_rx_ring *r, uint8_t c)
{
    uint16_t h = r->head;
    uint16_t n = (uint16_t)((h + 1u) % CDC_RX_RING_BYTES);

    if (n == r->tail)
        return 0;
    r->buf[h] = c;
    r->head = n;
    return 1;
}

/* 1 = one byte returned in *c, 0 = empty. */
static inline int cdc_rx_ring_pop(struct cdc_rx_ring *r, uint8_t *c)
{
    uint16_t t = r->tail;

    if (t == r->head)
        return 0;
    *c = r->buf[t];
    r->tail = (uint16_t)((t + 1u) % CDC_RX_RING_BYTES);
    return 1;
}

#endif /* TINYOS_DRIVERS_USB_CDC_RX_RING_H */
