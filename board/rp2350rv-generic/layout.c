#include "platform.h"
#include "board_config.h"

/* Board: Raspberry Pi RP2350 (Hazard3 RISC-V, PMP).
 *
 * Same SRAM map as the ARM half (board/rp2350-generic/layout.c), which this
 * file shadows so the RISC-V port can differ where its protection unit does.
 *
 * The Hazard3 uses PMP, not an MPU: the stack is its own NAPOT region whose
 * base must be aligned to its size, and the on-board tools (csc, rcc) ask
 * for 16 KiB.  The stack area gives that block its own 16 KiB alignment, so
 * data windows are packed at 4 KiB (PLAT_APP_GRAIN); the mklfs stack check
 * and pmp_map()'s SNAP policy use PLAT_PMP_SNAP_GRAIN = 16 KiB instead.
 * Windows above 32 KiB switch to buddy alignment (PLAT_WIN_GRAIN_MAX).
 * board_check.c compares the stack/PMP numbers with the generated
 * board_config.h and refuses to boot on a mismatch, so the RP2350-RV32
 * board configs carry grain 4 KiB and stack_align = 0 (the area supplies
 * the NAPOT alignment now). */

const uint32_t PLAT_KERNEL_BASE = 0x20000000u;

const uint32_t PLAT_APP_MAX    = 0x20080000u;   /* 512 KiB striped SRAM   */
const uint32_t PLAT_RAM_TOP    = 0x20080000u;
const uint32_t PLAT_RAM_BASE   = 0x20000000u;
const uint32_t PLAT_APP_GRAIN  = 0x00001000u;   /* 4 KiB data window      */

/* Data windows are image+heap only (the stack has its own area), so they
 * are packed in 4 KiB; a 4 KiB program then takes 4 KiB, not 16.  The
 * SNAP policy still rounds the code/data split at 16 KiB: with a 4 KiB
 * SNAP step rcc's 96 KiB window loses SPLIT and becomes IMAGE (code RWX).
 * Above 32 KiB data windows use buddy alignment; the host sweep in
 * pmp_small_harness.c shows that with six dynamic NAPOT entries (one spare
 * of the seven) every split up to 32 KiB still fits SPLIT at 4 KiB bases,
 * while 36 KiB already fails.  csc/rcc keep the 64/32 KiB buddy placement
 * and their SPLIT/SNAP maps. */
const uint32_t PLAT_PMP_SNAP_GRAIN = 0x00004000u;  /* 16 KiB SNAP step   */
const uint32_t PLAT_WIN_GRAIN_MAX = 32u * 1024u;   /* <=32K: 4 KiB       */
const uint32_t PLAT_WIN_ALIGN_BUDDY = 1;           /* >32K: buddy        */

const uint32_t PLAT_STACK_BYTES = 4u * 1024u;
const uint32_t PLAT_HEAP_GUARD  = 4u * 1024u;

/* Top of the user region: 16 KiB of task stacks, growing in 16 KiB steps.
 * Every block is a naturally aligned power of two, which is exactly what a
 * NAPOT entry needs; the stack is no longer tied to the window grain because
 * it is outside the window.  This overlays the ARM baseline's value; a board
 * built on either baseline inherits it. */
const uint32_t PLAT_STACK_AREA = 16u * 1024u;

/* littlefs geometry, same contract as the ARM layout: the numbers come from
 * board.conf through board_config.h and board_config_check() compares them. */
#if TOS_HAS_FLASH
const uint32_t PLAT_LFS_LBA = TOS_LFS_OFFSET / 512u;
const uint32_t PLAT_LFS_BLOCKS = TOS_LFS_BLOCKS;
#else
const uint32_t PLAT_LFS_LBA = 0;
const uint32_t PLAT_LFS_BLOCKS = 75;
#endif

/* One core unless the build asks for two (rpi-pico2-rv32-smp).  PLAT_MAX_CPUS
 * and TOS_MAX_CPUS have to agree: cpu_init() panics otherwise. */
#ifndef TOS_MAX_CPUS
#define TOS_MAX_CPUS 1
#endif
const uint32_t PLAT_MAX_CPUS = TOS_MAX_CPUS;
