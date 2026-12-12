/* GPIO for the ESP32-P4 (hw_ver3 register layout, chip rev v3.2).
 *
 * Like the C3, every P4 pad goes through an IO_MUX cell and then the GPIO
 * matrix.  Software-driven I/O needs four things, in this order:
 *
 *   1. IO_MUX[n].mcu_sel = 1   "this pad belongs to the GPIO peripheral"
 *      (function 0 is the pad's alternate, e.g. UART0 on 37/38 - leaving
 *       mcu_sel at its reset value of 0 is why GPIO_OUT never reaches the
 *       pad on those pins; measured on silicon 2026-12-12)
 *   2. IO_MUX[n].fun_ie        input enable (also needed to read back OUT)
 *   3. GPIO_FUNCn_OUT_SEL = 256  "output is driven by GPIO_OUT_REG[n]"
 *   4. GPIO_ENABLE_W1TS bit n  output driver on (OEN_SEL must be 0 so the
 *      enable comes from GPIO_ENABLE_REG, which is esp-idf's default)
 *
 * All level and enable changes use write-1-to-set/clear registers, so two
 * cores can touch different pins without read-modify-write races.
 *
 * Register addresses come from esp-idf release/v5.4,
 * components/soc/esp32p4/register/hw_ver3/soc/{gpio_reg.h,io_mux_reg.h,
 * io_mux_struct.h}.  Base 0x500E0000 = HPPERIPH1_BASE(0x500C0000)+0x20000;
 * IO_MUX base 0x500E1000 = HPPERIPH1_BASE+0x21000.  Both differ from the
 * C3 (0x60004000 / 0x60009000) and from the P4's own low-power GPIO block.
 *
 * Pins 24..27 are wired to the two internal USB PHYs (USJ on 24/25, USB-OTG
 * on 26/27).  Driving them as GPIO requires clearing the PHY's pad_enable
 * first, which would take the console down; those pins are refused here. */

#include "platform.h"
#include "board.h"

#define GPIO_BASE        0x500E0000u
#define GPIO_OUT_REG     (GPIO_BASE + 0x04u)
#define GPIO_OUT_W1TS    (GPIO_BASE + 0x08u)
#define GPIO_OUT_W1TC    (GPIO_BASE + 0x0Cu)
#define GPIO_OUT1_REG    (GPIO_BASE + 0x10u)
#define GPIO_OUT1_W1TS   (GPIO_BASE + 0x14u)
#define GPIO_OUT1_W1TC   (GPIO_BASE + 0x18u)
#define GPIO_ENABLE_W1TS (GPIO_BASE + 0x24u)
#define GPIO_ENABLE_W1TC (GPIO_BASE + 0x28u)
#define GPIO_ENABLE1_W1TS (GPIO_BASE + 0x30u)
#define GPIO_ENABLE1_W1TC (GPIO_BASE + 0x34u)
#define GPIO_IN_REG      (GPIO_BASE + 0x3Cu)
#define GPIO_IN1_REG     (GPIO_BASE + 0x40u)
#define GPIO_FUNC_OUT(n) (GPIO_BASE + 0x558u + 4u * (uint32_t)(n))

#define IO_MUX_BASE      0x500E1000u
/* io_mux_reg.h: IO_MUX_GPIO0_REG = REG_IO_MUX_BASE + 0x4, i.e. the first
 * U_PAD cell sits one word past the base.  The +1 is not optional: writing
 * base+4*n configures pin n-1 (measured 2026-12-12: GPIO51's mcu_sel stayed
 * 0 until base+0xD0 was used). */
#define IO_MUX(n)        (IO_MUX_BASE + 4u * ((uint32_t)(n) + 1u))

#define IO_MUX_FUN_WPD   (1u << 7)
#define IO_MUX_FUN_WPU   (1u << 8)
#define IO_MUX_FUN_IE    (1u << 9)
#define IO_MUX_MCU_SEL_M (7u << 12)
#define IO_MUX_MCU_SEL_GPIO (1u << 12)

#define SIG_GPIO_OUT_IDX 256u     /* GPIO_OUT_REG[n] drives the pad */

