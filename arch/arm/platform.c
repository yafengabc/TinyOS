#include "platform.h"
#include "board.h"
#include "scs.h"
#include "regs.h"
#include "console.h"
#include "string.h"
#include "process.h"
#include "cpu.h"

#ifdef TOS_SYSCALL_TRACE
/* Implemented in kernel/syscall.c, only on a bring-up build. */
void sys_trace_note(uint32_t v);
#endif

/* Generic ARM (Cortex-M) platform layer, shared by every ARM board.
 *
 * What lives here is identical across boards: exception dispatch, user
 * mode via the Thread/PSP split, interrupt enable/disable, the panic halt.
 * What differs - console, timer, block device, shutdown - belongs to the
 * board and is reached through the hooks in board.h.
 *
 * There is no MMU and no MPU-backed virtual memory: all addresses are
 * physical and task windows come from the bump allocator in
 * kernel/process.c.  User tasks run in Thread mode on PSP and
 * *unprivileged* (CONTROL.nPRIV = 1), with the MPU letting them reach their
 * own window and nothing else.  The kernel runs in Handler mode on MSP,
 * where the MPU's PRIVDEFENA keeps the whole flat address space available.
 *
 * nPRIV is written in arm_resume, still inside the exception: the bit is
 * ignored in Handler mode, so handlers and any interrupt taken on the way
 * out stay privileged, and only the Thread context the exception return
 * installs is unprivileged.  (A PendSV switch is not needed for this; it
 * is what a deferred context switch would use.)
 */

/* ---- faults ----------------------------------------------------------- */

static int frame_is_user(const regs_t *f)
{
    /* v7-M EXC_RETURN: 0xFFFFFFF1 = Handler+MSP, 0xFFFFFFF9 = Thread+MSP,
     * 0xFFFFFFFD = Thread+PSP.  Bit 2 is SPSEL, so this is true exactly for
     * frames that interrupted a user task - the kernel's own Thread-mode
     * launch path (cpu_take_task -> arm_enter_user) runs on MSP and reads
     * as kernel, which is what keeps a tick landing there from consuming
     * need_resched (OPEN-ITEMS §22/§24.4).  (regs.h used to call bit 2
     * "Thread mode"; it is the stack select.) */
    return (f->exc_return & ARM_EXC_RET_S_BIT) != 0;
}

static const char *vec_name(uint32_t vec)
{
    switch (vec) {
    case 0:  return "exception";
    case 2:  return "NMI";
    case 3:  return "HardFault";
    case 4:  return "MemManage";
    case 5:  return "BusFault";
    case 6:  return "UsageFault";
    case 7:  return "SecureFault";
    case 11: return "SVCall";
    case 14: return "PendSV";
    case 15: return "SysTick";
    default: return "exception";
    }
}

/* Data address a MemManage/BusFault refers to, when the status register
 * says it is valid.  A fault on an instruction fetch leaves it empty.
 *
 * On the Cortex-M0+ (ARMv6-M) there is only HardFault: no CFSR, no
 * MMFAR/BFAR, and no configurable fault status at all, so there is nothing
 * to decode - the fault message just reports the PC. */
#ifndef TOS_ARM_M0P
static uint32_t fault_addr(const regs_t *f)
{
    uint32_t cfsr = mmio_read32(ARM_CFSR);

    if (f->vec == 4 && (cfsr & ARM_CFSR_MMARVALID))
        return mmio_read32(ARM_MMFAR);
    if (f->vec == 5 && (cfsr & ARM_CFSR_BFARVALID))
        return mmio_read32(ARM_BFAR);
    return 0;
}
#else
static uint32_t fault_addr(const regs_t *f)
{
    (void)f;
    return 0;
}
#endif

/* A user fault kills the task that caused it.  If that task had an SVCall
 * latched when the fault was taken - the core pends SVC when a
 * higher-priority exception is ahead of it at the svc boundary, which is
 * exactly what a tick landing on a stack that cannot take the tick's frame
 * produces - the pending call outlives the task.  Whatever frame this core
 * returns to would then run syscall_dispatch with *that* frame's r0 as the
 * call number: a task that has never run would hand its entry argument to
 * the dispatcher, and a task that was already running would do whatever its
 * live r0 happens to name.  There is no ICSR bit that clears a pending
 * SVCall, so run it here and let arm_svc drop it (its Handler-mode check):
 * SVCall is raised above this handler, and above the tick whose vector
 * number is higher, so a tie at the top priority still picks SVC, for just
 * long enough to be taken on the kernel stack instead of a task's frame. */
static void arm_drop_pending_svc(void)
{
    uint32_t shpr2 = mmio_read32(ARM_SHPR2);

    mmio_write32(ARM_SHPR2, shpr2 & 0x00FFFFFFu); /* SVCall priority 0 */
    __asm__ volatile("dsb" ::: "memory");
    __asm__ volatile("isb" ::: "memory");
    mmio_write32(ARM_SHPR2, shpr2);
    __asm__ volatile("dsb" ::: "memory");
    __asm__ volatile("isb" ::: "memory");
}

/* Keep a polled console controller serviced between report lines.  Only ever
 * called from fault_report_print(), i.e. deferred to a thread, never from the
 * fault handler itself: from the handler this was measured to leave the board
 * without a console on the first iteration. */
__attribute__((weak)) void plat_fault_pump(void)
{
}

/* Whether this board has a printer that runs outside the faulting exception.
 * The default is "no", so the report is printed right here, synchronously,
 * with the CDC mirror muted - exactly the behaviour every UART-only ARM board
 * had before the deferred path existed.  A board with a polled USB console
 * overrides this: printing from the exception leaves the controller
 * unserviced for the length of the dump, the host drops CONNECTED and the
 * report is the last thing that gets through.  The override must only return
 * 1 once a printer that actually runs (pump thread or tick/PendSV fallback)
 * exists, or the report is queued and never printed. */
__attribute__((weak)) int plat_fault_defer(void)
{
    return 0;
}

extern void process_fault_thread_idle(void);
extern volatile int g_fault_exit[2];

/* Scratch Thread-mode stack for the fault-idle continuation.  A fault that
 * finds nothing runnable must leave the exception: idling here would park the
 * core for good, because a HardFault cannot be preempted and the tick that
 * wakes the console pump would never run.  Thread mode on PSP keeps the
 * handler stack (MSP) separate, and the SVC yield re-enters Handler mode
 * where the stub resumes whatever the scheduler picks.
 *
 * Only the Thread side lives on this stack, which is why it is small.
 * arm_frame_priv() re-bases a PSP frame's kernel stack to CPU_KSTACK_TOP()
 * before arm_resume() installs MSP, so every handler taken from this loop
 * (SVC, SysTick, the nested sched_switch) runs on the core's normal kernel
 * stack - the same one a user task's traps use.  What is left here is the
 * loop itself: process_fault_thread_idle() and process_ktask_yield() have
 * 0-byte frames (-fstack-usage: mps2 -O2, M33 -Os, M0+ -O2) and the 32-byte
 * hardware frame is popped by the exception return that enters them.  This
 * used to be 4 KiB per core on the assumption that handlers ran here too;
 * 512 B leaves 16x margin for a future local variable.
 *
 * The first word is a canary: there is no guard below the stack, so an
 * overflow would silently walk into whatever .bss follows.  Zero means the
 * stack has never been used; anything else that is not the magic means the
 * previous run went past it, and says so instead of corrupting a neighbour. */
#define FAULT_IDLE_STACK_BYTES 512u
#define FAULT_IDLE_CANARY      0x1d1e57acu

static uint8_t g_fault_idle_stack[2][FAULT_IDLE_STACK_BYTES]
    __attribute__((aligned(8)));
static regs_t  g_fault_idle_frame[2];

/* Disable the MPU for the Thread-mode continuation and let the next task
 * switch reprogram it.  Defined by the protection variant below. */
void plat_fault_idle_unprotect(void);

regs_t *plat_fault_idle_frame(void)
{
    uint32_t id  = plat_cpu_id() & 1u;
    uint32_t top = (uint32_t)&g_fault_idle_stack[id][FAULT_IDLE_STACK_BYTES];
    uint32_t hw  = (top - ARM_HW_SIZE) & ~7u;
    regs_t  *f   = &g_fault_idle_frame[id];
    volatile uint32_t *canary = (volatile uint32_t *)&g_fault_idle_stack[id][0];
    uint32_t seen = *canary;

    if (seen != 0 && seen != FAULT_IDLE_CANARY)
        kprintf("[fault] idle stack overflow on cpu %u\n", (unsigned)id);
    *canary = FAULT_IDLE_CANARY;

    /* The exception return into this frame unstacks it through the MPU.  The
     * scratch stack lives in .bss, outside every task region; with the dead
     * task's map still active that unstack fails on M33 (MUNSTKERR, measured
     * with `prot null`).  Drop to the flat map; apply_protection() reprograms
     * and re-enables the MPU when a task is picked next. */
    plat_fault_idle_unprotect();

    memset(f, 0, sizeof(*f));
    memset((void *)(uintptr_t)hw, 0, ARM_HW_SIZE);
    ((uint32_t *)(uintptr_t)hw)[ARM_HW_PC / 4]   = ((uint32_t)process_fault_thread_idle) | 1u;
    ((uint32_t *)(uintptr_t)hw)[ARM_HW_XPSR / 4] = ARM_XPSR_THUMB;

    f->hw         = hw;
    f->pc         = ((uint32_t)process_fault_thread_idle) | 1u;
    f->xpsr       = ARM_XPSR_THUMB;
    f->exc_return = ARM_EXC_RET_THREAD;     /* Thread mode, PSP             */
    /* Handlers run on the core's kernel stack, not on this scratch one: the
     * frame returns to Thread mode on PSP, so arm_frame_priv() re-bases it
     * exactly as it does for a user frame.  Naming it here keeps that true
     * even if the re-base ever grows a condition. */
    f->kern_sp    = CPU_KSTACK_TOP((uint32_t)plat_cpu_id());
    f->priv       = 1;                      /* kernel code stays privileged */
    return f;
}

