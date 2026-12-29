#ifndef RV32C_GOC_STDDEF_H
#define RV32C_GOC_STDDEF_H

/* Minimal freestanding C89 <stddef.h> for the goc c89 test cases. */
typedef unsigned int size_t;
typedef int ptrdiff_t;
#define NULL ((void *)0)

#endif
