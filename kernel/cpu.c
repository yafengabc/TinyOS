#include "cpu.h"
#include "platform.h"
#include "process.h"
#include "console.h"

/* Per-CPU state, secondary CPU bring-up, and the two lock primitives.  See
 * cpu.h for why there is so little of it. */

cpu_t cpus[TOS_MAX_CPUS];
volatile int cpu_count = 1;

/* Magic the secondary CPUs spin on in start.S.  It lives in .bss, which the
 * boot CPU clears before anything else, and is written only once the
 * scheduler and the timer exist - so a secondary that reads the magic
 * really can touch kernel memory.  A plain flag would race with the .bss
 * clear itself. */
volatile uint32_t cpu_release = 0;
#define CPU_RELEASE_MAGIC 0x534D5031u        /* "SMP1" */

int cpu_id(void)
{
    return plat_cpu_id();
}

cpu_t *cpu_self(void)
{
    return &cpus[plat_cpu_id()];
}

/* Uniprocessors have nothing to arm: plat_timer_init() already programmed
 * the one timer there is.  A board that grows a second hart overrides this
 * (qemu-virt does), which is the same weak-default pattern the GPIO and ADC
 * layers use - the kernel never has to know which boards are SMP. */
__attribute__((weak)) void plat_timer_start_cpu(void)
{
}

/* How a secondary CPU is brought out of reset.  Two models exist here:
 *
 *   - the secondaries are already running and wait for `cpu_release`
 *     (qemu-virt: every hart starts at the reset vector and start.S parks
 *     the ones that are not hart 0).  Those boards do not override this.
 *   - the secondary sits in a boot-ROM wait loop and has to be kicked, with
 *     a stack and an entry point (RP2350: the SIO FIFO launch).  Those
 *     boards implement it and return 1 on success.
 *
 * Returning 0 is not an error - it means "this board starts its own". */
__attribute__((weak)) int plat_start_cpu(int id)
{
    (void)id;
    return 0;
}

/* Poke a CPU that may be sitting in its idle wait.  On ARM that is `sev`
 * (the counterpart of the `wfi` in plat_cpu_idle); a port whose idle is a
 * real instruction with its own wake-up (rv32's wfi, woken by the timer)
 * needs nothing here, and the weak default keeps every board building. */
__attribute__((weak)) void plat_wake_cpu(void)
{
}

/* A polled idle loop is about to look for work again.  The default is to
 * look again immediately, which is what a hart with a `wfi` idle wants.  A
 * board whose idle is a poll (no sleep: the ESP32-P4 can lose the wake-up)
 * needs a pause instead: re-reading the shared run queue in a tight loop is
 * exactly the "one hart keeps touching the same cacheable line" pattern that
 * the P4's L1 D-cache arbiter is documented to livelock on (IDFGH-18624),
 * and the boot after a flash write is when it shows.  Measured on the P4 SMP
 * image: exec of /bin/sh wedged or faulted with a wild kernel stack while
 * the other hart re-scanned the table every few instructions. */
__attribute__((weak)) void plat_idle_backoff(void)
{
}

/* CPU description hooks.  A board that knows its core clock and model
 * overrides these; the architecture ports override the ISA string.  The
 * weak defaults keep /proc/cpuinfo usable (and every target building)
 * before a board has filled them in. */
__attribute__((weak)) uint32_t plat_cpu_hz(void)
{
    return 0;
}

__attribute__((weak)) const char *plat_cpu_model(void)
{
    return "unknown";
}

__attribute__((weak)) const char *plat_cpu_isa(void)
{
    return "unknown";
}

