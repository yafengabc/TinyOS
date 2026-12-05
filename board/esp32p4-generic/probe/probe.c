/*
 * Minimal ESP32-P4 probe.  Output goes to the USB-Serial/JTAG block at
 * 0x500D2000, the same port esptool uses, so no UART pin or second cable is
 * needed.
 *
 * This first version touches only the pad-enable bits: it does not enable
 * or reset the USB clock, does not remap pins and does not select an
 * external PHY.  If the ROM already left the block running (as it does for
 * the C3), the banner appears; if not, the next step adds the HP_SYS /
 * LP_AON clock gates.  Keeping the first attempt this small is deliberate:
 * losing the USB block would also lose the only way to reflash this board.
 */

typedef unsigned int u32;

#define USJ_BASE        0x500D2000u
#define USJ_EP1         0x00u
#define USJ_EP1_CONF    0x04u
#define USJ_IN_DATA_FREE (1u << 1)
#define USJ_WR_DONE      (1u << 0)
#define USJ_CONF0       0x18u
#define USJ_DP_PULLUP    (1u << 9)
#define USJ_USB_PAD_EN   (1u << 14)

static volatile u32 *reg(u32 addr) { return (volatile u32 *)addr; }

/* The ROM arms TIMG0's MWDT in flash-boot mode before it jumps to the image
 * (the stock boot log shows rst:0x7 HP_SYS_HP_WDT_RESET unless the image
 * clears it).  wdtconfig0 is bit 31 = enable, bit 14 = flashboot enable and
 * bit 22 = write-through update; the config block is write-protected until
 * the key is written to wdtwprotect.  Disabling it is safe and does not
 * touch USB. */
#define TIMG0_BASE        0x500C2000u
#define TIMG_WDTCONFIG0   0x48u
#define TIMG_WDTWPROTECT  0x64u
#define WDT_WKEY          0x50D83AA1u

static void wdt_flashboot_off(void)
{
    u32 v;

    *reg(TIMG0_BASE + TIMG_WDTWPROTECT) = WDT_WKEY;
    v = *reg(TIMG0_BASE + TIMG_WDTCONFIG0);
    v &= ~((1u << 31) | (1u << 14));    /* wdt_en, wdt_flashboot_mod_en */
    v |= (1u << 22);                    /* wdt_conf_update_en (WT)      */
    *reg(TIMG0_BASE + TIMG_WDTCONFIG0) = v;
    *reg(TIMG0_BASE + TIMG_WDTWPROTECT) = 0;
}

static void usj_putc(char c)
{
    u32 spins = 0;

    while (!(*reg(USJ_BASE + USJ_EP1_CONF) & USJ_IN_DATA_FREE)) {
        if (++spins > 2000000u)
            break;          /* no host: write anyway, do not hang */
    }
    *reg(USJ_BASE + USJ_EP1) = (u32)(unsigned char)c;
}

static void usj_puts(const char *s)
{
    while (*s)
        usj_putc(*s++);
    *reg(USJ_BASE + USJ_EP1_CONF) = USJ_WR_DONE;
}

void probe_main(void)
{
    /* The ROM's flash-boot watchdog fires ~1 s after the jump; clear it
     * before anything else so the banner is not a reboot loop. */
    wdt_flashboot_off();

    /* Pad enable + D+ pull-up; phy_sel = 0 is the internal PHY.  The ROM's
     * clock/PLL state is left untouched, so this cannot take the download
     * port away from esptool. */
    *reg(USJ_BASE + USJ_CONF0) |= USJ_DP_PULLUP | USJ_USB_PAD_EN;

    usj_puts("TinyOS ESP32-P4 B-5a probe: alive\n");

    for (;;)
        ;
}
