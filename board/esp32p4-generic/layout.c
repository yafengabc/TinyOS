#include "platform.h"
#include "board_config.h"

/* Board: ESP32-P4 devkit (P3 skeleton).
 *
 * The P4 has 768 KiB of L2MEM at 0x4FF00000-0x4FFC0000.  The ROM keeps the
 * bottom of it (its stack starts at 0x4FF3CFC0 and grows down) and the
 * stock ESP-IDF bootloader links its segments from 0x4FFAB2C0 upwards, so
 * the kernel starts at 0x4FF40000 and the task area ends below the ROM's
 * reserved top: 0x4FFBC000.  These are placeholder values for the first
 * kernel step; P4 (PMP/window) will move PLAT_APP_MAX only with a layout
 * test.
 *
 * One HP core is used in v1.  The second HP core and the LP core are not
 * started; PLAT_MAX_CPUS stays 1.
 */

const uint32_t PLAT_KERNEL_BASE = 0x4FF40000;
const uint32_t PLAT_RAM_BASE    = 0x4FF40000;
const uint32_t PLAT_RAM_TOP     = 0x4FFBC000;

/* Task area: the kernel's .data/.bss/heap sit below __app_base, the rest is
 * windows.  A 4 KiB grain keeps small images cheap, the same choice as the
 * C3; the P4 has enough RAM that the stack default can be 8 KiB. */
const uint32_t PLAT_APP_MAX     = 0x4FFBC000;
const uint32_t PLAT_APP_GRAIN   = 0x00004000;   /* 16 KiB: multiple of the 8 KiB stack */

/* P4 PMP supports exact ranges (TOR/NAPOT); the window base does not have
 * to be a power of two, so do not spend gaps on buddy placement. */
const uint32_t PLAT_WIN_ALIGN_BUDDY = 0;

const uint32_t PLAT_STACK_BYTES = 8u * 1024u;
const uint32_t PLAT_HEAP_GUARD  = 4u * 1024u;

/* 16 KiB initial stack area, growing in 16 KiB steps.  PLAT_APP_MAX is
 * 16 KiB aligned (0x4FFBC000) as layout_check() requires. */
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

const uint32_t PLAT_MAX_CPUS = 1;
