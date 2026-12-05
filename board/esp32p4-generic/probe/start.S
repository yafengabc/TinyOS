/*
 * ESP32-P4 B-5a probe: the smallest thing that can prove the boot path.
 *
 * The ROM loads an ESP image from flash 0x2000, copies the segments to
 * their load addresses and jumps to the entry point.  There is no C
 * runtime, no clock tree and no interrupt setup here: just a stack and a
 * polled write to the USB-Serial/JTAG FIFO, so the probe cannot take the
 * download port away from esptool.
 */

    .section .text.start, "ax"
    .globl _start
_start:
    la      sp, __stack_top
    call    probe_main
1:  j       1b
