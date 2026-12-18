package build

import (
	"crypto/sha256"
	"debug/elf"
	"encoding/binary"
	"fmt"
	"sort"
)

/* ESP32-C3 firmware image.
 *
 * The ROM bootloader reads this from SPI flash offset 0 (C3 differs from the
 * Xtensa parts, whose second stage lives at 0x1000), verifies the header and
 * checksum, copies every segment to its load address and jumps to the entry
 * point.  There is no filesystem, no partition table and no second stage: the
 * image is the kernel.
 *
 * Layout, all little-endian:
 *
 *   0   image header, 8 bytes   magic, segment count, flash mode, flash
 *                               size/frequency, entry point
 *   8   extended header, 16 B   WP pin, drive strength, chip id, chip
 *                               revisions, hash-appended flag
 *   24  segments                { load address, length, data } repeated
 *   ..  padding                 zeros, so that the checksum lands at a
 *                               16-byte boundary
 *   ..  checksum                1 byte, XOR of the segment payloads, seeded
 *                               with 0xEF
 *   ..  digest                  32 bytes SHA-256 of everything above, only
 *                               when the hash-appended flag is set
 *
 * The checksum is over the payloads alone - not "everything before the
 * byte", which is how the format is usually described.  An image whose
 * header and segment headers were also folded in is well formed by every
 * other measure and is rejected by the ROM with "Checksum failure.
 * Calculated 0x.. stored 0x.."; that is how this was found.
 */

const (
	ESPImageMagic = 0xE9
	ESPChipC3     = 5
	ESPChipC6     = 13
	ESPChipP4     = 0x12

	/* Byte 2: 0 = QIO, 1 = QOUT, 2 = DIO, 3 = DOUT.  DIO is what every
	   devkit flashes with, and it is the mode the ROM can always do. */
	ESPFlashDIO = 2

	/* Byte 3: high nibble = size (2 = 4 MiB), low nibble = frequency
	   (0 = 40 MHz). */
	ESPFlash4MB40MHz = 0x20
	/* 8 MiB, 40 MHz (3 << 4 | 0), the ESP32-C6 module's part. */
	ESPFlash8MB40MHz = 0x30
	/* 16 MiB, 80 MHz (4 << 4 | 0xF), what the P4 devkit reports. */
	ESPFlash16MB80MHz = 0x4F

	espHeaderLen    = 24
	espSegHeaderLen = 8
	espChecksumSeed = 0xEF
	espMaxSegments  = 16
)

// ESPSegment is one contiguous run of bytes the ROM copies into RAM.
type ESPSegment struct {
	Addr uint32
	Data []byte
}

// ESPImage is everything the packer needs, with the flash parameters filled
// in by the caller so that a board can override them.
type ESPImage struct {
	Entry         uint32
	Segments      []ESPSegment
	FlashMode     byte
	FlashFreqSize byte
	ChipID        uint16
	MinRev        uint16
	MaxRev        uint16
	/* The C3 ROM verifies this digest whether or not the flag in the header
	   says one is there: with the flag clear it compares against the 0xFF
	   that follows the checksum, prints "SHA-256 comparison failed" and
	   boots anyway.  So append it - 32 bytes buys a quiet boot and a real
	   integrity check. */
	AppendSHA256 bool

	/* XipBlob is code that runs straight out of flash instead of being
	   copied into SRAM.  The ROM cannot load it (0x42000000 is a read-only
	   alias of flash, not RAM), so it is appended past the checksum at
	   XipOffset and the kernel's own cache/MMU bring-up maps that page.
	   XipOffset is the flash offset of the blob's first byte and must be past
	   the segments.  XipVaddrBase is the virtual address the CPU fetches for
	   that first byte: normally 0x42000000, or 0x42000000 + (XipOffset -
	   map base) when the code starts inside the mapped 64 KiB page.  The
	   checksum and digest only cover the segments, so these trailing bytes
	   are invisible to the ROM's verifier. */
	XipBlob      []byte
	XipOffset    uint32
	XipVaddrBase uint32
}

/* One cache MMU page.  Cache_Ibus_MMU_Set() takes its page size in KiB and
 * the C3 only accepts 64. */