/* Print a user-fault report.  Deferred: runs from the pump thread or PendSV
 * (thread boundary), so the USB IRQ (priority 0) can preempt it and the owner
 * core keeps servicing the controller while the ~40 ms dump is printed.
 * Printing it synchronously in the HardFault was measured to make the host
 * drop the CDC connection when the fault landed on core 0 (SIE CONNECTED
 * cleared; the prompt then stayed in the class FIFO), while a fault on core 1
 * always passed.  A board that cannot defer (plat_fault_defer() == 0) calls
 * this from the handler instead, with the CDC mirror muted around it. */
static void fault_report_print(const regs_t *f, uint32_t addr, int pid, int cpu)
{
        /* Not muted here: in the deferred case a shell prompt may be
         * committed to the mirror concurrently, and muting truncated that
         * prompt on the CDC when the fault landed on its owner core
         * (measured: 51 of 56 bytes, no prompt).  The caller that prints
         * synchronously (plat_fault_defer() == 0) mutes around the whole
         * report instead, because no pump can drain the ring there. */
        /* Let a pending bus reset/E15 settle before the first byte: the
         * header was measured missing on some cycles while every later line
         * arrived, i.e. the reset discarded what was already queued. */
        plat_fault_pump();
        if (addr)
            kprintf_wait("\n[pid %d cpu %d] %s at 0x%08x (address 0x%08x)\n",
                         pid, cpu, vec_name(f->vec), f->pc, addr);
        else
            kprintf_wait("\n[pid %d cpu %d] %s at 0x%08x\n",
                         pid, cpu, vec_name(f->vec), f->pc);
        plat_fault_pump();
#ifndef TOS_ARM_M0P
        /* On a real board the exception name alone is not enough: CFSR says
         * whether this was a permission fault, a bad bus access or a bad
         * instruction, and BFAR/MMFAR name the address.  Keep it for user
         * faults too - the first task on a new port almost always dies here.
         *
         * Read once, clear, then print: CFSR/HFSR/SFSR are write-one-to-
         * clear and nothing else in the kernel clears them, so without this
         * the *second* task to die reports the first one's status.  Measured
         * by running the four `prot` cases back to back: all four printed
         * mmfar=0x2002c167, the address only the first one had touched -
         * MMARVALID stays set, so the stale value looks authoritative. */
        {
            uint32_t cfsr  = mmio_read32(ARM_CFSR);
            uint32_t hfsr  = mmio_read32(ARM_HFSR);
            uint32_t mmfar = mmio_read32(ARM_MMFAR);
            uint32_t bfar  = mmio_read32(ARM_BFAR);
            uint32_t sfsr  = mmio_read32(ARM_SFSR);
            uint32_t sfar  = mmio_read32(ARM_SFAR);

            mmio_write32(ARM_CFSR, cfsr);
            mmio_write32(ARM_HFSR, hfsr);
            mmio_write32(ARM_SFSR, sfsr);

            kprintf_wait("  cfsr=0x%08x hfsr=0x%08x mmfar=0x%08x bfar=0x%08x\n",
                    cfsr, hfsr, mmfar, bfar);

            /* A stack that runs past its bottom takes the exception frame
               with it: the push is the first access to fail, so pc/lr in the
               dump are meaningless - say so instead of letting the reader
               chase a fault at address 0.  (No port grows a stack.)
               Printed here, not at the end, because the console drops
               whatever does not fit in the CDC ring: the tail of a long
               dump is the first thing to go missing. */
            if (cfsr & (ARM_CFSR_MSTKERR | ARM_CFSR_MUNSTKERR)) {
                uint32_t psp;

                __asm__ volatile("mrs %0, psp" : "=r"(psp));
                kprintf_wait("  (stacking error: sp 0x%08x left the stack - stack "
                        "overrun, not a wild pointer)\n", (unsigned)psp);
            }

            kprintf_wait("  sfsr=0x%08x sfar=0x%08x sau_ctrl=0x%08x sau_type=0x%08x\n",
                    sfsr, sfar, mmio_read32(ARM_SAU_CTRL),
                    mmio_read32(ARM_SAU_TYPE));
            kprintf_wait("  aircr=0x%08x shcsr=0x%08x\n",
                    mmio_read32(ARM_AIRCR), mmio_read32(ARM_SHCSR));
            kprintf_wait("  shpr1=0x%08x shpr2=0x%08x shpr3=0x%08x\n",
                    mmio_read32(ARM_SHPR1), mmio_read32(ARM_SHPR2),
                    mmio_read32(ARM_SHPR3));
            {
                /* FAULTMASK/BASEPRI/PRIMASK together decide what may still
                 * preempt this handler.  A fault taken with FAULTMASK set
                 * masks everything but NMI, which is exactly how a handler
                 * that ends in sched_idle()'s WFI can park a core for good
                 * while SysTick stays pending. */
                uint32_t faultmask, basepri;
                __asm__ volatile("mrs %0, faultmask" : "=r"(faultmask));
                __asm__ volatile("mrs %0, basepri" : "=r"(basepri));
                kprintf_wait("  faultmask=0x%08x basepri=0x%08x systick_csr=0x%08x\n",
                        faultmask, basepri,
                        mmio_read32(ARM_SCS_BASE + 0x010u));
            }

            /* ICSR names the exception that was active when this one was
               taken; UFSR catches INVPC/INVSTATE, the two escalation causes
               CFSR's "FORCED-only" HardFault hides.  The raw hardware frame
               checks that regs_t was built from the right stack: if these
               eight words disagree with the fields below, the frame pointer
               (not the user program) is what is broken. */
            kprintf_wait("  icsr=0x%08x ufsr=0x%04x frame=0x%08x\n",
                    mmio_read32(ARM_SCS_BASE + 0xD04u),
                    (unsigned)(cfsr >> 16), (unsigned)(uintptr_t)f);
            const uint32_t *hwp = (const uint32_t *)(uintptr_t)f->hw;
            char line[112];
            int n = ksnprintf(line, sizeof line, "  hwords:");
            for (int i = 0; i < 8 && n < (int)sizeof line - 12; i++)
                n += ksnprintf(line + n, sizeof line - (size_t)n,
                               " %08x", (unsigned)hwp[i]);
            kprintf_wait("%s\n", line);
        }
#endif
        plat_fault_pump();
        kprintf_wait("  lr=0x%08x xpsr=0x%08x hw=0x%08x exc=0x%08x\n",
                f->lr, f->xpsr, f->hw, f->exc_return);
        plat_fault_pump();
        kprintf_wait("  r0=0x%08x r1=0x%08x r2=0x%08x r3=0x%08x\n",
                f->r0, f->r1, f->r2, f->r3);
        /* r4-r11 are not part of the hardware frame: arm_trap_enter copies
         * them out of the live registers, so they are as accurate as r0-r3. */
        plat_fault_pump();
        kprintf_wait("  r4=0x%08x r5=0x%08x r6=0x%08x r7=0x%08x\n",
                f->r4, f->r5, f->r6, f->r7);
        plat_fault_pump();
        kprintf_wait("  r8=0x%08x r9=0x%08x r10=0x%08x r11=0x%08x r12=0x%08x\n",
                f->r8, f->r9, f->r10, f->r11, f->r12);
        plat_fault_pump();
        {
            /* The exact bytes at the faulting PC settle "bad instruction"
             * vs "bad data access" without a debugger. */
            const uint16_t *insn = (const uint16_t *)(uintptr_t)(f->pc & ~1u);
            char line[64];
            int n = ksnprintf(line, sizeof line, "  code@pc:");
            for (int i = 0; i < 8 && n < (int)sizeof line - 8; i++)
                n += ksnprintf(line + n, sizeof line - (size_t)n,
                               " %04x", (unsigned)insn[i]);
            kprintf_wait("%s\n", line);
        }
        plat_fault_pump();
        {
            uint32_t ctrl, psp, msp, primask;
            __asm__ volatile("mrs %0, control" : "=r"(ctrl));
            __asm__ volatile("mrs %0, psp" : "=r"(psp));
            __asm__ volatile("mrs %0, msp" : "=r"(msp));
            __asm__ volatile("mrs %0, primask" : "=r"(primask));
            kprintf_wait("  control=0x%08x psp=0x%08x msp=0x%08x\n",
                    ctrl, psp, msp);
            /* An SVC taken with PRIMASK=1 is escalated to HardFault with
               CFSR completely clear.  Exception entry does not save
               PRIMASK, so this is the value user code was running with.
               (BASEPRI is deliberately not read: ARMv6-M has no such
               register and this diagnostic builds for the M0+ too.) */
            kprintf_wait("  primask=0x%08x\n", primask);
        }
#ifdef TOS_SYSCALL_TRACE
        {
            extern uint32_t g_sys_trace[16];
            extern uint32_t g_sys_trace_i;
            char line[128];
            int n = ksnprintf(line, sizeof line, "  trace:");
            for (int i = 0; i < 16 && n < (int)sizeof line - 8; i++)
                n += ksnprintf(line + n, sizeof line - (size_t)n,
                               " %04x",
                               (unsigned)g_sys_trace[(g_sys_trace_i + (uint32_t)i) & 15u]);
            kprintf_wait("%s\n", line);
        }
#endif
}

/* One deferred report per core.  Two cores can fault in the same instant, and
 * a single shared record lost one of them; a later fault must also never
 * rewrite a dump that is being printed, so the printer claims a slot under a
 * mask and copies it out. */
struct fault_report {
    regs_t        frame;
    uint32_t      addr;
    int           pid;
    int           cpu;
    volatile int  pending;
};

static struct fault_report g_fault_report[2];

static int fault_report_take(int id, struct fault_report *out)
{
    uint32_t irq = plat_irq_save();
    int got = g_fault_report[id].pending != 0;

    if (got) {
        *out = g_fault_report[id];
        g_fault_report[id].pending = 0;
    }
    plat_irq_restore(irq);
    return got;
}

/* Print queued reports.  Called from the pump thread (thread context, USB
 * pumped between lines) and from PendSV; never from the fault itself.  Both
 * slots are serviced, and only on core 0: that is where plat_fault_pump()
 * services the controller on every board that defers, so a report printed
 * from another core would run with no pump between lines - the exact failure
 * the deferral exists to avoid.  A core-1 PendSV that reaches this returns
 * and leaves the slot for core 0's pump. */
