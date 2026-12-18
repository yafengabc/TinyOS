/* ESP32-C6 kernel linker script, XIP variant.
 *
 * Two regions:
 *   0x40800000  SRAM  - entry stub, cache/MMU bring-up, trap vectors and
 *                       handlers, .data, .bss
 *   0x42000000  flash - .text and .rodata, fetched in place through the
 *                       C6 L1 cache / MSPI MMU window
 *
 * The packer (internal/build/espimage.go) keeps segments in the 0x42000000
 * window out of the ROM-loadable image and appends them as an XIP blob at
 * flash offset XipFlashBase.  The boot stub in arch/rv32/start.S programs the
 * C6 MMU through SPI0's MMU item registers and maps the 64 KiB page at
 * XipMapBase to 0x42000000; the code VMA is 0x42000000 +
 * (XipFlashBase - XipMapBase).
 */

ENTRY(_start)
SECTIONS
{
    . = 0x40800000;

    .boot : {
        *(.text.boot)
        *(.text.entry)
        *(.text.trap*)
        *(.text.iram)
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

    __app_base = ALIGN(__kernel_end, 0x4000);
    ASSERT(__app_base + 0x4000 <= 0x4087c000,
           "kernel leaves no room for a task window")

    .text XIP_TEXT_VADDR : {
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

    /DISCARD/ : {
        *(.comment)
        *(.eh_frame*)
        *(.note*)
        *(.riscv.attributes)
    }
}
