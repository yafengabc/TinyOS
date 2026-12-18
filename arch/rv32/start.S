/*
 * TinyOS RV32 entry point and trap vector.
 *
 * QEMU virt memory map (rv32):
 *   0x80000000  RAM (128 MiB by default)
 *   0x10000000  16550 UART0
 *   0x02000000  CLINT (mtime at +0xBFF8, mtimecmp at +0x4000)
 *
 * The kernel runs in machine mode; user programs run in U-mode and enter
 * the kernel through ecall.  There is no MMU, so U-mode is kept out of
 * kernel memory by PMP (which, in the flat model, grants the whole address
 * space: see plat_init in arch/rv32/platform.c).
 */

/* How many CPUs this build supports.  The build passes -DTOS_MAX_CPUS for an
 * SMP target (qemu-virt with -smp 2); everything else is 1 and none of the
 * multi-core code below is assembled. */
#ifndef TOS_MAX_CPUS
#define TOS_MAX_CPUS 1
#endif

/* Bytes of kernel stack per CPU.  Must match KSTACK_BYTES in kernel/cpu.h -
 * cpu_init() compares the reserved pool against the constant and panics on a
 * mismatch, because a mismatch does not fail to link: it moves the overflow
 * guard word into whatever happens to sit below the stack.
 *
 * Default 16 KiB; the C3 and Hazard3 targets set `kstack = 8k` (measured
 * high-water 1.7 KiB on the C3, and the deepest kernel path is a trap frame
 * plus a syscall - `py` recurses on the user stack).  Keep it a power of two:
 * the entry code scales the hart id by this size (KSTACK_SHIFT below). */
#ifndef TOS_KSTACK_BYTES
#define TOS_KSTACK_BYTES 16384
#endif

/* The entry code shifts hart ids, so the size has to be a power of two. */
#if TOS_KSTACK_BYTES == 8192
#define KSTACK_SHIFT 13
#elif TOS_KSTACK_BYTES == 16384
#define KSTACK_SHIFT 14
#elif TOS_KSTACK_BYTES == 32768
#define KSTACK_SHIFT 15
#elif TOS_KSTACK_BYTES == 65536
#define KSTACK_SHIFT 16
#else
#error "TOS_KSTACK_BYTES must be 8192, 16384, 32768 or 65536"
#endif

    .section .text.entry, "ax"
    .globl _start
_start:
    /* Force MIE off.  Reset does mask it, but the ESP32-C3's ROM hands
       over with mstatus.MIE = 1 (seen on the real chip: ticks arrived
       during early kmain), so this is not redundant - it normalizes both
       boards to a known state.  MIE comes back in sched_idle().  Writing
       the mie CSR itself would be the obvious belt-and-braces, but the
       ESP32-C3 has no mie CSR at all - the esp-riscv core routes every
       peripheral line through INTMTX and gates it with mstatus alone,
       and touching 0x304 is an illegal instruction (verified on the real
       chip, scripts/esp-c3/csr.S). */
    csrci   mstatus, 8

    /* Which hart are we?  Every hart starts here at reset, so the boot hart
       has to be singled out before it clears .bss - a second hart doing that
       concurrently would wipe memory the first one is already using. */
    csrr    t0, mhartid
    bnez    t0, .Lsecondary

#if defined(TOS_SECONDARY_HOLD)
    /* Boards that launch their secondaries from plat_start_cpu() must keep
     * them off until then.  On the ESP32-P4 the core-1 reset bit and the
     * core-1 boot-address register live in the always-on domain and survive
     * a chip reset, so a boot after a previous kick starts with core 1 out
     * of reset and pointed at the old image - it then runs whatever is in
     * SRAM while the ROM is loading the new one.  Hold it in reset and drop
     * the stale address before .bss is cleared. */
    li      t0, 0x500E60C0              /* HP_SYS_CLKRST_HP_RST_EN0      */
    lw      t1, 0(t0)
    ori     t1, t1, 0x100               /* RST_EN_CORE1_GLOBAL |         */
    sw      t1, 0(t0)
    li      t0, 0x50110164              /* core-1 boot address           */
    sw      zero, 0(t0)