void cpu_init(void)
{
    int n = (int)PLAT_MAX_CPUS;

    if (n < 1)
        n = 1;
    if (n > (int)(TOS_MAX_CPUS))
        n = (int)(TOS_MAX_CPUS);

    /* The linker reserved the stack pool; KSTACK_BYTES divides it.  A
     * mismatch does not fail to link - it puts the overflow guard word
     * somewhere else entirely (see cpu.h) - so it has to be caught here,
     * where the message still makes sense. */
    if (KSTACK_POOL_BYTES != KSTACK_BYTES * (uint32_t)n)
        panic("kernel stack pool is %u bytes, expected %u (%u per CPU)",
              (unsigned)KSTACK_POOL_BYTES, (unsigned)(KSTACK_BYTES * n),
              (unsigned)KSTACK_BYTES);

    for (int i = 0; i < n; i++) {
        cpus[i].id = i;
        cpus[i].online = 0;
        cpus[i].cur = 0;
        cpus[i].quantum = 0;
        cpus[i].need_resched = 0;
        cpus[i].rr = 0;
    }
    cpus[0].online = 1;
#if defined(__riscv)
    /* start.S finds this hart's ktask flag through mscratch; the boot CPU
     * needs it before interrupts are enabled. */
    process_ktask_trap_init();
#endif
    __sync_synchronize();
    cpu_count = 1;
    __sync_synchronize();

    if (n > 1) {
        /* Everything the secondaries need exists from here on: the process
         * table (process_init ran), the timer (plat_timer_init ran) and the
         * console.  Release them and give them a moment to appear.
         *
         * The magic is for the ports whose secondaries are already spinning
         * on it (rv32/qemu-virt).  A board whose cores have to be launched
         * gets the kick loop below as well; plat_start_cpu() is a no-op
         * there and returns 0. */
        __sync_synchronize();
        cpu_release = CPU_RELEASE_MAGIC;
        __sync_synchronize();

        for (int i = 1; i < n; i++)
            (void)plat_start_cpu(i);

        /* Give the secondaries 100 ms to appear.  The old spin bound was
         * written for a 125 MHz part and scales to ~51M iterations at
         * 320 MHz (2.6 s measured on the P4).  The timer is already running
         * here (plat_timer_init ran), so wait on ticks instead. */
        uint64_t deadline = plat_ticks() + (uint64_t)plat_tick_hz() / 10u;

        while (cpu_count != n && plat_ticks() < deadline)
            ;
        __sync_synchronize();
#if TOS_BOOT_TRACE
        kprintf("[smp] %d of %d CPU(s) online\n", cpu_count, n);
#endif
    }
}

/* Most ports have nothing per-core to set up beyond the timer.  ARM is the
 * exception: the exception priorities and the fault-enable bits are in that
 * core's own SCB, so a secondary core that skips them reports its first MPU
 * violation as a HardFault and runs its fault handler at priority 0. */
__attribute__((weak)) void plat_cpu_secondary_init(void)
{
}

/* Called on a secondary CPU, from start.S, with its own kernel stack and
 * trap vector already installed.  There is no kmain here: the kernel is up,
 * the only thing missing is somebody to run tasks. */
void cpu_secondary_main(void)
{
    int id = plat_cpu_id();
    cpu_t *me;

    if (id < 0 || id >= (int)(TOS_MAX_CPUS))
        plat_panic_halt();          /* no such hart: nothing sane to do */
    me = &cpus[id];

    me->id = id;
    me->cur = 0;
    me->quantum = 0;
    me->online = 1;
#if defined(__riscv)
    /* mscratch is per hart and this one starts at zero. */
    process_ktask_trap_init();
#endif
    /* One writer, but readers on the boot CPU poll it and spin_lock()/
     * spin_unlock() use it as the SMP/UP gate.  A full barrier before and
     * after the increment makes the per-CPU slot writes visible before the
     * boot CPU starts scheduling on that core. */
    __sync_synchronize();
    cpu_count++;
    __sync_synchronize();

    /* This CPU needs its own timer: mtimecmp is per hart, so the one the
     * boot CPU armed says nothing about us. */
    plat_cpu_secondary_init();
    plat_timer_start_cpu();

    plat_irq_enable();

    /* Deliberately no kprintf() from this hart: the console session (its
     * line buffer, echo queue and tty state) belongs to the boot CPU, and a
     * diagnostic line from here would run that single-threaded state on the
     * wrong core.  "This hart is up" is already visible as
     * `[smp] N of N CPU(s) online`, printed by the boot CPU after the
     * count-in. */

    for (;;) {
        struct thread *p = cpu_take_task();

        if (p) {
            /* First task on this CPU: drop straight into user mode.  From
             * here on every entry is a trap, exactly like the boot CPU. */
            plat_enter_user(process_saved_frame(p));
        }
        plat_irq_enable();
        plat_cpu_idle();
    }
}

/* ---- locks ----------------------------------------------------------- */

#if TOS_DIAG
/* The crash record itself - see kernel/diag.h for what each field answers.
 * .noinit, so a watchdog reset leaves the evidence for the next boot. */
TOS_NOINIT volatile uint32_t g_spin_wait[2];       /* spin_lock retries per core */
TOS_NOINIT volatile uint32_t g_cpu_idle[2];        /* times each core went idle */
TOS_NOINIT volatile uint32_t g_spin_lock_addr[2];  /* lock the core is waiting on */
TOS_NOINIT volatile uint32_t g_spin_caller[2];     /* who called spin_lock() */
TOS_NOINIT volatile uint32_t g_spin_count[2];      /* retries in the current wait */
TOS_NOINIT volatile uint32_t g_idle_site;          /* step inside sched_idle */
TOS_NOINIT volatile uint32_t g_usb_site[2];        /* step inside the CDC driver */
TOS_NOINIT volatile uint32_t g_tick_ctr[2];        /* ticks taken per core */
TOS_NOINIT volatile uint32_t g_mask_in[2];         /* inside a masked section */
TOS_NOINIT volatile uint32_t g_spin_in[2];         /* spinning for a kernel lock */
TOS_NOINIT volatile uint32_t g_park_in[2];         /* parked for a flash write */

