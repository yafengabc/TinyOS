#ifndef TINYOS_BOARD_ESP32P4_INTERNAL_H
#define TINYOS_BOARD_ESP32P4_INTERNAL_H

#include "types.h"

/* Register bases and pads shared by the ESP32-P4 board drivers.
 *
 * All addresses come from the ESP32-P4 TRM (memory map chapter) and the
 * hw_ver3 register layout used by drivers/gpio/esp32p4/gpio.c.  The GPIO
 * block and its IO_MUX live in HPPERIPH1 (0x500E0000 / 0x500E1000); reset
 * and clock gates live in HP_SYS_CLKRST (0x500E6000), while the LP
 * peripherals (LP_PERI and the LP ADC one-shot registers) are in the LP APB
 * block at 0x50120000 / 0x50127000. */

#define P4_GPIO_BASE        0x500E0000u
#define P4_IO_MUX_BASE      0x500E1000u
#define P4_HP_SYS_CLKRST    0x500E6000u
#define P4_LP_PERI_BASE     0x50120000u
#define P4_LP_ADC_BASE      0x50127000u
#define P4_ADC_BASE         0x500DE000u

/* IO_MUX cell for pin n sits at base + 4*(n+1), not base + 4*n. */
#define P4_IO_MUX(n)        (P4_IO_MUX_BASE + 4u * ((uint32_t)(n) + 1u))

#define P4_GPIO_ENABLE_W1TC (P4_GPIO_BASE + 0x28u)
#define P4_GPIO_ENABLE1_W1TC (P4_GPIO_BASE + 0x34u)

/* One 32-bit word per pad / input signal: [8:0] output signal, bit10
 * OEN_SEL (0 = peripheral owns the enable), bit 11 invert; input config
 * has [5:0] pin, bit7 SEL (1 = route the pin, not bypass).
 *
 * The input array starts at 0x158 (GPIO_FUNC0_IN_SEL_CFG); the SVD omits
 * that first word because the array it exposes starts at FUNC1 (0x15c).
 * The output array starts at 0x558 (GPIO_FUNC0_OUT_SEL_CFG). */
#define P4_GPIO_FUNC_OUT(n) (P4_GPIO_BASE + 0x558u + 4u * (uint32_t)(n))
#define P4_GPIO_FUNC_IN(sig) (P4_GPIO_BASE + 0x158u + 4u * (uint32_t)(sig))
#define P4_GPIO_IN_SEL_EN    (1u << 7)

/* HP_SYS_CLKRST peripheral clock/reset words used by the drivers. */
#define P4_SOC_CLK_CTRL1    (P4_HP_SYS_CLKRST + 0x18u)
#define P4_SOC_CLK_CTRL2    (P4_HP_SYS_CLKRST + 0x1Cu)
#define P4_SOC_CLK_CTRL3    (P4_HP_SYS_CLKRST + 0x20u)
#define P4_PERI_CLK_CTRL22  (P4_HP_SYS_CLKRST + 0x9Cu)
#define P4_PERI_CLK_CTRL23  (P4_HP_SYS_CLKRST + 0xA0u)
#define P4_PERI_CLK_CTRL116 (P4_HP_SYS_CLKRST + 0x80u)
#define P4_HP_RST_EN1       (P4_HP_SYS_CLKRST + 0xC4u)
#define P4_HP_RST_EN2       (P4_HP_SYS_CLKRST + 0xC8u)

#endif /* TINYOS_BOARD_ESP32P4_INTERNAL_H */
