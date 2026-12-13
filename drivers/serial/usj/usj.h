#ifndef TINYOS_DRIVERS_USJ_H
#define TINYOS_DRIVERS_USJ_H

#include "types.h"

/* USB-Serial/JTAG console: the fixed-function USB CDC block the ROM download
 * mode uses.  The same register layout is on the ESP32-C3/C6/S3 and the
 * ESP32-P4 (EP1 FIFO, EP1_CONF, INT_RAW/ENA/CLR, CONF0); chips differ only
 * in the base address, the pad bits and whether the interrupt is usable.
 *
 * The driver owns the data path: the transmit ring, packet framing, the
 * receive FIFO read, the optional interrupt service and the counters.
 * Board policy (pad overrides, DTR/chip reset, download/rescue, the wedge
 * watchdog) stays in the board file. */

#define USJ_CFG_DP_PULLUP   (1u << 9)
#define USJ_CFG_PAD_ENABLE  (1u << 14)

typedef struct {
    uint32_t base;          /* USB_SERIAL_JTAG peripheral base */
    uint32_t conf0_set;     /* bits to OR into CONF0 in usj_init() (0 = board did it) */
    int irq_mode;      /* 1: RX-packet + IN_EMPTY interrupts (C3); 0: polled (P4) */
} usj_cfg_t;

/* Bind the driver.  Called once from plat_console_init()/board init. */
void usj_init(const usj_cfg_t *cfg);

/* Transmit: never blocks.  With no host (or a slow one) the ring fills and
 * the byte is dropped, exactly like a full UART transmitter. */
void usj_putc(char c);

/* Push what fits into the FIFO now (bounded by one packet).  Callable from
 * task context, the idle poll, and the IN_EMPTY interrupt; the ring/fifo are
 * protected by a spin lock, so either hart may call it. */
unsigned usj_tx_drain(void);

/* Bytes that fit in the transmit ring right now. */
int usj_tx_room(void);

/* 1 while the ring holds bytes not committed to the FIFO. */
int usj_tx_pending(void);

/* Receive one byte, or -1.  Reads the OUT FIFO only; board wrappers add
 * their own DTR/rescue handling around it. */
int usj_getchar(void);

/* Bounded push on the way down (panic/reboot/shutdown). */
void usj_flush(void);

/* Interrupt mode (C3).  The board routes the source and enables its CPU
 * line; USJ_INT_ENA/INT_CLR belong to the driver.  No-ops when irq_mode=0. */
void usj_irq_enable(void);
void usj_irq_service(void);

/* Recovery helpers for a board whose endpoint wedged: recommit an IN
 * packet and clear every latch. */
void usj_recommit(void);
void usj_clear_latches(void);
void usj_drop_queued(void);

/* Counters (bytes offered, bytes moved into the FIFO, bytes dropped, packets
 * committed).  Stable across a boot; the board reports them in /proc. */
uint32_t usj_written(void);
uint32_t usj_moved(void);
uint32_t usj_dropped(void);
uint32_t usj_packets(void);

/* Called when an output byte is dropped on a full ring.  Weak no-op; the
 * P4 board counts the wedge context and pokes its endpoint there. */
void usj_on_drop(void);

#endif