void arm_fault_report_service(void)
{
    struct fault_report r;

    if (plat_cpu_id() != 0)
        return;
    if (fault_report_take(0, &r))
        fault_report_print(&r.frame, r.addr, r.pid, r.cpu);
    if (fault_report_take(1, &r))
        fault_report_print(&r.frame, r.addr, r.pid, r.cpu);
}

/* Called from every fault stub.  Returns the frame to resume with. */
regs_t *arm_handle_fault(regs_t *f)
{
#if TOS_DIAG
    /* Name this in the stall record.  Everything the handler prints goes
     * through the console, whose lock the other core may be holding, so a
     * core that dies here looks exactly like one wedged in the scheduler:
     * same frozen mask site, same stale PC.  A distinct site (and a sequence
     * bump, so "frozen" means frozen *inside* the handler) tells them apart. */
    {
        uint32_t id = (uint32_t)plat_cpu_id() & 1u;

        g_mask_site[id] = TOS_MASKSITE_FAULT;
        g_mask_seq[id]++;
    }
#endif
    if (frame_is_user(f)) {
        uint32_t addr = fault_addr(f);

        arm_drop_pending_svc();
        /* From here until a task is picked, sched_switch() must not idle
         * inside this exception (see g_fault_exit in kernel/process.c). */
        g_fault_exit[plat_cpu_id() & 1u] = 1;
#ifdef TOS_SYSCALL_TRACE
        sys_trace_note(0x4600u | (uint32_t)f->vec);
#endif
#ifndef TOS_ARM_M0P
        /* A stack overflow whose exception-entry push itself failed
         * (MSTKERR/MUNSTKERR) has no usable hardware frame: the pushed
         * registers are not there.  Do not dump a garbage frame as if it
         * were a wild pointer; the task has run out of stack and there is
         * nowhere to grow on this port, so kill it with the same message the
         * software guard uses.  The frame pointer is still passed to
         * process_exit() (which reaps without reading it); it must not be
         * printed or restored here. */
        {
            uint32_t cfsr = mmio_read32(ARM_CFSR);
            if (cfsr & (ARM_CFSR_MSTKERR | ARM_CFSR_MUNSTKERR)) {
                kprintf_wait("\n[pid %d] stack overflow (exception frame could not be stacked); "
                        "declare TOS_STACK() for the depth you need; killing\n",
                        process_current_pid());
                mmio_write32(ARM_CFSR, cfsr);
                return process_exit(f, 139);
            }
        }
        /* The same overflow with a usable frame: a store below stack_low
         * hit the guard and the exception frame fitted in the landing
         * slot.  Report it as a stack overflow with the fix, not as a
         * register dump that looks like a wild pointer. */
        {
            uint32_t sp = plat_frame_get_user_sp(f);

            if (process_stack_overflow_at(sp)) {
                kprintf_wait("\n[pid %d] stack overflow (sp 0x%08x left the stack); "
                        "declare TOS_STACK() for the depth you need; killing\n",
                        process_current_pid(), (unsigned)sp);
                return process_exit(f, 139);
            }
        }
#endif
        if (plat_fault_defer()) {
            struct fault_report *q = &g_fault_report[plat_cpu_id() & 1u];

            q->frame   = *f;
            q->addr    = addr;
            q->pid     = process_current_pid();
            q->cpu     = (int)plat_cpu_id();
            q->pending = 1;
        } else {
            /* No printer outside this exception: report it here, as every
             * UART-only ARM board did before the deferred path existed.  The
             * mirror is muted because no pump can drain the CDC ring while we
             * hold the fault. */
            int pid = process_current_pid();

            plat_console_mirror(0);
            fault_report_print(f, addr, pid, (int)plat_cpu_id());
            plat_console_mirror(1);
        }
        return process_exit(f, 139);
    }

    plat_console_mirror(0);             /* dying: primary sink only */
    kprintf("\n*** ARM EXCEPTION ***\n");
    kprintf("%s: pc=0x%08x lr=0x%08x xpsr=0x%08x\n",
            vec_name(f->vec), f->pc, f->lr, f->xpsr);
    kprintf("r0=0x%08x r1=0x%08x r2=0x%08x r3=0x%08x\n",
            f->r0, f->r1, f->r2, f->r3);
    kprintf("hw=0x%08x exc=0x%08x sp=0x%08x\n", f->hw, f->exc_return, f->kern_sp);
#ifndef TOS_ARM_M0P
    /* A kernel fault needs the same status the user path prints: without it
     * "HardFault at <addr>" is all a dead board says, and the cause (masked
     * SVC? invalid state after a bad exception return? IACCVIOL?) is exactly
     * what the dump is for. */
    kprintf("cfsr=0x%08x hfsr=0x%08x mmfar=0x%08x bfar=0x%08x cpu=%d\n",
            mmio_read32(ARM_CFSR), mmio_read32(ARM_HFSR),
            mmio_read32(ARM_MMFAR), mmio_read32(ARM_BFAR), plat_cpu_id());
#endif
    plat_panic_halt();
    return f;
}

#if TOS_DIAG
/* Where each core is when a tick interrupts it.  The initiator of a flash
 * write masks interrupts, so only the free core gets sampled - which is
 * exactly the core whose whereabouts are unknown. */
TOS_NOINIT volatile uint32_t g_tick_pc[2];
TOS_NOINIT volatile uint32_t g_tick_lr[2];

/* Every place that masks interrupts records which site it is, the caller's
 * return address and a monotonically increasing sequence number, per core.
 * When a core goes silent during a flash-park handshake the other core can
 * then tell the difference between "wedged inside a masked section" (sequence
 * frozen, site/LR pinned) and "still cycling through critical sections"
 * (sequence advancing).  This is the question the tick sampler cannot answer:
 * a masked core gets no ticks. */
TOS_NOINIT volatile uint32_t g_mask_seq[2];
TOS_NOINIT volatile uint32_t g_mask_lr[2];
TOS_NOINIT volatile uint32_t g_mask_site[2];

static void arm_mask_probe(uint32_t site, void *ra)
{
    uint32_t id = plat_cpu_id() & 1u;

    g_mask_lr[id]   = (uint32_t)ra;
    g_mask_site[id] = site;
    g_mask_seq[id]++;
    g_mask_in[id]   = 1;
}
#else
#define arm_mask_probe(site, ra) do { } while (0)
#endif

/* ---- deferred work ------------------------------------------------------ */

/* Set PendSV.  One SCB write.  PendSV is parked at the lowest exception
 * priority, so it runs only once every other handler has unwound - which is
 * the whole point: it is where deferred device work is allowed to run. */
static void arm_pend_deferred(void)
{
    mmio_write32(ARM_ICSR, ARM_ICSR_PENDSVSET);
}

/* PendSV: the trap-exit boundary.  The stub enters through arm_trap_enter()
 * like every other handler and hands the frame back unchanged, so this
 * behaves like a call made from Thread mode: no kernel lock is held (the
 * scheduler and every syscall have already unwound), interrupts are enabled,
 * and the USB controller interrupt at priority 0 can preempt it.  A long
 * pump here therefore costs a slice of user time, never the system.
 *
 * This is the only place on the ARM port where such work can run while a
 * task is runnable: the kernel itself is always Handler mode, and the idle
 * loop is never reached when some task is ready. */
regs_t *arm_handle_pendsv(regs_t *f)
{
    board_poll_deferred();
    arm_fault_report_service();
    return f;
}

/* Called from the SysTick stub. */
regs_t *arm_handle_tick(regs_t *f)
{
    int from_user = frame_is_user(f);

#if TOS_DIAG
    {
        uint32_t id = plat_cpu_id() & 1u;

        g_tick_pc[id] = f->pc;
        g_tick_lr[id] = f->lr;
        g_tick_ctr[id]++;                  /* heartbeat: freezing is the symptom */
    }
#endif

#ifdef TOS_SYSCALL_TRACE
    sys_trace_note(from_user ? 0x54u : 0x48u);
#endif
    plat_timer_tick();
    process_tick(f);

    /* A kernel thread is cooperative: this tick woke sleepers and added the
       slice to its clock, but it does not give the CPU away.  Returning the
       frame unchanged leaves need_resched set, and the next trap from a user
       task consumes it - which is also what keeps the WiFi blob from being
       preempted while it holds its own locks. */
    if (process_current_is_kernel())
        return f;

    /* A tick nested inside an SVCall handler must never switch tasks.  The
       SVCall below it is still active, so an arm_resume() carrying a
       "return to Thread mode" EXC_RETURN would unwind two active exceptions
       at once.  ARMv8-M escalates that to HardFault with HFSR.FORCED set
       and CFSR clear - exactly the RP2350 shell crash.  process_tick()
       already refuses to *raise* need_resched on a non-user frame; it must
       also refuse to *consume* an outstanding request here, leaving it for
       the next trap that really did interrupt user code. */
    if (!from_user)
        return f;

    /* An SVC is *pended*, not taken, when a higher-priority exception is
     * pending at the same instruction boundary - and SysTick (0x00)
     * outranks SVCall (0x40) here.  The stacked frame is Thread+PSP, so
     * the test above reads as "user", but the instruction that has not run
     * yet is an SVC: switching tasks now leaves it pending, the pending
     * SVC is tail-chained against whichever task we switch to, and the
     * saved user frame still holds the pre-svc registers (r0 = syscall
     * number).  Measured on mps2 as the lost syscall result, duplicated
     * 128-byte blocks and the `piperace` EPIPE storm (OPEN-ITEMS §24.4).
     * Let the tick return; the SVC runs at once on the original frame. */
    {
        uint32_t icsr = mmio_read32(ARM_ICSR);

        /* Do not switch while *any* exception is pending.  A pended SVCall
         * can be masked out of VECTPENDING by a higher-priority pending
         * exception (a second SysTick is the common one), and switching
         * then leaves the SVC pending while another task runs: the
         * tail-chained SVC executes against the wrong frame and one syscall
         * result is lost (measured on the RP2350 as a duplicated 128-byte
         * pipe block and a writer fault).  Deferring this switch by one
         * tick costs nothing; leaving an SVC pending does. */
        if ((icsr & ARM_ICSR_PENDSVSET) || (icsr & ARM_ICSR_VECTPENDING))
            return f;
    }

    /* Arm the deferred-work boundary on the way back out.  PendSV is below
     * every exception, so it cannot preempt anything: the board's pump runs
     * where the core is one exception return away from Thread mode - no
     * kernel lock held, interrupts on, the USB interrupt free to preempt it.
     * That is "thread context" in the sense kernel/plat/console.h and
     * docs/PLATFORM-CONTRACT.md use, and the only such boundary this port
     * has: the kernel itself always runs in Handler mode, and the idle loop
     * is never reached while some task is runnable (issue #46: with USB CDC
     * on the RP2350 a long console write stopped after about two packets).
     *
     * Three conditions, each load-bearing:
     *  - only from a user frame: a tick that interrupted the kernel leaves a
     *    half-finished syscall holding locks, and PendSV would run inside it;
     *  - only after the pending-exception test above, otherwise our own
     *    pended PendSV looks like a pended exception and suppresses the
     *    switch this function is about to make;
     *  - core 0, the console core by board contract (see
     *    board/rp2350-generic/platform.c).  A core with no pump to serve
     *    would pay an exception per tick for nothing.
     *
     * The pending-exception return above means a tick that raced a pended SVC
     * leaves the pump to the next tick; the SVC itself must run first.
     */
    if (plat_cpu_id() == 0 && board_poll_installed())
        arm_pend_deferred();

    return process_resched(f);
}

