#include "platform.h"
#include "board.h"
#include "board_internal.h"
#include "gpspi.h"

#ifdef TOS_SPI

#define SPI2_BASE          0x60081000u
#define SPI2_CLK_GATE      (SPI2_BASE + 0xE8u)

static uint32_t gpspi_src_hz(void)
{
    return 40000000u;               /* fixed XTAL */
}

static void gpspi_init_hw(void)
{
    uint32_t v;

    /* PCR SPI2: APB clock on, pulse function reset, release. */
    v = mmio_read32(C6_PCR_SPI2_CONF);
    v |= (1u << 0);
    mmio_write32(C6_PCR_SPI2_CONF, v);
    mmio_write32(C6_PCR_SPI2_CONF, v | (1u << 1));
    mmio_write32(C6_PCR_SPI2_CONF, v & ~(1u << 1));

    /* Function clock: XTAL (sel=0), enabled. */
    v = mmio_read32(C6_PCR_SPI2_CLKM);
    v &= ~(3u << 20);
    v |= (1u << 22);
    mmio_write32(C6_PCR_SPI2_CLKM, v);

    /* CLK_EN gates the register file; MST_CLK_ACTIVE powers the module.
     * Source mux is PCR_SPI2_CLKM, so MST_CLK_SEL stays 0. */
    mmio_write32(SPI2_CLK_GATE, (1u << 0) | (1u << 1));
}

static const gpspi_hw_t hw = {
    SPI2_BASE,
    gpspi_src_hz,
    0,                              /* little-endian words */
    gpspi_init_hw,
};

const gpspi_hw_t *plat_gpspi_hw(void)
{
    return &hw;
}

#endif /* TOS_SPI */
