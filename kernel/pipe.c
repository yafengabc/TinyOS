#include "pipe.h"
#include "cpu.h"
#include "heap.h"
#include "platform.h"
#include "string.h"

_Static_assert((PIPE_SIZE & PIPE_MASK) == 0,
               "PIPE_SIZE must be a power of two: the ring index is a mask");

/* Ring buffer with one reader end and one writer end (multiple tasks may
 * hold each end; the buffer itself does not care).  See pipe.h for the
 * division of labour with process.c and for the locking rule: the ring is
 * covered by proc_lock, the reference counters have a lock of their own. */

struct pipe {
    uint32_t head;          /* next byte to read, always in [0, PIPE_SIZE)  */
    uint32_t tail;          /* next byte to write, likewise                */
    uint32_t count;         /* bytes in the buffer                         */
    uint32_t readers;       /* open read ends  */
    uint32_t writers;       /* open write ends */
    /* readers/writers are the only fields outside proc_lock: fd_clone()
     * increments a reference while exec() builds a child table.  Without
     * this lock a plain ++ races the other core's -- on close, and a lost
     * writer reference makes readers see EOF while the writer is still
     * running (RP2350 `piperace 4 32`, OPEN-ITEMS §24). */
    spin_t   lock;
    uint8_t  buf[PIPE_SIZE];
};

struct pipe *pipe_create(void)
{
    struct pipe *p = kmalloc(sizeof(*p));

    if (!p)
        return NULL;
    memset(p, 0, sizeof(*p));
    return p;
}

/* Interrupts off as well as p->lock: the other side is fd_close_in(), which
 * holds proc_lock, so a tick landing here would ask for proc_lock while the
 * holder waits for p->lock - both cores stuck (OPEN-ITEMS §23.3). */
void pipe_ref_reader(struct pipe *p)
{
    uint32_t irq = plat_spin_lock_irqsave(&p->lock);

    p->readers++;
    plat_spin_unlock_irqrestore(&p->lock, irq);
}

void pipe_ref_writer(struct pipe *p)
{
    uint32_t irq = plat_spin_lock_irqsave(&p->lock);

    p->writers++;
    plat_spin_unlock_irqrestore(&p->lock, irq);
}

int pipe_drop_reader(struct pipe *p)
{
    uint32_t irq = plat_spin_lock_irqsave(&p->lock);
    int last;

    /* count never underflows: a caller can only drop a reference it took. */
    p->readers = p->readers ? p->readers - 1 : 0;
    last = p->readers == 0 && p->writers == 0;
    plat_spin_unlock_irqrestore(&p->lock, irq);
    return last;
}

int pipe_drop_writer(struct pipe *p)
{
    uint32_t irq = plat_spin_lock_irqsave(&p->lock);
    int last;

    p->writers = p->writers ? p->writers - 1 : 0;
    last = p->writers == 0 && p->readers == 0;
    plat_spin_unlock_irqrestore(&p->lock, irq);
    return last;
}

/* Same rule: never take p->lock with interrupts on. */
uint32_t pipe_readers(struct pipe *p)
{
    uint32_t irq = plat_spin_lock_irqsave(&p->lock);
    uint32_t n;

    n = p->readers;
    plat_spin_unlock_irqrestore(&p->lock, irq);
    return n;
}

uint32_t pipe_writers(struct pipe *p)
{
    uint32_t irq = plat_spin_lock_irqsave(&p->lock);
    uint32_t n;

    n = p->writers;
    plat_spin_unlock_irqrestore(&p->lock, irq);
    return n;
}

/* Copy whole runs instead of bytes: the run up to the wrap is contiguous in
 * the ring, so one memcpy (word-at-a-time, kernel/string.c) replaces a byte
 * loop that also did a divide per byte.  Runs with proc_lock held and
 * interrupts off, which is the other half of the point - the critical
 * section is O(bytes / word) rather than O(bytes x divide).
 *
 * pipe_read/pipe_write read readers/writers without p->lock.  Every
 * decrement is made under proc_lock too (process_pipe_closed), so no
 * decrement can be missed here; the only unlocked-from-proc_lock update is
 * fd_clone()'s increment, and missing that can only turn the last write into
 * a spurious EPIPE.  It cannot corrupt the ring or lose a reference. */
int pipe_read(struct pipe *p, void *buf, uint32_t len)
{
    uint8_t *dst = buf;
    uint32_t n = 0;

    if (len == 0)
        return 0;
    if (p->count == 0)
        return p->writers ? PIPE_EAGAIN : 0;    /* empty, or EOF */

    while (n < len && p->count > 0) {
        uint32_t head = p->head & PIPE_MASK;
        uint32_t chunk = PIPE_SIZE - head;      /* bytes before the wrap */

        if (chunk > p->count)
            chunk = p->count;
        if (chunk > len - n)
            chunk = len - n;
        memcpy(dst + n, p->buf + head, chunk);
        p->head = (head + chunk) & PIPE_MASK;
        p->count -= chunk;
        n += chunk;
    }
    return (int)n;
}

int pipe_write(struct pipe *p, const void *buf, uint32_t len)
{
    const uint8_t *src = buf;
    uint32_t n = 0;

    if (len == 0)
        return 0;
    if (p->readers == 0)
        return PIPE_EPIPE;                      /* nobody left to read */

    while (n < len && p->count < PIPE_SIZE) {
        uint32_t tail = p->tail & PIPE_MASK;
        uint32_t chunk = PIPE_SIZE - tail;      /* bytes before the wrap */
        uint32_t room = PIPE_SIZE - p->count;

        if (chunk > room)
            chunk = room;
        if (chunk > len - n)
            chunk = len - n;
        memcpy(p->buf + tail, src + n, chunk);
        p->tail = (tail + chunk) & PIPE_MASK;
        p->count += chunk;
        n += chunk;
    }
    return n ? (int)n : PIPE_EAGAIN;
}

int pipe_readable(struct pipe *p)
{
    return p->count > 0 || p->writers == 0;
}

int pipe_writable(struct pipe *p)
{
    return p->readers > 0 && p->count < PIPE_SIZE;
}
