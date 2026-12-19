/*
 * WebAssembly host wrapper for the RV32IMC / ESP32-C3 emulator core.
 *
 * The core files in this directory are the C port from RV32EMU-C, with
 * elf_load_mem() added so a browser can hand over ELF and littlefs images
 * directly instead of going through a host filesystem.  This file provides
 * the same machine setup as main.c, but with:
 *   - UART TX appended to an output ring drained through exports;
 *   - UART RX fed from an input ring at a serial-like pace;
 *   - wall-clock timers from WASI clock_gettime();
 *   - software reset preserving flash, and a hard reset reloading the
 *     pristine ramdisk.
 *
 * The module is built as a WASI reactor; the page calls _initialize() once,
 * allocates buffers with emu_alloc(), and drives emu_run_slice() from a Web
 * Worker.  No host filesystem, terminal or thread is used.
 */
#include "rv32.h"

#include <stdbool.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

bool g_quiet = true;

#define EMU_SYSTIMER_HZ 16000000u
#define EMU_RTC_HZ      136000u
#define RAMDISK_OFF     0x80000u
#define OUT_CAP         (64u * 1024u)
#define IN_CAP          (8u * 1024u)

typedef struct {
    bus_t *bus;
    cpu_t *cpu;
    uart_t *uart;
    rtc_t *rtc;
    c3timer_t *timer;
    gpio_t *gpio;
    usj_t *usj;
    c3intc_t *intc;
    c3systimer_t *systimer;
    c3efuse_t *efuse;
    c3adc_t *adc;
    c3extras_t *extras;
    c3spi_t *spi0;
    c3spi_t *spi1;
    flashmmu_t *mmu;
    c3cache_t *cache;
    c3xip_t *drom;
    c3xip_t *irom;
    rom_service_t *rom;
} machine_t;

static uint8_t *g_elf;
static uint32_t g_elf_len;
static uint8_t *g_ramdisk;
static uint32_t g_ramdisk_len;
static uint8_t *g_flash;
static machine_t *g_m;
static uart_t *g_uart;

static uint8_t  g_out[OUT_CAP];
static size_t   g_out_len;
static uint32_t g_out_dropped;

static uint8_t  g_in[IN_CAP];
static size_t   g_in_head;
static size_t   g_in_len;
static uint64_t g_last_feed_ns;

static uint64_t g_clk_prev;
static uint64_t g_rem_apb;
static uint64_t g_rem_st;
static uint64_t g_rem_rtc;

static uint64_t host_ns(void) {
    struct timespec ts;
    if (clock_gettime(CLOCK_MONOTONIC, &ts) != 0)
        return 0;
    return (uint64_t)ts.tv_sec * 1000000000ull + (uint64_t)ts.tv_nsec;
}

static uint64_t ns_to_counts(uint64_t ns, uint32_t hz, uint64_t *rem) {
    uint64_t whole = ns / 1000000000ull;
    uint64_t frac = ns % 1000000000ull;
    uint64_t acc = frac * (uint64_t)hz + *rem;
    *rem = acc % 1000000000ull;
    return whole * (uint64_t)hz + acc / 1000000000ull;
}

static void out_write(const char *data, size_t n) {
    if (!data || n == 0)
        return;
    if (n > OUT_CAP - g_out_len) {
        g_out_dropped += (uint32_t)(n - (OUT_CAP - g_out_len));
        n = OUT_CAP - g_out_len;
    }
    if (n) {
        memcpy(g_out + g_out_len, data, n);
        g_out_len += n;
    }
}

static void out_str(const char *s) {
    out_write(s, strlen(s));
}

static void tx_hook(const char *data, size_t n) {
    out_write(data, n);
}

static void machine_free(machine_t *m) {
    if (!m)
        return;
    cpu_free(m->cpu);
    bus_free(m->bus);
    rom_service_free(m->rom);
    c3extras_free(m->extras);
    c3xip_free(m->drom);
    c3xip_free(m->irom);
    c3cache_free(m->cache);
    flashmmu_free(m->mmu);
    c3spi_free(m->spi0);
    c3spi_free(m->spi1);
    c3adc_free(m->adc);
    c3efuse_free(m->efuse);
    c3systimer_free(m->systimer);
    c3timer_free(m->timer);
    c3intc_free(m->intc);
    gpio_free(m->gpio);
    usj_free(m->usj);
    rtc_free(m->rtc);
    free(m);
}