#endif

    /* Park a secondary hart.  QEMU virt passes the hart id in a0 (0 on
       the one that matters); the C3's ROM hands over a0 = 17 - it is not
       a hart id at all - so this must not be the only thing deciding
       whether to continue.  mhartid is the real answer and is 0 on every
       single-hart board here. */

    .option push
    .option norelax
    la      sp, __kernel_stack_top
    .option pop

    /* Clear .bss (covers the kernel stack: it is .bss space). */
    .option push
    .option norelax
    la      t0, __bss_start
    la      t1, __bss_end
    .option pop
1:
    bgeu    t0, t1, 2f
    sw      zero, 0(t0)
    addi    t0, t0, 4
    j       1b
2:
#ifdef TOS_COPY_DATA
    /* Loaded-image boards (RP2350 RISC-V) are started by a ROM that only
       jumps to the entry point: .text runs in place from flash, but .data
       has to be moved from its flash LMA to its SRAM VMA here, before any
       global is read.  The RP2350 XIP window is plain memory, so this is a
       word copy from one address to another.  Both ends are 4-byte aligned
       and the section is padded to a word by the board's linker script. */
    .option push
    .option norelax
    la      t0, __data_load
    la      t1, __data_start
    la      t2, __data_end
    .option pop
3:
    bgeu    t1, t2, 4f
    lw      t3, 0(t0)
    sw      t3, 0(t1)
    addi    t0, t0, 4
    addi    t1, t1, 4
    j       3b
4:
#endif

    .option push
    .option norelax
    la      t0, trap_vectors
    .option pop
    csrw    mtvec, t0

#if TOS_XIP_CODE_OFFSET
#ifdef TOS_XIP_C6
    /* C6: the I/D shared 0x42000000 window is backed by an MSPI MMU whose
     * item registers are at SPI0 + 0x37C (content) / 0x380 (index).  An
     * entry is (flash_offset >> 16) | SOC_MMU_VALID (bit 9).  The boot stub
     * lives in SRAM and must not fetch through the window until the cache is
     * re-enabled with our mapping. */
    call    xip_map_window_c6
#else
    /* Map the IROM window onto the code half of the image.
     *
     * 0x42000000 is pure translation on this chip: one 4-byte MMU entry per
     * 64 KiB page at 0x600C5000, entry = physical address / 64 KiB, 0x100 =
     * unmapped.  The ROM's own helpers (Cache_Ibus_MMU_Set,
     * spi_flash_enable_cache) report success without changing anything here,
     * so the table is written directly.  All of it checked on hardware,
     * scripts/esp-c3/irom.S.
     *
     * This runs from RAM, before the window resolves, so it uses no literal
     * pool, no data and no calls into flash. */

    /* 1. cache owner/mode/enable.  The table alone is not enough: the
     *    instruction path stays shut until this has run. */
    li      t0, 0x400004c8          /* ROM_Boot_Cache_Init */
    jalr    ra, t0, 0

    /* 2. the two gate bits.  ICACHE_ENABLE resets to 0 and
     *    ICACHE_SHUT_IBUS/DBUS reset to 1, which is why a mapping written
     *    without them leaves the first fetch hanging forever. */
    li      t0, 0x600C4000
    lw      t1, 0(t0)
    ori     t1, t1, 1
    sw      t1, 0(t0)

    li      t0, 0x600C4004
    lw      t1, 0(t0)
    andi    t1, t1, -4              /* clear SHUT_IBUS | SHUT_DBUS */
    sw      t1, 0(t0)

    /* 3. the table, then drop whatever the cache picked up under the ROM's
     *    mapping. */
    call    xip_map_window
    li      t0, 0x400004d8          /* Cache_Invalidate_ICache_All */
    jalr    ra, t0, 0
#endif

    /* 4. hand the trap vector to the real table before anything can trap.
     *    The ESP cores run mtvec in vectored mode (the C6 must be told with
     *    mode=1), so a stale base sends an interrupt to base + 4*code
     *    instead of the handler. */
    .option push
    .option norelax
    la      t0, trap_vectors
    .option pop
