#include "platform.h"
#include "board_config.h"

/* Board: ESP32-P4 devkit.
 *
 * The P4 has 768 KiB of L2MEM at 0x4FF00000-0x4FFC0000, but the bottom is
 * not all SRAM: the L2 cache is 128 KiB by default and lives at
 * 0x4FF00000-0x4FF20000.  Measured 2026-12-06: CACHE_L2_CACHE_CACHESIZE_CONF
 * (0x3FF10278) reads 0x200 (one-hot bit 9 = 128 KiB); a kernel linked at
 * 0x4FF00000 fails to boot (ROM SHA mismatch then illegal instruction) while
 * 0x4FF20000 boots, so the boundary is the cache size.  The ROM's own
 * data/bss are copied to 0x4FFBF000-0x4FFC0000 and its boot stacks are
 * 0x4FFBCFC0 (core 0) and 0x4FFBEFC0 (core 1) - decoded from the auipc
 * sequences in the ROM dump, not from the old 0x4FF3CFC0 note - so the task
 * area ends below 0x4FFBC000.
 *
 * The kernel therefore starts at 0x4FF20000 (first byte above the cache)
 * and the task area is 0x4FFBC000 - __app_base (448 KiB at this kernel
 * size).  Shrinking the L2 cache would give the 128 KiB back but takes the
 * flash path's second-level cache away; keep it.
 *
 * One HP core is used in v1.  The second HP core and the LP core are not
 * started; PLAT_MAX_CPUS stays 1.
 */

/* Mirrors __kernel_base in kernel.ld (the image starts there); the linker
 * ASSERT fails the build if the kernel no longer fits below the ROM. */
/* Kernel image base: 32 KiB below the old 0x4FF98000, so the image has
 * headroom under the ROM stacks even for the SMP build with board drivers. */
const uint32_t PLAT_KERNEL_BASE = 0x4FF90000;
const uint32_t PLAT_RAM_BASE    = 0x4FF00000;
const uint32_t PLAT_RAM_TOP     = 0x4FFBC000;

/* Task area: the kernel's .data/.bss/heap sit below __app_base, the rest is
 * windows.  A 4 KiB grain keeps small images cheap, the same choice as the
 * C3; the P4 has enough RAM that the stack default can be 8 KiB. */
/* The task area ends at the kernel image: HIMEM puts the kernel at the top,
 * so [0x4FF00000, __kernel_base) is one contiguous span (576 KiB with the
 * L2 cache off). */
const uint32_t PLAT_APP_MAX     = 0x4FF90000;
const uint32_t PLAT_APP_GRAIN   = 0x00004000;   /* 16 KiB: multiple of the 8 KiB stack */

/* P4 PMP supports exact ranges (TOR/NAPOT); the window base does not have
 * to be a power of two, so do not spend gaps on buddy placement. */
const uint32_t PLAT_WIN_ALIGN_BUDDY = 0;

const uint32_t PLAT_STACK_BYTES = 8u * 1024u;
const uint32_t PLAT_HEAP_GUARD  = 4u * 1024u;

/* 16 KiB initial stack area, growing in 16 KiB steps.  PLAT_APP_MAX is
 * 16 KiB aligned (0x4FF90000) as layout_check() requires. */
const uint32_t PLAT_STACK_AREA = 16u * 1024u;

/* littlefs geometry.  P3a boots with the filesystem linked into the image
 * (embedded), so the partition starts at block 0; the flash layout comes
 * back with the SPI driver in P5. */
#if TOS_HAS_FLASH
const uint32_t PLAT_LFS_LBA = TOS_LFS_OFFSET / 512u;
const uint32_t PLAT_LFS_BLOCKS = TOS_LFS_BLOCKS;
#else
const uint32_t PLAT_LFS_LBA = 0;
const uint32_t PLAT_LFS_BLOCKS = 128;
#endif

#ifndef TOS_MAX_CPUS
#define TOS_MAX_CPUS 1
#endif
const uint32_t PLAT_MAX_CPUS = TOS_MAX_CPUS;
