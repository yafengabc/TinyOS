#ifndef TINYOS_CONSOLE_SINK_H
#define TINYOS_CONSOLE_SINK_H

/* Two-sink console: one sink is the one somebody is looking at, the other is
 * a tap.  The board owns the hardware (which register to poll, how to write a
 * byte); this owns the policy, so every board does not carry its own copy of
 * the timestamps, the freshness window and the report rule.
 *
 * Used by boards that mirror one console onto a second one: RP2040 / RP2350
 * (PL011 + USB CDC) and ESP32-C3 (UART0 + USB-Serial/JTAG).  A single-console
 * board never calls any of this and keeps its own plat_console_putc().
 *
 * The rule: the sink that most recently delivered input is the console.  It
 * paces output and the other sink becomes best effort (write only if it has
 * room, otherwise drop).  UART input takes priority back immediately, boot
 * starts on the primary (UART) sink, and the state is reset by
 * console_sink_reset() so a warm reset does not inherit a session.  Ten
 * seconds without secondary input falls back to the primary: an xfer get ACKs
 * every chunk and never lapses, while a later UART-only script gets its
 * prompt back byte for byte.
 *
 * Fault and panic reports call console_sink_mirror(0): the primary (UART)
 * sink is the one that clocks itself out with interrupts masked, so it must
 * get every byte.  The secondary still receives the bytes that fit - a board
 * with only the native cable attached has to see the dump too. */

void console_sink_reset(void);

/* A console byte arrived: from_secondary != 0 for USB CDC / USB-Serial/JTAG,
 * 0 for the primary (UART).  Called from plat_console_getchar(). */
void console_sink_note(int from_secondary);

/* Mirror switch, the plat_console_mirror() contract: 0 sends the report to
 * the primary sink with no waiting on the secondary. */
void console_sink_mirror(int on);

/* The shared plat_console_putc() body. */
void console_sink_putc(char c);

/* The shared plat_console_can_take() body: 0 means "sink is behind, come
 * back short", which makes write_all() yield so the pump can drain. */
int console_sink_can_take(int need);

/* Bulk path for a buffered secondary sink.  console_sink_room() answers the
 * room the secondary ring has right now, or -1 when the byte path owns the
 * output (primary session, or a board whose secondary has no bulk hook).
 * console_sink_write() appends as much of s[0..n) as the ring takes, mirrors
 * the accepted bytes to the primary tap, and answers the count, or -1 when
 * the board has no bulk hook and the caller must fall back to putc(). */
int console_sink_room(void);
int console_sink_write(const char *s, unsigned n);

/* Hardware, implemented by a board whose plat_console_putc() calls
 * console_sink_putc().  The secondary ones are weak defaults so a board
 * without a second sink still links. */
void plat_console_primary_putc(char c);    /* the normal, may-wait path   */
void plat_console_primary_tryc(char c);    /* write only if it fits now   */
void plat_console_secondary_putc(char c);  /* queue a byte on USB         */
int  plat_console_secondary_ready(void);   /* a host is attached          */
int  plat_console_secondary_room(void);    /* bytes that fit right now    */
/* Queue a block on the secondary sink and answer how many bytes it took,
 * or -1 when the board has no bulk hook (weak default).  One lock
 * acquisition instead of one per byte: the byte-at-a-time path costs about
 * 12 us per character on the RP2 boards and held a CDC transfer at ~80 KiB/s
 * while the host could pull 191 KiB/s. */
int  plat_console_secondary_write(const char *s, unsigned n);

#endif