#ifdef TOS_XIP_C6
    ori     t0, t0, 1
#endif
    csrw    mtvec, t0
#endif  /* TOS_XIP_CODE_OFFSET */

    /* Into the kernel.  Everything from here on executes out of flash. */
    call    kmain

park:
    wfi
    j       park

/* -------------------------------------------------------------------- */
/* Secondary harts: wait for the boot CPU to say the kernel is usable,   */
/* then join the scheduler.  They must not touch .bss or any kernel      */
/* structure before that - the boot CPU is still clearing .bss.          */

.Lsecondary:
#if !defined(TOS_SECONDARY_LAUNCHED)
    la      t0, cpu_release
    li      t1, 0x534D5031              /* "SMP1", see kernel/cpu.c */
1:  lw      t2, 0(t0)
    bne     t2, t1, 1b
    fence   rw, rw                      /* acquire: cpu.c wrote this last */
#else
    /* This board starts its secondaries itself, from plat_start_cpu(), after
     * the kernel, .bss and the timer are up - so a released hart has nothing
     * to wait for.  A RAM flag is also the wrong handoff here: the boot
     * CPU's L1 D-cache may still hold it dirty while this hart reads SRAM.
     * The boot-register write is ordered by the ROM's own loop.
     *
     * Clear the boot register on the way in: the ROM has already consumed
     * it, and leaving it set means the next chip reset starts this hart
     * pointed at a half-loaded image (the register is always-on). */
    li      t0, 0x50110164
    sw      zero, 0(t0)
    fence   rw, rw
#endif

    .option push
    .option norelax
    la      sp, __kernel_stack_top
    .option pop
    csrr    t0, mhartid
    slli    t0, t0, KSTACK_SHIFT
    sub     sp, sp, t0                  /* this hart's own kernel stack */

#if TOS_MAX_CPUS > 1
    .option push
    .option norelax
    la      t0, trap_vectors_h1
    .option pop
    csrw    mtvec, t0
#endif

    call    cpu_secondary_main          /* never returns */
    j       park

/* -------------------------------------------------------------------- */
/* Trap frame layout shared with C (arch/rv32/regs.h):                  */
/*     0..124   x0..x31 (offset == 4 * register number)                 */
/*   128        mepc                                                    */
/*   132        mstatus                                                 */
/*   136        mcause                                                  */
/*   140        mtval                                                   */
/*   = 144 bytes, 16-byte aligned                                       */
/*                                                                      */
/* Two stacks meet here.  A trap from U-mode switches to the kernel      */
/* stack before pushing the frame; a trap from M-mode (timer interrupt   */
/* while a syscall runs, or a kernel bug) pushes onto whichever kernel   */
/* stack is already in use, which is what makes nesting safe.  A trap    */
/* clears mstatus.MIE in hardware, so the entry sequence itself cannot   */
/* be interrupted and may use t0 as scratch.                            */

    .equ FRAME_SIZE, 144

    .section .text.trap, "ax"
    .align 4
    .globl trap_entry

/* Vectored trap table.  The ESP32-C3 hard-wires mtvec to vectored mode
 * (verified on the real chip: writing 0x403800c0 reads back 0x40380001)
 * and its base must be 256-byte aligned - anything below that gets
 * zeroed, which silently redirects every synchronous exception to the
 * 256-byte boundary.  QEMU virt accepts vectored mode as well, so both
 * boards share this table: cause 0 (all synchronous exceptions) enters
 * through the base, interrupts enter at base + 4*cause.  Every slot
 * jumps to the same handler because the C side dispatches on mcause.
 * Entries are forced to 4 bytes with norvc: the assembler would shrink
 * `j` to 2-byte c.j, and base + 4*cause then lands mid-table (seen on
 * the real C3: an arriving tick was re-routed into the sync handler). */
    .option push
    .option norvc
    .balign 256
    .globl trap_vectors
trap_vectors:
    j       trap_entry_h0           /* 0: synchronous exceptions land here */
    .rept 31
    j       trap_entry_h0
    .endr
    .option pop

