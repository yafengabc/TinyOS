#include "hwdev.h"
#include "platform.h"
#include "console.h"
#include "string.h"
#include "types.h"
#include "cpu.h"      /* spin_t: the mirror runs inside console output */

#ifndef TOS_PANEL
#define TOS_PANEL 1
#endif

#if TOS_PANEL

/* A text screen on top of a pixel panel.
 *
 * The panel driver only knows how to paint one character cell; everything
 * a console needs - a cursor, wrapping, scrolling, a colour pair, the
 * mirror switch - is here, so a second panel or a different controller
 * costs nothing above the pixel level.
 *
 * The shadow buffer is why there is a buffer at all: scrolling a 135-pixel
 * panel means repainting it, and repainting from the panel's own RAM is not
 * possible (ST7789 has no read path wired on this board).  640 bytes buys
 * correct scrolling instead of a teletype that clears and restarts.
 *
 * Concurrency: one lock covers the buffer and the panel.  The mirror runs
 * inside console output (out_lock held in console.c), so nothing here may
 * call back into the console - it never prints, it never panics.
 *
 * That path also means every acquisition already happens with interrupts
 * masked: console writes come from a syscall (a trap, MIE off) or from the
 * tick.  So this lock stays a plain spin_lock() on purpose - masking a cell
 * repaint would be redundant, and paint_cell() can push a whole cell over
 * SPI, which is not a section to lengthen. */

#define SCREEN_MAX_COLS 48
#define SCREEN_MAX_ROWS 20

static spin_t lock = SPIN_INIT;

static int  cols, rows;          /* text grid */
static int  cell_w, cell_h;      /* pixels per cell */
static int  cx, cy;
static uint16_t fg = 0xFFFFu;    /* white */
static uint16_t bg = 0x0000u;    /* black */
static int  inverted;
static int  mirror_on;
static int  ready;
static char cells[SCREEN_MAX_ROWS][SCREEN_MAX_COLS];
static uint32_t dirty_rows;      /* rows whose cells changed since the last paint */
static unsigned flush_ticks;     /* tick divider for screen_tick() */

static void mark_row(int row)
{
    if (row >= 0 && row < rows && row < 32)
        dirty_rows |= 1u << row;
}

static void mark_all(void)
{
    dirty_rows = rows >= 32 ? 0xffffffffu : ((1u << rows) - 1u);
}

static void paint_cell(int col, int row)
{
    char c = cells[row][col];
    uint16_t f = inverted ? bg : fg;
    uint16_t b = inverted ? fg : bg;

    plat_display_cell(0, col, row, c, f, b);
}

static void paint_row(int row)
{
    uint16_t f = inverted ? bg : fg;
    uint16_t b = inverted ? fg : bg;

    /* Fast path: one window + one DMA for the whole row, pixels moved in
     * the background.  Boards without the row hook fall back to one cell
     * transaction per column. */
    if (plat_display_row(0, row, cells[row], cols, f, b) != 0)
        for (int c = 0; c < cols; c++)
            paint_cell(c, row);
}

static void clear_buffer(char fill)
{
    for (int r = 0; r < rows; r++)
        for (int c = 0; c < cols; c++)
            cells[r][c] = fill;
}

/* One line up: shift the buffer, blank the last row, repaint everything.
 * The panel has no hardware scroll usable in landscape (MADCTL 0x70 maps
 * the VSCSAD axis sideways), so the repaint is real - but each row goes
 * out as one DMA'd window (~0.8 ms of wire time each at 37.5 MHz), the
 * CPU only queues them and scrolling a full screen costs ~13 ms of bus
 * time, none of it polled. */
static void scroll_up(void)
{
    memmove(cells[0], cells[1], (size_t)(rows - 1) * SCREEN_MAX_COLS);
    for (int c = 0; c < cols; c++)
        cells[rows - 1][c] = ' ';
    mark_all();
}

