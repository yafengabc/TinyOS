#ifndef TINYOS_BOARD_ESP32C6_INTERNAL_H
#define TINYOS_BOARD_ESP32C6_INTERNAL_H

#include "types.h"

/* Register bases shared by the ESP32-C6 board drivers.
 *
 * All addresses come from the ESP32-C6 register headers (idf master):
 *   GPIO        0x60091000
 *   IO_MUX      0x60090000
 *   PCR         0x60096000
 *   LEDC        0x60007000
 *   APB_SARADC  0x6000E000
 *   SPI2        0x60081000
 *   USJ         0x6000F000
 *
 * Note that GPIO/IO_MUX are NOT at the C3 addresses (0x60004000/0x60009000):
 * on the C6 0x60009000 is TIMERGROUP1. */

#define C6_GPIO_BASE        0x60091000u
#define C6_IO_MUX_BASE      0x60090000u
#define C6_PCR_BASE         0x60096000u

/* GPIO output function select: signal 128 = GPIO_OUT_REG[n], bit 9
 * (OEN_SEL) = 1 selects GPIO_ENABLE_REG[n] as the output-enable source;
 * writing a peripheral signal instead leaves OEN_SEL=0 so the peripheral
 * owns the pad. */
#define C6_GPIO_FUNC_OUT(n) (C6_GPIO_BASE + 0x554u + 4u * (uint32_t)(n))
#define C6_GPIO_OUT_GPIO    128u
#define C6_GPIO_OEN_GPIO    (1u << 9)

/* GPIO input function select: bits [5:0] pin, bit 6 invert, bit 7 SEL
 * ("do not bypass GPIO"; must be 1 to use the GPIO matrix input). */
#define C6_GPIO_FUNC_IN(sig) (C6_GPIO_BASE + 0x154u + 4u * (uint32_t)(sig))
#define C6_GPIO_IN_SEL_EN    (1u << 7)

/* PCR clock/reset registers used by the peripheral drivers. */
#define C6_PCR_LEDC_CONF       (C6_PCR_BASE + 0x34u)
#define C6_PCR_LEDC_SCLK_CONF  (C6_PCR_BASE + 0x38u)
#define C6_PCR_SARADC_CONF     (C6_PCR_BASE + 0x80u)
#define C6_PCR_SARADC_CLKM     (C6_PCR_BASE + 0x84u)
#define C6_PCR_SPI2_CONF       (C6_PCR_BASE + 0xC0u)
#define C6_PCR_SPI2_CLKM       (C6_PCR_BASE + 0xC4u)

/* C6 analog clock helpers implemented in platform.c (shared with drivers):
 * c6_pll_enable() powers and calibrates the 480 MHz BBPLL (idempotent);
 * c6_regi2c_write_mask() writes a field in an analog regI2C register. */
int c6_pll_enable(void);
void c6_regi2c_write_mask(uint32_t slave, uint32_t reg,
                          unsigned msb, unsigned lsb, uint32_t data);

/* RGB LED status animation hooks (board_devs.c): note console TX/RX bytes
 * and advance the breathing / red-flash frame from the scheduler tick. */
void c6_led_activity(void);
void c6_led_tick(void);

/* Board wiring policy for the generic C6 header.  The shared ESP32 drivers
 * (drivers/i2c/bitbang, drivers/spi/gpspi, drivers/pwm/ledc) and the C6
 * chip backends implement the controllers; these are the pads this carrier
 * board exposes for them. */
#define TOS_I2C_SDA_PIN         6
#define TOS_I2C_SCL_PIN         7

#define TOS_SPI_SCK_PIN         4
#define TOS_SPI_MOSI_PIN        5
#define TOS_SPI_MISO_PIN        2
#define TOS_SPI_SIG_CLK         63u
#define TOS_SPI_SIG_Q_IN        64u
#define TOS_SPI_SIG_D_OUT       65u

/* LEDC can route to any pad; exclude the USB PHY (12/13) and the UART0
 * console (16/17). */
#define TOS_PWM_PIN_OK(gpio)    ((gpio) >= 0 && (gpio) <= 23 && \
                                 (gpio) != 12 && (gpio) != 13 && \
                                 (gpio) != 16 && (gpio) != 17)

/* Generic names for the shared SPI/PWM drivers. */
#define TOS_GPIO_FUNC_OUT(n)    C6_GPIO_FUNC_OUT(n)
#define TOS_GPIO_FUNC_IN(sig)   C6_GPIO_FUNC_IN(sig)
#define TOS_GPIO_IN_SEL_EN      C6_GPIO_IN_SEL_EN

#endif /* TINYOS_BOARD_ESP32C6_INTERNAL_H */
