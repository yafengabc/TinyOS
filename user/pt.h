#ifndef TINYOS_PT_H
#define TINYOS_PT_H

/* Protothreads: stackless coroutines for TinyOS user programs.
 *
 * The PT_* macro names and the switch/__LINE__ continuation technique follow
 * Adam Dunkels' protothreads (Swedish Institute of Computer Science,
 * BSD-3-Clause, http://dunkels.com/adam/pt/).  This file is a compact
 * reimplementation for TinyOS, not a vendored copy of the upstream library;
 * the public macro shape is kept so examples and code from that model port
 * directly.
 *
 * A protothread is a normal C function that is called again and again by a
 * scheduler (or by main's loop).  It keeps one small state word and returns
 * at every PT_WAIT_UNTIL/PT_YIELD; there is no per-thread stack and no
 * context switch.  The price is that a local variable does not survive a
 * wait unless it is static or lives in the state struct, and a normal
 * function cannot suspend in the middle of a call.
 *
 * This is the old Adam Dunkels protothread shape, written in portable C:
 * every wait is a switch label, so no compiler extension is needed.  It is
 * deliberately not a preemptive thread: read()/sleep() must be non-blocking
 * or the whole poll loop stops.
 *
 *   struct sensor { struct pt pt; int value; };
 *
 *   static PT_THREAD(sensor_task(struct sensor *s))
 *   {
 *       PT_BEGIN(&s->pt);
 *       for (;;) {
 *           PT_WAIT_UNTIL(&s->pt, adc_ready());
 *           s->value = adc_read(0);
 *           PT_YIELD(&s->pt);
 *       }
 *       PT_END(&s->pt);
 *   }
 *
 *   PT_INIT(&s->pt);
 *   for (;;)
 *       (void)sensor_task(s);       // a real scheduler polls its tasks
 */

struct pt {
    unsigned int lc;        /* resume label; 0 means "not started" */
};

#define PT_WAITING 0
#define PT_YIELDED 1
#define PT_EXITED  2
#define PT_ENDED   3

#define PT_INIT(pt) ((pt)->lc = 0)

#define PT_THREAD(name_args) char name_args

#define PT_BEGIN(pt) {                                                    \
    char PT_YIELD_FLAG = 1;                                               \
    switch ((pt)->lc) {                                                   \
    case 0:

#define PT_END(pt) }                                                      \
    (void)PT_YIELD_FLAG;                                                  \
    (pt)->lc = 0;                                                         \
    return PT_ENDED;                                                      \
}

#define PT_EXIT(pt) do {                                                  \
    (pt)->lc = 0;                                                         \
    return PT_EXITED;                                                     \
} while (0)

#define PT_RESTART(pt) do {                                               \
    (pt)->lc = 0;                                                         \
    return PT_WAITING;                                                    \
} while (0)

#define PT_WAIT_UNTIL(pt, condition) do {                                 \
    (pt)->lc = __LINE__;                                                  \
    case __LINE__:                                                        \
    if (!(condition))                                                     \
        return PT_WAITING;                                                \
} while (0)

#define PT_WAIT_WHILE(pt, condition)                                      \
    PT_WAIT_UNTIL((pt), !(condition))

#define PT_WAIT_THREAD(pt, thread)                                        \
    PT_WAIT_UNTIL((pt), (thread) != PT_WAITING)

#define PT_SPAWN(pt, child, thread) do {                                  \
    PT_INIT(child);                                                       \
    PT_WAIT_THREAD((pt), (thread));                                       \
} while (0)

#define PT_YIELD(pt) do {                                                 \
    PT_YIELD_FLAG = 0;                                                    \
    PT_WAIT_UNTIL((pt), PT_YIELD_FLAG);                                   \
} while (0)

#define PT_YIELD_UNTIL(pt, condition) do {                                \
    PT_YIELD_FLAG = 0;                                                    \
    PT_WAIT_UNTIL((pt), ((condition) || !PT_YIELD_FLAG));                 \
} while (0)

/* A scheduler's "should I keep this one running?" test. */
#define PT_SCHEDULE(thread) ((thread) != PT_WAITING)

#endif /* TINYOS_PT_H */
