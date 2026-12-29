#ifndef RV32C_GOC_STDIO_H
#define RV32C_GOC_STDIO_H

#include <stddef.h>

/* The goc tests use standard C names.  Rename the handful of names that
 * collide with csc builtins so the RV32 runtime implementation is called
 * instead of the csc language lowering. */
int __rv_printf(const char *fmt, ...);
int __rv_sprintf(char *buf, const char *fmt, ...);
int __rv_sscanf(const char *str, const char *fmt, ...);
int __rv_puts(const char *s);
#define printf __rv_printf
#define sprintf __rv_sprintf
#define sscanf __rv_sscanf
#define puts __rv_puts

int putchar(int c);
int getchar(void);

typedef struct __rv_FILE FILE;
#define EOF (-1)
#define SEEK_SET 0
#define SEEK_CUR 1
#define SEEK_END 2

FILE *fopen(const char *path, const char *mode);
int fclose(FILE *f);
int fputc(int c, FILE *f);
int fgetc(FILE *f);
long ftell(FILE *f);
int fseek(FILE *f, long off, int whence);
int remove(const char *path);
int fflush(FILE *f);

#endif