static void newline(void)
{
    cx = 0;
    if (++cy >= rows) {
        cy = rows - 1;
        scroll_up();
    }
}

static void putc_locked(char c)
{
    if (c == '\n') {
        newline();
        return;
    }
    if (c == '\r') {
        cx = 0;
        return;
    }
    if (c == '\b') {
        if (cx > 0) {
            cx--;
        } else if (cy > 0) {
            cy--;
            cx = cols - 1;
        }
        cells[cy][cx] = ' ';
        mark_row(cy);
        return;
    }
    if (c == '\t') {
        /* Count cells, do not compare against the stop column: when the
         * stop is the last column the wrap resets cx to 0, the comparison
         * keeps passing and the tab repaints the screen forever. */
        int n = 4 - (cx & 3);

        while (n-- > 0)
            putc_locked(' ');
        return;
    }
    if ((unsigned char)c < 0x20 || (unsigned char)c > 0x7e)
        c = '?';         /* the font is ASCII; show a marker, not garbage */

    cells[cy][cx] = c;
    mark_row(cy);
    if (++cx >= cols)
        newline();
}

int screen_init(void)
{
    int w, h, cw, ch;

    spin_lock(&lock);
    if (ready) {
        spin_unlock(&lock);
        return 0;
    }
    if (plat_display_count() <= 0 ||
        plat_display_info(0, &w, &h, &cw, &ch) < 0) {
        spin_unlock(&lock);
        return -1;
    }
    if (cw <= 0 || ch <= 0) {
        spin_unlock(&lock);
        return -1;
    }

    cols = w / cw;
    rows = h / ch;
    if (cols > SCREEN_MAX_COLS)
        cols = SCREEN_MAX_COLS;
    if (rows > SCREEN_MAX_ROWS)
        rows = SCREEN_MAX_ROWS;
    if (cols <= 0 || rows <= 0) {
        spin_unlock(&lock);
        return -1;
    }

    cell_w = cw;
    cell_h = ch;
    cx = cy = 0;
    clear_buffer(' ');
    plat_display_clear(0, bg);
    plat_display_backlight(0, 1);
    /* A board that went to the trouble of fitting a panel wants the
     * console on it; `screen mirror off` turns it back into a plain
     * framebuffer for programs that would rather draw themselves. */
    mirror_on = 1;
    ready = 1;
    spin_unlock(&lock);
    return 0;
}

void screen_putc(char c)
{
    if (!ready)
        return;
    spin_lock(&lock);
    putc_locked(c);
    spin_unlock(&lock);
}

void screen_puts(const char *s)
{
    if (!ready || !s)
        return;
    spin_lock(&lock);
    while (*s)
        putc_locked(*s++);
    spin_unlock(&lock);
}

void screen_clear(uint16_t color)
{
    if (!ready)
        return;
    spin_lock(&lock);
    bg = color;
    clear_buffer(' ');
    dirty_rows = 0;
    cx = cy = 0;
    plat_display_clear(0, color);
    spin_unlock(&lock);
}

void screen_mirror(int on)
{
    if (!ready)
        return;
    spin_lock(&lock);
    mirror_on = on != 0;
    spin_unlock(&lock);
}

int screen_mirror_on(void)
{
    return mirror_on;
}

void screen_mirror_putc(char c)
{
    if (!ready || !mirror_on)
        return;

    /* Try, never wait - the mirror is the *second* sink and is best effort.
     * con_putc() calls this for every character, including from kprintf() in
     * the fault/panic handlers.  Those run with interrupts masked and may
     * land on this very core while it is inside screen_putc()/screen_puts()
     * holding `lock` (a HardFault is not masked by PRIMASK).  Taking a plain
     * spin_lock() here would then spin on a lock this core already owns:
     * interrupts off, nobody can release it, both cores eventually park on
     * it and the watchdog resets the board.  Measured on atk-dnr2350am-smp
     * under `piperace 4 32`: both cores in TOS_MASKSITE_SPIN_GATE with
     * g_spin_lock_addr = &lock (0x2001715c) and sc0 = screen_putc.
     *
     * Dropping a mirrored character is invisible on the primary sink (UART
     * and USB still get it), and matches screen_flush() and kprintf(), which
     * already refuse to spin here for the same reason. */
    if (!spin_trylock(&lock))
        return;
    putc_locked(c);
    spin_unlock(&lock);
}

