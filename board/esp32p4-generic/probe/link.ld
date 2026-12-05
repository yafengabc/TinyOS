/*
 * The probe is one loadable segment in the part of L2MEM the ROM leaves
 * free.  The stock ESP-IDF bootloader links its segments at 0x4FFAB2C0 and
 * up; 0x4FF40000 is the documented start of usable SRAM below that.
 *
 * Everything is copied into IRAM by the ROM, so there is no flash mapping
 * and no cache setup in this image.  The stack top stays clear of the
 * ROM's own stack (0x4FF3CFC0, growing down) and of the segment.
 */
OUTPUT_ARCH(riscv)
ENTRY(_start)

SECTIONS
{
  . = 0x4FF40000;

  .text : {
    *(.text.start)
    *(.text*)
    *(.rodata*)
  }

  .data : {
    *(.data*)
    *(.sdata*)
  }

  .bss (NOLOAD) : {
    *(.bss*)
    *(.sbss*)
    *(COMMON)
  }

  __stack_top = 0x4FFB0000;

  /DISCARD/ : {
    *(.comment)
    *(.riscv.attributes)
  }
}
