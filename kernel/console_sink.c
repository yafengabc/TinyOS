#include "console_sink.h"
#include "platform.h"
#include "types.h"

/* How long a USB session keeps the primary sink non-blocking without any
 * input.  An xfer get ACKs every chunk (tens of ms), so a live transfer never
 * lapses; an idle editor does, and a UART-only script started later gets its
 * prompt back byte for byte. */
#define CONSOLE_FRESH_MS 10000u

static volatile int      from_secondary;
static volatile uint32_t secondary_ms;   /* tick of the last USB byte */
static volatile int      primary_only;   /* fault/panic report */

void console_sink_reset(void)
{
    from_secondary = 0;
    secondary_ms = 0;
    primary_only = 0;
}

void console_sink_note(int from_usb)
{
    if (from_usb) {
        from_secondary = 1;
        secondary_ms = (uint32_t)plat_ticks();
    } else {
        from_secondary = 0;
    }
}

void console_sink_mirror(int on)
{
    primary_only = on ? 0 : 1;
}

static int secondary_active(void)
{
    if (!from_secondary || primary_only)
        return 0;
    if (!plat_console_secondary_ready())
        return 0;
    return (uint32_t)((uint32_t)plat_ticks() - secondary_ms) <
           CONSOLE_FRESH_MS;
}

void console_sink_putc(char c)
{
    if (secondary_active()) {
        /* The host is on USB; never wait for the primary transmitter.  Its
         * log is a tap in this session, not the console. */
        plat_console_secondary_putc(c);
        plat_console_primary_tryc(c);
        return;
    }
    plat_console_primary_putc(c);
    if (plat_console_secondary_ready())
        plat_console_secondary_putc(c);
}

int console_sink_can_take(int need)
{
    if (secondary_active() && plat_console_secondary_room() < need)
        return 0;
    return 1;
}

/* A single-console board links these away: it never calls console_sink_putc()
 * and plat_console_can_take() finds no active secondary. */
__attribute__((weak)) void plat_console_primary_putc(char c) { (void)c; }
__attribute__((weak)) void plat_console_primary_tryc(char c) { (void)c; }
__attribute__((weak)) void plat_console_secondary_putc(char c) { (void)c; }
__attribute__((weak)) int  plat_console_secondary_ready(void) { return 0; }
__attribute__((weak)) int  plat_console_secondary_room(void) { return 0x7fffffff; }
/* -1 means "no bulk hook": console_write_some() then keeps its byte loop. */
__attribute__((weak)) int  plat_console_secondary_write(const char *s, unsigned n)
{
    (void)s;
    (void)n;
    return -1;
}

int console_sink_room(void)
{
    if (!secondary_active())
        return -1;
    return plat_console_secondary_room();
}

int console_sink_write(const char *s, unsigned n)
{
    int w;

    if (!secondary_active())
        return -1;
    w = plat_console_secondary_write(s, n);
    if (w <= 0)
        return w;
    /* The primary is only a tap in a secondary session: no waiting, and a
     * full UART FIFO drops the byte exactly as console_sink_putc() would. */
    for (int i = 0; i < w; i++)
        plat_console_primary_tryc(s[i]);
    return w;
}

/* The platform contract, implemented once and weak so a board with a
 * different mirror rule (RP2040 mutes its CDC inside a HardFault) overrides
 * it. */
__attribute__((weak)) void plat_console_mirror(int on)
{
    console_sink_mirror(on);
}

__attribute__((weak)) int plat_console_can_take(int need)
{
    return console_sink_can_take(need);
}
