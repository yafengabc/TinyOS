#include "heap.h"
#include "cpu.h"
#include "kassert.h"
#include "string.h"

/* First-fit allocator over a static arena with free-block coalescing.
   The kernel's .bss is cleared by entry.S, so the arena starts zeroed;
   heap_init() links it into one free block.

   The free list is kept sorted by address so kfree() can merge adjacent
   free blocks.  littlefs allocates and frees many small buffers (caches,
   per-file buffers) while writing, which fragments the arena quickly if
   coalescing is missing.

   Block layout (8 byte header):
     [size | next]
   The low bit of `size` marks an allocated block.  Payloads stay 8-byte
   aligned without a pad: the arena is 16-aligned, sizes are rounded to 8,
   and every block advances by 8 + size. */

/* The arena is .bss, so its size is a board decision: the build passes
   -DTOS_HEAP_BYTES for boards that say something other than the 32 KiB
   default (the C3 dropped to 16 KiB once exec() stopped loading images
   through the heap, then to 15 KiB to step over the 16 KiB __app_base
   alignment boundary - see docs/RESOURCE-BUDGET.md section 2).  Peak use is
   littlefs's working set plus the small per-open-file caches - exec()
   decompresses straight into the task window and never allocates a buffer
   proportional to the program size.  Measured on the C3: 7.8 KiB peak under
   3 concurrent pipes + a full fd table + exec argv (8 B block headers
   included).  Do not size the arena from that peak alone: it is the
   __app_base boundary, not the peak, that fixes the C3 value. */
#ifndef TOS_HEAP_BYTES
#define TOS_HEAP_BYTES 32768     /* 32 KiB for boards that say nothing */
#endif
#define HEAP_ARENA ((uint32_t)TOS_HEAP_BYTES)

static uint8_t arena[HEAP_ARENA] __attribute__((aligned(16)));

static uint32_t heap_used;
static uint32_t heap_peak;

typedef struct blk {
    uint32_t    size;            /* payload size | allocated bit */
    struct blk *next;            /* only meaningful while free */
} blk_t;

_Static_assert(sizeof(blk_t) == 8, "heap header stays 8 bytes and 8-aligned");

#define ALLOC_BIT 0x80000000u
#define BLK_HEADER ((uint32_t)sizeof(blk_t))

static blk_t *free_head;
static int    init_done;

static blk_t *header_of(void *payload)
{
    return (blk_t *)((uint8_t *)payload - BLK_HEADER);
}

void heap_init(void)
{
    if (init_done)
        return;
    free_head = (blk_t *)arena;
    free_head->size = HEAP_ARENA - BLK_HEADER;   /* free, no alloc bit */
    free_head->next = NULL;
    init_done = 1;
}

static void *kmalloc_locked(size_t size)
{
    heap_init();
    if (size == 0)
        size = 1;
    size = (size + 7u) & ~7u;

    blk_t *prev = NULL;
    for (blk_t *b = free_head; b; prev = b, b = b->next) {
        if (b->size < size)
            continue;

        if (b->size >= size + BLK_HEADER + 8) {
            /* Split: keep the remainder as a free block at b+size. */
            uint32_t remain = b->size - size - BLK_HEADER;
            blk_t *rest = (blk_t *)((uint8_t *)b + BLK_HEADER + size);
            rest->size = remain;
            rest->next = b->next;   /* insert before the old successor */
            b->size = size | ALLOC_BIT;
            if (prev)
                prev->next = rest;
            else
                free_head = rest;
        } else {
            b->size |= ALLOC_BIT;
            if (prev)
                prev->next = b->next;
            else
                free_head = b->next;
        }
        /* Account the block header too: the caller asked for `size`, but the
         * arena paid 8 more bytes for the blk_t that owns it.  Counting only
         * the payload made `free`'s used/peak systematically low, and the
         * heap sizes in targets/*.conf were argued from that number. */
        heap_used += (b->size & ~ALLOC_BIT) + BLK_HEADER;
        if (heap_used > heap_peak)
            heap_peak = heap_used;
        return (void *)((uint8_t *)b + BLK_HEADER);
    }
    return NULL;   /* out of heap */
}

