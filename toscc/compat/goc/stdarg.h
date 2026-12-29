#ifndef RV32C_GOC_STDARG_H
#define RV32C_GOC_STDARG_H

/* RV32 variadic calls pass int and binary32-valued double arguments in
 * 4-byte slots.  va_start is a compiler builtin that points at the saved
 * argument-register area; va_arg advances one slot per argument. */
typedef char *va_list;
#if defined(RV32C_CLANG_REF)
/* The clang size baseline only needs the test's user code to compile; its
 * real va_list ABI differs from rv32c's 4-byte-slot convention. */
#define va_start(ap, last) ((ap) = 0)
#else
#define va_start(ap, last) __builtin_va_start(ap, last)
#endif
#define va_arg(ap, type) (*(type *)(((ap) += 4) - 4))
#define va_end(ap) ((void)0)

#endif
