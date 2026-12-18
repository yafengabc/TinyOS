/* ESP32-C6 kernel linker script.
 *
 * The ROM loads the ESP image at flash offset 0, copies every segment into
 * the single SRAM window at 0x40800000 and jumps to the entry.  Everything
 * (code, rodata, data, bss) lives in that window; no flash MMU is used in
 * v1.
 *
 * The image packer copies whole words and rejects a short trailing word, so
 * each file-backed section ends with an explicit padding word.
 */

ENTRY(_start)
SECTIONS
{
    . = 0x40800000;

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

    __kernel_end = .;

    /* The task area starts at the first 16 KiB boundary after the kernel;
     * the top is capped below the ROM's stack and download area. */
    __app_base = ALIGN(__kernel_end, 0x4000);
    ASSERT(__app_base + 0x4000 <= 0x4087c000,
           "kernel leaves no room for a task window")

    /DISCARD/ : {
        *(.comment)
        *(.eh_frame*)
        *(.note*)
        *(.riscv.attributes)
    }
}
