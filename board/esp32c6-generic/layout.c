#include "platform.h"
#include "board_config.h"

/* Board: ESP32-C6 (512 KiB SRAM, 8 MiB flash).
 *
 * Unlike the ESP32-C3 there is only one SRAM window on the C6: the HP core
 * fetches and loads through 0x40800000..0x40880000.  The ROM keeps its boot
 * stack and shared download buffers at the top of that window (ROM stack
 * starts at 0x4087e610, legacy flash data at 0x4087ffec), so the kernel and
 * task area stop below 0x4087c000.
 */

const uint32_t PLAT_KERNEL_BASE = 0x40800000;
const uint32_t PLAT_RAM_BASE    = 0x40800000;
const uint32_t PLAT_RAM_TOP     = 0x4087e000;

/* Task windows are carved from the first 16 KiB boundary after the kernel up
 * to PLAT_APP_MAX.  A 4 KiB grain keeps small images cheap. */
const uint32_t PLAT_APP_MAX     = 0x4087c000;   /* top of the user area */
const uint32_t PLAT_APP_GRAIN   = 0x00001000;   /* 4 KiB per step */

/* The C6 PMP supports TOR ranges (like the C3), so the window allocator does
 * not need power-of-two placement. */
const uint32_t PLAT_WIN_ALIGN_BUDDY = 0;

const uint32_t PLAT_STACK_BYTES = 4u * 1024u;
const uint32_t PLAT_HEAP_GUARD  = 4u * 1024u;

/* Initial 16 KiB task-stack area at the top of the user region. */
const uint32_t PLAT_STACK_AREA = 16u * 1024u;

/* littlefs lives at lfs_offset in the 8 MiB flash (board.conf). */
const uint32_t PLAT_LFS_LBA = TOS_LFS_OFFSET / 512u;
const uint32_t PLAT_LFS_BLOCKS = TOS_LFS_BLOCKS;

/* Single HP core; the LP core is not started. */
const uint32_t PLAT_MAX_CPUS = 1;
