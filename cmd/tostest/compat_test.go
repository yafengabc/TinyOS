package main

import "testing"

// The ARM fault report carries the CPU number in the pid tag
// ("[pid 3 cpu 1] MemManage at ..."), while rv32/x86 and the other kernel
// messages use "[pid 3]".  normalize has to fold both forms onto "[pid N]"
// so getVerdict can recognise the trap line as a protection fault.
func TestCompatNormalizeFaultTag(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "arm cpu tag",
			raw:  "tos> prot null\nreading address zero\n[pid 3 cpu 1] MemManage at 0x20001000\n",
			want: "killed: protection fault",
		},
		{
			name: "rv32 no cpu tag",
			raw:  "tos> prot null\n[pid 3] load access fault at 0x00000000\n",
			want: "killed: protection fault",
		},
		{
			name: "survived",
			raw:  "tos> prot null\nsurvived: this machine cannot stop us\n",
			want: "survived",
		},
	}
	for _, tc := range cases {
		if got := getVerdict(normalize(tc.raw)); got != tc.want {
			t.Errorf("%s: getVerdict(normalize(...)) = %q, want %q", tc.name, got, tc.want)
		}
	}
}