/* Insert a free block into the address-sorted free list and coalesce
   with any adjacent free neighbours. */
static void free_insert(blk_t *b)
{
    uint8_t *addr = (uint8_t *)b;
    uint8_t *end = addr + BLK_HEADER + (b->size & ~ALLOC_BIT);

    blk_t *prev = NULL;
    blk_t *cur = free_head;
    while (cur && (uint8_t *)cur < addr) {
        prev = cur;
        cur = cur->next;
    }

    /* merge with successor if it starts right after this block */
    if (cur && (uint8_t *)cur == end) {
        b->size = (b->size & ~ALLOC_BIT) + BLK_HEADER + (cur->size & ~ALLOC_BIT);
        b->next = cur->next;
        cur = b->next;
    } else {
        b->next = cur;
    }

    /* merge with predecessor if this block starts right after it */
    if (prev && (uint8_t *)prev + BLK_HEADER + (prev->size & ~ALLOC_BIT) == addr) {
        prev->size = (prev->size & ~ALLOC_BIT) + BLK_HEADER + (b->size & ~ALLOC_BIT);
        prev->next = b->next;
        return;
    }

    if (prev)
        prev->next = b;
    else
        free_head = b;
}

static void kfree_locked(void *ptr)
{
    if (!ptr)
        return;
    blk_t *b = header_of(ptr);
    if (!(b->size & ALLOC_BIT)) {
        /* The only entry to kfree_locked(); no caller can hide a second
         * free path.  A non-allocated header here means the free list is
         * already corrupt, so a silent return would spread the damage. */
        KASSERT_HALT(0);
        return;
    }

    heap_used -= (b->size & ~ALLOC_BIT) + BLK_HEADER;
    b->size &= ~ALLOC_BIT;
    free_insert(b);
}

/* ---- locking ---------------------------------------------------------- *
 *
 * The arena is one free list, and on an SMP build two CPUs really can be in
 * it at once: an exec() on one hart and a /proc open() on the other is
 * enough.  Two interleaved first-fit walks hand out the same block twice,
 * and that does not fail loudly - it silently corrupts whoever got the block
 * first.
 *
 * Interrupts are masked too.  Today no handler allocates (the tty queues are
 * static arrays and the timer path only touches the process table), so the
 * lock alone would be enough - but that is an invariant every future driver
 * has to keep, and the failure mode when one does not is a self-deadlock that
 * shows up as "the board stopped".  A first-fit walk over a few dozen blocks
 * is a dozen instructions of masking; it is cheaper than the audit. */
static spin_t heap_lock = SPIN_INIT;

void *kmalloc(size_t size)
{
    void *p;

    uint32_t irq = plat_spin_lock_irqsave(&heap_lock);
    p = kmalloc_locked(size);
    plat_spin_unlock_irqrestore(&heap_lock, irq);
    return p;
}

void *krealloc(void *ptr, size_t size)
{
    if (!ptr)
        return kmalloc(size);
    if (!size) {
        kfree(ptr);
        return NULL;
    }
    blk_t *b = header_of(ptr);
    size_t old = b->size & ~ALLOC_BIT;
    if (old >= size)
        return ptr;
    void *n = kmalloc(size);
    if (!n)
        return NULL;
    memcpy(n, ptr, old);
    kfree(ptr);
    return n;
}

void kfree(void *ptr)
{
    uint32_t irq = plat_spin_lock_irqsave(&heap_lock);

    kfree_locked(ptr);
    plat_spin_unlock_irqrestore(&heap_lock, irq);
}

uint32_t heap_peak_bytes(void)
{
    return heap_peak;
}

uint32_t heap_arena_bytes(void)
{
    return HEAP_ARENA;
}

uint32_t heap_used_bytes(void)
{
    return heap_used;
}