#if TOS_MAX_CPUS > 1
/* A second hart needs its own 256-byte table: mtvec is a per-hart CSR, and
 * the entry has to know which kernel stack to switch to.  The two tables are
 * emitted back to back so one NAPOT PMP entry covers both. */
    .option push
    .option norvc
    .balign 256
    .globl trap_vectors_h1
trap_vectors_h1:
    j       trap_entry_h1
    .rept 31
    j       trap_entry_h1
    .endr
    .option pop
#endif

/* One trap entry per hart.
 *
 * `kstack` is the top of that hart's kernel stack, an absolute expression the
 * linker folds into the la - which is what lets the entry switch stacks with
 * a single scratch register.  The sequence is: park t0 in mscratch (the only
 * place a trap may write before it has a stack), load the stack top, stash
 * the interrupted sp just above the frame, then recover t0 from mscratch. */
    .macro TRAP_ENTRY name, kstack
\name:
    /* mscratch holds this hart's ktask state (process.c):
     *   0 = running flag, 4 = saved t1, 8 = saved t2.
     * A trap has no stack to spill to, and reading mhartid would need a
     * second scratch register, so the state is reached through mscratch
     * itself.  Parking t1 there and t0 in the state keeps every interrupted
     * register recoverable before the frame is built. */
    csrrw   t1, mscratch, t1        /* t1 = state, mscratch = old t1 */
    sw      t2, 8(t1)               /* old t2 */
    lw      t2, 0(t1)               /* this hart's ktask flag */
    csrrw   t0, mscratch, t0        /* t0 = old t1, mscratch = old t0 */
    sw      t0, 4(t1)               /* old t1 */
    bnez    t2, .Lm_\name

    /* Decide by the interrupted stack, not mstatus.MPP: the P4 can leave a
     * user task executing in M-mode on the user stack after a CLIC return
     * that did not take the U bit, and MPP then says M for a trap that is
     * really a user task.  A stack inside the user area always means the
     * user path (switch to the kernel stack); a kernel stack means the
     * M-mode path.  Same rule as the mret side in .Lrestore. */
#ifdef TOS_KERNEL_HIMEM
    .option push
    .option norelax
    la      t0, __app_base
    .option pop
    bltu    sp, t0, .Lm_\name      /* below the user area: kernel */
    .option push
    .option norelax
    la      t0, __kernel_base
    .option pop
    bgeu    sp, t0, .Lm_\name      /* at/above the image: kernel */
    j       .Luser_\name           /* inside [app_base, kernel_base): user */
#else
    .option push
    .option norelax
    la      t0, __app_base
    .option pop
    bgeu    sp, t0, .Luser_\name
#endif

    /* ---- trap from M-mode: the current stack is already a kernel one --- */
.Lm_\name:
    addi    sp, sp, -FRAME_SIZE
    csrr    t0, mscratch            /* original t0 */
    sw      t0, 20(sp)              /* frame->x5 */
    addi    t0, sp, FRAME_SIZE
    sw      t0, 8(sp)               /* frame->sp = sp at trap */
    csrw    mscratch, t1            /* state back for the next trap */
    lw      t2, 8(t1)
    lw      t1, 4(t1)
    j       .Lsave

.Luser_\name:
    /* ---- trap from U-mode: switch to this hart's kernel stack --------- */
    .option push
    .option norelax
    la      t0, \kstack
    .option pop
    sw      sp, -4(t0)              /* park the interrupted sp */
    addi    sp, t0, -(FRAME_SIZE + 16)
    lw      t0, (FRAME_SIZE + 12)(sp)
    sw      t0, 8(sp)               /* frame->sp = user sp */
    csrr    t0, mscratch            /* original t0 */
    sw      t0, 20(sp)              /* frame->x5 */
    csrw    mscratch, t1            /* state back for the next trap */
    lw      t2, 8(t1)
    lw      t1, 4(t1)
    j       .Lsave
    .endm

    TRAP_ENTRY trap_entry_h0, __kernel_stack_top
#if TOS_MAX_CPUS > 1
    TRAP_ENTRY trap_entry_h1, __kernel_stack_top - (1 << KSTACK_SHIFT)
#endif

