#ifndef TINYOS_BOARD_ESP32C3_INTERNAL_H
#define TINYOS_BOARD_ESP32C3_INTERNAL_H

#include "types.h"

/* APB clock as measured at boot: 80 MHz when PLL_SYS came up (the normal
 * case at both 80 and 160 MHz CPU), 20 MHz when the port had to stay on the
 * ROM's XTAL/2.  The SPI and I2C drivers scale their dividers from it.
 *
 * It is a separate number from plat_cpu_hz(): the C3 can run the CPU at
 * 160 MHz with APB at 80, so "cpu/2" is only right in one of the cases. */
uint32_t c3_apb_hz(void);

/* Board pin policy for the shared ESP32 peripheral drivers. */
#define TOS_I2C_SDA_PIN     8
#define TOS_I2C_SCL_PIN     9

#define TOS_SPI_SCK_PIN     4
#define TOS_SPI_MOSI_PIN    5
#define TOS_SPI_MISO_PIN    2
#define TOS_SPI_SIG_CLK     63u
#define TOS_SPI_SIG_Q_IN    64u
#define TOS_SPI_SIG_D_OUT   65u

#define TOS_PWM_PIN_OK(gpio) ((gpio) >= 0 && (gpio) <= 10)

/* C3 GPIO matrix function selectors (shared SPI driver). */
#define TOS_GPIO_FUNC_OUT(n) (0x60004000u + 0x554u + 4u * (uint32_t)(n))
#define TOS_GPIO_FUNC_IN(sig) (0x60004000u + 0x154u + 4u * (uint32_t)(sig))
#define TOS_GPIO_IN_SEL_EN   (1u << 6)

#endif
