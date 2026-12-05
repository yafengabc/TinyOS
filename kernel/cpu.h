#ifndef TINYOS_CPU_H
#define TINYOS_CPU_H

#include "types.h"
#include "diag.h"

/* Per-CPU state and the locks that make sharing it safe.
 *
 * The kernel was written for one CPU: `current`, the round-robin cursor and
 * the "slice is over" flag were file-static variables in process.c.  On an
 * SMP build those become per-CPU, because two cores running two different
 * tasks each need their own answer to "who am I running".
 *
 * What stays shared is the process table itself: there is one run queue, and
 * both cores take tasks from it.  That is the part that needs a lock, and it
 * is the only part: memory protection, the trap frame and the kernel stack
 * are already per-CPU by construction.
 *
 * The lock collapses to nothing on a uniprocessor, which is why the single
 * core boards pay no price for any of this. */

struct thread;

/* Bytes of kernel stack per CPU.  arch/{arm,rv32}/start.S reserve
 * `KSTACK_BYTES * TOS_MAX_CPUS` in .bss and arch/x86/entry.S reserves the
 * same constant; process.c uses it for the overflow guard.
 *
 * The reservation, this constant and the guard offset are three places that
 * must agree by construction.  When they do not, the guard word lands inside
 * the process table instead (i386 once reserved 16 KiB while this said
 * 32 KiB, and `ps` showed a phantom task whose state was 0x5354414B).
 * cpu_init() therefore compares the linked pool against
 * `KSTACK_BYTES * min(PLAT_MAX_CPUS, TOS_MAX_CPUS)` and panics on a
 * mismatch.
 *
 * Default is 16 KiB for ARM and RISC-V, 32 KiB for i386 (entry.S).  The
 * small boards override it in the target file (`kstack = 8k`): RP2040,
 * RP2350 and the non-WiFi C3 all ship 8 KiB, because measured high-water
 * marks are 1.7 KiB (C3) and 2.2/2.1 KiB (Pico 2 SMP), and the RP2350 has
 * only 128 KiB of kernel RAM.  The deep user recursion (`py`) runs on the
 * user stack, not this one.  WiFi images keep 16 KiB: the blob's call depth
 * is unmeasured. */
#ifndef TOS_KSTACK_BYTES
#if defined(__arm__) || defined(__thumb__) || defined(__riscv)
#define TOS_KSTACK_BYTES 16384
#else
#define TOS_KSTACK_BYTES 32768
#endif
#endif

#define KSTACK_BYTES ((uint32_t)TOS_KSTACK_BYTES)

/* Where CPU `id`'s kernel stack sits.  The linker lays the blocks out back
 * to back with hart 0's at the top, so this is arithmetic rather than a
 * per-CPU table: a value that has to be initialised is a value that can be
 * read before it is. */
extern uint8_t __kernel_stack[];
extern uint8_t __kernel_stack_top[];
#define CPU_KSTACK_TOP(id) ((uint32_t)__kernel_stack_top - (uint32_t)(id) * KSTACK_BYTES)
#define CPU_KSTACK_LOW(id) (CPU_KSTACK_TOP(id) - KSTACK_BYTES)

/* What the linker actually reserved, for cpu_init()'s boot-time check. */
#define KSTACK_POOL_BYTES ((uint32_t)__kernel_stack_top - (uint32_t)__kernel_stack)

/* Maximum CPU count any table may assume.  A `const uint32_t` cannot size an
 * array, so this is a macro.  It bounds process.c's ktask_cpu[] and
 * ktask_entry_sp[] and arch/arm's irq_ready[]; cpus[] itself is sized by
 * TOS_MAX_CPUS.  No board here has more than two cores, so eight is
 * headroom, not a requirement - every slot costs real .bss. */
#define MAX_CPUS 8

/* How many CPUs this image was built for.  start.S uses the same macro with
 * the same default; the build passes -DTOS_MAX_CPUS only for a
 * multiprocessor image.  plat/irq.h has the same fallback for the `#if`
 * users; keep the two in step.  The CPU table is sized by this, not by
 * MAX_CPUS: a uniprocessor used to carry seven unused 52-byte slots. */
