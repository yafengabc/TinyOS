/* Host harness for drivers/usb/cdc_tx_ring.h.
 *
 * The three RP2 CDC ports share this ring now.  The cases are the ones the
 * drivers rely on: the reserved slot, drop-newest-when-full, order across the
 * wrap, clear() after a host goes away, and a long put/pop interleave checked
 * against a model queue.
 */
#include <stdio.h>

#include "cdc_tx_ring.h"
#include "cdc_rx_ring.h"

static int failures;

static void want(const char *what, long got, long expect)
{
    if (got != expect) {
        printf("FAIL %s: got %ld want %ld\n", what, got, expect);
        failures++;
    }
}

static void want_byte(const char *what, int got, int expect)
{
    want(what, (long)got, (long)expect);
}

/* The model queue the random phase compares against. */
static uint8_t model[CDC_TX_RING_USABLE];
static unsigned model_head, model_tail;

static unsigned model_count(void)
{
    return model_head - model_tail;
}

static int model_put(uint8_t c)
{
    if (model_count() == CDC_TX_RING_USABLE)
        return 0;
    model[model_head++ % CDC_TX_RING_USABLE] = c;
    return 1;
}

static int model_pop(uint8_t *c)
{
    if (model_head == model_tail)
        return 0;
    *c = model[model_tail++ % CDC_TX_RING_USABLE];
    return 1;
}

