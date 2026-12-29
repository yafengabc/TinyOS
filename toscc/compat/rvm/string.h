#ifndef RV32C_COMPAT_STRING_H
#define RV32C_COMPAT_STRING_H
#include <stddef.h>
void *memset(void *dst, int v, size_t n);
void *memcpy(void *dst, const void *src, size_t n);
void *memmove(void *dst, const void *src, size_t n);
size_t strlen(const char *s);
int strcmp(const char *a, const char *b);
char *strcpy(char *dst, const char *src);
char *strncpy(char *dst, const char *src, size_t n);
char *strchr(const char *s, int c);
#endif