#ifndef TOS_MAX_CPUS
#define TOS_MAX_CPUS 1
#endif

typedef struct cpu {
    int      id;
    int      online;
    /* The task this CPU is running.  Named `cur` rather than `current`
     * because process.c reaches the same field through a macro called
     * `current`, and `cpus[i].current` would then expand twice. */
    struct thread *cur;
    int      quantum;          /* ticks left in this CPU's slice   */
    volatile int need_resched; /* get off this task at the next exit */
    int      rr;               /* round-robin cursor for this CPU  */

    /* The window shape this CPU has programmed into its protection unit.
     * Applying a window is idempotent, and a switch between two threads of
     * one process changes none of these six inputs, so comparing them is
     * enough to skip the MPU/PMP write.  Comparing the inputs themselves -
     * rather than a "programmed process" pointer plus a generation - also
     * makes a reused table slot harmless: equal values mean equal regions,
     * and anything else programs again.  Per CPU because the MPU, PMP and
     * page tables are per CPU, and threads of one process may run on two. */
    struct {
        uint32_t win_base, win_size, wx_start, brk, stack_top, stack_size;
    } prot;
    int      prot_valid;       /* prot holds something this CPU programmed */
} cpu_t;

extern cpu_t cpus[TOS_MAX_CPUS];
extern volatile int cpu_count;

/* Which CPU is asking, and its state. */
int  cpu_id(void);
cpu_t *cpu_self(void);

/* Bring-up: called once on the boot CPU after the process table exists,
 * then starts every other CPU. */
void cpu_init(void);

/* Entry point for a secondary CPU, from start.S.  Never returns. */
void cpu_secondary_main(void) __attribute__((noreturn));

/* Take the first runnable task for this CPU, mark it running and return it;
 * NULL when nothing is ready.  Used by a secondary CPU that has no trap
 * frame yet - it starts a task by entering user mode directly. */
struct thread *cpu_take_task(void);

/* ---- locks ----------------------------------------------------------- */

/* A spin lock.  On a uniprocessor both calls compile to nothing: the kernel
 * cannot be switched away from inside a syscall (a tick that lands there
 * returns without rescheduling), so there is nothing to exclude. */
typedef struct {
    volatile int v;
} spin_t;

#define SPIN_INIT { 0 }

void spin_lock(spin_t *s);
void spin_unlock(spin_t *s);

/* Take the lock only if it is free right now; returns 0 when somebody else
 * holds it.  For output paths: a console that drops a line under contention
 * can never wedge a core, while one that spins can (and did - the board hung
 * solid with interrupts off inside a print). */
int  spin_trylock(spin_t *s);

/* The arch/board primitives behind the two calls above.  A port with more
 * than one CPU must provide real atomics here (RV32A amoswap, ARM LDREX/STREX,
 * or the RP2040's SIO spinlock block). */
void plat_spin_acquire(volatile int *v);
void plat_spin_release(volatile int *v);

/* Take a spin lock with interrupts masked, as one step.
 *
 * The two halves must not be written separately: masking after acquiring
 * leaves a window in which a tick can re-enter the same lock on this CPU and
 * spin to the limit (OPEN-ITEMS 23.3).  The return value goes back to the
 * matching unlock, so an interrupt state that was already masked on entry
 * stays masked on exit. */
uint32_t plat_spin_lock_irqsave(spin_t *s);
void     plat_spin_unlock_irqrestore(spin_t *s, uint32_t state);

/* Called from a core's idle loop and timer tick so that another core can park
 * it out of XIP for a ROM flash operation (XIP is in direct mode then, and an
 * instruction fetch from it is a bus fault).  Weak no-op by default; boards
 * with flash programming override it. */
void plat_flash_park_poll(void);

/* Wake a CPU that is parked in plat_cpu_idle().  Weak no-op by default; a
 * port whose idle is wfi and whose wake-up is sev (ARM) overrides it. */
void plat_wake_cpu(void);

#endif