.Lsave:
    sw      x1,    4(sp)
    sw      x3,   12(sp)            /* gp (unused, but keep the frame whole) */
    sw      x4,   16(sp)            /* tp */
    sw      x6,   24(sp)
    sw      x7,   28(sp)
    sw      x8,   32(sp)
    sw      x9,   36(sp)
    sw      x10,  40(sp)
    sw      x11,  44(sp)
    sw      x12,  48(sp)
    sw      x13,  52(sp)
    sw      x14,  56(sp)
    sw      x15,  60(sp)
    sw      x16,  64(sp)
    sw      x17,  68(sp)
    sw      x18,  72(sp)
    sw      x19,  76(sp)
    sw      x20,  80(sp)
    sw      x21,  84(sp)
    sw      x22,  88(sp)
    sw      x23,  92(sp)
    sw      x24,  96(sp)
    sw      x25, 100(sp)
    sw      x26, 104(sp)
    sw      x27, 108(sp)
    sw      x28, 112(sp)
    sw      x29, 116(sp)
    sw      x30, 120(sp)
    sw      x31, 124(sp)

    csrr    t0, mepc
    sw      t0, 128(sp)
    csrr    t0, mstatus
    sw      t0, 132(sp)
    csrr    t0, mcause
    sw      t0, 136(sp)
    csrr    t0, mtval
    sw      t0, 140(sp)

#ifdef TOS_RV32_CLIC
    /* Push this trap's entry type (mcause[31]) on the hart's nesting
     * stack, reached through mscratch (ktask_cpu_t, process.c).  The
     * return path needs the entry type of the trap it is exiting, and
     * sched_idle() can enable interrupts inside a handler, so a nested
     * tick must not be mistaken for the outer trap's type. */
    lw      t0, 136(sp)
    srli    t0, t0, 31              /* 0 exception, 1 interrupt */
    csrr    t1, mscratch
    lw      t2, 12(t1)              /* depth */
    li      t3, 8
    bgeu    t2, t3, .Lkind_push_full
    slli    t3, t2, 2
    add     t3, t1, t3
    sw      t0, 16(t3)
    addi    t2, t2, 1
    sw      t2, 12(t1)
.Lkind_push_full:
#endif
    mv      a0, sp
    call    trap_handler

    /* trap_handler returns the frame to resume on (exec and exit can
       replace it with a parent's saved frame). */
    mv      sp, a0
    j       .Lrestore

/* First entry of a kernel thread.  The generic M-mode restore derives sp
 * from the frame address, which for a ktask is proc_t.saved in .bss; this
 * stub switches to the thread's own stack before any C code runs, then
 * enables interrupts.  a0/a1 are still the function and its argument. */
    .section .text.trap, "ax"
    .align 4
    .globl ktask_start_stub
ktask_start_stub:
    .option push
    .option norelax
    la      sp, ktask_entry_sp
    .option pop
    csrr    t0, mhartid             /* this hart's slot */
    slli    t0, t0, 2
    add     sp, sp, t0
    lw      sp, 0(sp)
    csrsi   mstatus, 8
    .option push
    .option norelax
    la      t0, ktask_trampoline    /* XIP, farther than a JAL reaches */
    .option pop
    jr      t0

/* -------------------------------------------------------------------- */
/* Resume a frame: restore CSRs and registers, then mret.  a0 hands the  */
/* frame in (sp follows it).  Shared with plat_enter_user(), which is    */
/* how the very first user program is started.                          */

    .globl rv32_enter_user
rv32_enter_user:
    /* Mask first, move sp second.  Between those two instructions sp already
     * points at a frame that lives in the process table, while mstatus.MPP
     * still says "came from M-mode" - a tick landing there pushes its frame
     * on top of that table entry, and process_tick() sees a kernel stack
     * pointer outside the kernel stack ("kstack oob sp=8009daa4", pid 1,
     * at boot and at every first exec of a fresh program).  Widening the
     * window to 400k iterations reproduced it three times out of three;
     * with this instruction the same window is silent.  mret takes MIE from
     * the frame, so nothing here survives the mret that ends .Lrestore. */
    csrci   mstatus, 8
    mv      sp, a0
    /* fall through */

