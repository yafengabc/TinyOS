#ifndef RV32C_COMPAT_STDINT_H
#define RV32C_COMPAT_STDINT_H
typedef signed char int8_t;
typedef unsigned char uint8_t;
typedef short int16_t;
typedef unsigned short uint16_t;
typedef int int32_t;
typedef unsigned int uint32_t;
typedef long long int64_t;
typedef unsigned long long uint64_t;
typedef unsigned int uintptr_t;
typedef int intptr_t;
#define INT32_MIN (-2147483647 - 1)
#define INT32_MAX 2147483647
#define INT16_MIN (-32767 - 1)
#define INT16_MAX 32767
#define UINT32_MAX 4294967295u
#define UINT16_MAX 65535u
#endif