const espXipPageSize = 0x10000

/* The window the C3 maps flash into, and the range inside it that code can
 * be linked to.  Anything linked here is fetched, never loaded. */
const (
	espXipVaddrLow  = 0x42000000
	espXipVaddrHigh = 0x42800000
)

// addrRange is a region the ROM is allowed to copy a segment into.  It exists
// to catch the expensive mistake of packaging a kernel that was linked for
// another board: a qemu-virt ELF at 0x80000000 would otherwise produce a
// perfectly well-formed image that the chip refuses to boot.
type addrRange struct {
	lo, hi uint32
	name   string
}

var espC3Loadable = []addrRange{
	{0x3FC80000, 0x3FCE0000, "DRAM"},       /* SRAM1, data bus          */
	{0x40380000, 0x403E0000, "IRAM"},       /* SRAM1, instruction bus   */
	{0x42000000, 0x42800000, "flash IROM"}, /* cached flash, read-only  */
	{0x3C000000, 0x3C800000, "flash DROM"}, /* cached flash, read-only  */
	{0x50000000, 0x50002000, "RTC memory"}, /* 8 KiB, survives reset    */
}

/* ESP32-P4: the ROM copies the second-stage image from flash 0x2000 into
 * HP L2MEM.  The kernel is one flat IRAM image (no flash MMU in v1). */
var espP4Loadable = []addrRange{
	{0x4FF00000, 0x4FFC0000, "HP L2MEM"},
}

/* ESP32-C6: one flat SRAM image loaded from flash 0x0 (no XIP in v1).  The
 * HP core's IRAM and DRAM share the 0x40800000..0x40880000 window, so a
 * single range covers code, rodata and data; RTC memory is separate. */
var espC6Loadable = []addrRange{
	{0x40800000, 0x40880000, "SRAM"},
	{0x50000000, 0x50004000, "RTC memory"},
}

func espLoadable(chip uint16) ([]addrRange, string) {
	switch chip {
	case ESPChipP4:
		return espP4Loadable, "ESP32-P4"
	case ESPChipC6:
		return espC6Loadable, "ESP32-C6"
	}
	return espC3Loadable, "ESP32-C3"
}

func (a addrRange) contains(addr, size uint32) bool {
	return addr >= a.lo && addr+size <= a.hi && addr+size >= addr
}