.Lrestore:
#ifdef TOS_RV32_CLIC
    /* Fetch the entry type of the trap being exited from the per-hart
     * nesting stack (0 = exception when entered directly, e.g. the very
     * first rv32_enter_user()).  Live mcause is not enough: sched_idle()
     * enables interrupts inside a handler, and a nested tick leaves the
     * live mcause interrupt-typed even when the outer trap is an ecall. */
    csrr    t6, mscratch
    lw      t5, 12(t6)
    beqz    t5, .Lkind_none
    addi    t5, t5, -1
    sw      t5, 12(t6)
    slli    t5, t5, 2
    add     t6, t6, t5
    lw      t6, 16(t6)
    j       .Lkind_got
.Lkind_none:
    li      t6, 0
.Lkind_got:
#endif
    lw      t0, 128(sp)
    csrw    mepc, t0

    /* The interrupted stack decides the privilege: the P4's CLIC can
     * leave a user task executing in M-mode for one trap, so mstatus.MPP
     * is not trusted.  A stack inside [__app_base, __kernel_base) means
     * user; anything else is kernel. */
    lw      t0, 132(sp)             /* frame mstatus */
    lw      t1, 136(sp)             /* frame mcause  */
    lw      t2,   8(sp)             /* interrupted sp */
#ifdef TOS_KERNEL_HIMEM
    .option push
    .option norelax
    la      t3, __app_base
    .option pop
    bltu    t2, t3, 9f              /* below the user area: kernel */
    .option push
    .option norelax
    la      t3, __kernel_base
    .option pop
    bgeu    t2, t3, 9f              /* at/above the image: kernel */
    j       1f                      /* user stack -> U */
9:  /* kernel stack: MPP = M, keep the frame's MPIE (it may have been inside
     * a critical section), unwind the frame */
    li      t3, 0x00001800
    or      t0, t0, t3
    li      t2, 0x30000000
    addi    t3, sp, FRAME_SIZE
    sw      t3,   8(sp)             /* frame->sp = frame + FRAME_SIZE */
    j       2f
#else
    .option push
    .option norelax
    la      t3, __app_base
    .option pop
    bgeu    t2, t3, 1f              /* user stack -> U */
    /* kernel stack: MPP = M, keep the frame's MPIE, unwind the frame */
    li      t3, 0x00001800
    or      t0, t0, t3
    li      t2, 0x30000000
    addi    t3, sp, FRAME_SIZE
    sw      t3,   8(sp)
    j       2f
#endif
1:  /* User return: the user-frame contract is MPP=U and MPIE=1, whatever the
     * trap saved.  A frame saved inside an M-mode trap carries MPIE=0, and
     * restoring that ran the task with interrupts off for ever (OPEN-ITEMS
     * §40).  Build exactly that. */
    li      t0, 0x00000080          /* MPIE=1, MPP=U, everything else 0 */
    li      t2, 0
2:  sw      t0, 132(sp)
#ifdef TOS_RV32_CLIC
    /* mcause.interrupt (bit 31) must match the entry type of the trap
     * being returned from.  On this CLIC mret reloads mintstatus.MIL from
     * mcause[23:16] only when bit 31 is set, and a mismatched mret
     * corrupts the CLIC state (the next exception is never delivered and
     * the interrupt level can stay stuck).  A task resumed out of a tick
     * carries a frame saved by its last ecall, whose bit 31 is clear:
     * returning it with bit 31 clear left MIL at the tick's level and
     * killed all further ticks on that hart.
     *
     * Exception exit at MIL 0 keeps the interrupt bit clear.  An
     * exception taken at non-zero MIL (inside an interrupt handler)
     * returns at that MIL with the interrupt bit set.  Interrupt exit
     * sets the bit; an exception-saved frame gets MPIL cleared so it
     * resumes at MIL 0, while an interrupt-saved frame keeps its MPIL.
     * The cause code stays from the frame; MPP and the MPIE mirror are
     * overwritten from the privilege decision and mstatus below. */
    /* t6 = entry type of the trap being exited, from the nesting stack
     * pushed at trap entry (0 exception, 1 interrupt). */
    beqz    t6, .Lmc_exc
    li      t3, 0x80000000
    and     t4, t1, t3
    bnez    t4, .Lmc_irqset
    li      t3, 0x00ff0000
    not     t3, t3
    and     t1, t1, t3
