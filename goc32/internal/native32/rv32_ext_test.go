package native32

import "testing"

func TestDropRedundantExtensions(t *testing.T) {
	cases := []struct {
		name string
		in   []string
		want []string
	}{
		{
			// `lhu` already zero-extends, so a zext pair into the *same*
			// register does nothing... but this pair writes s2 from a4, and it
			// is s2's only definition: deleting it would leave every later
			// read of s2 undefined, so it must stay.
			name: "zext-into-other-reg-is-a-definition",
			in: []string{
				"\tlhu a4, 0(a0)",
				"\tslli s2, a4, 16",
				"\tsrli s2, s2, 16",
				"\tslli a4, s2, 16",
				"\tsrai a4, a4, 16",
			},
			want: []string{
				"\tlhu a4, 0(a0)",
				"\tslli s2, a4, 16",
				"\tsrli s2, s2, 16",
				"\tslli a4, s2, 16",
				"\tsrai a4, a4, 16",
			},
		},
		{
			// The self form is a real no-op once the register already holds a
			// zero-extended 16-bit value, which `lhu` establishes.
			name: "self-zext-after-lhu",
			in: []string{
				"\tlhu s2, 0(a0)",
				"\tslli s2, s2, 16",
				"\tsrli s2, s2, 16",
				"\tslli s2, s2, 16",
				"\tsrli s2, s2, 16",
			},
			want: []string{
				"\tlhu s2, 0(a0)",
			},
		},
		{
			// A sign extension is not implied by a zero extension.
			name: "sext-not-implied-by-zext",
			in: []string{
				"\tlhu s2, 0(a0)",
				"\tslli s2, s2, 16",
				"\tsrai s2, s2, 16",
			},
			want: []string{
				"\tlhu s2, 0(a0)",
				"\tslli s2, s2, 16",
				"\tsrai s2, s2, 16",
			},
		},
		{
			// A sign-extended value must keep its mask: `lh` leaves ones above
			// bit 15, and `and 65535` would clear them.
			name: "mask-after-lh-is-kept",
			in: []string{
				"\tlh a4, 0(a0)",
				"\tli a5, 65535",
				"\tand a4, a4, a5",
			},
			want: []string{
				"\tlh a4, 0(a0)",
				"\tli a5, 65535",
				"\tand a4, a4, a5",
			},
		},
		{
			// The second mask is redundant once the first narrowed the value,
			// and the constant goes with the folded `and`.
			name: "double-mask",
			in: []string{
				"\tandi a4, a4, 1",
				"\tandi a4, a4, 255",
				"\tli a5, 65535",
				"\tand a4, a4, a5",
			},
			want: []string{
				"\tandi a4, a4, 1",
			},
		},
		{
			// A branch invalidates everything known before it.
			name: "branch-clears-state",
			in: []string{
				"\tlhu a4, 0(a0)",
				"\tbeqz a4, .L1",
				"\tslli a4, a4, 16",
				"\tsrli a4, a4, 16",
			},
			want: []string{
				"\tlhu a4, 0(a0)",
				"\tbeqz a4, .L1",
				"\tslli a4, a4, 16",
				"\tsrli a4, a4, 16",
			},
		},
	}
	for _, c := range cases {
		got := rv32DropRedundantExtensions(c.in)
		if len(got) != len(c.want) {
			t.Fatalf("%s: got %d lines, want %d\n got=%v", c.name, len(got), len(c.want), got)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Fatalf("%s: line %d = %q, want %q\n got=%v", c.name, i, got[i], c.want[i], got)
			}
		}
	}
}
