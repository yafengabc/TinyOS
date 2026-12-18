#include "platform.h"
#include "board.h"
#include "board_internal.h"
#include "gpspi.h"

#ifdef TOS_SPI

/* Shared GP-SPI master driver for the ESP32 C3/C6/P4 ports.
 *
 * All three chips have a general-purpose SPI2 controller with the same
 * CPU-controlled ("buffer") layout: a 16-word buffer covers 64 bytes per
 * transaction, so longer transfers are split into 64-byte chunks with the
 * chip select held low across them.  The register offsets are identical;
 * chip base, clock source and word byte order come from plat_gpspi_hw().
 *
 * Pins are routed through the GPIO matrix from the board contract:
 *   TOS_SPI_SCK_PIN / TOS_SPI_MOSI_PIN / TOS_SPI_MISO_PIN
 *   TOS_SPI_SIG_CLK / TOS_SPI_SIG_Q_IN / TOS_SPI_SIG_D_OUT
 * CS is a plain caller-owned GPIO (hardware CS disabled).
 *
 * `mode == 4` is the userland "internal loopback" convention: the SPI FSPIQ
 * input is routed from the MOSI pad, so the driven waveform is sampled back
 * without an external jumper. */

#define SPI_CMD_OFF        0x00u
#define SPI_CTRL_OFF       0x08u
#define SPI_CLOCK_OFF      0x0Cu
#define SPI_USER_OFF       0x10u
#define SPI_USER1_OFF      0x14u
#define SPI_USER2_OFF      0x18u
#define SPI_MS_DLEN_OFF    0x1Cu
#define SPI_MISC_OFF       0x20u
#define SPI_DIN_MODE_OFF   0x24u
#define SPI_DIN_NUM_OFF    0x28u
#define SPI_W0_OFF         0x98u
#define SPI_SLAVE_OFF      0xE0u
#define SPI_CLK_GATE_OFF   0xE8u

#define SPI_USR            (1u << 24)
#define SPI_UPDATE         (1u << 23)
#define SPI_CLKCNT_N_S     12
#define SPI_CLKCNT_H_S     6
#define SPI_CLKCNT_L_S     0
#define SPI_USR_MISO       (1u << 28)
#define SPI_USR_MOSI       (1u << 27)
#define SPI_CK_OUT_EDGE    (1u << 9)
#define SPI_DOUTDIN        (1u << 0)
#define SPI_CS_DIS_ALL     0x3Fu
#define SPI_CK_IDLE_EDGE   (1u << 29)
#define SPI_SLAVE_MODE     (1u << 26)

#define SPI_CHUNK          64

static uint32_t g_base;
static int g_ready;

static inline uint32_t spi_rd(uint32_t off)
{
    return mmio_read32(g_base + off);
}

static inline void spi_wr(uint32_t off, uint32_t v)
{
    mmio_write32(g_base + off, v);
}

static void spi_wait_update(void)
{
    for (uint32_t i = 0; i < 10000u; i++)
        if (!(spi_rd(SPI_CMD_OFF) & SPI_UPDATE))
            break;
}

static void spi_init_once(void)
{
    const gpspi_hw_t *hw = plat_gpspi_hw();

    if (g_ready)
        return;
    g_base = hw->base;
    hw->init_hw();

    spi_wr(SPI_SLAVE_OFF, spi_rd(SPI_SLAVE_OFF) & ~SPI_SLAVE_MODE);
    spi_wr(SPI_CTRL_OFF, 0);                    /* MSB first, single line */
    spi_wr(SPI_MISC_OFF, SPI_CS_DIS_ALL);       /* CS is a plain GPIO     */
    spi_wr(SPI_DIN_MODE_OFF, 0);
    spi_wr(SPI_DIN_NUM_OFF, 0);
    spi_wr(SPI_USER1_OFF, 0);
    spi_wr(SPI_USER2_OFF, 0);
    g_ready = 1;
}

/* Route FSPIQ input from MOSI for internal loopback (mode 4), or from the
 * MISO pad for normal transfers. */
static void spi_route_miso(int loopback)
{
    uint32_t pin = loopback ? (uint32_t)TOS_SPI_MOSI_PIN
                            : (uint32_t)TOS_SPI_MISO_PIN;

    mmio_write32(TOS_GPIO_FUNC_IN(TOS_SPI_SIG_Q_IN),
                 pin | TOS_GPIO_IN_SEL_EN);
}