.Lmc_irqset:
    li      t3, 0x80000000
    or      t1, t1, t3
    j       .Lmc_done
.Lmc_exc:
    csrr    t4, 0xfb1               /* mintstatus */
    srli    t4, t4, 24              /* MIL */
    beqz    t4, .Lmc_exc0
    li      t3, 0x00ff0000
    not     t3, t3
    and     t1, t1, t3
    slli    t4, t4, 16
    or      t1, t1, t4
    li      t3, 0x80000000
    or      t1, t1, t3
    j       .Lmc_done
.Lmc_exc0:
    li      t3, 0x80000000
    not     t3, t3
    and     t1, t1, t3
.Lmc_done:
    li      t3, 0x38000000          /* MPP + MPIE mirror */
    not     t3, t3
    and     t1, t1, t3
    or      t1, t1, t2
    slli    t3, t0, 20
    li      t4, 0x08000000
    and     t3, t3, t4
    or      t1, t1, t3
    sw      t1, 136(sp)
#else
    /* Standard trap return: keep the cause code, take MPP from t2 and the
     * MPIE mirror (bit 27) from the mstatus we are about to write, and
     * clear MPIL (bits 23:16): this kernel never nests interrupt levels,
     * so every return pops mintstatus.MIL to 0. */
    li      t3, 0x38ff0000
    not     t3, t3
    and     t1, t1, t3
    or      t1, t1, t2
    slli    t3, t0, 20
    li      t4, 0x08000000
    and     t3, t3, t4
    or      t1, t1, t3
    sw      t1, 136(sp)
#endif

    lw      x1,    4(sp)
    lw      x3,   12(sp)
    lw      x4,   16(sp)
    lw      x6,   24(sp)
    lw      x7,   28(sp)
    lw      x8,   32(sp)
    lw      x9,   36(sp)
    lw      x10,  40(sp)
    lw      x11,  44(sp)
    lw      x12,  48(sp)
    lw      x13,  52(sp)
    lw      x14,  56(sp)
    lw      x15,  60(sp)
    lw      x16,  64(sp)
    lw      x17,  68(sp)
    lw      x18,  72(sp)
    lw      x19,  76(sp)
    lw      x20,  80(sp)
    lw      x21,  84(sp)
    lw      x22,  88(sp)
    lw      x23,  92(sp)
    lw      x24,  96(sp)
    lw      x25, 100(sp)
    lw      x26, 104(sp)
    lw      x27, 108(sp)
    lw      x28, 112(sp)
    lw      x29, 116(sp)
    lw      x30, 120(sp)
    lw      x31, 124(sp)

    /* The two CSR writes and the mret are deliberately the last
     * instructions.  A CLIC interrupt can be taken with mstatus.MIE clear,
     * and a trap landing between the mcause write and the mret overwrites
     * mcause[29:28] with its own (M-mode) privilege; the outer mret would
     * then resume a user task privileged, which is how the P4 ended up
     * executing user code in M-mode (OPEN-ITEMS §39).  Two instructions of
     * window cannot be removed - a trap there is caught by the next one,
     * because the entry, from_user() and this routine all decide by the
     * interrupted stack. */
    lw      t0, 132(sp)
    csrw    mstatus, t0
    lw      t0, 136(sp)
    csrw    mcause, t0
    lw      x5,   20(sp)
    lw      sp,    8(sp)
    mret

/* -------------------------------------------------------------------- */

    .section .bss
    .balign 16
    .globl __kernel_stack
__kernel_stack:
    /* One stack per CPU, allocated statically: hart N gets
     * [__kernel_stack_top - (N+1)*KSTACK_SHIFT, __kernel_stack_top - N*KSTACK_SHIFT).
     * Sized from the same macro the trap entry uses, so the two cannot
     * drift apart the way they once did on i386. */
    .space (1 << KSTACK_SHIFT) * TOS_MAX_CPUS
    .globl __kernel_stack_top
