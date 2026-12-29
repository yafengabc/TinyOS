#ifndef RV32C_GOC_STDLIB_H
#define RV32C_GOC_STDLIB_H

#include <stddef.h>

int __rv_atoi(const char *s);
#define atoi __rv_atoi

void *malloc(size_t n);
void *calloc(size_t n, size_t size);
void *realloc(void *ptr, size_t n);
void free(void *ptr);

int atoi(const char *s);
long atol(const char *s);
long strtol(const char *s, char **endp, int base);
unsigned long strtoul(const char *s, char **endp, int base);
int abs(int x);
long labs(long x);

typedef struct { int quot; int rem; } div_t;
typedef struct { long quot; long rem; } ldiv_t;
/* rv32c lowers all aggregate returns through a hidden result pointer. */
div_t __rv_div(int numer, int denom);
ldiv_t __rv_ldiv(long numer, long denom);
#define div __rv_div
#define ldiv __rv_ldiv

void qsort(void *base, size_t nmemb, size_t size,
           int (*cmp)(const void *, const void *));
void *bsearch(const void *key, const void *base, size_t nmemb, size_t size,
              int (*cmp)(const void *, const void *));

int rand(void);
void srand(unsigned int seed);
#define RAND_MAX 32767

int atexit(void (*fn)(void));
void exit(int code);
void abort(void);

#endif
