package native32

import "testing"

func testDSEStores(t *testing.T, body string) (stores, loads int) {
	t.Helper()
	f := parseSingleFunc(t, body)
	for _, in := range f.Blocks[0].Insts {
		switch in.Op {
		case "store":
			stores++
		case "load":
			loads++
		}
	}
	return
}

func TestDSEDropsOverwrittenStore(t *testing.T) {
	stores, loads := testDSEStores(t, `
  %a = alloca i32, align 4
  store i32 %x, ptr %a, align 4
  store i32 7, ptr %a, align 4
  %v = load i32, ptr %a, align 4
  ret i32 %v
`)
	if stores != 1 || loads != 1 {
		t.Fatalf("stores=%d loads=%d, want 1/1", stores, loads)
	}
}

func TestDSEKeepsStoreReadBetween(t *testing.T) {
	stores, loads := testDSEStores(t, `
  %a = alloca i32, align 4
  store i32 %x, ptr %a, align 4
  %v = load i32, ptr %a, align 4
  store i32 7, ptr %a, align 4
  %r = add i32 %v, 1
  ret i32 %r
`)
	if stores != 2 || loads != 1 {
		t.Fatalf("stores=%d loads=%d, want 2/1", stores, loads)
	}
}

func TestDSECallDoesNotInvalidateDirectAlloca(t *testing.T) {
	stores, _ := testDSEStores(t, `
  %a = alloca i32, align 4
  store i32 %x, ptr %a, align 4
  %c = call i32 @g(i32 %x)
  store i32 %c, ptr %a, align 4
  %v = load i32, ptr %a, align 4
  ret i32 %v
`)
	if stores != 1 {
		t.Fatalf("stores=%d, want 1", stores)
	}
}
