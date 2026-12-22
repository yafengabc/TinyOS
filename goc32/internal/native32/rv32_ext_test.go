package native32

import "testing"

// A pair is only dropped when the source already has the shape the shift pair
// would produce, so the implication itself has to be exact.  Enumerate every
// (kind, width) pair, check the claim numerically on values that conform to the
// source state, and fail if the extension ever changes one of them.
func TestExtImpliesIsSound(t *testing.T) {
	sext := func(v uint32, w int) uint32 {
		if w >= 32 {
			return v
		}
		sh := uint(32 - w)
		return uint32(int32(v<<sh) >> sh)
	}
	zext := func(v uint32, w int) uint32 {
		if w >= 32 {
			return v
		}
		return v & (1<<uint(w) - 1)
	}
	kinds := []int{extZero, extSign}
	for _, kk := range kinds {
		for w := 1; w < 32; w++ {
			// Values that conform to the source state.
			var samples []uint32
			for _, x := range []uint32{0, 1, 2, 5, 0x7f, 0xff, 0x1234, (1 << uint(w)) - 1, 1 << uint(w-1), (1 << uint(w-1)) - 1} {
				if kk == extZero {
					samples = append(samples, zext(x, w))
				} else {
					samples = append(samples, sext(x, w))
				}
			}
			for _, tk := range kinds {
				for tw := 1; tw <= 32; tw++ {
					k := extState{kind: kk, width: w}
					target := extState{kind: tk, width: tw}
					if !extImplies(k, target) {
						continue
					}
					for _, v := range samples {
						got := v
						if tk == extZero {
							got = zext(v, tw)
						} else {
							got = sext(v, tw)
						}
						if got != v {
							t.Fatalf("extImplies(src kind=%d width=%d, target kind=%d width=%d) dropped a pair that changes 0x%08x to 0x%08x",
								kk, w, tk, tw, v, got)
						}
					}
				}
			}
		}
	}
}

// A mask constant hoisted above the loop must still tell the pass that the
// masked value fits 16 bits, otherwise the extension pair that follows every
// and survives the whole loop.
func TestExtDropsZextAfterHoistedMask(t *testing.T) {
	in := []string{
		"f:",
		"\tli t0, 65535",
		".L1:",
		"\txor a4, s0, t2",
		"\tand s0, a4, t0",
		"\tslli s0, s0, 16",
		"\tsrli s0, s0, 16",
		"\tbnez a4, .L1",
	}
	out := rv32DropRedundantExtensions(in)
	for _, line := range out {
		if line == "\tslli s0, s0, 16" {
			t.Fatalf("extension pair kept: %q", out)
		}
	}
	if len(out) != len(in)-2 {
		t.Fatalf("got %d lines, want %d: %q", len(out), len(in)-2, out)
	}
}

// A constant that is written again later is not a prologue constant, so the
// mask cannot be assumed inside the loop.
func TestExtKeepsZextForRewrittenMask(t *testing.T) {
	in := []string{
		"f:",
		"\tli t0, 65535",
		".L1:",
		"\tand s0, a4, t0",
		"\tslli s0, s0, 16",
		"\tsrli s0, s0, 16",
		"\tli t0, 3",
		"\tbnez a4, .L1",
	}
	out := rv32DropRedundantExtensions(in)
	kept := false
	for _, line := range out {
		if line == "\tslli s0, s0, 16" {
			kept = true
		}
	}
	if !kept {
		t.Fatalf("extension pair dropped on an unknown mask: %q", out)
	}
}

