/* swcost - what a context switch costs, in nanoseconds.
 *
 * Measures two baselines a thread design has to be compared against:
 *
 *   getpid   a syscall that does not schedule (trap in, trap out)
 *   yield    the full scheduler path: trap, sched_switch, frame restore
 *            (with one runnable task the scheduler switches to itself)
 *
 * Run two copies with `swcost & swcost` for a real cross-task switch: both
 * tasks yield, so every iteration really does switch away and back.
 *
 * The numbers are wall clock from clock_ns(), divided by iterations; they
 * include the loop and the console-free printf path, so treat them as an
 * upper bound on the switch itself.
 */

#include "lib.h"

#define N 20000

int main(int argc, char *argv[])
{
    uint64_t t0, t1;
    volatile int pid = 0;
    unsigned n = N;

    /* A slow target (QEMU rv32 is ~2000x slower than the board) needs a
     * smaller loop: `swcost 200`. */
    if (argc > 1 && atoi(argv[1]) > 0)
        n = (unsigned)atoi(argv[1]);

    t0 = clock_ns();
    for (unsigned i = 0; i < n; i++)
        pid = getpid();
    t1 = clock_ns();
    printf("swcost: getpid  %u ns/op (%d)\n", (unsigned)((uint32_t)(t1 - t0) / n), pid);

    t0 = clock_ns();
    for (unsigned i = 0; i < n; i++)
        yield();
    t1 = clock_ns();
    printf("swcost: yield   %u ns/op\n", (unsigned)((uint32_t)(t1 - t0) / n));

    puts("swcost: run two copies ('swcost & swcost') for a real cross-task switch\n");
    return 0;
}