static machine_t *machine_new(const uint8_t *flash, uart_t *uart) {
    machine_t *m = (machine_t *)calloc(1, sizeof(*m));
    if (!m)
        return NULL;

    m->bus = bus_new();
    m->gpio = gpio_new();
    m->usj = usj_new();
    m->rtc = rtc_new();
    m->intc = c3intc_new();
    m->systimer = c3systimer_new();
    m->efuse = c3efuse_new();
    m->adc = c3adc_new();
    m->uart = uart;

    perip_attach_uart(m->bus, uart);
    perip_attach_gpio(m->bus, m->gpio);
    perip_attach_iomux(m->bus, m->gpio);
    perip_attach_usj(m->bus, m->usj);
    perip_attach_rtc(m->bus, m->rtc);
    perip_attach_intc(m->bus, m->intc);
    uart_set_intc(uart, m->intc);
    uart_set_tx_hook(uart, tx_hook, NULL);

    bus_add_ram(m->bus, FLASH_EMU_BASE, FLASH_SIZE);
    bus_copy_into(m->bus, FLASH_EMU_BASE, 0, flash, FLASH_SIZE);

    uint8_t *rom = (uint8_t *)malloc(ROM_SIZE);
    if (!rom) {
        machine_free(m);
        return NULL;
    }
    rom_build(rom);
    bus_load_rom(m->bus, 0, rom, ROM_SIZE);
    free(rom);

    rom_service_load_rom_data(m->bus);

    m->timer = c3timer_new(NULL);
    m->spi1 = c3spi_new(m->bus, FLASH_EMU_BASE, "C3SPI1");
    m->spi0 = c3spi_new(m->bus, FLASH_EMU_BASE, "C3SPI0");
    perip_attach_timer(m->bus, m->timer);
    perip_attach_systimer(m->bus, m->systimer);
    perip_attach_efuse(m->bus, m->efuse);
    perip_attach_adc(m->bus, m->adc);
    perip_attach_spi(m->bus, m->spi1, 0x60002000u);
    perip_attach_spi(m->bus, m->spi0, 0x60003000u);
    m->extras = c3extras_new(m->bus, m->intc);

    m->mmu = flashmmu_new(m->bus, FLASH_EMU_BASE, FLASH_SIZE);
    m->cache = c3cache_new(m->mmu);
    m->drom = c3xip_new(m->mmu, DROM_BASE, "DROM");
    m->irom = c3xip_new(m->mmu, IROM_BASE, "IROM");
    perip_attach_cache(m->bus, m->cache);
    perip_attach_xip(m->bus, m->drom);
    perip_attach_xip(m->bus, m->irom);

    m->cpu = cpu_new(m->bus);
    cpu_set_pmp_enforce(m->cpu, true);
    c3timer_set_cpu(m->timer, m->cpu);
    c3timer_set_div(m->timer, 1);
    c3timer_set_intc(m->timer, m->intc);
    c3systimer_set_intc(m->systimer, m->intc);
    c3intc_set_cpu(m->intc, m->cpu);

    uint32_t entry = elf_load_mem(g_elf, g_elf_len, m->bus);
    if (!entry) {
        machine_free(m);
        return NULL;
    }
    cpu_set_pc(m->cpu, entry);
    m->cpu->x[2] = 0x3FCDE000u;

    m->rom = rom_service_new(m->bus, uart);
    if (m->rom) {
        m->cpu->rom_call = (void (*)(void *, cpu_t *, uint32_t))rom_service_call;
        m->cpu->rom_ctx = m->rom;
    }
    return m;
}

static int start_machine(void) {
    g_m = machine_new(g_flash, g_uart);
    if (!g_m)
        return -1;
    g_clk_prev = host_ns();
    g_rem_apb = 0;
    g_rem_st = 0;
    g_rem_rtc = 0;
    g_last_feed_ns = host_ns();
    return 0;
}

static void snapshot_flash(void) {
    if (g_m)
        bus_copy_out(g_m->bus, FLASH_EMU_BASE, g_flash, FLASH_SIZE);
}

static void soft_reboot(void) {
    snapshot_flash();
    uart_reset(g_m->uart);
    machine_free(g_m);
    g_m = NULL;
    out_str("\r\n[booting]\r\n");
    start_machine();
}

static void feed_input(uint64_t now) {
    if (now < g_last_feed_ns || now - g_last_feed_ns < 1000000ull)
        return;
    g_last_feed_ns = now;
    size_t budget = 16;
    while (budget-- > 0 && g_in_len > 0) {
        uint8_t b = g_in[g_in_head];
        if (uart_rx_push(g_uart, &b, 1) != 1)
            break;
        g_in_head = (g_in_head + 1) % IN_CAP;
        g_in_len--;
    }
    if (g_in_len == 0)
        g_in_head = 0;
}

__attribute__((export_name("emu_alloc")))
void *emu_alloc(uint32_t n) {
    return malloc(n ? n : 1);
}

__attribute__((export_name("emu_free")))
void emu_free(void *p) {
    free(p);
}