/* ---- boot ------------------------------------------------------------ */

/* Cortex-M0+ (RP2040) has no MPU at all; the M3/M33 ports program one. */
int plat_has_memprot(void)
{
#if defined(TOS_ARM_M0P) || defined(TOS_ARM_NO_MPU)
    return 0;
#else
    return 1;
#endif
}

void plat_early_init(void)
{
    plat_board_early();
}

int plat_cpu_id(void)
{
    return (int)plat_board_cpu_id();
}

/* Exception priorities and fault enables live in the SCB, and the SCB is
 * per core: every core has its own SHPR1/2/3 and its own SHCSR.  Both cores
 * have to run this, which is why it is a function rather than four writes
 * inside plat_init().  A secondary core used to enter the scheduler with
 * SHPR1/2/3 = 0 and SHCSR = 0, and the first MPU violation that landed on it
 * escalated: with SHCSR.MEMFAULTENA clear the MemManage becomes a FORCED
 * HardFault, so the report said "HardFault" with hfsr=0x40000000 and
 * shcsr=0x00000004 instead of naming the access that was denied (measured on
 * the RP2350 with msh scheduled on core 1; the identical test on core 0 gave
 * the expected MemManage).  Its fault handler also sat at priority 0, above
 * the tick - the deadlock described below, on the core least likely to be
 * watched. */
/* Board override for the SysTick priority.  The generic layer must set the
 * priority itself (it runs after plat_board_early() on the boot core, and
 * again on every secondary), so a board cannot safely patch SHPR3 from its
 * console init: that write is overwritten here.  RP2350 needs 0x20 to let
 * USBCTRL at 0x00 preempt the tick; every other ARM board keeps the reset
 * value, which is also what SVCall at 0x40 requires. */
__attribute__((weak)) uint32_t plat_arm_systick_priority(void)
{
    return ARM_PRIO_SYSTICK;
}

static void arm_exceptions_init(void)
{
    /* SysTick must outrank SVCall.  A task that blocks inside a syscall
       idles in sched_idle() with SVCall still marked active (there is no
       idle task), and it is the tick that hands over console input and
       wakes sleepers.  At equal priority one exception cannot preempt
       another, so that WFI would park forever with ICSR showing SVCall
       active and SysTick pending - the shell prompt appears and then the
       system goes silent, receiving not a single keystroke.  Raising the
       tick above SVCall also keeps the kernel safe: process_tick() only
       reschedules when the interrupted frame is a user frame, so a tick
       that lands in the middle of a kernel call just returns.

       PendSV is the deferred-work boundary: the tick (or a syscall the tick
       landed inside) only sets its pending bit, and the work itself runs when
       the core is one exception return away from Thread mode (see
       arm_handle_pendsv). */
    mmio_write32(ARM_SHPR3, (plat_arm_systick_priority() << 24) |
                            (ARM_PRIO_PENDSV << 16));
    mmio_write32(ARM_SHPR2, ARM_PRIO_SVC << 24);
#ifndef TOS_ARM_M0P
    /* Faults sit *below* SysTick so the tick can always preempt a fault
     * handler.  A user fault kills the task from inside the exception -
     * process_exit() ends in sched_switch() and, when nothing else is
     * runnable, in sched_idle()'s WFI.  WFI only wakes on an exception of
     * equal or higher priority than the one that is active; MemManage is
     * 0x00 by reset, so a tick at 0x00 could not interrupt it, and a fault
     * that left no runnable task parked the machine for good (measured on
     * the RP2350: `run prot heap &` went silent after the fault report).
     * At 0x40 the tick outranks a fault handler just as it outranks SVC.
     *
     * SHPR1 is [23:16] UsageFault, [15:8] BusFault, [7:0] MemManage.  The
     * MemManage byte used to be left at its 0x00 reset value, which put a
     * fault handler *above* SysTick (0x20 on the RP2350): idling from inside
     * MemManage then cost the core every following tick, and since the
     * watchdog is fed from the boot core's tick the board reset about two
     * seconds later.
     *
     * ARMv8-M also has a SecureFault in [31:24], and it has exactly the same
     * shape: the vector is arm_default_handler, so a user-mode security
     * violation takes the user-frame path in arm_handle_fault(), which ends
     * in process_exit() -> sched_switch() -> sched_idle().  At its 0x00 reset
     * value no tick can preempt that either, so it gets the fault priority
     * too.  ARMv7-M (the M3) has no SecureFault and that byte is reserved:
     * write zero there. */
#ifdef TOS_ARM_MPU_V8
#define SHPR1_SECUREFault (ARM_PRIO_FAULT << 24)
#else
#define SHPR1_SECUREFault 0u
#endif
    mmio_write32(ARM_SHPR1, SHPR1_SECUREFault      |   /* SecureFault (v8-M) */
                            ARM_PRIO_FAULT << 16 |   /* UsageFault  */
                            ARM_PRIO_FAULT << 8  |   /* BusFault    */
                            ARM_PRIO_FAULT);         /* MemManage   */
#undef SHPR1_SECUREFault
#endif

#ifndef TOS_ARM_M0P
    /* Turn the configurable faults on: without these bits an MPU violation
       is escalated to HardFault and `prot` cannot say why the task died.
       The Cortex-M0+ has no configurable fault status (everything is
       HardFault), so this is M3-and-up only.  The Cortex-M33 has the same
       CFSR/MMFAR/BFAR layout, so it gets the full fault report. */
    mmio_write32(ARM_SHCSR, ARM_SHCSR_MEMFAULTENA |
                            ARM_SHCSR_BUSFAULTENA |
                            ARM_SHCSR_USGFAULTENA);
#endif
}

/* A secondary core calls this from cpu_secondary_main() before it touches the
 * scheduler, for the same reason it calls plat_timer_start_cpu(): these are
 * per-core registers and nothing was inherited from core 0. */
void plat_cpu_secondary_init(void)
{
    arm_exceptions_init();
}

void plat_init(void)
{
    arm_exceptions_init();

#if !defined(TOS_ARM_M0P) && !defined(TOS_ARM_NO_MPU)
    /* Nothing here touches the MPU or its MAIR.  Both are programmed by the
       first plat_task_protect(), because until then the region set - and the
       attribute bytes those regions index - belong to the boot ROM, and
       rewriting MAIR underneath it changes what its own regions mean.
       (Measured on the RP2350: writing MAIR0 here was enough to wedge the
       board after the ramdisk test, with the MPU still disabled.)
       The first plat_task_protect() is what switches it on.  Boot runs with
       it off (nothing user-mode exists yet), and an MPU that is on before
       its first region set is a good way to turn a mistake in that set into
       a boot-time hang with no console output.  Switching it on at the first
       context switch means user mode still can never start unprotected,
       while everything that happens before - the banner, the first exec -
       runs on the default map and reports its own failures.  (Measured on
       the RP2350: enabling it here wedged the board silently between the
       ramdisk test and the banner.)
       The Cortex-M0+ (RP2040) has no MPU and keeps the flat model. */
#endif

    plat_board_init();
}

/* ---- interrupts ------------------------------------------------------ */

/* UART0 RX, from the vector table.  The board hook drains the PL011 into the
 * tty and clears the source; a port without the interrupt leaves the weak
 * default empty. */
void arm_uart_irq(void)
{
    plat_console_rx_irq();
}

/* Per CPU: "have this core's tick source been unmasked" is a per-core fact
 * (PRIMASK and SysTick's TICKINT are per-core registers).  A plain static
 * here meant a secondary core saw core 0's "already done" and never enabled
 * its own tick - it would sit in the scheduler loop and simply never be
 * preempted. */
static int irq_ready[MAX_CPUS];

void plat_irq_enable(void)
{
    int id = plat_cpu_id();

    if (id < 0 || id >= (int)MAX_CPUS)
        id = 0;
    /* The boards leave their tick source masked until the scheduler is up;
       this is the first safe moment to unmask it. */
    if (!irq_ready[id]) {
        irq_ready[id] = 1;
        plat_timer_irq_unmask();
        /* The board's UART RX FIFO is smaller than one tick of wire time.
         * Open its interrupt only now: the tty (queues, echo) exists and the
         * scheduler is about to run.  CPU 0 owns the shared UART. */
        if (id == 0)
            plat_console_irq_enable();
    }
    __asm__ volatile("cpsie i" ::: "memory");
#if TOS_DIAG
    g_mask_in[id] = 0;
#endif
}

void plat_irq_disable(void)
{
    arm_mask_probe(TOS_MASKSITE_IRQ_DISABLE, __builtin_return_address(0));
    __asm__ volatile("cpsid i" ::: "memory");
}

