package main

import (
	"strings"
	"testing"
)

func TestDefaultHeapNoteAsmLayout(t *testing.T) {
	src := defaultHeapNoteAsm(8192)
	want := []string{
		`.section .note.tos,"a",%note`,
		"\t.word 7",                      // namesz, includes the terminating NUL
		"\t.word 4",                      // descsz
		"\t.word 2",                      // TOS_NOTE_HEAP
		"\t.byte 84,105,110,121,79,83,0", // "TinyOS\0"
		"\t.word 8192",
	}
	for _, w := range want {
		if !strings.Contains(src, w) {
			t.Fatalf("missing %q in heap note asm:\n%s", w, src)
		}
	}
	if strings.Count(src, ".balign 4") < 2 {
		t.Fatalf("name and descriptor must each be 4-byte aligned:\n%s", src)
	}
}