__attribute__((export_name("emu_boot")))
int emu_boot(const uint8_t *elf, uint32_t elf_len,
             const uint8_t *ramdisk, uint32_t ramdisk_len) {
    if (g_m) {
        machine_free(g_m);
        g_m = NULL;
    }
    free(g_elf);
    free(g_ramdisk);
    free(g_flash);
    g_elf = NULL;
    g_ramdisk = NULL;
    g_flash = NULL;

    if (!elf || elf_len == 0 || !ramdisk || ramdisk_len == 0)
        return -1;
    if (ramdisk_len > FLASH_SIZE - RAMDISK_OFF)
        ramdisk_len = FLASH_SIZE - RAMDISK_OFF;

    g_elf = (uint8_t *)malloc(elf_len);
    g_ramdisk = (uint8_t *)malloc(ramdisk_len);
    g_flash = (uint8_t *)malloc(FLASH_SIZE);
    if (!g_elf || !g_ramdisk || !g_flash)
        return -1;
    memcpy(g_elf, elf, elf_len);
    memcpy(g_ramdisk, ramdisk, ramdisk_len);
    g_elf_len = elf_len;
    g_ramdisk_len = ramdisk_len;

    memset(g_flash, 0xFF, FLASH_SIZE);
    memcpy(g_flash + RAMDISK_OFF, g_ramdisk, g_ramdisk_len);

    if (g_uart)
        uart_free(g_uart);
    g_uart = uart_new();
    if (!g_uart)
        return -1;
    memset(g_in, 0, sizeof(g_in));
    g_in_head = g_in_len = 0;
    g_out_len = 0;
    g_out_dropped = 0;
    return start_machine();
}

__attribute__((export_name("emu_hard_reset")))
int emu_hard_reset(void) {
    if (!g_ramdisk || !g_elf)
        return -1;
    if (g_m) {
        machine_free(g_m);
        g_m = NULL;
    }
    memset(g_flash, 0xFF, FLASH_SIZE);
    memcpy(g_flash + RAMDISK_OFF, g_ramdisk, g_ramdisk_len);
    if (g_uart)
        uart_reset(g_uart);
    g_in_head = g_in_len = 0;
    g_out_len = 0;
    g_out_dropped = 0;
    return start_machine();
}

__attribute__((export_name("emu_input")))
int emu_input(const uint8_t *data, uint32_t len) {
    uint32_t accepted = 0;
    for (uint32_t i = 0; i < len; i++) {
        uint8_t b = data[i];
        if (b == 0x0d) {
            b = 0x0a;
            if (i + 1 < len && data[i + 1] == 0x0a)
                i++;
        }
        if (g_in_len >= IN_CAP)
            break;
        size_t tail = (g_in_head + g_in_len) % IN_CAP;
        g_in[tail] = b;
        g_in_len++;
        accepted++;
    }
    return (int)accepted;
}

__attribute__((export_name("emu_run_slice")))
int emu_run_slice(double budget_ms) {
    if (!g_m || !g_m->cpu)
        return 0;
    cpu_t *c = g_m->cpu;
    uint64_t budget_ns = (uint64_t)(budget_ms * 1000000.0);
    if (budget_ns < 1000000ull)
        budget_ns = 1000000ull;
    uint64_t start = host_ns();

    while (!c->halted) {
        uint64_t now = host_ns();
        if (now >= start && now - start >= budget_ns)
            break;
        if (g_out_len >= OUT_CAP - 4096)
            break;

        feed_input(now);

        uint64_t ran = cpu_run_hot(c, 1000);
        if (ran == 0)
            break;

        uint64_t t = host_ns();
        uint64_t d = (t >= g_clk_prev) ? t - g_clk_prev : 0;
        g_clk_prev = t;
        if (d > 100000000ull)   /* clamp a background-tab time jump */
            d = 100000000ull;
        c3timer_tick_n(g_m->timer,
                       ns_to_counts(d, c3clk_apb_hz(g_m->bus), &g_rem_apb));
        c3systimer_tick_n(g_m->systimer,
                          ns_to_counts(d, EMU_SYSTIMER_HZ, &g_rem_st));
        rtc_tick(g_m->rtc, ns_to_counts(d, EMU_RTC_HZ, &g_rem_rtc));

        if (rtc_reset_pending(g_m->rtc) ||
            rtc_wdt_reset_pending(g_m->rtc) ||
            c3timer_wdt_reset_pending(g_m->timer)) {
            soft_reboot();
            return 1;
        }
    }

    if (c->halted) {
        out_str("\r\n[CPU halted]\r\n");
        return 0;
    }
    return 1;
}

__attribute__((export_name("emu_out_ptr")))
uint32_t emu_out_ptr(void) {
    return (uint32_t)(uintptr_t)g_out;
}

__attribute__((export_name("emu_out_len")))
uint32_t emu_out_len(void) {
    return (uint32_t)g_out_len;
}

__attribute__((export_name("emu_out_clear")))
void emu_out_clear(void) {
    g_out_len = 0;
}

__attribute__((export_name("emu_out_dropped")))
uint32_t emu_out_dropped(void) {
    return g_out_dropped;
}

__attribute__((export_name("emu_inst_count")))
double emu_inst_count(void) {
    return g_m && g_m->cpu ? (double)g_m->cpu->inst_count : 0.0;
}
