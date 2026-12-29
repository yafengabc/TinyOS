/* TinyOS user entry for toscc-generated RV32 programs.  Per-translation-unit
 * tp/gp data bases are installed by each function, so startup only forwards
 * argc/argv and calls main/exit like TinyOS's own crt0_rv32.S. */
    .section .text.entry, "ax"
    .globl _start
_start:
    lw      a0, 0(sp)
    addi    a1, sp, 4
    call    main
    call    exit
1:  j       1b
