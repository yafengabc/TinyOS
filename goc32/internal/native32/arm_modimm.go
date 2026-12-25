package native32

// armModifiedImm reports whether v is encodable as a Thumb-2 modified
// immediate (an 8-bit constant rotated right by an even amount, or one of the
// byte-replication forms).  It mirrors thumbModImmInverse in internal/as so
// the emitter only chooses forms the assembler accepts.
func armModifiedImm(v uint32) bool {
	if v <= 0xff {
		return true
	}
	b := v & 0xff
	if v == (b<<16)|b {
		return true
	}
	hi := (v >> 24) & 0xff
	if v == (hi<<24)|(hi<<8) {
		return true
	}
	if v == (b<<24)|(b<<16)|(b<<8)|b {
		return true
	}
	for rot := uint32(8); rot < 32; rot++ {
		u := v<<rot | v>>(32-rot)
		if u >= 0x80 && u <= 0xff {
			return true
		}
	}
	return false
}
