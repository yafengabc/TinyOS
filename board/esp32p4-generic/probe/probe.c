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

static void usj_puthex(u32 v)
{
    usj_puts("0x");
    for (int i = 28; i >= 0; i -= 4) {
        u32 d = (v >> i) & 0xfu;
        usj_putc((char)(d < 10 ? '0' + d : 'a' + d - 10));
    }
}

static void usj_putdec(u32 v)
{
    u32 div = 1000000000u;
    int started = 0;

    while (div) {
        u32 d = 0;
        while (v >= div) {
            v -= div;
            d++;
        }
        if (d || started || div == 1) {
            usj_putc((char)('0' + d));
            started = 1;
        }
        div /= 10u;
    }
}

static u32 csr_misa(void)    { u32 v; __asm__ volatile("csrr %0, misa"    : "=r"(v)); return v; }
static u32 csr_mhartid(void) { u32 v; __asm__ volatile("csrr %0, mhartid" : "=r"(v)); return v; }
static u32 csr_mvendorid(void){u32 v; __asm__ volatile("csrr %0, mvendorid":"=r"(v)); return v; }
static u32 csr_marchid(void) { u32 v; __asm__ volatile("csrr %0, marchid" : "=r"(v)); return v; }
static u32 csr_mimpid(void)  { u32 v; __asm__ volatile("csrr %0, mimpid"  : "=r"(v)); return v; }
static u32 csr_mcycle(void)  { u32 v; __asm__ volatile("csrr %0, mcycle"  : "=r"(v)); return v; }

/* ROM exports (esp32p4.rom.ld): ets_get_cpu_frequency at 0x4FC00040 and
 * rtc_get_reset_reason at 0x4FC00018.  Calling them keeps this probe from
 * guessing the clock and gives the reset-cause code the kernel will have to
 * reproduce later. */
static u32 rom_cpu_mhz(void)      { return ((u32 (*)(void))0x4FC00040u)(); }
static u32 rom_reset_reason(void) { return ((u32 (*)(u32))0x4FC00018u)(0); }

/* misa extension bits are alphabetical: bit 0 = A, bit 8 = I, bit 12 = M. */
static void usj_put_isa(u32 misa)
{
    usj_puts("rv32");
    for (int b = 0; b < 26; b++)
        if (misa & (1u << b))
            usj_putc((char)('a' + b));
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

    usj_puts("csr: misa=");
    usj_puthex(csr_misa());
    usj_puts(" isa=");
    usj_put_isa(csr_misa());
    usj_puts(" hart=");
    usj_putdec(csr_mhartid());
    usj_puts("\ncsr: mvendorid=");
    usj_puthex(csr_mvendorid());
    usj_puts(" marchid=");
    usj_puthex(csr_marchid());
    usj_puts(" mimpid=");
    usj_puthex(csr_mimpid());
    usj_puts("\n");

    /* HP_SYS_CLKRST: CPU_SRC_FREQ0 (RO, +0xDC) and CPU_CLK_STATUS0
     * (RO, +0xE0).  Print raw; the ROM has not run the IDF clock tree yet,
     * so this is the hand-off frequency, not the 400 MHz maximum. */
    usj_puts("clk: cpu_src_freq0=");
    usj_puthex(*reg(0x500E6000u + 0xDCu));
    usj_puts(" status0=");
    usj_puthex(*reg(0x500E6000u + 0xE0u));
    usj_puts("\n");

    usj_puts("rom: cpu_mhz=");
    usj_putdec(rom_cpu_mhz());
    usj_puts(" reset_reason=");
    usj_puthex(rom_reset_reason());
    usj_puts("\n");

    /* Cross-check the clock register against the cycle counter: sample
     * CLINT mtime for a fixed window and count mcycle.  The host divides
     * the deltas; no divide is needed here (rv32 has no hardware divide
     * and this probe links without libgcc). */
    {
        u32 t0 = *reg(0x2000BFF8u);          /* CLINT mtime, low word */
        u32 c0 = csr_mcycle();
        u32 t1, c1;

        while ((u32)(*reg(0x2000BFF8u) - t0) < 1000000u)
            ;
        t1 = *reg(0x2000BFF8u);
        c1 = csr_mcycle();
        usj_puts("perf: dcycle=");
        usj_putdec(c1 - c0);
        usj_puts(" dmtime=");
        usj_putdec(t1 - t0);
        usj_puts("\n");
    }

    for (;;)
        ;
}