/* PRIMASK is 1 when interrupts are masked, so returning it verbatim is the
 * whole state.  Restored with MSR rather than CPSIE: plat_irq_enable()
 * unmasks the board's tick source on first use per core and this must not. */
uint32_t plat_irq_save(void)
{
    uint32_t pm;

    arm_mask_probe(TOS_MASKSITE_IRQ_SAVE, __builtin_return_address(0));
    __asm__ volatile("mrs %0, primask\n\t"
                     "cpsid i"
                     : "=r"(pm)
                     :
                     : "memory");
    return pm;
}

void plat_irq_restore(uint32_t state)
{
    /* MSR PRIMASK needs a context synchronisation event before the next
     * instruction may rely on the new value. */
    __asm__ volatile("msr primask, %0\n\t"
                     "isb"
                     :
                     : "r"(state)
                     : "memory");
#if TOS_DIAG
    /* PRIMASK is one bit, so the previous value *is* the nesting state:
     * restoring 1 means the caller is still inside an outer section. */
    {
        uint32_t id = plat_cpu_id() & 1u;

        g_mask_seq[id]++;       /* the section ended */
        g_mask_in[id] = state & 1u;
    }
#endif
}

__attribute__((weak)) void plat_flash_park_poll(void)
{
}

void plat_cpu_idle(void)
{
#if TOS_DIAG
    g_cpu_idle[plat_cpu_id() & 1u]++;     /* liveness probe */
#endif
    /* A secondary-core flash operation parks this core through its idle
     * loop as well as its tick: while a CPU sits in sched_idle() it is
     * already inside the SysTick exception, so no further tick can preempt
     * it and the park flag would otherwise never be seen. */
    plat_flash_park_poll();
    /* Idle as a poll, not a WFI.
     *
     * WFI is what an idle core should use and it works for the ordinary
     * case (the shell blocked in read(), tick arriving every millisecond).
     * It does not survive the MemManage handler that `run prot heap &`
     * produces: the core parks and never wakes, with SysTick pending
     * (ICSR PENDSTSET=1, VECTPENDING=15), SysTick at priority 0x00 against
     * MemManage's 0x40, and PRIMASK/BASEPRI/FAULTMASK all zero.  The same
     * core polling this spot instead keeps receiving ticks - measured by
     * counting plat_ticks() across the wait - so the timer, its delivery
     * and the priorities are sound; only the wake-up is lost.
     *
     * Until that is understood, sleeping is not worth a machine that can
     * silently stop.  The scheduler re-checks the run queue between calls,
     * and sched_idle() also pumps the console, so a missed tick costs one
     * pass instead of the system.  The cost is a core that stays busy while
     * idle - the honest trade against a hang; see docs/OPEN-ITEMS.md. */
    __asm__ volatile("cpsie i" ::: "memory");
}

/* Counterpart of the WFI above: the scheduler wakes the other core after
 * publishing a task so that its next idle-loop pass can take it. */
void plat_wake_cpu(void)
{
    __asm__ volatile("sev" ::: "memory");
}

/* ---- spin locks -------------------------------------------------------
 *
 * Cortex-M has LDREX/STREX (ARMv7-M and ARMv8-M) but no atomic
 * read-modify-write, so the lock is the load-exclusive/store-exclusive
 * retry loop every ARM spinlock is.  A failed STREX - because the other
 * core wrote the word between our LDREX and our STREX - means we never
 * held it, so retrying is the whole algorithm; the LDREX at the top of the
 * next pass is also what clears a stale exclusive tag, so no CLREX is
 * needed on that path.
 *
 * The Cortex-M0+ has neither instruction (ARMv6-M), so its SMP build takes
 * the SIO hardware-spinlock path below instead (TOS_ARM_SIO_SPIN); the
 * single-core build compiles this out and links the weak no-op defaults in
 * kernel/cpu.c. */
#if defined(TOS_MAX_CPUS) && TOS_MAX_CPUS > 1 && \
    (!defined(TOS_ARM_M0P) || defined(TOS_ARM_SIO_SPIN))

#if !defined(TOS_ARM_SIO_SPIN)

static inline uint32_t arm_ldrex(volatile int *p)
{
    uint32_t v;

    __asm__ volatile("ldrex %0, [%1]" : "=r"(v) : "r"(p) : "memory");
    return v;
}

static inline uint32_t arm_strex(uint32_t val, volatile int *p)
{
    uint32_t res;

    __asm__ volatile("strex %0, %1, [%2]"
                     : "=&r"(res) : "r"(val), "r"(p) : "memory");
    return res;
}

#endif /* !TOS_ARM_SIO_SPIN */

/* Raw console line, used when the normal path may itself be stuck.  The
 * board's putc takes no lock (it writes the UART and the USB ring directly),
 * so this works even if out_lock is the lock we are spinning on. */
static void raw_puts(const char *s)
{
    while (*s)
        plat_console_putc(*s++);
}

static void raw_puthex(uint32_t v)
{
    static const char digits[] = "0123456789abcdef";

    raw_puts("0x");
    for (int shift = 28; shift >= 0; shift -= 4)
        plat_console_putc(digits[(v >> shift) & 0xfu]);
}

static void raw_putdec(uint32_t v)
{
    char tmp[12];
    int i = 0;

    do {
        tmp[i++] = (char)('0' + v % 10u);
        v /= 10u;
    } while (v > 0u && i < (int)sizeof(tmp));
    while (i > 0)
        plat_console_putc(tmp[--i]);
}

/* How long a lock may stay taken before we call it stuck.  At 150 MHz a
 * pass through the acquire loop is a handful of cycles, so this is
 * seconds: long enough that no legitimate holder (a flash erase is 20 ms,
 * the longest thing the kernel does under a lock) trips it. */
#define SPIN_LIMIT 40000000u

/* The Cortex-M33 cores of the RP2350 share no global exclusive monitor:
 * LDREX/STREX only excludes against the local core, so two cores could both
 * "acquire" the same word - measured on real hardware as proc_lock held by
 * both sides at once, with two cores running one task (OPEN-ITEMS §24.4).
 * This is why the SIO block carries 32 real hardware spinlocks: reading
 * SPINLOCK[n] claims it atomically (bit 31 set means we own it now) and
 * writing it releases, with no cache or exclusive-monitor involvement.
 *
 * The gate protects only the flag's test-and-set - never a whole critical
 * section - so the nested-lock shape of the kernel (proc_lock inside
 * heap_lock, a pipe lock inside proc_lock, ...) cannot self-deadlock on
 * one hardware lock.  The gate window is three instructions and is IRQ
 * masked, so a tick landing inside it cannot try to pass it again. */
#if defined(TOS_ARM_SIO_SPIN)

#define SIO_BASE       0xD0000000u
#define SIO_SPINLOCK0  (SIO_BASE + 0x100u)
/* Kernel has no other SIO-spinlock user; pick one far from boot ROM's. */
#define TOS_SIO_GATE   31u

static inline int sio_gate_claim(void)
{
    /* Non-zero means "claimed".  RP2350 answers one-hot (bit 31 for the gate),
     * RP2040 answers 1; testing "non-zero" is the only form true on both. */
    return mmio_read32(SIO_SPINLOCK0 + 4u * TOS_SIO_GATE) != 0u;
}

static inline void sio_gate_free(void)
{
    mmio_write32(SIO_SPINLOCK0 + 4u * TOS_SIO_GATE, 0);
}

static inline uint32_t sio_gate_irq_save(void)
{
    uint32_t pm;

    __asm__ volatile("mrs %0, primask\n"
                     "cpsid i" : "=r"(pm) :: "memory");
    return pm;
}


/* Bounded gate acquisition.  An unbounded spin here is the worst possible
 * failure mode: interrupts are already masked, so the core stops ticking,
 * prints nothing, and the board only recovers through the watchdog.  A gate
 * that is still taken after a full timeout has no live owner - the holder
 * took a fault or halted inside the three-instruction window - so take it
 * back and carry on; only a second timeout means something is really wrong. */
static int sio_gate_claim_bounded(void)
{
    int forced = 0;

    for (uint32_t i = 0; ; i++) {
        if (sio_gate_claim())
            return 1;
        if ((i & 0x3fffffu) == 0x3fffffu && !forced) {
            /* The gate protects a three-instruction window with interrupts
             * masked, so a live owner cannot hold it for anything close to
             * this long.  Whoever took it is gone (a core that halted inside
             * the window), and waiting for it only converts one dead core into
             * two.  Release it and try once more; only a gate that comes back
             * taken a second time is a real problem. */
            raw_puts("\r\n[GATE] cpu ");
            raw_putdec((uint32_t)plat_cpu_id());
            raw_puts(" lost gate, forcing release\r\n");
            sio_gate_free();
            forced = 1;
        } else if ((i & 0x3fffffu) == 0x3fffffu) {
            raw_puts("\r\n[GATE!] cpu ");
            raw_putdec((uint32_t)plat_cpu_id());
#if TOS_DIAG
            raw_puts(" msite=");
            raw_putdec(g_mask_site[0]);
            raw_puts("/");
            raw_putdec(g_mask_site[1]);
            raw_puts(" mlr=");
            raw_puthex(g_mask_lr[0]);
            raw_puts("/");
            raw_puthex(g_mask_lr[1]);
            raw_puts(" seq=");
            raw_putdec(g_mask_seq[0]);
            raw_puts("/");
            raw_putdec(g_mask_seq[1]);
#endif
            raw_puts("\r\n");
            plat_panic_halt();      /* let the watchdog take it from here */
        }
    }
}

static inline void sio_gate_irq_restore(uint32_t pm)
{
    /* Same context synchronisation as plat_irq_restore(): the next
     * instruction may already rely on the new PRIMASK value. */
    __asm__ volatile("msr primask, %0\n\t"
                     "isb" :: "r"(pm) : "memory");
}

#endif /* TOS_ARM_SIO_SPIN */

