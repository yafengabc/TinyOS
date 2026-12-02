/*
 * Shared byte ring for the RP2 CDC console ports.
 *
 * Every RP2040/RP2350 image has the same USB controller and runs the same
 * TinyUSB device stack, but the console driver used to carry its own copy of
 * this ring - three copies, with two different occupancy rules.  That is how
 * the RV32 port grew a DTR gate the ARM port never had: nothing tied the two
 * policies together.  This header is the one implementation, and
 * internal/build/testdata/cdc_ring_harness.c pins its contract on the host.
 *
 * Contract:
 *   - capacity is CDC_TX_RING_BYTES bytes; one slot is reserved so
 *     head == tail means empty, i.e. CDC_TX_RING_BYTES - 1 usable bytes;
 *   - put() appends and returns 0 when full - the newest byte is dropped,
 *     never an older one, because the host may still drain the backlog;
 *   - pop() removes in order; clear() discards the backlog (used by the
 *     no-reader guard when a host goes away);
 *   - producers and consumers run on different harts.  They must hold their
 *     port's lock (the drivers do); the fence keeps the byte store ordered
 *     before the index publish for the compiler, and on ARM emits the dmb
 *     the original code had.
 *
 * The two indices are free-running modulo the capacity.  uint16_t is enough
 * (capacity is a power of two below 32 KiB) and keeps the struct, and the
 * loads/stores, 16-bit on Cortex-M0+ and Hazard3.
 */
#ifndef TINYOS_DRIVERS_USB_CDC_TX_RING_H
#define TINYOS_DRIVERS_USB_CDC_TX_RING_H

#include <stdint.h>

#define CDC_TX_RING_BYTES  1024u
#define CDC_TX_RING_USABLE (CDC_TX_RING_BYTES - 1u)

struct cdc_tx_ring {
    volatile uint8_t  buf[CDC_TX_RING_BYTES];
    volatile uint16_t head;     /* producer writes                      */
    volatile uint16_t tail;     /* consumer writes                      */
};

#if defined(__arm__)
#define cdc_tx_ring_fence() __asm__ volatile("dmb" ::: "memory")
#else
/* RV32 (in-order, no weak stores) and the host only need the compiler
 * barrier; keeping it here means the drivers do not grow an #if. */
#define cdc_tx_ring_fence() __asm__ volatile("" ::: "memory")
#endif

static inline void cdc_tx_ring_init(struct cdc_tx_ring *r)
{
    r->head = 0;
    r->tail = 0;
}

static inline unsigned cdc_tx_ring_count(const struct cdc_tx_ring *r)
{
    return (unsigned)((r->head + CDC_TX_RING_BYTES - r->tail) %
                      CDC_TX_RING_BYTES);
}

static inline unsigned cdc_tx_ring_room(const struct cdc_tx_ring *r)
{
    return (unsigned)(CDC_TX_RING_USABLE - cdc_tx_ring_count(r));
}

/* 1 = stored, 0 = full.  Caller holds the producer-side lock. */
static inline int cdc_tx_ring_put(struct cdc_tx_ring *r, uint8_t c)
{
    uint16_t h = r->head;
    uint16_t n = (uint16_t)((h + 1u) % CDC_TX_RING_BYTES);

    if (n == r->tail)
        return 0;
    r->buf[h] = c;
    cdc_tx_ring_fence();            /* the byte before the new head */
    r->head = n;
    return 1;
}

/* 1 = one byte returned in *c, 0 = empty.  Caller holds the consumer lock. */
static inline int cdc_tx_ring_pop(struct cdc_tx_ring *r, uint8_t *c)
{
    uint16_t t = r->tail;

    if (t == r->head)
        return 0;
    *c = r->buf[t];
    r->tail = (uint16_t)((t + 1u) % CDC_TX_RING_BYTES);
    return 1;
}

/* Drop the backlog, keep the indices consistent (used when no host reads). */
static inline void cdc_tx_ring_clear(struct cdc_tx_ring *r)
{
    r->tail = r->head;
}

#endif /* TINYOS_DRIVERS_USB_CDC_TX_RING_H */
