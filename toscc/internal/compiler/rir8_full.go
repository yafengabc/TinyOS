package compiler

import (
	"encoding/binary"
	"fmt"
)

// rirDataLayout describes the unified byte-addressed data image used by
// RIR8 v2 (full-C) modules. Initialized globals live in data[0:len(data)];
// zero-initialized globals follow at byte offsets starting at len(data) and
// are zeroed by rvm at load/restart. Pointers are byte offsets into this
// arena; the stack starts after both regions.
type rirDataLayout struct {
	version int
	data    []byte
	bssSize int
	symOff  map[string]int
}

func allZeroBytes(b []byte) bool {
	for _, v := range b {
		if v != 0 {
			return false
		}
	}
	return true
}

func layoutRIRData(m *Module) (*rirDataLayout, error) {
	lay := &rirDataLayout{version: 2, symOff: map[string]int{}}
	var initGlobals, bssGlobals []*GlobalVar
	maxAlign := 1
	for _, gl := range m.Globals {
		if gl == nil || gl.Extern {
			continue
		}
		symOff := gl.Name
		if _, dup := lay.symOff[symOff]; dup {
			// Duplicate declarations should already be rejected by the
			// frontend; ignore an identical redeclaration defensively.
			continue
		}
		al := gl.Align
		if al < 1 {
			al = 1
		}
		if al > maxAlign {
			maxAlign = al
		}
		if len(gl.Init) > 0 && (len(gl.Relocs) != 0 || !allZeroBytes(gl.Init)) {
			initGlobals = append(initGlobals, gl)
		} else {
			bssGlobals = append(bssGlobals, gl)
		}
	}
	// Initialized data section.
	off := 0
	var data []byte
	for _, gl := range initGlobals {
		al := gl.Align
		if al < 1 {
			al = 1
		}
		off = alignUp(off, al)
		sz := gl.Size
		if sz < 1 {
			sz = 1
		}
		if len(gl.Init) > sz {
			return nil, fmt.Errorf("global %q initializer %d exceeds size %d", gl.Name, len(gl.Init), sz)
		}
		need := off + sz
		if len(data) < need {
			data = append(data, make([]byte, need-len(data))...)
		}
		copy(data[off:], gl.Init)
		lay.symOff[gl.Name] = off
		off += sz
	}
	// Pad the initialized section so BSS globals retain their alignment
	// relative to the start of the arena.
	off = alignUp(off, maxAlign)
	if len(data) < off {
		data = append(data, make([]byte, off-len(data))...)
	}
	// Zero-initialized data section.
	bssOff := 0
	for _, gl := range bssGlobals {
		al := gl.Align
		if al < 1 {
			al = 1
		}
		bssOff = alignUp(bssOff, al)
		sz := gl.Size
		if sz < 1 {
			sz = 1
		}
		lay.symOff[gl.Name] = off + bssOff
		bssOff += sz
	}
	lay.data = data
	lay.bssSize = bssOff

	// Apply global pointer relocations now that every symbol offset is known.
	for _, gl := range initGlobals {
		if len(gl.Relocs) == 0 {
			continue
		}
		base, ok := lay.symOff[gl.Name]
		if !ok {
			return nil, fmt.Errorf("internal: missing data offset for %q", gl.Name)
		}
		for _, rel := range gl.Relocs {
			var val uint32
			if target, ok := lay.symOff[rel.Sym]; ok {
				val = uint32(int64(target) + int64(rel.Addend))
			} else if fid, ok := m.FuncIndex[rel.Sym]; ok {
				// Function pointer values are one-based function ids so that
				// zero remains the null function pointer.
				val = uint32(fid + 1 + int(rel.Addend))
			} else {
				return nil, fmt.Errorf("RIR8 v2: unresolved relocation to %q in %q", rel.Sym, gl.Name)
			}
			pos := base + rel.Offset
			if rel.Offset < 0 || pos+4 > len(data) {
				return nil, fmt.Errorf("RIR8 v2: relocation offset %d out of range in %q", rel.Offset, gl.Name)
			}
			binary.LittleEndian.PutUint32(data[pos:], val)
		}
	}
	return lay, nil
}