void plat_spin_acquire(volatile int *v)
{
    uint32_t spins = 0;

    for (;;) {
        while (*v != 0) {
            /* A flash park may be pending.  The core that asked for it is
             * inside a ROM flash call and needs every other core off XIP; a
             * core stuck in this loop never reaches a tick or an idle poll,
             * so it cannot answer that request and the writer waits forever.
             * This is the loop the "[spin] cpu 0 stuck on lock" freeze came
             * from. */
            plat_flash_park_poll();

            if (++spins == SPIN_LIMIT) {
                /* The holder is not coming back.  A hung board that says which
                 * lock and which core is worth a hundred blind reboots; a panic
                 * here cannot make things worse. */
                raw_puts("\r\n[spin] cpu ");
                raw_putdec((uint32_t)plat_cpu_id());
                raw_puts(" stuck on lock ");
                raw_puthex((uint32_t)(uintptr_t)v);
                raw_puts(" ticks=");
                raw_putdec((uint32_t)plat_ticks());
                raw_puts("\r\n");
                plat_panic_halt();
            }
        }
#if defined(TOS_ARM_SIO_SPIN)
        {
            uint32_t pm;

            arm_mask_probe(TOS_MASKSITE_SPIN_GATE, __builtin_return_address(0));
            pm = sio_gate_irq_save();

            (void)sio_gate_claim_bounded();
            __asm__ volatile("dmb" ::: "memory");   /* order the gate vs *v */
            if (*v == 0) {
                *v = 1;
                __asm__ volatile("dmb" ::: "memory");
                sio_gate_free();
                sio_gate_irq_restore(pm);
                __asm__ volatile("dmb" ::: "memory");
                return;
            }
            sio_gate_free();
            sio_gate_irq_restore(pm);
            /* Lost the race: go back and watch the flag. */
        }
#else
        if (arm_ldrex(v) == 0 && arm_strex(1, v) == 0) {
            __asm__ volatile("dmb" ::: "memory");   /* acquire: later reads see the holder's writes */
            return;
        }
        /* Do not leave the exclusive tag set across the retry spin. */
        __asm__ volatile("clrex" ::: "memory");
#endif
    }
}

int plat_spin_try_acquire(volatile int *v)
{
#if defined(TOS_ARM_SIO_SPIN)
    uint32_t pm;

    arm_mask_probe(TOS_MASKSITE_SPIN_TRY_GATE, __builtin_return_address(0));
    pm = sio_gate_irq_save();

    (void)sio_gate_claim_bounded();
    __asm__ volatile("dmb" ::: "memory");
    if (*v == 0) {
        *v = 1;
        __asm__ volatile("dmb" ::: "memory");
        sio_gate_free();
        sio_gate_irq_restore(pm);
        return 1;
    }
    sio_gate_free();
    sio_gate_irq_restore(pm);
    return 0;
#else
    if (arm_ldrex(v) != 0) {
        /* Do not leave the exclusive tag set: a later LDREX on this core
         * would otherwise be the one that clears it, and in between a STREX
         * elsewhere behaves surprisingly. */
        __asm__ volatile("clrex" ::: "memory");
        return 0;
    }
    if (arm_strex(1, v) != 0)
        return 0;
    __asm__ volatile("dmb" ::: "memory");
    return 1;
#endif
}

void plat_spin_release(volatile int *v)
{
    __asm__ volatile("dmb" ::: "memory");   /* release: our writes land before the unlock */
    *v = 0;
}

#endif /* SMP-capable ARM */

/* ---- user mode ------------------------------------------------------- */

#if !defined(TOS_ARM_M0P) && !defined(TOS_ARM_NO_MPU)

/* Two MPU dialects share this file.  The Cortex-M3 (qemu-mps2) has the
 * ARMv7-M one: RASR carries a size field, and the attribute word says both
 * "privileged/user" and cache policy.  The Cortex-M33 (RP2350) has PMSAv8:
 * RBAR/RLAR carry a base and an inclusive limit, permissions live in the
 * base register, and the memory type is an index into MAIR.  The task
 * protection model on top - region numbering, priority, the 32-byte
 * minimum, w^X - is the same, so only the two writers and the three
 * attribute words differ. */

#if defined(TOS_ARM_MPU_V8)

/* PMSAv8.  Region n: RBAR = base | AP | XN, RLAR = limit | AttrIndx << 1 |
 * enable.  RBAR/RLAR are a base and an inclusive limit at 32-byte
 * granularity - there is NO power-of-two size rule here (that was the
 * ARMv7-M RASR+SRD shape; see docs/NUTTX-COMPARE.md 2.2).
 *
 * AttrIndx 0 is SRAM: normal, non-cacheable.  The RP2350's M33 has no data
 * cache, and the LCD's DMA reads row buffers straight out of this memory,
 * so "non-cacheable" is the honest description rather than a pessimistic
 * one. */
/* PMSAv8 packs AP into two bits (RBAR bits 2:1), and the four values are
 * 00 privileged RW, 01 RW at both levels, 10 privileged read-only,
 * 11 read-only at both levels.  Using 10 for "read-only" - the ARMv7-M
 * half-word that means "read-only, both worlds" - left user mode with no
 * access at all and the first instruction fetch faulted (measured: MemManage
 * cfsr=0x1 at win_base). */
#define MPU_ATTR_WINDOW  (1u << 1) | 1u   /* AP 01 RW both, XN              */
#define MPU_ATTR_CODE    (3u << 1)        /* AP 11 RO both, executable      */
#define MPU_ATTR_GUARD   (0u << 1) | 1u   /* AP 00 priv RW only, XN         */

/* Top slice of the guard hole that user mode MAY write.  On Cortex-M an
 * exception pushes its frame onto PSP, so a stack that has run past its
 * bottom makes the exception entry itself fault (MSTKERR, cfsr=0x92) before
 * any fault handler can look at it.  Letting the hardware frame (32 bytes)
 * land below stack_low means a fault just past the bottom still reaches the
 * handler with a usable frame; a deeper overrun gets MSTKERR and the
 * dedicated kill path, which is fine now that there is no growth to give it
 * a frame for.
 *
 * This used to be 0xF00: the old layout had the stack's whole 4 KiB hole
 * below it, so the strip was free space the removed stack growth could use.
 * With PLAT_STACK_AREA the bytes below a stack block belong to the next
 * block (or the 4 KiB hole), and a 0xF00 strip let a 2 KiB frame write
 * through it into a neighbour before the 256-byte guard stopped it (measured
 * on the Pico 2 M33: deep 4 corrupted the adjacent stack at ~7.33 KiB).
 * Keep only the frame, and let guard(7) cover the rest. */
#define ARM_STACK_LANDING ARM_HW_SIZE

static void mpu_region(uint32_t n, uint32_t base, uint32_t size, uint32_t attr)
{
    uint32_t limit = base + size - ARM_MPU_MIN_SIZE;

    mmio_write32(ARM_MPU_RNR, n);
    mmio_write32(ARM_MPU_RBAR, base | (attr & 0xFu));
    mmio_write32(ARM_MPU_RLAR, limit | 1u);      /* AttrIndx 0, enabled */
}

static void mpu_disable(uint32_t n)
{
    mmio_write32(ARM_MPU_RNR, n);
    mmio_write32(ARM_MPU_RLAR, 0);
}

/* PMSAv8 describes any area whose size is a multiple of 32 bytes with a
 * single region - the base/limit form is what makes that possible, and it is
 * the whole reason this port does not need the block-splitting the ARMv7-M
 * one does.  Two areas (code, data) plus the guard fit in three regions. */
static uint32_t mpu_area(uint32_t n, uint32_t base, uint32_t end, uint32_t attr)
{
    if (end <= base || n >= 7)
        return n;
    mpu_region(n, base, end - base, attr);
    return n + 1;
}

#else  /* ARMv7-M: Cortex-M3 and friends */

#define MPU_ATTR_WINDOW  (ARM_MPU_AP_FULL | ARM_MPU_SRAM | ARM_MPU_XN)
#define MPU_ATTR_CODE    (ARM_MPU_AP_RO | ARM_MPU_SRAM)
#define MPU_ATTR_GUARD   (ARM_MPU_AP_PRIV_RW | ARM_MPU_SRAM | ARM_MPU_XN)
/* The degraded window: RW *and* executable.  Only used when the region
 * budget cannot describe the precise shape - see plat_task_protect. */
#define MPU_ATTR_WINDOW_RWX (ARM_MPU_AP_FULL | ARM_MPU_SRAM)

/* Program one MPU region.  `size` must be a power of two, at least 32 bytes
 * (the ARMv7-M minimum), and `base` aligned to it; the RASR size field
 * stores log2(size)-1, so 4 KiB is 11 and 256 KiB is 17. */
static void mpu_region(uint32_t n, uint32_t base, uint32_t size, uint32_t attr)
{
    uint32_t log2 = 0;

    while ((1u << log2) < size)
        log2++;
    mmio_write32(ARM_MPU_RNR, n);
    mmio_write32(ARM_MPU_RBAR, base);
    mmio_write32(ARM_MPU_RASR, attr | ((log2 - 1u) << 1) | 1u);
}

static void mpu_disable(uint32_t n)
{
    mmio_write32(ARM_MPU_RNR, n);
    mmio_write32(ARM_MPU_RASR, 0);
}

/* ARMv7-M has no base/limit form: an area that is not a naturally aligned
 * power of two becomes several blocks, smallest first. */
static uint32_t mpu_area(uint32_t n, uint32_t base, uint32_t end, uint32_t attr)
{
    while (base < end && n < 7) {
        uint32_t size = ARM_MPU_MIN_SIZE;

        while ((base & (2u * size - 1u)) == 0 && base + 2u * size <= end)
            size *= 2;
        mpu_region(n++, base, size, attr);
        base += size;
    }
    return n;
}

/* How many blocks mpu_area() would spend on [base, end), without touching
 * the hardware.  The region budget is the whole reason this exists: an
 * area whose start is not nicely aligned costs one block per bit, and a
 * task that silently runs out of regions loses its stack region and dies
 * on the first push with no hint as to why. */
static uint32_t mpu_blocks(uint32_t base, uint32_t end)
{
    uint32_t n = 0;

    while (base < end) {
        uint32_t size = ARM_MPU_MIN_SIZE;

        while ((base & (2u * size - 1u)) == 0 && base + 2u * size <= end)
            size *= 2;
        base += size;
        n++;
    }
    return n;
}

#endif

