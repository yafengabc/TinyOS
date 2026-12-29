package tinyos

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
		{"rv32im", "rv32im"},
		{"rv32ima_zba", "rv32ima_zba"},
		{"", "rv32im"},
	}
	for _, tc := range cases {
		if got := withoutRVC(tc.march); got != tc.want {
			t.Errorf("withoutRVC(%q)=%q, want %q", tc.march, got, tc.want)
		}
	}
}

func TestHasRVCIncludesCodeSizeExtensions(t *testing.T) {
	cases := []struct {
		march string
		want  bool
	}{
		{"rv32imac", true},
		{"rv32imac_zba_zcb", true},
		{"rv32ima_zcb", true},
		{"rv32ima_zcmp", true},
		{"rv32ima_zba", false},
		{"rv32im", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := hasRVC(tc.march); got != tc.want {
			t.Errorf("hasRVC(%q)=%v, want %v", tc.march, got, tc.want)
		}
	}
}
