#ifndef TINYOS_DRIVERS_SPI_GPSPI_H
#define TINYOS_DRIVERS_SPI_GPSPI_H

#include "types.h"

/* Chip backend description for the shared GP-SPI master driver.
 *
 * The C3/C6/P4 general-purpose SPI blocks share the same register layout
 * (CMD/CLOCK/USER/W0..W15, 64-byte buffer) but differ in base address,
 * clock source/reset tree and buffer word byte order (C3 is big-endian per
 * word, C6/P4 little-endian).  The chip backend
 * (drivers/spi/esp32cN/gpspi_hw.c) fills this in; board pins and matrix
 * signal indices stay in board/<board>/board_internal.h (TOS_SPI_*). */
typedef struct {
    uint32_t base;               /* GP-SPI block base */
    uint32_t (*src_hz)(void);    /* timer/clock source for CLKCNT */
    int word_be;                 /* 1: byte 0 in [31:24]; 0: byte 0 in [7:0] */
    void (*init_hw)(void);       /* one-time clock/reset/CLK_GATE bring-up */
} gpspi_hw_t;

const gpspi_hw_t *plat_gpspi_hw(void);

#endif