/* Per-task MPU.  Two dialects, two shapes.
 *
 * PMSAv8 (M33) describes an area with a base and an inclusive limit, 32
 * bytes of granularity, no alignment or power-of-two requirement, so the
 * four areas need four regions and nothing else:
 *
 *   0  RO, X    [win_base, wx)        the image
 *   1  RW, XN   [wx, brk)             data and the heap that sbrk() has
 *                                     handed out
 *   2  RW, XN   [stack_low, win_end)  the stack
 *   7  --       the hole under the stack   stack overflow guard
 *
 * Nothing claims the gap between the break and the stack, so a heap that
 * runs off its end faults exactly like a stack that runs off its bottom -
 * the same shape rv32 gets from PMP (code RX, heap and stack RW with X off,
 * the hole in between denied).
 *
 * ARMv7-M (M3) has no such form: a region is a naturally aligned power of
 * two and RASR stores its log2.  Covering an arbitrary [a,b) there costs
 * one region per block, which is why that dialect keeps the coarser shape -
 * the code area in doubling blocks, then everything above it writable:
 *
 *   0..k   RO       [win_base, wx) in aligned power-of-two blocks
 *   k..6   RW, XN   the rest of the window, in aligned power-of-two blocks
 *   7      --       the hole under the stack   stack overflow guard
 *
 * Region numbers are priority: a higher number wins where two overlap.  The
 * v8 shape never relies on that - its areas do not overlap at all, which is
 * deliberate: an earlier version overlapped the read-only blocks over the
 * writable ones and got an instruction-access fault on the very first
 * fetch.  The v7 shape does rely on it, so the read-only blocks sit on top.
 * Because the writable blocks are execute-never, only the read-only ones
 * can be executed: that is w^X.
 *
 * Everything outside the window - kernel RAM, MMIO, other tasks - matches
 * no region and is denied to user mode (the kernel still reaches it through
 * PRIVDEFENA).
 *
 * The window needs more than one region on ARMv7-M whenever its size is not
 * a power of two.  That is the normal case: windows are whole grains, and a
 * window of a few grains is rarely a power of two.  Describing it with the
 * largest power of two that fits would leave the top of the window - where
 * the stack lives - uncovered, and the first push would fault.
 *
 * The one boundary even PMSAv8 cannot express exactly is `brk`, because 32
 * bytes is the granularity: the heap region ends at brk rounded *up*, so
 * the last partial block stays usable and no legitimate allocation fails
 * (rounding down would fault on a chunk that straddles the boundary).  A
 * write lands in that slack only within 31 bytes of the break; past it the
 * fault is real.  user/prot.c accounts for the slack when it probes.
 *
 * mpu_region/mpu_disable are not atomic with respect to the tick.  That is
 * fine: a handler taken mid-update runs privileged and access to RAM and
 * MMIO does not depend on these regions, and process_tick only reschedules
 * on a user frame. */
/* Set by the first call on each core: see the note in plat_init about why
 * the MPU is not switched on during boot.  Per core because the MPU, its
 * MAIR and MPU_CTRL are per-core registers: core 1 that skipped this would
 * run its tasks with no regions at all, i.e. with the whole flat address
 * space reachable from user mode. */
static int mpu_on[MAX_CPUS];

void plat_fault_idle_unprotect(void)
{
    mmio_write32(ARM_MPU_CTRL, 0);
    __asm__ volatile("dsb" ::: "memory");
    __asm__ volatile("isb" ::: "memory");
    mpu_on[plat_cpu_id()] = 0;
    /* apply_protection() caches the window it programmed, and the hardware
     * no longer matches that cache.  A next task whose inputs happen to equal
     * the cached ones would otherwise skip the reprogram and run user code
     * with the MPU off (a sibling thread of the same process is the obvious
     * case).  Force one reprogram. */
    process_prot_invalidate();
}

void plat_task_protect(const plat_seg_t *segs, int n)
{
    uint32_t win_base = n > 0 ? segs[0].base : 0;
    uint32_t win_end = n > 0 ? segs[n - 1].top : 0;
    uint32_t wx = win_base;
    uint32_t brk, stack_low = win_end;
    uint32_t r;
    int cid = plat_cpu_id();
    int i = 0;
#if TOS_DIAG
    /* Only the one-shot summary below uses this; keep it out of the image
     * when the diagnostics are compiled out. */
    static int reported;
#endif

    if (cid < 0 || cid >= (int)MAX_CPUS)
        cid = 0;

    /* Read the pieces back out of the list, by position: code first, then
     * the heap, then the stack - and any of them may be missing.  This port
     * describes the task as code / data / stack anyway, so the list is not
     * being reinterpreted, it is being named. */
    if (i < n && segs[i].attr == PLAT_SEG_CODE)
        wx = segs[i++].top;
    brk = wx;
    if (i < n - 1)                      /* a data piece that is not the stack */
        brk = segs[i++].top;
    if (i < n)
        stack_low = segs[i].base;

    (void)win_end;

    /* wx is 32-byte aligned by user.ld; round up defensively so a stale
       script cannot turn the tail of .text into non-executable memory. */
    wx = (wx + ARM_MPU_MIN_SIZE - 1u) & ~(ARM_MPU_MIN_SIZE - 1u);
    if (wx > win_end)
        wx = win_end;

#if defined(TOS_ARM_MPU_V8)
    /* The heap ends where sbrk() has taken it, rounded up to the region
       granularity.  Clamped to the stack so a stale brk cannot make the two
       areas overlap - overlapping areas are the one thing this shape must
       not have. */
    brk = (brk + ARM_MPU_MIN_SIZE - 1u) & ~(ARM_MPU_MIN_SIZE - 1u);
    if (brk > stack_low)
        brk = stack_low;

    r = 0;
    r = mpu_area(r, win_base, wx, MPU_ATTR_CODE);
    r = mpu_area(r, wx, brk, MPU_ATTR_WINDOW);         /* data + heap */
    r = mpu_area(r, stack_low, win_end, MPU_ATTR_WINDOW);  /* stack */
#else
    (void)brk;

    /* The precise shape needs one block per zero bit-run at the area's
     * start, at both ends of the split - a 21 KiB image at wx-win_base =
     * 0x5420 costs 4 code blocks and 9 data blocks, against a budget of 7.
     * When it does not fit, a precise shape truncated at the budget would
     * leave the window's upper half (the stack) uncovered and the first
     * push would fault with no explanation.  So measure first and fall back
     * to one whole-window RWX area, which still bounds the task to its own
     * window and keeps the stack guard: less protection, but a task that
     * runs and a message that says why. */
    if (mpu_blocks(win_base, wx) + mpu_blocks(wx, win_end) <= 7) {
        r = 0;
        r = mpu_area(r, win_base, wx, MPU_ATTR_CODE);
        r = mpu_area(r, wx, win_end, MPU_ATTR_WINDOW);
    } else {
        static int warned;

        r = 0;
        r = mpu_area(r, win_base, win_end, MPU_ATTR_WINDOW_RWX);
        if (!warned) {
            warned = 1;
            kprintf("[mpu] window needs %u+%u blocks (budget 7): code is "
                    "writable and executable for this task\n",
                    (unsigned)mpu_blocks(win_base, wx),
                    (unsigned)mpu_blocks(wx, win_end));
        }
    }
#endif
    /* How many regions the areas above actually used.  Counted before the
       disable loop: after it every index is 7, and reporting that (as this
       line used to) says nothing about the shape that was programmed. */
    uint32_t used = r;
    while (r < 7)
        mpu_disable(r++);

    /* A stack that grows past its bottom hits this block: user mode has no
       access, the kernel still does.  Its size is the hole process.c keeps
       between the break and the stack, so no legitimate heap write lands
       here.
       PMSAv8 splits that hole: the top ARM_STACK_LANDING bytes are left
       writable so an exception taken just after sp ran off the bottom can
       still push its frame (otherwise MSTKERR leaves no frame at all), and
       the lower part stays MPU_ATTR_GUARD so prot heap / prot stack still
       fault.  ARMv7-M and M0+ keep the whole hole denied. */
#if defined(TOS_ARM_MPU_V8)
    mpu_region(6, stack_low - ARM_STACK_LANDING, ARM_STACK_LANDING,
               MPU_ATTR_WINDOW);
    mpu_region(7, stack_low - PLAT_HEAP_GUARD,
               PLAT_HEAP_GUARD - ARM_STACK_LANDING, MPU_ATTR_GUARD);
#else
    mpu_region(7, stack_low - PLAT_HEAP_GUARD, PLAT_HEAP_GUARD,
               MPU_ATTR_GUARD);
#endif

    if (!mpu_on[cid]) {
        mpu_on[cid] = 1;
#if defined(TOS_ARM_MPU_V8)
        /* Attribute byte 0 (the only one the task regions index) is normal,
           non-cacheable memory: the M33 in the RP2350 has no data cache and
           the panel's DMA reads row buffers straight out of SRAM, so there
           is nothing to keep coherent.  Written here rather than at boot so
           that the ROM's own regions never see a changed attribute. */
        mmio_write32(ARM_MPU_MAIR0, 0x44444444u);
        mmio_write32(ARM_MPU_MAIR1, 0x00000000u);
#endif
        mmio_write32(ARM_MPU_CTRL,
                     ARM_MPU_CTRL_ENABLE | ARM_MPU_CTRL_PRIVDEFENA);
    }

#if TOS_DIAG
    if (!reported) {
        reported = 1;
        kprintf("[mpu] type=%x win=%x..%x wx=%x brk=%x stk=%x..%x regions=%u\n",
                (unsigned)mmio_read32(ARM_MPU_TYPE),
                (unsigned)win_base, (unsigned)win_end, (unsigned)wx,
                (unsigned)brk,
                (unsigned)(stack_low - PLAT_HEAP_GUARD), (unsigned)stack_low,
                (unsigned)used);
    }
#endif

    __asm__ volatile("dsb" ::: "memory");
    __asm__ volatile("isb" ::: "memory");
}

#else /* M0+ or TOS_ARM_NO_MPU: user tasks run unprivileged but unprotected. */

void plat_fault_idle_unprotect(void)
{
}

void plat_task_protect(const plat_seg_t *segs, int n)
{
    (void)segs; (void)n;
}

