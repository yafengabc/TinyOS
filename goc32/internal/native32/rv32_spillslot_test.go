package native32

import "testing"

func TestRV32EscapedFrameIgnoresSPAdjustInSizeMode(t *testing.T) {
	lines := []string{"\taddi sp, sp, -16", "\tsw a0, 8(sp)"}
	if rv32EscapedFrame(lines, true)(8, 4) {
		t.Fatal("sp adjust counted as an escaping pointer")
	}
	if !rv32EscapedFrame([]string{"\taddi a4, sp, 8"}, true)(8, 4) {
		t.Fatal("interior pointer materialisation not treated as escape")
	}
}