static void spi_pins_once(void)
{
    /* Output enable for SCK/MOSI comes from the SPI peripheral, so write the
     * matrix selector without the OEN_SEL bit that plat_gpio_configure sets
     * for a plain GPIO. */
    if (plat_gpio_configure(TOS_SPI_SCK_PIN, PLAT_GPIO_OUT) < 0)
        return;
    mmio_write32(TOS_GPIO_FUNC_OUT(TOS_SPI_SCK_PIN), TOS_SPI_SIG_CLK);

    if (plat_gpio_configure(TOS_SPI_MOSI_PIN, PLAT_GPIO_OUT) < 0)
        return;
    mmio_write32(TOS_GPIO_FUNC_OUT(TOS_SPI_MOSI_PIN), TOS_SPI_SIG_D_OUT);

    if (plat_gpio_configure(TOS_SPI_MISO_PIN, PLAT_GPIO_IN_PULLUP) < 0)
        return;
    spi_route_miso(0);
}

static int spi_apply(int freq_hz, int mode)
{
    const gpspi_hw_t *hw = plat_gpspi_hw();
    uint32_t base = hw->src_hz();
    uint32_t n, user, misc;

    if (freq_hz <= 0 || mode < 0 || mode > 3 || base == 0)
        return -1;
    if ((uint32_t)freq_hz > base / 2u)
        freq_hz = (int)(base / 2u);

    n = base / (uint32_t)freq_hz;               /* (N+1) */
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

    spi_wr(SPI_CLOCK_OFF,
           (((n + 1u) / 2u - 1u) << SPI_CLKCNT_H_S) |
           (n << SPI_CLKCNT_N_S) |
           (n << SPI_CLKCNT_L_S));              /* EQU_SYSCLK=0, PRE=0 */
    spi_wr(SPI_USER_OFF, user);
    spi_wr(SPI_MISC_OFF, misc);
    spi_wr(SPI_CMD_OFF, SPI_UPDATE);
    spi_wait_update();
    return 0;
}

static void spi_put_word(uint32_t idx, const uint8_t *p, int n, int be)
{
    uint32_t w = 0;

    for (int i = 0; i < 4; i++) {
        uint32_t b = (uint32_t)((p && i < n) ? p[i] : 0u);
        w |= b << (be ? (24 - 8 * i) : (8 * i));
    }
    spi_wr(SPI_W0_OFF + 4u * idx, w);
}

static void spi_get_word(uint32_t idx, uint8_t *p, int n, int be)
{
    uint32_t w = spi_rd(SPI_W0_OFF + 4u * idx);

    for (int i = 0; i < n; i++)
        p[i] = (uint8_t)(w >> (be ? (24 - 8 * i) : (8 * i)));
}

int plat_spi_count(void)
{
    return 1;
}

int plat_spi_xfer(int bus, int cs_gpio, int freq_hz, int mode,
                  const void *tx, void *rx, int len)
{
    const gpspi_hw_t *hw = plat_gpspi_hw();
    const uint8_t *out = (const uint8_t *)tx;
    uint8_t *in = (uint8_t *)rx;
    int loopback = (mode == 4);

    if (bus != 0 || len < 0)
        return -1;
    if (len > 0 && !out && !in)
        return -1;
    if (loopback)
        mode = 0;                               /* loopback uses SPI mode 0 */
    if (mode < 0 || mode > 3)
        return -1;

    spi_init_once();
    spi_pins_once();
    spi_route_miso(loopback);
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
            spi_put_word((uint32_t)(i / 4), out ? out + off + i : 0, n,
                         hw->word_be);
        }

        spi_wr(SPI_MS_DLEN_OFF, (uint32_t)chunk * 8u - 1u);
        spi_wr(SPI_CMD_OFF, SPI_UPDATE);
        spi_wait_update();
        spi_wr(SPI_CMD_OFF, SPI_USR);

        int done = 0;
        for (uint32_t i = 0; i < 2000000u; i++) {
            if (!(spi_rd(SPI_CMD_OFF) & SPI_USR)) {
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
                spi_get_word((uint32_t)(i / 4), in + off + i, n,
                             hw->word_be);
            }
        }
    }

    if (cs_gpio >= 0)
        plat_gpio_write(cs_gpio, 1);
    if (loopback)
        spi_route_miso(0);                      /* restore normal MISO pin */
    return ok ? len : -1;
}

#endif /* TOS_SPI */
