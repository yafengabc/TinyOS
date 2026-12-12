/* ESP32-P4 kernel linker script (P3, flat IRAM).
 *
 * The ROM reads the ESP image at flash 0x2000, copies the PT_LOAD segments
 * into HP L2MEM and jumps to the entry.  There is no flash MMU and no XIP in
 * v1: code, rodata and data all live in the 0x4FF20000-0x4FFBC000 window.
 * The bottom 128 KiB of L2MEM is the L2 cache (0x4FF00000-0x4FF20000,
 * CACHE_L2_CACHE_CACHESIZE_CONF = 128k), so the kernel starts at
 * 0x4FF20000; the top ends below the ROM's stacks and data
 * (0x4FFBCFC0 / 0x4FFBF000).  See layout.c for the measurements.
 *
 * The image packer copies whole words and rejects a short trailing word, so
 * each section ends with an explicit padding word (same trick as the C3
 * script).
 */

ENTRY(_start)

SECTIONS
{
    /* HIMEM: the image sits at the top of SRAM, above the user area, so the
     * region [__app_base, __kernel_base) is one contiguous task area.  The
     * bottom 128 KiB is the L2 cache until plat_board_early() turns it off;
     * the ROM loads this image above the cache, so no two-stage boot is
     * needed. */
    /* 32 KiB of headroom below the ROM stacks is reserved for kernel image
     * growth (drivers and board tables).  Raising the base to 0x4FF98000
     * leaves the SMP image only tens of bytes before the ASSERT fails. */
    . = 0x4FF90000;

    .text : {
        *(.text.entry)
        *(.text*)
        . = ALIGN(4);
        LONG(0);
    }

    .rodata : ALIGN(16) {
        *(.rodata*)
        *(.srodata*)
        . = ALIGN(4);
        LONG(0);
    }

    .data : ALIGN(16) {
        *(.data*)
        *(.sdata*)
        . = ALIGN(4);
        LONG(0);
    }

    .bss (NOLOAD) : ALIGN(16) {
        __bss_start = .;
        *(.bss*)
        *(.sbss*)
        *(COMMON)
        . = ALIGN(16);
        __bss_end = .;
    }

    /* Diagnostic mailbox that must survive a core reset (the USB-UART reset
     * happens every time the host closes the port).  NOLOAD and outside the
     * bss range, so the startup clear leaves it alone. */
    .noinit (NOLOAD) : ALIGN(16) {
        __noinit_start = .;
        *(.noinit*)
        . = ALIGN(16);
        __noinit_end = .;
    }

    __kernel_end = .;

    /* Same 16 KiB boundary as the other boards; __app_base is the first
     * one above the kernel and every byte below it is kernel RAM. */
    __kernel_base = 0x4FF90000;
    __app_base = 0x4FF00000;             /* user area runs below the image */
    ASSERT(__kernel_end <= 0x4FFBC000 - 0x100,
           "kernel does not fit below the ROM stacks/data")

    /DISCARD/ : {
        *(.comment)
        *(.eh_frame*)
        *(.note*)
        *(.riscv.attributes)
    }
}
