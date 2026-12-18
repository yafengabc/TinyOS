#include "platform.h"
#include "board.h"

/* GPIO for the ESP32-C6.
 *
 * The C6 uses the same IO_MUX + GPIO matrix model as the C3: a pad must be
 * switched to function 1 (GPIO) in its IO_MUX cell, input-enable set, the
 * output signal selected from GPIO_OUT, and the output driver enabled
 * through GPIO_ENABLE_W1TS.
 *
 * Register map from the ESP32-C6 register headers (idf master):
 *   GPIO        0x60091000   OUT_W1TS +0x08, OUT_W1TC +0x0C,
 *                            ENABLE_W1TS +0x24, ENABLE_W1TC +0x28,
 *                            IN +0x3C, FUNCn_OUT_SEL_CFG +0x554+4n
 *   IO_MUX      0x60090000   GPIOn at +0x04+4n (GPIO0 is XTAL_32K_P)
 *   FUN_PU bit8, FUN_PD bit7, FUN_IE bit9, MCU_SEL [14:12] = 1 for GPIO.
 *
 * These high addresses differ from the C3 (GPIO 0x60004000, IO_MUX
 * 0x60009000): on the C6 the 0x60009000 page is TIMERGROUP1, and IO_MUX /
 * GPIO moved up to 0x60090000 / 0x60091000.  Writing the C3 addresses does
 * not fault - it quietly pokes timer/I2C registers instead and every pin
 * reads 0 (measured on hardware 2026-12-18).
 *
 * The one C6 difference from the C3/P4 is in GPIO_FUNCn_OUT_SEL_CFG:
 * bit 9 (OEN_SEL) must be 1 so the output enable comes from
 * GPIO_ENABLE_REG[n].  With OEN_SEL=0 the pad listens to the peripheral
 * output-enable signal instead, so GPIO_OUT_W1TS/W1TC never reach the pad.
 * The C3/P4 ports write just 128 there because their default is the other
 * way round; writing 128 on the C6 left the pin undriven (hardware check
 * 2026-12-18).
 *
 * All level/enable changes go through write-1-to-set/clear registers, so
 * setting one pin never needs a read-modify-write of the others. */

#define GPIO_BASE        0x60091000u
#define GPIO_OUT_W1TS    (GPIO_BASE + 0x08u)
#define GPIO_OUT_W1TC    (GPIO_BASE + 0x0Cu)
#define GPIO_ENABLE_W1TS (GPIO_BASE + 0x24u)
#define GPIO_ENABLE_W1TC (GPIO_BASE + 0x28u)
#define GPIO_IN_REG      (GPIO_BASE + 0x3Cu)
#define GPIO_FUNC_OUT(n) (GPIO_BASE + 0x554u + 4u * (uint32_t)(n))

#define IO_MUX_BASE      0x60090000u
/* IO_MUX_GPIO0_REG is the XTAL_32K_P cell at base + 0x04; GPIO0..30 follow
 * one word each (GPIO16/17 are U0TXD/U0RXD, GPIO24..30 the SPI pads). */
#define IO_MUX(n)        (IO_MUX_BASE + 0x04u + 4u * (uint32_t)(n))

#define IO_MUX_FUN_WPD   (1u << 7)
#define IO_MUX_FUN_WPU   (1u << 8)
#define IO_MUX_FUN_IE    (1u << 9)
#define IO_MUX_MCU_SEL_M (7u << 12)
#define IO_MUX_MCU_SEL_GPIO (1u << 12)   /* function 1 = GPIO */

#define SIG_GPIO_OUT_IDX 128u    /* output = GPIO_OUT_REG[n] */
#define GPIO_OEN_FROM_ENABLE (1u << 9)

/* SOC_GPIO_PIN_COUNT = 31: GPIO0..GPIO30. */
#define C6_GPIO_PINS 31

int plat_gpio_count(void)
{
    return C6_GPIO_PINS;
}

int plat_gpio_configure(int pin, int mode)
{
    uint32_t mux;

    if (pin < 0 || pin >= C6_GPIO_PINS)
        return -1;

    mux = mmio_read32(IO_MUX(pin)) & ~(IO_MUX_MCU_SEL_M | IO_MUX_FUN_IE |
                                       IO_MUX_FUN_WPU | IO_MUX_FUN_WPD);
    mux |= IO_MUX_MCU_SEL_GPIO;

    switch (mode) {
    case PLAT_GPIO_IN:
        mux |= IO_MUX_FUN_IE;
        mmio_write32(GPIO_ENABLE_W1TC, 1u << pin);
        break;
    case PLAT_GPIO_IN_PULLUP:
        mux |= IO_MUX_FUN_IE | IO_MUX_FUN_WPU;
        mmio_write32(GPIO_ENABLE_W1TC, 1u << pin);
        break;
    case PLAT_GPIO_IN_PULLDOWN:
        mux |= IO_MUX_FUN_IE | IO_MUX_FUN_WPD;
        mmio_write32(GPIO_ENABLE_W1TC, 1u << pin);
        break;
    case PLAT_GPIO_OUT:
        /* Input enable stays on so a read-back reports the level actually
         * driven on the pad.  OEN_SEL=1 selects GPIO_ENABLE_REG[n] as the
         * output-enable source (see the header comment). */
        mux |= IO_MUX_FUN_IE;
        mmio_write32(GPIO_FUNC_OUT(pin),
                     SIG_GPIO_OUT_IDX | GPIO_OEN_FROM_ENABLE);
        mmio_write32(GPIO_ENABLE_W1TS, 1u << pin);
        break;
    default:
        return -1;
    }

    mmio_write32(IO_MUX(pin), mux);
    return 0;
}

int plat_gpio_write(int pin, int value)
{
    if (pin < 0 || pin >= C6_GPIO_PINS)
        return -1;
    mmio_write32(value ? GPIO_OUT_W1TS : GPIO_OUT_W1TC, 1u << pin);
    return 0;
}

int plat_gpio_read(int pin)
{
    if (pin < 0 || pin >= C6_GPIO_PINS)
        return -1;
    return (int)((mmio_read32(GPIO_IN_REG) >> pin) & 1u);
}
