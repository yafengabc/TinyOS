package native32

// subwordConst returns the low sz-byte value of a constant stored to a 1- or
// 2-byte register variable.  Such a store is a plain li/mov instead of loading
// the source into a scratch and masking it with two shifts.
func rv32SubwordConst(v Value, sz int) (uint64, bool) {
	if sz != 1 && sz != 2 {
		return 0, false
	}
	var raw uint64
	switch v.Kind {
	case VInt:
		raw = v.U
	case VBool:
		raw = v.U & 1
	case VNull, VUndef:
		raw = 0
	default:
		return 0, false
	}
	mask := uint64(1)<<(8*sz) - 1
	return raw & mask, true
}