#define P4_GPIO_PINS 55           /* GPIO0..GPIO54 */

/* Pin mask / bit for either bank.  The P4 splits the 55 pins into a low
 * register pair (0..31) and a high pair (32..54); every W1TS/W1TC write
 * therefore has to pick the right one. */
static inline uint32_t bank_mask(int pin, uint32_t *w1ts, uint32_t *w1tc)
{
    if (pin < 32) {
        *w1ts = GPIO_OUT_W1TS;
        *w1tc = GPIO_OUT_W1TC;
        return 1u << pin;
    }
    *w1ts = GPIO_OUT1_W1TS;
    *w1tc = GPIO_OUT1_W1TC;
    return 1u << (pin - 32);
}

int plat_gpio_count(void)
{
    return P4_GPIO_PINS;
}

int plat_gpio_configure(int pin, int mode)
{
    uint32_t mux;

    if (pin < 0 || pin >= P4_GPIO_PINS)
        return -1;
    /* 24..27 are the internal USB PHY pads - see the file header. */
    if (pin >= 24 && pin <= 27)
        return -1;

    mux = mmio_read32(IO_MUX(pin)) &
          ~(IO_MUX_MCU_SEL_M | IO_MUX_FUN_IE | IO_MUX_FUN_WPU | IO_MUX_FUN_WPD);
    mux |= IO_MUX_MCU_SEL_GPIO;         /* function 1 = plain GPIO on the P4 */

    switch (mode) {
    case PLAT_GPIO_IN:
        mux |= IO_MUX_FUN_IE;
        if (pin < 32)
            mmio_write32(GPIO_ENABLE_W1TC, 1u << pin);
        else
            mmio_write32(GPIO_ENABLE1_W1TC, 1u << (pin - 32));
        break;
    case PLAT_GPIO_IN_PULLUP:
        mux |= IO_MUX_FUN_IE | IO_MUX_FUN_WPU;
        if (pin < 32)
            mmio_write32(GPIO_ENABLE_W1TC, 1u << pin);
        else
            mmio_write32(GPIO_ENABLE1_W1TC, 1u << (pin - 32));
        break;
    case PLAT_GPIO_IN_PULLDOWN:
        mux |= IO_MUX_FUN_IE | IO_MUX_FUN_WPD;
        if (pin < 32)
            mmio_write32(GPIO_ENABLE_W1TC, 1u << pin);
        else
            mmio_write32(GPIO_ENABLE1_W1TC, 1u << (pin - 32));
        break;
    case PLAT_GPIO_OUT:
        /* Keep input enable on so a read-back reports the driven level, the
         * same contract the C3 and RP2 ports give userland.
         *
         * OUT_SEL=256 picks GPIO_OUT_REG; OEN_SEL (bit10) stays 0 so the
         * pad's output-enable follows GPIO_ENABLE_REG.  Writing the whole
         * FUNC register is safe: bits 9..11 are all zero by design. */
        mux |= IO_MUX_FUN_IE;
        mmio_write32(GPIO_FUNC_OUT(pin), SIG_GPIO_OUT_IDX);
        if (pin < 32)
            mmio_write32(GPIO_ENABLE_W1TS, 1u << pin);
        else
            mmio_write32(GPIO_ENABLE1_W1TS, 1u << (pin - 32));
        break;
    default:
        return -1;
    }

    mmio_write32(IO_MUX(pin), mux);
    return 0;
}

int plat_gpio_write(int pin, int value)
{
    uint32_t w1ts, w1tc, mask;

    if (pin < 0 || pin >= P4_GPIO_PINS || (pin >= 24 && pin <= 27))
        return -1;
    mask = bank_mask(pin, &w1ts, &w1tc);
    mmio_write32(value ? w1ts : w1tc, mask);
    return 0;
}

int plat_gpio_read(int pin)
{
    if (pin < 0 || pin >= P4_GPIO_PINS || (pin >= 24 && pin <= 27))
        return -1;
    if (pin < 32)
        return (int)((mmio_read32(GPIO_IN_REG) >> pin) & 1u);
    return (int)((mmio_read32(GPIO_IN1_REG) >> (pin - 32)) & 1u);
}