/* Paint every row that changed since the last pass.  Called from the tick
 * (screen_tick) and from console_shutdown, never from the console write
 * path: putc only updates the shadow buffer and a dirty bit, so a writer
 * never waits for SPI.  Holding the screen lock while paint_row queues its
 * DMA is bounded - the CPU only queues the window, it does not poll the
 * wire.
 *
 * Try, never wait: the tick must not spin behind a console writer on the
 * other core, and console_shutdown runs while the machine is dying - if the
 * fault left this lock held, waiting would trade a visible panic for a
 * silent hang.  A skipped pass keeps the dirty bits, so the next tick
 * retries. */
void screen_flush(void)
{
    uint32_t d;
    int r;

    if (!ready)
        return;
    if (!spin_trylock(&lock))
        return;
    d = dirty_rows;
    dirty_rows = 0;
    for (r = 0; r < rows; r++)
        if (d & (1u << r))
            paint_row(r);
    spin_unlock(&lock);
}

/* Coalesce bursts: a row is at most ~0.8 ms of DMA, and repainting one row
 * for every typed character would be worse than the old cell paint.  Five
 * ticks (5 ms at the 1 kHz tick) keeps typing snappy and turns a `cat` or a
 * paste into one row transaction instead of one per character. */
void screen_tick(void)
{
    if (!ready || !dirty_rows)
        return;
    if (++flush_ticks < 5)
        return;
    flush_ticks = 0;
    screen_flush();
}

void screen_cursor(int col, int row)
{
    if (!ready)
        return;
    spin_lock(&lock);
    if (col >= 0 && col < cols)
        cx = col;
    if (row >= 0 && row < rows)
        cy = row;
    spin_unlock(&lock);
}

int screen_cursor_col(void) { return cx; }
int screen_cursor_row(void) { return cy; }
int screen_cols(void) { return cols; }
int screen_rows(void) { return rows; }

void screen_colors(uint16_t f, uint16_t b)
{
    if (!ready)
        return;
    spin_lock(&lock);
    fg = f;
    bg = b;
    mark_all();
    spin_unlock(&lock);
}

uint16_t screen_fg(void) { return fg; }
uint16_t screen_bg(void) { return bg; }

void screen_invert(int on)
{
    if (!ready)
        return;
    spin_lock(&lock);
    inverted = on != 0;
    mark_all();
    spin_unlock(&lock);
}

int screen_inverted(void) { return inverted; }

#else  /* !TOS_PANEL: no shadow grid, no panel text, every call is a no-op */

int  screen_init(void) { return -1; }
void screen_putc(char c) { (void)c; }
void screen_puts(const char *s) { (void)s; }
void screen_clear(uint16_t color) { (void)color; }
int  screen_cols(void) { return 0; }
int  screen_rows(void) { return 0; }
void screen_mirror(int on) { (void)on; }
int  screen_mirror_on(void) { return 0; }
void screen_mirror_putc(char c) { (void)c; }
void screen_flush(void) { }
void screen_tick(void) { }
void screen_cursor(int col, int row) { (void)col; (void)row; }
int  screen_cursor_col(void) { return 0; }
int  screen_cursor_row(void) { return 0; }
void screen_colors(uint16_t fg, uint16_t bg) { (void)fg; (void)bg; }
uint16_t screen_fg(void) { return 0; }
uint16_t screen_bg(void) { return 0; }
void screen_invert(int on) { (void)on; }
int  screen_inverted(void) { return 0; }

#endif
