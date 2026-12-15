#include "platform.h"
#include "board.h"
#include "board_internal.h"

#ifdef TOS_SPI

/* SPI master on the ESP32-P4's general-purpose SPI2 controller.
 *
 * SPI0/SPI1 are the flash/PSRAM controllers; SPI2 is the one on the header.
 * The controller's register block is the same generic SPI block as on the
 * C3 (0x500D0000, CPU-controlled buffer mode, 16 words = 64 bytes per
 * transaction, longer transfers split with CS held low).  What differs is
 * the clock tree: the source is selected in HP_SYS_CLKRST PERI_CLK_CTRL116,
 * and the function clock is a fixed 40 MHz XTAL (source selector value 0),
 * so the divider math does not depend on the CPU/APB rate.
 *
 * Pins (routed through the GPIO matrix, so board policy):
 *
 *   SCK  = GPIO30  -> SPI2_CK_PAD_OUT (53)
 *   MOSI = GPIO29  -> SPI2_D_PAD_OUT  (55)
 *   MISO = GPIO31  <- SPI2_Q_PAD_IN   (54)
 *   CS   = a plain GPIO from the caller (hardware CS is disabled)
 *
 * All three are on the J7 header of the WT9932P4-TINY board and are also
 * the chip's IO_MUX SPI2 alternate pins.  The GP-SPI data buffer is
 * little-endian per 32-bit word (byte 0 in [7:0], see spi_put_word). */

#define SPI_BASE            0x500D0000u

#define SPI_CMD             (SPI_BASE + 0x00u)
#define SPI_CTRL            (SPI_BASE + 0x08u)
#define SPI_CLOCK           (SPI_BASE + 0x0Cu)
#define SPI_USER            (SPI_BASE + 0x10u)
#define SPI_USER1           (SPI_BASE + 0x14u)
#define SPI_USER2           (SPI_BASE + 0x18u)
#define SPI_MS_DLEN         (SPI_BASE + 0x1Cu)
#define SPI_MISC            (SPI_BASE + 0x20u)
#define SPI_DIN_MODE        (SPI_BASE + 0x24u)
#define SPI_DIN_NUM         (SPI_BASE + 0x28u)
#define SPI_W(n)            (SPI_BASE + 0x98u + 4u * (uint32_t)(n))
#define SPI_SLAVE           (SPI_BASE + 0xE0u)
#define SPI_CLK_GATE        (SPI_BASE + 0xE8u)

#define SPI_USR             (1u << 24)
#define SPI_UPDATE          (1u << 23)

#define SPI_CLKCNT_N_S      12
#define SPI_CLKCNT_H_S      6
#define SPI_CLKCNT_L_S      0

#define SPI_USR_MISO        (1u << 28)
#define SPI_USR_MOSI        (1u << 27)
#define SPI_CK_OUT_EDGE     (1u << 9)
#define SPI_DOUTDIN         (1u << 0)

#define SPI_CS_DIS_ALL      0x3Fu          /* CS0..CS5 disabled            */
#define SPI_CK_IDLE_EDGE    (1u << 29)
#define SPI_SLAVE_MODE      (1u << 26)

#define SPI_SRC_HZ          40000000u      /* fixed XTAL */
#define SPI_CHUNK           64             /* 16 words */

#define SIG_FSPICLK_OUT     53u
#define SIG_FSPIQ_IN        54u
#define SIG_FSPID_OUT       55u

#define SPI_SCK_PIN         30
#define SPI_MOSI_PIN        29
#define SPI_MISO_PIN        31

static int g_ready;

static void spi_init_once(void)
{
    uint32_t v;

    if (g_ready)
        return;

    /* Enable the SPI2 system and APB clocks, then release its reset. */
    mmio_write32(P4_SOC_CLK_CTRL1,
                 mmio_read32(P4_SOC_CLK_CTRL1) | (1u << 0));
    mmio_write32(P4_SOC_CLK_CTRL2,
                 mmio_read32(P4_SOC_CLK_CTRL2) | (1u << 19));
    v = mmio_read32(P4_HP_RST_EN2);
    mmio_write32(P4_HP_RST_EN2, v | (1u << 7));
    mmio_write32(P4_HP_RST_EN2, v & ~(1u << 7));

    /* GPSPI2: source XTAL, no high-speed divider, master clock on. */
    v = mmio_read32(P4_PERI_CLK_CTRL116);
    v &= ~((7u << 0) | (0xFFu << 4) | (0xFFu << 12));
    v |= (1u << 20);
    mmio_write32(P4_PERI_CLK_CTRL116, v);

    /* CLK_EN gates the register file; MST_CLK_ACTIVE powers the module.
     * The source mux is the one above, so CLK_GATE.MST_CLK_SEL stays 0. */
    mmio_write32(SPI_CLK_GATE, (1u << 0) | (1u << 1));

    mmio_write32(SPI_SLAVE, mmio_read32(SPI_SLAVE) & ~SPI_SLAVE_MODE);
    mmio_write32(SPI_CTRL, 0);                  /* MSB first, single line  */
    mmio_write32(SPI_MISC, SPI_CS_DIS_ALL);     /* CS is a plain GPIO      */
    mmio_write32(SPI_DIN_MODE, 0);
    mmio_write32(SPI_DIN_NUM, 0);
    mmio_write32(SPI_USER1, 0);
    mmio_write32(SPI_USER2, 0);

    g_ready = 1;
}