#endif

/* First argument of a user entry point.  On ARM the core pops r0 from the
 * hardware frame, so the value has to land there as well as in the regs_t
 * view that a syscall would later read. */
void plat_frame_set_arg(regs_t *frame, uint32_t arg)
{
    frame->r0 = arg;
    if (frame->hw)
        ((uint32_t *)(uintptr_t)frame->hw)[ARM_HW_R0] = arg;
}

void plat_prepare_user_frame(regs_t *frame, uint32_t entry, uint32_t sp)
{
    memset(frame, 0, sizeof(*frame));

    /* The hardware frame (32 bytes) sits *below* whatever process.c packed
       on the user stack (argc/argv), and sp points just under it.  The core
       pops those 32 bytes on the exception return that starts the task, so
       the first instruction sees sp pointing at [argc][argv..][NULL]. */
    uint32_t *hw = (uint32_t *)((sp - ARM_HW_SIZE) & ~7u);
    memset(hw, 0, ARM_HW_SIZE);
    hw[5] = 0;                             /* lr: returning from main exits */
    hw[6] = entry | 1u;                    /* pc: Thumb bit must be set     */
    hw[7] = ARM_XPSR_THUMB;                /* xpsr                          */

    frame->hw = (uint32_t)hw;
    frame->pc = hw[6];
    frame->xpsr = hw[7];
    frame->lr = 0;
    frame->exc_return = ARM_EXC_RET_THREAD;

    /* arm_enter_user restores MSP from this.  A task that has never run has
       no kernel frame of its own, so start from the top of the kernel stack
       of whichever core prepares it: the next trap overwrites whatever is
       below it anyway, and a task may start on either core. */
    frame->kern_sp = CPU_KSTACK_TOP((uint32_t)plat_cpu_id());
}

/* Called from arm_resume with the frame about to be restored: record
 * whether it belongs to a kernel thread, so the resume path leaves
 * CONTROL.nPRIV clear for it.  This is the only place that knows both the
 * frame and the task being resumed, and it runs on the core that is about
 * to execute it. */
regs_t *arm_frame_priv(regs_t *f)
{
    /* A task frame already carries the right mode: kernel frames are built
     * with priv = 1, user frames with 0.  The one exception is the fault-idle
     * trampoline: it runs kernel code on a kernel stack while no task is
     * current, so process_current_is_kernel() answers "no" and the old
     * unconditional write sent it to Thread mode with nPRIV = 1.  On the M33
     * the MPU then denies the kernel text it is executing and the stack it is
     * using - an immediate fault whose exception frame cannot even be stacked
     * (PSP is outside the window), i.e. a lockup instead of the fix.  Name
     * that frame explicitly instead of OR-ing every frame's priv, so a stale
     * privileged bit can never leak into a user task. */
    int idle = (f == &g_fault_idle_frame[plat_cpu_id() & 1u]);

    f->priv = (process_current_is_kernel() || idle) ? 1u : 0u;

    /* The kernel stack is PER CORE (CPU_KSTACK_TOP(id)), and this is the last
     * moment before arm_resume moves f->kern_sp into MSP.  A user frame's
     * kern_sp is chosen when the frame is prepared - plat_prepare_user_frame()
     * stamps the preparing core's stack top, and a frame that blocked keeps
     * whatever its last trap recorded - but the task may be picked by the
     * OTHER core (sched_pick is per-CPU and a READY task can run anywhere).
     * Resuming it there leaves two cores carving frames out of one
     * kernel-stack block: they overwrite each other's saved registers, and
     * the loser's stack walks down through the neighbour's block and into
     * .bss below the pool.  That is the `sp=0x2001bf40` panic (inside cpu1's
     * block, reported by cpu0's kstack_check) and the `sp=exc=lr=0x2001058c`
     * dump that follows it - 0x2001058c is &proc_lock, the first .bss object
     * under the pool, so the next exception entry stacks its frame over the
     * process table and fails with MSTKERR, leaving pc=0.
     *
     * Re-base it to THIS core's stack top.  Only user frames: a Handler-mode
     * or kernel-thread frame (EXC_RETURN without bit 2) is unwound from MSP
     * itself, so its kern_sp must keep pointing at the frame it was built on.
     * For a user frame the hardware frame comes back from PSP (f->hw), so MSP
     * is pure scratch - nothing on it has to survive the exception return. */
    if (frame_is_user(f))
        f->kern_sp = CPU_KSTACK_TOP((uint32_t)plat_cpu_id());

    return f;
}

/* The kernel-thread counterpart of plat_prepare_user_frame(): a hardware
 * frame on the thread's own pool stack, entered through Thread mode on PSP
 * like a user task but with CONTROL.nPRIV left at 0 (see arm_frame_priv).
 * The thread runs with the kernel's privileges - it is kernel code - and
 * nothing else can reach its stack; it gives up the CPU only at an SVC
 * (sleep/yield/exit), because the tick refuses to switch away from it. */
void plat_prepare_kernel_frame(regs_t *frame, uint32_t entry, uint32_t a0,
                               uint32_t a1, uint32_t stack_top)
{
    uint32_t *hw = (uint32_t *)((stack_top - ARM_HW_SIZE) & ~7u);

    memset(frame, 0, sizeof(*frame));
    memset(hw, 0, ARM_HW_SIZE);
    hw[ARM_HW_R0 / 4]     = a0;
    hw[ARM_HW_R1 / 4]     = a1;
    hw[ARM_HW_LR / 4]     = 0;              /* returning from entry exits  */
    hw[ARM_HW_PC / 4]     = entry | 1u;     /* Thumb bit must be set       */
    hw[ARM_HW_XPSR / 4]   = ARM_XPSR_THUMB;

    frame->hw = (uint32_t)hw;
    frame->r0 = a0;
    frame->r1 = a1;
    frame->pc = hw[ARM_HW_PC / 4];
    frame->xpsr = hw[ARM_HW_XPSR / 4];
    frame->exc_return = ARM_EXC_RET_THREAD;
    frame->priv = 1;
    frame->kern_sp = CPU_KSTACK_TOP((uint32_t)plat_cpu_id());
}

/* Diagnostics for the kernel-thread selftest: 1 when the caller is running
 * in privileged Thread mode.  A kernel thread must answer 1; a user task 0.
 * CONTROL is readable from both, so this does not fault either way. */
int plat_thread_is_privileged(void)
{
    uint32_t c;

    __asm__ volatile("mrs %0, control" : "=r"(c));
    return (c & 1u) == 0;
}

/* ARM syscall convention: r0 = number, r1/r2/r3 = arguments, r0 = result.
 * These live in the hardware-frame copy. */
void plat_frame_get_syscall(const regs_t *r, syscall_t *sc)
{
    sc->nr = r->r0;
    sc->a0 = r->r1;
    sc->a1 = r->r2;
    sc->a2 = r->r3;
}

void plat_frame_set_ret(regs_t *r, uint32_t val) { r->r0 = val; }
uint32_t plat_frame_get_ret(const regs_t *r)    { return r->r0; }

uint32_t plat_frame_get_user_sp(const regs_t *r)
{
    /* The core stacked the exception frame on the PSP, so the user sp before
     * the trap is one frame above the copy start.S keeps. */
    return r->hw + ARM_HW_SIZE;
}

uint32_t plat_frame_pc(const regs_t *r)
{
    return r->pc;
}

int plat_fault_is_user(void *frame)
{
    return frame_is_user((const regs_t *)frame);
}

/* Implemented in start.S. */
extern void arm_enter_user(void *frame) __attribute__((noreturn));

void plat_enter_user(void *frame)
{ arm_enter_user(frame);
}

void plat_set_kernel_stack(uint32_t top)
{
    /* MSP is per core, and a task that migrates to the other core carries a
     * frame whose kern_sp was recorded on the core it last ran on.  Restoring
     * that value would point MSP into the other core's stack, and the next
     * trap there would push its frame on top of whatever that core was
     * doing - measured on the RP2350 as the shell dying with a corrupted
     * buffer pointer a second after boot, because the two cores had been
     * stacking exceptions in the same kernel-stack block.
     *
     * So: whenever the scheduler installs a task on this CPU, rewrite the
     * frame's kernel stack to this CPU's.  The port hook exists for exactly
     * this; the plain ARM behaviour of "MSP comes from the vector table and
     * never changes" is only true on one core. */
    regs_t *r = process_current_frame();

    if (r)
        r->kern_sp = top;
}

/* Optional board hook, run inside the panic loop.  A pointer instead of a
 * weak symbol because the C compilers used here do not all implement
 * __attribute__((weak)), and a board that does not set it keeps the old
 * behaviour exactly.  The rp2350 port points this at a Ctrl-D poll so a
 * dead kernel can still be pushed back into the ROM bootloader without
 * physical access to the BOOTSEL button. */
void (*g_panic_poll)(void);

/* USBCTRL (IRQ 14) body.  The vector table is shared by every ARM board, so
 * the stub in start.S cannot name a board symbol; the port that owns the
 * controller installs its handler here.  Boards without USB leave it NULL
 * and the vector just returns. */
void (*g_usb_irq_handler)(void);

void arm_usbctrl_irq_c(void)
{
    if (g_usb_irq_handler)
        g_usb_irq_handler();
}

void plat_panic_halt(void)
{
    for (;;) {
        if (g_panic_poll) {
            g_panic_poll();
            /* Spin instead of WFI: a panic can happen with interrupts
             * masked (early init, or a fault inside a critical section),
             * and WFI would then never wake to poll the console again. */
            for (volatile int i = 0; i < 200; i++)
                ;
        } else {
            __asm__ volatile("wfi");
        }
    }
}

/* Thumb/ARM profile as compiled, not as the board might wish. */
const char *plat_cpu_isa(void)
{
#if defined(__ARM_ARCH_8M_MAIN__)
    return "thumbv8m.main";
#elif defined(__ARM_ARCH_8M_BASE__)
    return "thumbv8m.base";
#elif defined(__ARM_ARCH_7M__)
    return "thumbv7m";
#elif defined(__ARM_ARCH_6M__)
    return "thumbv6m";
#else
    return "arm";
#endif
}