__kernel_stack_top:

/* -------------------------------------------------------------------- */
/* XIP bring-up diagnostics.                                            */
/*                                                                      */
/* Lives in .text.boot, which the XIP linker script keeps in SRAM:      */
/* everything here has to work before the flash mapping exists, so it   */
/* uses no literal pool, calls nothing, and loads nothing.              */

#if TOS_XIP_CODE_OFFSET

    .section .text.boot, "ax"
    .align 4

#ifdef TOS_XIP_C6
/* xip_map_window_c6(): programme the C6 MSPI MMU and bring the L1 cache up.
 *
 * SPI0 MMU registers (from the ESP32-C6 register map / esp_hal_cache):
 *   0x60002384 SPI_MEM_MMU_POWER_CTRL  [4:3] page size (0 = 64 KiB)
 *   0x60002380 SPI_MEM_MMU_ITEM_INDEX
 *   0x6000237C SPI_MEM_MMU_ITEM_CONTENT  value | bit9 valid
 * EXTMEM 0x600C8004: bits 0/1 are SHUT_IBUS/DBUS (0 = enabled).
 * ROM entry points: Cache_Disable_ICache 0x40000690,
 * Cache_Invalidate_ICache_All 0x4000064c, Cache_Enable_ICache 0x40000694.
 *
 * The loop maps 64 consecutive 64 KiB pages (4 MiB) starting at
 * TOS_XIP_MAP_BASE, which covers the kernel code/rodata.
 */
xip_map_window_c6:
    mv      s0, ra                  /* ROM calls overwrite ra */

    li      t0, 0x40000690          /* Cache_Disable_ICache */
    jalr    ra, t0, 0

    li      t0, 0x60002384          /* SPI_MEM_MMU_POWER_CTRL */
    lw      t1, 0(t0)
    li      t2, 0xffffffe7          /* clear PAGE_SIZE bits 4:3 */
    and     t1, t1, t2
    sw      t1, 0(t0)

    li      t0, 0x60002380          /* MMU_ITEM_INDEX */
    li      t4, 0x6000237c          /* MMU_ITEM_CONTENT */
    li      t1, (TOS_XIP_MAP_BASE >> 16)
    ori     t1, t1, 0x200           /* SOC_MMU_VALID (bit 9) */
    li      t5, 0                   /* entry id */
    li      t2, 64                  /* pages */
    li      t3, 1
1:  sw      t5, 0(t0)
    sw      t1, 0(t4)
    add     t5, t5, t3
    add     t1, t1, t3
    addi    t2, t2, -1
    bnez    t2, 1b

    li      t0, 0x4000064c          /* Cache_Invalidate_ICache_All */
    jalr    ra, t0, 0

    li      t0, 0x600c8004          /* EXTMEM_L1_CACHE_CTRL */
    lw      t1, 0(t0)
    andi    t1, t1, -4              /* clear SHUT_IBUS | SHUT_DBUS */
    sw      t1, 0(t0)

    li      t0, 0x40000694          /* Cache_Enable_ICache(0) */
    li      a0, 0
    jalr    ra, t0, 0

    mv      ra, s0
    ret
#else
/* xip_map_window(): point the whole code window at the image.
 *
 * One entry per 64 KiB page; the entry holds the physical address divided by
 * the page size, not the address itself - writing the byte address makes the
 * window address a page number far past the end of the chip, and the first
 * fetch through it never completes (measured).  The page starts at
 * TOS_XIP_MAP_BASE; the code itself may sit at an offset inside it
 * (TOS_XIP_CODE_OFFSET). */
xip_map_window:
    li      t0, 0x600C5000
    li      t1, (TOS_XIP_MAP_BASE >> 16)
    li      t2, 56                  /* 3.5 MiB of code from the XIP base */
    li      t3, 1
1:  sw      t1, 0(t0)
    addi    t0, t0, 4
    add     t1, t1, t3
    addi    t2, t2, -1
    bnez    t2, 1b
    ret
#endif  /* TOS_XIP_C6 */

#endif  /* TOS_XIP_CODE_OFFSET */