// BuildESPImage returns the bytes to write at flash offset 0.
func BuildESPImage(img ESPImage) ([]byte, error) {
	if len(img.Segments) == 0 {
		return nil, fmt.Errorf("esp image: no segments")
	}
	if len(img.Segments) > espMaxSegments {
		return nil, fmt.Errorf("esp image: %d segments, the ROM reads at most %d",
			len(img.Segments), espMaxSegments)
	}
	if img.FlashFreqSize == 0 {
		img.FlashFreqSize = ESPFlash4MB40MHz
	}
	if img.ChipID == 0 {
		img.ChipID = ESPChipC3
	}
	if img.MaxRev == 0 {
		img.MaxRev = 0xFFFF
	}
	if img.FlashMode > 3 {
		return nil, fmt.Errorf("esp image: flash mode %d is not one of 0..3", img.FlashMode)
	}

	segs := make([]ESPSegment, len(img.Segments))
	copy(segs, img.Segments)
	sort.Slice(segs, func(i, j int) bool { return segs[i].Addr < segs[j].Addr })

	ranges, chipName := espLoadable(img.ChipID)
	for i, s := range segs {
		if len(s.Data) == 0 {
			return nil, fmt.Errorf("esp image: segment %d is empty", i)
		}
		if s.Addr%4 != 0 {
			return nil, fmt.Errorf("esp image: segment %d load address 0x%x is not 4-byte aligned",
				i, s.Addr)
		}
		if len(s.Data)%4 != 0 {
			return nil, fmt.Errorf("esp image: segment %d is %d bytes, not a multiple of 4",
				i, len(s.Data))
		}
		if i > 0 && s.Addr < segs[i-1].Addr+uint32(len(segs[i-1].Data)) {
			return nil, fmt.Errorf("esp image: segments at 0x%x and 0x%x overlap",
				segs[i-1].Addr, s.Addr)
		}
		ok := false
		for _, r := range ranges {
			if r.contains(s.Addr, uint32(len(s.Data))) {
				ok = true
				break
			}
		}
		if !ok {
			return nil, fmt.Errorf("esp image: segment %d (0x%x, %d bytes) is not in %s memory",
				i, s.Addr, len(s.Data), chipName)
		}
	}

	entryOK := false
	for _, s := range segs {
		if img.Entry >= s.Addr && img.Entry < s.Addr+uint32(len(s.Data)) {
			entryOK = true
			break
		}
	}
	if !entryOK {
		return nil, fmt.Errorf("esp image: entry 0x%x is not inside any segment", img.Entry)
	}

	out := make([]byte, espHeaderLen, espHeaderLen+len(segs)*(espSegHeaderLen+1024))
	out[0] = ESPImageMagic
	out[1] = byte(len(segs))
	out[2] = img.FlashMode
	out[3] = img.FlashFreqSize
	binary.LittleEndian.PutUint32(out[4:], img.Entry)
	out[8] = 0xEE /* WP pin disabled: the ROM must not touch it */
	binary.LittleEndian.PutUint16(out[12:], img.ChipID)
	binary.LittleEndian.PutUint16(out[15:], img.MinRev)
	binary.LittleEndian.PutUint16(out[17:], img.MaxRev)
	if img.AppendSHA256 {
		out[23] = 1
	}

	for _, s := range segs {
		var hdr [espSegHeaderLen]byte
		binary.LittleEndian.PutUint32(hdr[0:], s.Addr)
		binary.LittleEndian.PutUint32(hdr[4:], uint32(len(s.Data)))
		out = append(out, hdr[:]...)
		out = append(out, s.Data...)
	}

	/* The checksum covers the segment payloads and nothing else.  The
	   segment headers carry the load addresses, so folding them in would
	   make the value depend on where the image is linked - which is why the
	   ROM cannot be doing that, and does not. */
	ck := espChecksum(segs)

	/* The checksum byte is the last byte of a 16-byte block, so the padding
	   goes first.  Zeros do not change an XOR, which is why the order of
	   these two steps does not matter for the value - only for the length. */
	for (len(out)+1)%16 != 0 {
		out = append(out, 0)
	}
	out = append(out, ck)

	if img.AppendSHA256 {
		sum := sha256.Sum256(out)
		out = append(out, sum[:]...)
	}

	if len(img.XipBlob) > 0 {
		xipHigh := uint32(espXipVaddrHigh)
		if img.ChipID == ESPChipC6 {
			xipHigh = 0x43000000
		}
		if img.XipOffset%4 != 0 {
			return nil, fmt.Errorf("esp image: XIP offset 0x%x is not 4-byte aligned",
				img.XipOffset)
		}
		if img.XipVaddrBase < espXipVaddrLow || img.XipVaddrBase >= xipHigh {
			return nil, fmt.Errorf("esp image: XIP vaddr base 0x%x is outside the flash window",
				img.XipVaddrBase)
		}
		if len(img.XipBlob)%4 != 0 {
			return nil, fmt.Errorf("esp image: XIP blob is %d bytes, not a multiple of 4",
				len(img.XipBlob))
		}
		if uint32(len(out)) > img.XipOffset {
			return nil, fmt.Errorf("esp image: segments end at 0x%x, past the XIP blob offset 0x%x",
				len(out), img.XipOffset)
		}
		out = append(out, make([]byte, int(img.XipOffset)-len(out))...)
		out = append(out, img.XipBlob...)
	}
	return out, nil
}

// espChecksum folds every payload byte into an XOR seeded with 0xEF.
//
// The order of the segments does not matter and neither does their number:
// only the bytes the ROM actually copies into RAM are covered.
func espChecksum(segs []ESPSegment) byte {
	ck := byte(espChecksumSeed)
	for _, s := range segs {
		for _, v := range s.Data {
			ck ^= v
		}
	}
	return ck
}

