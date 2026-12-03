/* USB CDC-ACM console for the RP2350 (TinyUSB-backed; see usb_cdc.c).
 *
 * The public surface is deliberately small: the kernel console layer only
 * needs a byte sink, a byte source, and a "is the host actually listening"
 * flag.  Everything else here exists for the bring-up trace in platform.c. */

#include "types.h"

/* Take the USB controller's interrupt on Hazard3 instead of polling it.
 *
 * Hazard3 has no NVIC: external lines arrive as mcause 11 (machine external)
 * and are enabled through the XH3IRQ CSR array meiea (0xbe0).  That register
 * is indexed: bits [4:0] select the 16-line entry and bits [31:16] carry the
 * enable mask for it.  USBCTRL_IRQ is line 14 on the RP2350 (entry 0, bit
 * 14).  Defined here, not in usb_cdc.c, because board/rp2350rv-generic/
 * platform.c installs the line dispatcher under the same switch - when the
 * two halves disagreed the gate was opened with no handler to clear it.
 *
 * On by default now that the cross-core lock matches the ARM port: bounded,
 * and on timeout it fails and the caller skips that pass instead of spinning
 * forever.  Before that, opening the gate (the old 1<<14 write was a no-op,
 * so this path had never run) deadlocked the Pico 2 RV32 image before the
 * shell on 2026-12-03: the ISR took the USB lock while the other hart still
 * held it.  The idle poll stays in place as a fallback, so a lost interrupt
 * degrades to the old behaviour rather than a dead console. */
#ifndef TOS_RV_USB_IRQ
#define TOS_RV_USB_IRQ 1
#endif

/* clk_hz is the measured clk_sys, kept in the signature shared by the three
 * RP2 CDC ports; this port no longer uses it to bound a boot wait (#29). */
void usb_cdc_console_init(uint32_t clk_hz);

/* Run TinyUSB's task loop.  Called every SysTick (1 ms) by the platform layer
 * and from the console API, because the host may enumerate at any time. */
void usb_cdc_poll(void);

/* Run TinyUSB's task loop from interrupt context, immediately after the
 * controller handler.  The shim's IRQ trampoline calls this; deferring the
 * task to the 1 ms tick is too slow for the host's control-transfer timing. */
void usb_cdc_irq_task(void);
/* Nonzero when usb_hw->ints has a bit set.  The Hazard3 external-interrupt
 * dispatcher uses this to tell our line from the console UART's. */
int usb_cdc_irq_pending(void);

/* Open the NVIC gate for IRQ 14.  dcd_init() has already registered the
 * controller handler; this is the second half of the handshake, called once
 * the console is otherwise up. */
void usb_cdc_irq_enable(void);

void usb_cdc_putc(char c);
/* Queue a block and answer how many bytes the ring took.  One lock
 * acquisition, unlike usb_cdc_putc() per byte. */
int  usb_cdc_write(const char *s, unsigned n);
/* Free space in the transmit FIFO: putc never blocks, it drops when full,
 * but knowing the room lets echo pace itself instead of losing characters. */
int  usb_cdc_tx_room(void);
void usb_cdc_flush(void);
/* Bounded transmit drain, safe from interrupt context: refills the CDC FIFO
 * from the ring without running TinyUSB's state machine. */
void usb_cdc_tx_kick(void);
int  usb_cdc_getchar(void);

/* Cross-core USB critical section (SIO hardware spinlock 30 + mstatus.MIE).
 * Everything that touches TinyUSB state must hold it.  The returned word is
 * the saved interrupt state and must be given back to usb_cdc_unlock().
 *
 * The acquire is bounded.  When it gives up it returns a token that fails
 * USB_LK_OK(), and the caller MUST skip the operation: carrying on unlocked
 * corrupts TinyUSB's queues on the other hart, which is worse than dropping
 * one update.  usb_cdc_trylock() is the same thing with a single attempt, for
 * callers that are masked and must never wait. */
uint32_t usb_cdc_lock(void);
uint32_t usb_cdc_trylock(void);
void usb_cdc_unlock(uint32_t tok);
#define USB_LK_FAILED 0x20000000u
#define USB_LK_OK(tok) (((tok) & USB_LK_FAILED) == 0u)

int  usb_cdc_configured(void);   /* 1 once the host has SET_CONFIGURATION */
int  usb_cdc_hw_ready(void);     /* 1 when reset + PLL handshake succeeded */
int  usb_cdc_init_stage(void);   /* 0 ok, 1 reset timeout, 2 PLL timeout  */
uint32_t usb_cdc_pll_boot(void); /* PLL_CS as the ROM handed it over      */

/* Force the host to see a disconnect/reconnect: on=0 drops the D+ pull-up,
 * on=1 puts it back.  Recovery path for a port the host has parked. */
void usb_cdc_replug(int on);

/* Bring-up probe, see usb_cdc_dbg() in usb_cdc.c for the index list. */
uint32_t usb_cdc_dbg(uint32_t which);
