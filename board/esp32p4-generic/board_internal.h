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

/* Board pin policy for the shared ESP32 peripheral drivers. */
#define TOS_I2C_SDA_PIN     7
#define TOS_I2C_SCL_PIN     8

#define TOS_SPI_SCK_PIN     30
#define TOS_SPI_MOSI_PIN    29
#define TOS_SPI_MISO_PIN    31
#define TOS_SPI_SIG_CLK     53u
#define TOS_SPI_SIG_Q_IN    54u
#define TOS_SPI_SIG_D_OUT   55u

/* Header/FPC pads, minus USB PHY (24..27) and UART0 (37/38). */
#define TOS_PWM_PIN_OK(gpio) ((gpio) >= 0 && (gpio) < 55 && \
                              !((gpio) >= 24 && (gpio) <= 27) && \
                              (gpio) != 37 && (gpio) != 38)

/* ADC1 channels 0..7 are wired to the left header GPIO16..23. */
#define TOS_ADC_FIRST_GPIO   16

/* Generic names for the shared SPI/PWM drivers. */
#define TOS_GPIO_FUNC_OUT(n) P4_GPIO_FUNC_OUT(n)
#define TOS_GPIO_FUNC_IN(sig) P4_GPIO_FUNC_IN(sig)
#define TOS_GPIO_IN_SEL_EN   P4_GPIO_IN_SEL_EN

#endif /* TINYOS_BOARD_ESP32P4_INTERNAL_H */
