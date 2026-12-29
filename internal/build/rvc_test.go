package build

import "testing"

func TestWithoutRVCStripsCodeSizeExtensions(t *testing.T) {
	cases := []struct {
		march string
		want  string
	}{
		{"rv32imac", "rv32ima"},
		{"rv32imac_zba", "rv32ima_zba"},
		{"rv32imac_zba_zcb", "rv32ima_zba"},
		{"rv32ima_zcb", "rv32ima"},
		{"rv32ima_zcb_zcmp", "rv32ima"},
		{"rv32ima_zba_zbb_zbs_zbkb_zca_zcb_zcmp", "rv32ima_zba_zbb_zbs_zbkb"},
		{"rv32im", ""},
		{"rv32ima_zba", ""},
		{"", ""},
	}
	for _, tc := range cases {
		if got := withoutRVC(tc.march); got != tc.want {
			t.Errorf("withoutRVC(%q)=%q, want %q", tc.march, got, tc.want)
		}
	}
}
