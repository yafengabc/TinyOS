/* ESP32-P4 kernel linker script (P3, flat IRAM).
 *
 * The ROM reads the ESP image at flash 0x2000, copies the PT_LOAD segments
 * into HP L2MEM and jumps to the entry.  There is no flash MMU and no XIP in
 * v1: code, rodata and data all live in the 0x4FF40000-0x4FFBC000 window,
 * which is above the ROM's stack and below its reserved top.
 *
 * The image packer copies whole words and rejects a short trailing word, so
 * each section ends with an explicit padding word (same trick as the C3
 * script).
 */

ENTRY(_start)

SECTIONS
{
    . = 0x4FF40000;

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
    __app_base = ALIGN(__kernel_end, 0x4000);
    ASSERT(__app_base + 0x4000 <= 0x4FFBC000,
           "kernel leaves no room for a task window")

    /DISCARD/ : {
        *(.comment)
        *(.eh_frame*)
        *(.note*)
        *(.riscv.attributes)
    }
}
