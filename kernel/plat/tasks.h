#ifndef TINYOS_PLAT_TASKS_H
#define TINYOS_PLAT_TASKS_H

#include "types.h"

/* ---- board-owned kernel threads -------------------------------------- */

/* Start board-owned kernel threads, just before the first user task.  The
 * process table, the scheduler and every CPU exist by now, but plat_init()
 * runs too early for that.  Weak no-op by default; a board whose device needs
 * its own thread creates it here (the RP2350 RV32 USB pump is the first).
 *
 * A board thread that owns a device asks process_ktask_create() to pin itself
 * to the hart that owns it; the scheduler will not pick it anywhere else. */
void plat_start_tasks(void);

/* Does this port enforce user-memory protection (MPU/PMP)?  The weak default
 * is 0: a port that cannot answer is assumed to have none, which is the
 * conservative answer for a test that expects a fault.  RP2040 (Cortex-M0+)
 * returns 0; the ARM M3/M33 ports and the RISC-V PMP ports return 1.
 * /proc/cpuinfo exposes it as "memprot: on|off". */
int plat_has_memprot(void);

/* Pet the board's watchdog.  Weak no-op; a port that arms one during boot
 * implements it so a long pre-scheduler wait (USB enumeration on RP2350, ~2 s
 * of poll budget at -O2 and longer at -Oz) cannot reset the board mid-boot.
 * One register write, safe from any context. */
void plat_watchdog_feed(void);

/* 1 when the idle loop should poll instead of sleeping.  A port whose
 * interrupt delivery is unreliable (the ESP32-P4 CLIC loses a pending line
 * while the hart sits in wfi) still has to service the console and the
 * clock; spinning in the idle loop keeps those alive at the cost of power.
 * Weak default 0: sleep. */
int plat_idle_spin(void);

/* Called from the polled idle path (plat_cpu_idle() when plat_idle_spin()
 * is 1), once per idle round.  A port whose idle re-scans a shared run queue
 * adds a bounded pause here: on the ESP32-P4 one hart touching the same
 * cacheable line while the other misses is what the L1 D-cache arbiter
 * livelocks on (IDFGH-18624).  Weak no-op by default. */
void plat_idle_backoff(void);

#endif /* TINYOS_PLAT_TASKS_H */