static void spi_pins_once(void)
{
    plat_gpio_configure(SPI_SCK_PIN, PLAT_GPIO_OUT);
    mmio_write32(P4_GPIO_FUNC_OUT(SPI_SCK_PIN), SIG_FSPICLK_OUT);

    plat_gpio_configure(SPI_MOSI_PIN, PLAT_GPIO_OUT);
    mmio_write32(P4_GPIO_FUNC_OUT(SPI_MOSI_PIN), SIG_FSPID_OUT);

    plat_gpio_configure(SPI_MISO_PIN, PLAT_GPIO_IN_PULLUP);
    mmio_write32(P4_GPIO_FUNC_IN(SIG_FSPIQ_IN),
                 (uint32_t)SPI_MISO_PIN | P4_GPIO_IN_SEL_EN);
}

static int spi_apply(int freq_hz, int mode)
{
    uint32_t n, user, misc;

    if (freq_hz <= 0 || mode < 0 || mode > 3)
        return -1;
    if ((uint32_t)freq_hz > SPI_SRC_HZ / 2u)
        freq_hz = (int)(SPI_SRC_HZ / 2u);

    n = SPI_SRC_HZ / (uint32_t)freq_hz;         /* (N+1) */
    if (n < 2u)
        n = 2u;
    if (n > 64u)
        n = 64u;
    n -= 1u;                                    /* N = clkcnt */

    user = SPI_DOUTDIN | SPI_USR_MOSI | SPI_USR_MISO;
    if (mode & 1)
        user |= SPI_CK_OUT_EDGE;                /* CPHA */
    misc = SPI_CS_DIS_ALL;
    if (mode & 2)
        misc |= SPI_CK_IDLE_EDGE;               /* CPOL */

    mmio_write32(SPI_CLOCK,
                 (((n + 1u) / 2u - 1u) << SPI_CLKCNT_H_S) |
                 (n << SPI_CLKCNT_N_S) |
                 (n << SPI_CLKCNT_L_S));        /* EQU_SYSCLK=0, PRE=0 */
    mmio_write32(SPI_USER, user);
    mmio_write32(SPI_MISC, misc);
    mmio_write32(SPI_CMD, SPI_UPDATE);
    for (uint32_t i = 0; i < 10000u; i++)
        if (!(mmio_read32(SPI_CMD) & SPI_UPDATE))
            break;
    return 0;
}

/* The P4's GP-SPI buffer is little-endian per 32-bit word (byte 0 in
 * [7:0]), unlike the C3's older GP-SPI block: esp-hal's P4 driver uses
 * u32::from_le_bytes / to_le_bytes for the same W registers. */
static void spi_put_word(uint32_t idx, const uint8_t *p, int n)
{
    uint32_t w = 0;

    for (int i = 0; i < 4; i++)
        w |= (uint32_t)((p && i < n) ? p[i] : 0u) << (8 * i);
    mmio_write32(SPI_W(idx), w);
}

static void spi_get_word(uint32_t idx, uint8_t *p, int n)
{
    uint32_t w = mmio_read32(SPI_W(idx));

    for (int i = 0; i < 4; i++)
        if (i < n)
            p[i] = (uint8_t)(w >> (8 * i));
}

int plat_spi_count(void)
{
    return 1;
}

int plat_spi_xfer(int bus, int cs_gpio, int freq_hz, int mode,
                  const void *tx, void *rx, int len)
{
    const uint8_t *out = (const uint8_t *)tx;
    uint8_t *in = (uint8_t *)rx;

    if (bus != 0 || len < 0)
        return -1;
    if (len > 0 && !out && !in)
        return -1;

    spi_init_once();
    spi_pins_once();
    if (spi_apply(freq_hz, mode) < 0)
        return -1;

    if (cs_gpio >= 0) {
        if (plat_gpio_configure(cs_gpio, PLAT_GPIO_OUT) < 0)
            return -1;
        plat_gpio_write(cs_gpio, 1);
        plat_gpio_write(cs_gpio, 0);
    }

    int ok = 1;
    for (int off = 0; off < len; off += SPI_CHUNK) {
        int chunk = len - off;
        if (chunk > SPI_CHUNK)
            chunk = SPI_CHUNK;

        for (int i = 0; i < chunk; i += 4) {
            int n = chunk - i;
            if (n > 4)
                n = 4;
            spi_put_word((uint32_t)(i / 4), out ? out + off + i : 0, n);
        }

        mmio_write32(SPI_MS_DLEN, (uint32_t)chunk * 8u - 1u);
        mmio_write32(SPI_CMD, SPI_UPDATE);
        for (uint32_t i = 0; i < 10000u; i++)
            if (!(mmio_read32(SPI_CMD) & SPI_UPDATE))
                break;
        mmio_write32(SPI_CMD, SPI_USR);

        int done = 0;
        for (uint32_t i = 0; i < 2000000u; i++) {
            if (!(mmio_read32(SPI_CMD) & SPI_USR)) {
                done = 1;
                break;
            }
        }
        if (!done) {
            ok = 0;
            break;
        }

        if (in) {
            for (int i = 0; i < chunk; i += 4) {
                int n = chunk - i;
                if (n > 4)
                    n = 4;
                spi_get_word((uint32_t)(i / 4), in + off + i, n);
            }
        }
    }

    if (cs_gpio >= 0)
        plat_gpio_write(cs_gpio, 1);
    return ok ? len : -1;
}

#endif /* TOS_SPI */