// ESPImageFromELF packages a linked kernel.
//
// Only file-backed PT_LOAD segments go in: .bss is not part of the image,
// exactly like the flat binary the PC target uses, and start.S zeroes it.
//
// A segment linked into the IROM window (0x42000000..) is *not* loaded by
// the ROM - that window is a read-only alias of flash, and the ROM would be
// writing into a mapping it has not even built yet.  Those bytes travel as
// XipBlob at xipOffset instead, with the blob laid out so that
// blob[vaddr - 0x42000000] is the byte the CPU will fetch from vaddr.  The
// boot stub maps 0x42000000 -> xipOffset and hops in.  Pass xipOffset 0 to
// refuse such a segment (the qemu targets have none).
func ESPImageFromELF(path string, withSHA256 bool, xipOffset, xipVaddrBase uint32) ([]byte, []ESPSegment, error) {
	return ESPImageFromELFFor(path, withSHA256, xipOffset, xipVaddrBase,
		ESPChipC3, ESPFlash4MB40MHz)
}

// ESPImageFromELFFor is ESPImageFromELF for a specific chip and flash part.
// The XIP segments stay in the 0x42000000 window; non-XIP segments must fall
// inside that chip's ROM-loadable ranges.
func ESPImageFromELFFor(path string, withSHA256 bool, xipOffset, xipVaddrBase uint32,
	chipID uint16, flashFreqSize byte) ([]byte, []ESPSegment, error) {
	f, err := elf.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()

	if f.Class != elf.ELFCLASS32 || f.Machine != elf.EM_RISCV {
		return nil, nil, fmt.Errorf("%s: not a RISC-V ELF32 file", path)
	}

	ranges, chipName := espLoadable(chipID)
	xipHigh := uint32(espXipVaddrHigh)
	if chipID == ESPChipC6 {
		xipHigh = 0x43000000
	}
	var segs []ESPSegment
	var xip []ESPSegment
	for _, p := range f.Progs {
		if p.Type != elf.PT_LOAD || p.Filesz == 0 {
			continue
		}
		if p.Vaddr%4 != 0 {
			return nil, nil, fmt.Errorf("%s: segment at 0x%x is not 4-byte aligned", path, p.Vaddr)
		}
		if p.Vaddr >= espXipVaddrLow && p.Vaddr < uint64(xipHigh) {
			if xipOffset == 0 {
				return nil, nil, fmt.Errorf("%s: segment at 0x%x is in the flash window but no XIP offset was given",
					path, p.Vaddr)
			}
			if uint32(p.Vaddr) < xipVaddrBase {
				return nil, nil, fmt.Errorf("%s: XIP segment at 0x%x is below the blob base 0x%x",
					path, p.Vaddr, xipVaddrBase)
			}
			/* Vendor blobs can leave a 2-byte tail section at the end
			 * of .text; pad the flash blob rather than failing the image.
			 * The padding is behind the last instruction and the loader
			 * copies whole words. */
			n := (p.Filesz + 3) &^ 3
			buf := make([]byte, n)
			if _, err := p.ReadAt(buf[:p.Filesz], 0); err != nil {
				return nil, nil, fmt.Errorf("%s: reading XIP segment at 0x%x: %w", path, p.Vaddr, err)
			}
			xip = append(xip, ESPSegment{Addr: uint32(p.Vaddr), Data: buf})
			continue
		}
		/* A foreign-board kernel (e.g. the qemu-virt one at 0x80000000)
		   must be refused for its address space, not for some incidental
		   length problem: the message should say where the address is. */
		inRange := false
		for _, r := range ranges {
			if r.contains(uint32(p.Vaddr), uint32(p.Filesz)) {
				inRange = true
				break
			}
		}
		if !inRange {
			return nil, nil, fmt.Errorf("%s: segment at 0x%x (%d bytes) is not in %s memory",
				path, p.Vaddr, p.Filesz, chipName)
		}
		if p.Filesz%4 != 0 {
			/* The ROM copies segments a word at a time, so a short
			   trailing partial word is rejected before it can silently
			   read past the end of the file.  Padding the section is
			   the fix; naming the length here keeps the address in the
			   message from looking like the culprit. */
			return nil, nil, fmt.Errorf("%s: segment at 0x%x is %d bytes, not a multiple of 4",
				path, p.Vaddr, p.Filesz)
		}
		buf := make([]byte, p.Filesz)
		if _, err := p.ReadAt(buf, 0); err != nil {
			return nil, nil, fmt.Errorf("%s: reading segment at 0x%x: %w", path, p.Vaddr, err)
		}
		segs = append(segs, ESPSegment{Addr: uint32(p.Vaddr), Data: buf})
	}
	if len(segs) == 0 {
		return nil, nil, fmt.Errorf("%s: no loadable segments", path)
	}

	img, err := BuildESPImage(ESPImage{
		Entry:         uint32(f.Entry),
		Segments:      segs,
		FlashMode:     ESPFlashDIO,
		FlashFreqSize: flashFreqSize,
		ChipID:        chipID,
		AppendSHA256:  withSHA256,
		XipBlob:       xipBlob(xip, xipVaddrBase),
		XipOffset:     xipOffset,
		XipVaddrBase:  xipVaddrBase,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", path, err)
	}
	return img, segs, nil
}

/* ESPImageFromELFFlat packages an image from a chip whose ROM copies every
 * PT_LOAD segment into RAM and jumps to it - no flash MMU, no XIP blob.
 *
 * The ESP32-P4 is the first user: its ROM reads the image at flash 0x2000,
 * copies segments to HP L2MEM (0x4FF0_0000-0x4FFC_0000) and jumps to the
 * entry point.  The flash offset is a property of the write command, not the
 * image, so it is the caller's business (build.go logs 0x2000). */
func ESPImageFromELFFlat(path string, withSHA256 bool, chipID uint16, flashByte byte) ([]byte, []ESPSegment, error) {
	f, err := elf.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()

	if f.Class != elf.ELFCLASS32 || f.Machine != elf.EM_RISCV {
		return nil, nil, fmt.Errorf("%s: not a RISC-V ELF32 file", path)
	}

	ranges, chipName := espLoadable(chipID)
	var segs []ESPSegment
	for _, p := range f.Progs {
		if p.Type != elf.PT_LOAD || p.Filesz == 0 {
			continue
		}
		if p.Vaddr%4 != 0 || p.Filesz%4 != 0 {
			return nil, nil, fmt.Errorf("%s: segment at 0x%x has a non-word size/address",
				path, p.Vaddr)
		}
		ok := false
		for _, r := range ranges {
			if r.contains(uint32(p.Vaddr), uint32(p.Filesz)) {
				ok = true
				break
			}
		}
		if !ok {
			return nil, nil, fmt.Errorf("%s: segment at 0x%x (%d bytes) is not in %s memory",
				path, p.Vaddr, p.Filesz, chipName)
		}
		buf := make([]byte, p.Filesz)
		if _, err := p.ReadAt(buf, 0); err != nil {
			return nil, nil, fmt.Errorf("%s: reading segment at 0x%x: %w", path, p.Vaddr, err)
		}
		segs = append(segs, ESPSegment{Addr: uint32(p.Vaddr), Data: buf})
	}
	if len(segs) == 0 {
		return nil, nil, fmt.Errorf("%s: no loadable segments", path)
	}
	img, err := BuildESPImage(ESPImage{
		Entry:         uint32(f.Entry),
		Segments:      segs,
		FlashMode:     ESPFlashDIO,
		FlashFreqSize: flashByte,
		ChipID:        chipID,
		AppendSHA256:  withSHA256,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", path, err)
	}
	return img, segs, nil
}

/* Lay the XIP segments out the way the CPU will address them: byte k of the
 * blob is what the window returns for xipVaddrBase+k.  The default base is
 * 0x42000000; a code offset inside the mapped page shifts it (C3 at 0x2000). */
func xipBlob(xip []ESPSegment, xipVaddrBase uint32) []byte {
	if len(xip) == 0 {
		return nil
	}
	var end uint32
	for _, s := range xip {
		if s.Addr < xipVaddrBase {
			continue
		}
		if e := s.Addr - xipVaddrBase + uint32(len(s.Data)); e > end {
			end = e
		}
	}
	blob := make([]byte, end)
	for _, s := range xip {
		if s.Addr < xipVaddrBase {
			continue
		}
		copy(blob[s.Addr-xipVaddrBase:], s.Data)
	}
	return blob
}
