#ifndef TINYOS_WIN_LAYOUT_H
#define TINYOS_WIN_LAYOUT_H

/* Pure arithmetic for task-window placement, shared with the host harness
 * (internal/build/testdata/win_layout_harness.c).  No locks, no globals: the
 * caller owns the proc table and the interrupts.
 *
 * A window is a run of `grain`-sized steps: the caller passes the window
 * packing grain, which on a stack-area board can be finer than the
 * stack/PMP grain (Hazard3: 4 KiB windows over 16 KiB stacks).  When the
 * stack is inside the window, layout_check() also makes the grain a
 * multiple of the stack size.
 *
 * Placement has two goals that used to be one rule:
 *
 *  1. fit - the C3 (4 KiB grain, TOR PMP) has 224 KiB free after msh and csc
 *     asks for 128 KiB.  Aligning that window to its own size needs 128 KiB
 *     of slack and fails (issue #55).  The grain is the only hard constraint.
 *  2. keep the protection map cheap - on the Hazard3 (NAPOT, seven regions)
 *     and the ARMv7-M MPU (seven regions) the number of blocks/regions a
 *     window needs depends on the base's low bits.  A 96 KiB rcc window at a
 *     64 KiB-aligned base maps as SPLIT; at a 16 KiB-aligned base it can fall
 *     to SNAP and part of .text becomes writable.
 *
 * So: try the old buddy alignment first (largest power of two not exceeding
 * the window), and fall back to the grain only when that cannot be placed.
 * C3 gets its 128 KiB window through the fallback; the NAPOT/MPU boards keep
 * the alignment that gives them the tightest map. */

/* Largest power of two not exceeding both the request and the area.  The
 * alignment the pre-#55 rule used, kept as the preferred placement. */
static inline uint32_t win_align_buddy(uint32_t bytes, uint32_t size)
{
    uint32_t cap = bytes < size ? bytes : size;
    uint32_t align = 1u;

    while (align * 2u <= cap)
        align *= 2u;
    return align;
}

static inline uint32_t win_align_grain(uint32_t grain)
{
    return (grain != 0 && (grain & (grain - 1u)) == 0) ? grain : 1u;
}

/* Largest alignment a window of `bytes` must observe in an area of `size`
 * bytes with the given grain.  Never below the grain, never above the
 * request/area, and always a power of two (align_up() below is a bit mask). */
static inline uint32_t win_align(uint32_t bytes, uint32_t size, uint32_t grain)
{
    uint32_t align = win_align_buddy(bytes, size);
    uint32_t floor = win_align_grain(grain);

    return align < floor ? floor : align;
}

/* Place a `want`-byte window at or after `cand`, ending before `next`, with
 * alignment `align`.  Returns 0 when it does not fit. */
static inline uint32_t win_place_at(uint32_t cand, uint32_t next,
                                    uint32_t want, uint32_t align)
{
    uint32_t base;

    if (align == 0 || (align & (align - 1u)) != 0)
        return 0;                       /* align_up() needs a power of two */
    base = (cand + align - 1u) & ~(align - 1u);
    if (base < cand || base >= next)    /* overflow, or aligned past the gap */
        return 0;
    return (next - base >= want) ? base : 0;
}

/* Grain-only placement: the policy for a flat port, a TOR PMP, or PMSAv8.
 * The window still starts on a grain boundary, but no larger alignment is
 * attempted, so a gap that starts one grain into a 64 KiB block is usable
 * instead of being skipped.  Those protection units describe exact ranges;
 * only a NAPOT PMP or an ARMv7-M MPU buys region count and W^X with the
 * larger alignment. */
static inline uint32_t win_place_grain(uint32_t cand, uint32_t next,
                                       uint32_t want, uint32_t grain)
{
    return win_place_at(cand, next, want, win_align_grain(grain));
}

/* Buddy alignment first, grain as the fallback.  This is what a NAPOT PMP
 * or an ARMv7-M MPU port uses for every gap, so the C3 regression and the
 * NAPOT map quality stay one rule rather than two board-specific branches. */
static inline uint32_t win_place(uint32_t cand, uint32_t next,
                                 uint32_t want, uint32_t grain)
{
    uint32_t base = win_place_at(cand, next, want,
                                 win_align_buddy(want, next - cand));

    if (base == 0)
        base = win_place_grain(cand, next, want, grain);
    return base;
}

#endif /* TINYOS_WIN_LAYOUT_H */
