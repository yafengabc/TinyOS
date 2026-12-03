/* Host harness for kernel/uart_rx_ring.h.
 *
 * The three RP2 UART ports share this ring now.  These cases are the ones the
 * console drivers rely on: empty pop, order across the wrap, drop-newest when
 * full (with a count), and a long push/pop interleave checked against a model
 * queue.
 */
#include <stdio.h>

#include "uart_rx_ring.h"

static int failures;

static void want(const char *what, long got, long expect)
{
    if (got != expect) {
        printf("FAIL %s: got %ld want %ld\n", what, got, expect);
        failures++;
    }
}

/* Model queue: same capacity and drop-newest rule. */
static uint8_t model[UART_RX_RING_BYTES];
static unsigned model_head, model_tail;
static unsigned model_drops;

static unsigned model_count(void)
{
    return model_head - model_tail;
}

static void model_push(uint8_t c)
{
    if (model_count() == UART_RX_RING_BYTES) {
        model_drops++;
        return;
    }
    model[model_head & (UART_RX_RING_BYTES - 1u)] = c;
    model_head++;
}

static int model_pop(void)
{
    if (model_tail == model_head)
        return -1;
    return (int)model[model_tail++ & (UART_RX_RING_BYTES - 1u)];
}

int main(void)
{
    struct uart_rx_ring r;

    uart_rx_ring_init(&r);
    want("empty count", (long)uart_rx_ring_count(&r), 0);
    want("empty pop", uart_rx_ring_pop(&r), -1);
    want("empty drops", (long)r.drops, 0);

    want("push 1", uart_rx_ring_push(&r, 'A'), 1);
    want("push 2", uart_rx_ring_push(&r, 'B'), 1);
    want("count 2", (long)uart_rx_ring_count(&r), 2);
    want("pop A", uart_rx_ring_pop(&r), 'A');
    want("pop B", uart_rx_ring_pop(&r), 'B');
    want("pop empty", uart_rx_ring_pop(&r), -1);

    /* Fill exactly, then overflow: the newest bytes are the ones dropped. */
    for (unsigned i = 0; i < UART_RX_RING_BYTES; i++)
        want("fill", uart_rx_ring_push(&r, (uint8_t)i), 1);
    want("full count", (long)uart_rx_ring_count(&r), (long)UART_RX_RING_BYTES);
    for (unsigned i = 0; i < 3; i++)
        want("overflow", uart_rx_ring_push(&r, 0xEE), 0);
    want("overflow drops", (long)r.drops, 3);
    for (unsigned i = 0; i < UART_RX_RING_BYTES; i++)
        want("order", uart_rx_ring_pop(&r), (long)i);
    want("drained", (long)uart_rx_ring_count(&r), 0);

    /* Long interleave against the model, so the 16-bit index wrap is
     * exercised (more than 256 pushes and pops). */
    uart_rx_ring_init(&r);
    model_head = model_tail = model_drops = 0;
    unsigned x = 0x12345678u;
    for (unsigned step = 0; step < 20000; step++) {
        x = x * 1103515245u + 12345u;
        unsigned op = (x >> 16) & 3u;
        if (op == 0) {
            uint8_t c = (uint8_t)(x >> 8);
            int got = uart_rx_ring_push(&r, c);
            int before = (model_count() == UART_RX_RING_BYTES);
            model_push(c);
            want("model push", got, before ? 0 : 1);
        } else {
            int got = uart_rx_ring_pop(&r);
            want("model pop", got, model_pop());
        }
        want("model count", (long)uart_rx_ring_count(&r), (long)model_count());
        want("model drops", (long)r.drops, (long)model_drops);
    }

    if (failures) {
        printf("uart_rx_ring %d failure(s)\n", failures);
        return 1;
    }
    printf("uart_rx_ring ok\n");
    return 0;
}
