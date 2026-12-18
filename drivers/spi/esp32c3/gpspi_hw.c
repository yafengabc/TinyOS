#include "platform.h"
#include "board.h"
#include "board_internal.h"
#include "gpspi.h"

#ifdef TOS_SPI

#define SYSTEM_BASE        0x60026000u
#define PERIP_CLK_EN0      (SYSTEM_BASE + 0x10u)
#define PERIP_RST_EN0      (SYSTEM_BASE + 0x18u)
#define PERIP_SPI2         (1u << 6)
#define PERIP_SPI2_DMA     (1u << 22)

#define SPI2_BASE          0x60024000u
#define SPI2_CLK_GATE      (SPI2_BASE + 0xE8u)

static uint32_t gpspi_src_hz(void)
{
    return (c3_apb_hz() >= 80000000u) ? 80000000u : 40000000u;
}

static void gpspi_init_hw(void)
{
    uint32_t clk_gate;

    mmio_write32(PERIP_CLK_EN0,
                 mmio_read32(PERIP_CLK_EN0) | PERIP_SPI2 | PERIP_SPI2_DMA);
    mmio_write32(PERIP_RST_EN0, mmio_read32(PERIP_RST_EN0) & ~PERIP_SPI2);

    /* CLK_EN gates the register file, MST_CLK_ACTIVE powers the module.
     * MST_CLK_SEL: 1 = PLL_F80M, 0 = XTAL. */
    clk_gate = (1u << 0) | (1u << 1);
    if (c3_apb_hz() >= 80000000u)
        clk_gate |= (1u << 2);
    mmio_write32(SPI2_CLK_GATE, clk_gate);
}

static const gpspi_hw_t hw = {
    SPI2_BASE,
    gpspi_src_hz,
    1,                              /* big-endian words */
    gpspi_init_hw,
};

const gpspi_hw_t *plat_gpspi_hw(void)
{
    return &hw;
}

#endif /* TOS_SPI */
