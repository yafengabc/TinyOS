#ifndef RV32C_GOC_FLOAT_H
#define RV32C_GOC_FLOAT_H

/* rv32c's RV32 backend currently gives float/double/long double one binary32
 * value representation (double/long double are 8-byte storage), so the
 * double limits intentionally mirror the binary32 limits here. */
#define FLT_RADIX 2
#define FLT_MANT_DIG 24
#define FLT_DIG 6
#define FLT_MIN_EXP (-125)
#define FLT_MAX_EXP 128
#define FLT_MIN_10_EXP (-37)
#define FLT_MAX_10_EXP 38
#define FLT_MAX 3.4028234663852886e+38F
#define FLT_MIN 1.1754943508222875e-38F
#define FLT_EPSILON 1.1920928955078125e-07F

#define DBL_MANT_DIG FLT_MANT_DIG
#define DBL_DIG FLT_DIG
#define DBL_MIN_EXP FLT_MIN_EXP
#define DBL_MAX_EXP FLT_MAX_EXP
#define DBL_MIN_10_EXP FLT_MIN_10_EXP
#define DBL_MAX_10_EXP FLT_MAX_10_EXP
#define DBL_MAX FLT_MAX
#define DBL_MIN FLT_MIN
#define DBL_EPSILON FLT_EPSILON

#define LDBL_MANT_DIG FLT_MANT_DIG
#define LDBL_DIG FLT_DIG
#define LDBL_MAX FLT_MAX
#define LDBL_MIN FLT_MIN
#define LDBL_EPSILON FLT_EPSILON

#endif
