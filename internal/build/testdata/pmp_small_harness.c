/* Host harness for the small-window margin on the RP2350 Hazard3.
 *
 * The board has seven dynamic NAPOT entries.  This harness is built with
 * PMP_ENTRIES=7 (vector entry plus six dynamic) to prove that every window
 * up to 32 KiB still fits a page-granular SPLIT map even with one entry
 * left unused.  That is the evidence for PLAT_WIN_BUDDY_MIN = 32 KiB.
 *
 * The sweep matches the kernel's area layout: a data window of `size` bytes
 * at a 4 KiB-aligned base, a 16 KiB stack block at the top of the user
 * region, and every page-granular code/data split. */
#include <stdint.h>
#include <stdio.h>

typedef struct {
    uint32_t base;
    uint32_t top;
    int attr;
} plat_seg_t;

#define PLAT_SEG_CODE 0
#define PLAT_SEG_DATA 1

static const uint32_t PLAT_APP_GRAIN = 4096u;
static const uint32_t PLAT_PMP_SNAP_GRAIN = 16384u;

#include "pmp_map.h"

int main(void)
{
    const uint32_t app_top = 0x20080000u;
    const uint32_t stack_low = app_top - 16u * 1024u;
    uint32_t addr[PMP_ENTRIES], cfg[PMP_ENTRIES];
    int failures = 0, total = 0;

    for (uint32_t size = 8u * 1024u; size <= 32u * 1024u;
         size += 4u * 1024u) {
        for (uint32_t off = 0; off < 64u * 1024u; off += 4u * 1024u) {
            uint32_t base = 0x20020000u + off;

            for (uint32_t code = 0; code + 4u * 1024u <= size;
                 code += 4u * 1024u) {
                for (uint32_t data = code; data + 4u * 1024u <= size;
                     data += 4u * 1024u) {
                    plat_seg_t segs[3];
                    int n = 0;

                    segs[n].base = base;
                    segs[n].top = base + code;
                    segs[n].attr = PLAT_SEG_CODE;
                    n++;
                    segs[n].base = base + code;
                    segs[n].top = base + data;
                    segs[n].attr = PLAT_SEG_DATA;
                    n++;
                    segs[n].base = stack_low;
                    segs[n].top = app_top;
                    segs[n].attr = PLAT_SEG_DATA;
                    n++;
                    for (int i = 0; i < PMP_ENTRIES; i++)
                        addr[i] = cfg[i] = 0;
                    total++;
                    if (pmp_layout(segs, n, base, app_top, PMP_MAP_SPLIT,
                                   addr, cfg) < 0)
                        failures++;
                }
            }
        }
    }

    printf("small: %d failures / %d (PMP_ENTRIES=%d)\n",
           failures, total, PMP_ENTRIES);
    return failures ? 1 : 0;
}