int main(void)
{
    struct cdc_tx_ring r;
    uint8_t c;
    unsigned i;

    cdc_tx_ring_init(&r);
    want("init room", (long)cdc_tx_ring_room(&r), (long)CDC_TX_RING_USABLE);
    want("init count", (long)cdc_tx_ring_count(&r), 0);
    want_byte("pop empty", cdc_tx_ring_pop(&r, &c), 0);

    /* Fill to the reserved slot. */
    for (i = 0; i < CDC_TX_RING_USABLE; i++)
        want_byte("put fills", cdc_tx_ring_put(&r, (uint8_t)(i * 7u + 3u)), 1);
    want("full room", (long)cdc_tx_ring_room(&r), 0);
    want("full count", (long)cdc_tx_ring_count(&r),
         (long)CDC_TX_RING_USABLE);
    for (i = 0; i < 8; i++)
        want_byte("put drops when full", cdc_tx_ring_put(&r, 0xa5), 0);
    want("count unchanged after drops", (long)cdc_tx_ring_count(&r),
         (long)CDC_TX_RING_USABLE);

    /* Drop-newest means the oldest bytes survive in order. */
    for (i = 0; i < CDC_TX_RING_USABLE; i++) {
        want_byte("pop full", cdc_tx_ring_pop(&r, &c), 1);
        want_byte("pop order", c, (uint8_t)(i * 7u + 3u));
    }
    want_byte("empty after drain", cdc_tx_ring_pop(&r, &c), 0);

    /* Wrap the indices: fill most of the way, drain part, fill again so the
     * producer crosses the 1024 boundary while the tail is behind it. */
    for (i = 0; i < CDC_TX_RING_USABLE - 20; i++)
        cdc_tx_ring_put(&r, (uint8_t)i);
    for (i = 0; i < 600; i++)
        cdc_tx_ring_pop(&r, &c);
    for (i = 0; i < 500; i++)
        want_byte("put after wrap", cdc_tx_ring_put(&r, (uint8_t)(i ^ 0x5a)), 1);
    for (i = 600; i < CDC_TX_RING_USABLE - 20; i++) {
        want_byte("pop after wrap", cdc_tx_ring_pop(&r, &c), 1);
        want_byte("pop after wrap value", c, (uint8_t)i);
    }
    for (i = 0; i < 500; i++) {
        want_byte("pop wrapped value", cdc_tx_ring_pop(&r, &c), 1);
        want_byte("pop wrapped order", c, (uint8_t)(i ^ 0x5a));
    }
    want_byte("empty after wrap", cdc_tx_ring_pop(&r, &c), 0);

    /* clear() keeps the indices consistent: room comes back, nothing pops. */
    for (i = 0; i < 100; i++)
        cdc_tx_ring_put(&r, (uint8_t)i);
    cdc_tx_ring_clear(&r);
    want("clear room", (long)cdc_tx_ring_room(&r), (long)CDC_TX_RING_USABLE);
    want_byte("clear pops nothing", cdc_tx_ring_pop(&r, &c), 0);
    want_byte("put after clear", cdc_tx_ring_put(&r, 0x42), 1);

    /* Deterministic interleave against the model queue. */
    cdc_tx_ring_init(&r);
    model_head = model_tail = 0;
    {
        uint32_t x = 0x12345678u;
        unsigned n;

        for (n = 0; n < 20000; n++) {
            x = x * 1103515245u + 12345u;
            if ((x >> 16) % 100u < 70u) {
                uint8_t v = (uint8_t)(x >> 8);
                int a = cdc_tx_ring_put(&r, v);
                int b = model_put(v);

                if (a != b) {
                    printf("FAIL put return at %u: ring %d model %d\n", n, a, b);
                    failures++;
                }
            } else {
                uint8_t ra = 0, rb = 0;
                int a = cdc_tx_ring_pop(&r, &ra);
                int b = model_pop(&rb);

                if (a != b) {
                    printf("FAIL pop return at %u: ring %d model %d\n", n, a, b);
                    failures++;
                } else if (a && ra != rb) {
                    printf("FAIL pop value at %u: ring %02x model %02x\n",
                           n, ra, rb);
                    failures++;
                }
            }
            if (cdc_tx_ring_count(&r) != model_count()) {
                printf("FAIL count at %u: ring %u model %u\n", n,
                       cdc_tx_ring_count(&r), model_count());
                failures++;
                break;
            }
        }
    }

    /* ---- RX queue: full leaves the byte in TinyUSB, order across wrap ---- */
    {
        struct cdc_rx_ring rx;
        uint8_t rbuf[CDC_RX_RING_USABLE];
        unsigned rh = 0, rt = 0;

        cdc_rx_ring_init(&rx);
        want("rx init room", (long)cdc_rx_ring_room(&rx),
             (long)CDC_RX_RING_USABLE);
        want_byte("rx pop empty", cdc_rx_ring_pop(&rx, &c), 0);

        for (i = 0; i < CDC_RX_RING_USABLE; i++) {
            want_byte("rx put fills", cdc_rx_ring_put(&rx, (uint8_t)(i * 3u)), 1);
            rbuf[rh++ % CDC_RX_RING_USABLE] = (uint8_t)(i * 3u);
        }
        want("rx full room", (long)cdc_rx_ring_room(&rx), 0);
        want_byte("rx put full refuses", cdc_rx_ring_put(&rx, 0xff), 0);

        for (i = 0; i < 100; i++) {
            want_byte("rx pop full", cdc_rx_ring_pop(&rx, &c), 1);
            want_byte("rx pop order", c, rbuf[rt++ % CDC_RX_RING_USABLE]);
        }
        for (i = 0; i < 100; i++) {
            want_byte("rx put wrap", cdc_rx_ring_put(&rx, (uint8_t)(i ^ 0x3c)), 1);
            rbuf[rh++ % CDC_RX_RING_USABLE] = (uint8_t)(i ^ 0x3c);
        }
        while (rh != rt) {
            want_byte("rx pop wrap", cdc_rx_ring_pop(&rx, &c), 1);
            want_byte("rx pop wrap order", c, rbuf[rt++ % CDC_RX_RING_USABLE]);
        }
        want_byte("rx empty after wrap", cdc_rx_ring_pop(&rx, &c), 0);
    }

    if (failures)
        return 1;
    printf("cdc_ring ok\n");
    return 0;
}
