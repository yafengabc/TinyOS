package native32

import (
	"strings"
	"testing"
)

func itStoreBase() string {
	return strings.Join([]string{
		"f:",
		"\tpush {r9, r10, lr}",
		".L0:",
		"\tcmp r10, #0",
		"\tbeq .L36",
		".L34:",
		"\tstr r9, [r10]",
		"\tb .L35",
		".L36:",
		"\tstr r9, [sp, #4]",
		".L35:",
		"\tmov r10, r9",
		"\tpop {r9, r10, pc}",
		"\t.size f, .-f",
	}, "\n")
}

func TestArmIfThenStores(t *testing.T) {
	got := armIfThenStores(itStoreBase(), true)
	want := "f:\n\tpush {r9, r10, lr}\n.L0:\n\tcmp r10, #0\n\tite eq\n\tstreq r9, [sp, #4]\n\tstrne r9, [r10]\n.L35:\n\tmov r10, r9\n\tpop {r9, r10, pc}\n\t.size f, .-f"
	if got != want {
		t.Fatalf("IT store select:\n got:\n%s\nwant:\n%s", got, want)
	}
}

func TestArmIfThenStoresRejectsExtraRefs(t *testing.T) {
	hot := strings.Replace(itStoreBase(), "\tmov r10, r9", "\tb .L34\n\tmov r10, r9", 1)
	if got := armIfThenStores(hot, true); got != hot {
		t.Fatalf("referenced hot label must block:\n%s", got)
	}
	cold := strings.Replace(itStoreBase(), "\tmov r10, r9", "\tb .L36\n\tmov r10, r9", 1)
	if got := armIfThenStores(cold, true); got != cold {
		t.Fatalf("cold label with another branch must block:\n%s", got)
	}
}

func TestArmIfThenStoresKillSwitch(t *testing.T) {
	t.Setenv("TOSCC_NO_ARMITSEL", "1")
	if got := armIfThenStores(itStoreBase(), true); got != itStoreBase() {
		t.Fatalf("kill switch ignored:\n%s", got)
	}
	if got := armIfThenStores(itStoreBase(), false); got != itStoreBase() {
		t.Fatalf("Thumb-1 must stay unchanged:\n%s", got)
	}
}
