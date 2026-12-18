package tosfmt

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

// minimalELF64 returns a little-endian ELF64 header with one PT_LOAD spanning
// 0x10000..0x10200.  The segment bytes themselves are not present: WindowHint
// only reads addresses/sizes and program headers, so 120 bytes are enough.
func minimalELF64() []byte {
	const ehsize = 64
	const phentsize = 56
	b := make([]byte, ehsize+phentsize)

	b[0], b[1], b[2], b[3] = 0x7f, 'E', 'L', 'F'
	b[4] = 2 // ELFCLASS64
	b[5] = 1 // ELFDATA2LSB
	b[6] = 1 // EV_CURRENT

	binary.LittleEndian.PutUint16(b[16:], 2)  // e_type = ET_EXEC
	binary.LittleEndian.PutUint16(b[18:], 40) // e_machine = EM_ARM
	binary.LittleEndian.PutUint32(b[20:], 1)  // e_version
	binary.LittleEndian.PutUint64(b[24:], 0x10000)
	binary.LittleEndian.PutUint64(b[32:], ehsize) // e_phoff
	binary.LittleEndian.PutUint32(b[48:], 0)      // e_flags
	binary.LittleEndian.PutUint16(b[52:], ehsize)
	binary.LittleEndian.PutUint16(b[54:], phentsize)
	binary.LittleEndian.PutUint16(b[56:], 1) // e_phnum

	p := ehsize
	binary.LittleEndian.PutUint32(b[p+0:], 1) // p_type = PT_LOAD
	binary.LittleEndian.PutUint32(b[p+4:], 5) // p_flags = R+X
	binary.LittleEndian.PutUint64(b[p+8:], 0) // p_offset
	binary.LittleEndian.PutUint64(b[p+16:], 0x10000)
	binary.LittleEndian.PutUint64(b[p+24:], 0x10000)
	binary.LittleEndian.PutUint64(b[p+32:], 0x200) // p_filesz
	binary.LittleEndian.PutUint64(b[p+40:], 0x200) // p_memsz
	binary.LittleEndian.PutUint64(b[p+48:], 0x1000)

	return b
}

func TestWindowHintLoadSpan(t *testing.T) {
	h, err := WindowHint(minimalELF64())
	if err != nil {
		t.Fatalf("WindowHint: %v", err)
	}
	if h.Span != 0x1000 {
		t.Errorf("span = %#x, want 0x1000", h.Span)
	}
	if h.StackAsk != 0 || h.HeapAsk != 0 {
		t.Errorf("asks = %d/%d, want 0/0", h.StackAsk, h.HeapAsk)
	}
}

func TestEncodeHeader(t *testing.T) {
	raw := minimalELF64()
	env, h, clen, err := Encode(raw)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if string(env[:6]) != magic {
		t.Errorf("magic = %q", env[:6])
	}
	if env[6] != hintBit {
		t.Errorf("flags = %#x, want bit0", env[6])
	}
	if got := binary.LittleEndian.Uint32(env[8:12]); got != uint32(len(raw)) {
		t.Errorf("raw_size = %d, want %d", got, len(raw))
	}
	if got := binary.LittleEndian.Uint32(env[12:16]); got != uint32(clen) {
		t.Errorf("comp_size header = %d, want %d", got, clen)
	}
	if got := binary.LittleEndian.Uint32(env[16:20]); got != h.Span || got != 0x1000 {
		t.Errorf("span header = %d (%#x)", got, got)
	}
	if binary.LittleEndian.Uint32(env[20:24]) != 0 ||
		binary.LittleEndian.Uint32(env[24:28]) != 0 {
		t.Errorf("stack/heap header not zero")
	}
	if len(env) != HeaderSize+clen {
		t.Errorf("envelope len = %d, want %d", len(env), HeaderSize+clen)
	}
	if clen <= 0 || clen > lz4CompressBound(len(raw)) {
		t.Errorf("bad compressed length %d", clen)
	}
}

func TestPackWritesFile(t *testing.T) {
	dir := t.TempDir()
	elfPath := filepath.Join(dir, "prog.elf")
	outPath := filepath.Join(dir, "prog.tos")
	raw := minimalELF64()
	if err := os.WriteFile(elfPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := Pack(elfPath, outPath)
	if err != nil {
		t.Fatalf("Pack: %v", err)
	}
	if res.RawSize != len(raw) || res.Hint.Span != 0x1000 {
		t.Errorf("result = %+v", res)
	}

	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != HeaderSize+res.CompSize {
		t.Errorf("file len = %d, want %d", len(data), HeaderSize+res.CompSize)
	}
	if string(data[:6]) != magic {
		t.Errorf("bad magic on disk")
	}
}
