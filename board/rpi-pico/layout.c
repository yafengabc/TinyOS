#include "platform.h"
#include "board_config.h"

/* Board: Raspberry Pi RP2040 (Cortex-M0+).
 *
 * Code runs in place from XIP flash at 0x10000100 (the address the on-board
 * stage-2 jumps to, just past the 256-byte boot stage-2 at 0x10000000).  The
 * 264 KiB of on-chip SRAM at 0x20000000 holds .data/.bss and the kernel
 * stack; user programs are relocated into SRAM above them.
 *
 * The RP2040 has no MMU and no MPU: a user task runs unprivileged (so a fault
 * cannot corrupt the kernel) but with the whole flat address space visible,
 * exactly like the x86 port.  A window is therefore just an allocation, and
 * PLAT_APP_GRAIN is the step it is rounded to.
 *
 * The task area is not a fixed reservation: kernel.ld puts __app_base at the
 * first 16 KiB boundary after the real __kernel_end, so every byte the kernel
 * does not use is user memory.  With the current kernel (about 46 KiB: 8 KiB
 * heap, 8 KiB kernel stack, 8 process slots) that leaves 0x2000c000..
 * 0x20040000 = 208 KiB, i.e. 52 windows of 4 KiB - plenty for a board whose
 * whole SRAM is 264 KiB.  Growing the kernel by a 16 KiB boundary costs one
 * window's worth, which is the intended trade.
 *
 * The task area ends at 0x20040000, not at the SRAM top 0x20042000: the stack
 * area is anchored at the top of the user region and its 16 KiB growth step
 * needs a 16 KiB-aligned top.  The last 8 KiB of SRAM is therefore outside
 * the task area (free reports it as unused); PMP/MPU ports have the same
 * rule. */

const uint32_t PLAT_KERNEL_BASE = 0x20000000u;   /* SRAM reserved for the
                                                   kernel image + .bss      */

const uint32_t PLAT_APP_MAX    = 0x20040000u;   /* 16 KiB boundary below the
                                                   SRAM top, for the stack
                                                   area's aligned growth    */
const uint32_t PLAT_RAM_TOP    = 0x20042000u;   /* true end: 264 KiB SRAM   */
const uint32_t PLAT_RAM_BASE   = 0x20000000u;   /* .data/.bss start of SRAM  */
const uint32_t PLAT_APP_GRAIN  = 0x00001000u;   /* 4 KiB per step          */

/* No protection unit, so there is no region map to keep small: pack a data
 * window into the lowest gap that fits on a 4 KiB boundary.  The buddy rule
 * would round a 108 KiB `csc` window up to 0x20020000 and leave 60 KiB
 * unusable below it, then pin the window against the data ceiling where the
 * stack area needs to grow. */
const uint32_t PLAT_WIN_ALIGN_BUDDY = 0;
/* Stack at the top of every task window, and the hole left under it.  See
 * kernel/platform.h for the four conditions this pair has to satisfy.
 * 8 KiB by default; a program that needs more asks for it in its image
 * (TOS_STACK()), up to the 16 KiB grain. */
const uint32_t PLAT_STACK_BYTES = 4u * 1024u;
const uint32_t PLAT_HEAP_GUARD  = 4u * 1024u;

/* Top of the user region: 16 KiB of task stacks, growing in 16 KiB steps and
 * shrinking back.  The RP2040 has no MPU, so the canary that catches an
 * overflow lives in the lowest word of each area block (kernel/process.c
 * area_guard_bytes); the bytes below a block are the allocator's, not a
 * hole.  This is still a best-effort guard: a single large frame can jump
 * over the canary and land in a neighbour, which is why the build-time frame
 * audit matters here.
 *
 * 16 KiB is the resting size, not the ceiling: the shell holds one 4 KiB
 * block, so a program with a 16 KiB stack grows the area to 32 KiB while it
 * runs and the area shrinks when it exits.  Keeping the resting reserve
 * small matters on a 264 KiB part - every reserved block is address space a
 * data window cannot use, and `stack_area_min_blocks` stops the shrink at
 * this value.  Growth must not be blocked by the new process's own data
 * window, which is why exec() claims the stack before win_alloc(). */
const uint32_t PLAT_STACK_AREA = 16u * 1024u;

/* littlefs starts 512 KiB into the flash (the same offset as the ESP32-C3
 * and RP2350, see rpLfsOffset in internal/build/uf2.go) and runs to the end
 * of the chip.  How big the chip is and where the partition starts are board
 * facts now, written down in board/rpi-pico/board.conf: a 2 MiB part gives the
 * 1.5 MiB / 384-block partition this port was calibrated on, and a board with
 * a different flash part only changes the conf.  The flashed image is still
 * 300 KiB; ramdisk_init() grows the mounted filesystem over the rest.
 *
 * TOS_LFS_OFFSET/TOS_LFS_BLOCKS come from the generated board_config.h and
 * board_config_check() refuses to boot if they disagree with these two. */
const uint32_t PLAT_LFS_LBA = TOS_LFS_OFFSET / 512u;
const uint32_t PLAT_LFS_BLOCKS = TOS_LFS_BLOCKS;

/* One CPU by default; the rpi-pico-smp target builds with TOS_MAX_CPUS=2 and
 * start.S brings the second core up from the ROM's FIFO wait loop (the
 * board's plat_start_cpu). */
#if defined(TOS_MAX_CPUS) && TOS_MAX_CPUS > 1
const uint32_t PLAT_MAX_CPUS = TOS_MAX_CPUS;
#else
const uint32_t PLAT_MAX_CPUS = 1;
#endif