__attribute__((weak)) void plat_diag_poll(void)
{
}
#endif

/* Weak default: a port that has no flash parking (or a single-core build)
 * simply never parks.  The board's real implementation overrides it. */
__attribute__((weak)) void plat_flash_park_poll(void)
{
}

/* Weak C3/A-4 seams.  RP2350/2040 override begin/end with their existing
 * park handshake; cache maintenance is a no-op until a board needs it. */
__attribute__((weak)) int plat_flash_exclusive_begin(void)
{
    return 0;
}

__attribute__((weak)) void plat_flash_exclusive_end(void)
{
}

__attribute__((weak)) void plat_icache_sync(void)
{
}

__attribute__((weak)) void plat_dcache_clean(const void *addr, unsigned len)
{
    (void)addr;
    (void)len;
}

__attribute__((weak)) void plat_dcache_invalidate(const void *addr, unsigned len)
{
    (void)addr;
    (void)len;
}

/* Weak defaults for a port that has no atomic instruction of its own.  Every
 * board here is a uniprocessor except the qemu-virt SMP build, so "do
 * nothing" is the correct implementation for them - arch/rv32/platform.c
 * overrides both with `amoswap.w.aqrl` when the build is multiprocessor.  It
 * has to be weak rather than absent so that ARMv6-M (no LDREX/STREX) and
 * i386 (no LOCK prefix in this toolchain path) still link. */
__attribute__((weak)) void plat_spin_acquire(volatile int *v)
{
    (void)v;
}

__attribute__((weak)) void plat_spin_release(volatile int *v)
{
    (void)v;
}

uint32_t plat_spin_lock_irqsave(spin_t *s)
{
    uint32_t state = plat_irq_save();

    spin_lock(s);
    return state;
}

void plat_spin_unlock_irqrestore(spin_t *s, uint32_t state)
{
    spin_unlock(s);
    plat_irq_restore(state);
}

/* On a uniprocessor the lock is a no-op in the compiler, not just in the
 * hardware: the kernel is never preempted inside a kernel call (a tick that
 * lands there returns without rescheduling), so there is nothing to exclude.
 * Keeping the test here rather than in each port means a single-hart build
 * of an SMP-capable port still assembles - and, more importantly, that a
 * board which cannot do atomics does not have to fake them. */
__attribute__((weak)) int plat_spin_try_acquire(volatile int *v)
{
    (void)v;
    return 1;              /* one CPU: the lock is never contended */
}

void spin_lock(spin_t *s)
{
    uint32_t spins = 0;

    if (cpu_count <= 1)
        return;

    for (;;) {
        if (plat_spin_try_acquire(&s->v)) {
#if TOS_DIAG
            g_spin_in[plat_cpu_id() & 1u] = 0;
#endif
            return;
        }

#if TOS_DIAG
        {
            uint32_t id = plat_cpu_id() & 1u;

            g_spin_in[id] = 1;
            g_spin_wait[id]++;
            g_spin_lock_addr[id] = (uint32_t)(uintptr_t)&s->v;
            g_spin_caller[id] =
                (uint32_t)(uintptr_t)__builtin_return_address(0);
            g_spin_count[id] = spins;
        }
        plat_diag_poll();
#endif
        /* A flash park may be pending.  The core that asked for it is inside
         * a ROM flash call and needs every other core off XIP; a core that is
         * spinning here for a lock cannot answer that request, because it
         * never reaches a tick or an idle poll.  The two then deadlock against
         * each other: the writer holds the lock we are waiting for and waits
         * for us to park, we hold nothing and wait for the writer to finish.
         * That is the "[spin] cpu 0 stuck on lock" freeze seen on atk-dnr2350am-smp.
         * Park first, then try the lock again - we are holding nothing, so
         * there is nothing to release first. */
        plat_flash_park_poll();

        if (++spins == 40000000u) {
            kprintf("\n[spin] cpu %u stuck on lock %p\n",
                    plat_cpu_id(), (void *)&s->v);
            panic("spin lock");
        }
    }
}

void spin_unlock(spin_t *s)
{
    if (cpu_count > 1)
        plat_spin_release(&s->v);
}

int spin_trylock(spin_t *s)
{
    if (cpu_count <= 1)
        return 1;
    return plat_spin_try_acquire(&s->v);
}
