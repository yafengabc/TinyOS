package native32

import "testing"

// rv32ConstDivSignedModel mirrors the emitted MULHSU magic sequence so the
// quotient/remainder can be checked over edge values without running RV32.
func rv32ConstDivSignedModel(x int32, d uint32) (int32, int32) {
	if d&(d-1) == 0 {
		k := uint(0)
		for s := d; s > 1; s >>= 1 {
			k++
		}
		if k == 0 {
			return x, 0
		}
		bias := uint32(x>>31) >> (32 - k)
		t := int32(uint32(x) + bias)
		q := t >> k
		return q, x - q*int32(d)
	}
	m, shift, _ := armSignedDivMagic(d)
	t := int32((int64(x) * int64(uint64(m))) >> 32) // MULHSU
	q := (t >> shift) + int32(uint32(t)>>31)
	return q, x - q*int32(d)
}

func TestRV32ConstDivSignedModel(t *testing.T) {
	xs := []int32{0, 1, 6, 7, 8, 13, 14, 15, 100, 1234567, -1, -6, -7, -8, -14, -1234567, 0x7fffffff, -0x80000000}
	for _, d := range []uint32{1, 2, 3, 4, 5, 7, 8, 9, 10, 24, 32, 100, 1000, 65537, 0x40000000} {
		for _, x := range xs {
			q, r := rv32ConstDivSignedModel(x, d)
			if q != x/int32(d) || r != x%int32(d) {
				t.Errorf("x=%d d=%d: got q=%d r=%d want q=%d r=%d", x, d, q, r, x/int32(d), x%int32(d))
			}
		}
	}
	if _, _, ok := armSignedDivMagic(7); !ok {
		t.Fatal("expected magic for 7")
	}
}
