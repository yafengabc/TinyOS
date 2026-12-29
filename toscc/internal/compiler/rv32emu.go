package compiler

import (
	"debug/elf"
	"fmt"
	"io"
	"math/bits"
	"os"
	"strings"
)

const rvPageSize = 4096

type rv32Machine struct {
	pages  map[uint32]*[rvPageSize]byte
	regs   [32]uint32
	pc     uint32
	steps  uint64
	limit  uint64
	exited bool
	result int32

	// Freestanding runtime support for the full-C programs: captured stdout,
	// host-backed file descriptors and optional extra execution arguments.
	out    strings.Builder
	files  map[int]*os.File
	nextFD int
}

func newRV32Machine() *rv32Machine {
	return &rv32Machine{
		pages: map[uint32]*[rvPageSize]byte{}, limit: 200_000_000,
		files: map[int]*os.File{}, nextFD: 3,
	}
}

func (m *rv32Machine) page(addr uint32, alloc bool) *[rvPageSize]byte {
	key := addr >> 12
	p := m.pages[key]
	if p == nil && alloc {
		p = new([rvPageSize]byte)
		m.pages[key] = p
	}
	return p
}

func (m *rv32Machine) read8(addr uint32) byte {
	p := m.page(addr, false)
	if p == nil {
		return 0
	}
	return p[addr&(rvPageSize-1)]
}

func (m *rv32Machine) write8(addr uint32, v byte) {
	m.page(addr, true)[addr&(rvPageSize-1)] = v
}

func (m *rv32Machine) read16(addr uint32) uint16 {
	return uint16(m.read8(addr)) | uint16(m.read8(addr+1))<<8
}

func (m *rv32Machine) read32(addr uint32) uint32 {
	return uint32(m.read8(addr)) | uint32(m.read8(addr+1))<<8 | uint32(m.read8(addr+2))<<16 | uint32(m.read8(addr+3))<<24
}

func (m *rv32Machine) write16(addr uint32, v uint16) {
	m.write8(addr, byte(v))
	m.write8(addr+1, byte(v>>8))
}

func (m *rv32Machine) write32(addr uint32, v uint32) {
	m.write8(addr, byte(v))
	m.write8(addr+1, byte(v>>8))
	m.write8(addr+2, byte(v>>16))
	m.write8(addr+3, byte(v>>24))
}

func (m *rv32Machine) writeBytes(addr uint32, data []byte) {
	for i, b := range data {
		m.write8(addr+uint32(i), b)
	}
}

// RunRV32ELF loads a statically linked RV32IM ELF and runs from its entry
// point until the startup stub executes ecall with a7=93 (exit). The program
// result is the value in a0.
func RunRV32ELF(path string) (int32, error) {
	r, _, err := runRV32ELF(path, nil, 0)
	return r, err
}

// RunRV32ELFArgs is RunRV32ELF with an explicit argv (argv[0] included) and
// captured stdout/stderr output from the guest.
func RunRV32ELFArgs(path string, argv []string) (int32, string, error) {
	return runRV32ELF(path, argv, 0)
}

// RunRV32ELFArgsLimit is RunRV32ELFArgs with an explicit instruction limit
// (0 uses the default limit).
func RunRV32ELFArgsLimit(path string, argv []string, limit uint64) (int32, string, error) {
	return runRV32ELF(path, argv, limit)
}

func runRV32ELF(path string, argv []string, limit uint64) (int32, string, error) {
	f, err := elf.Open(path)
	if err != nil {
		return 0, "", err
	}
	defer f.Close()
	if f.Machine != elf.EM_RISCV {
		return 0, "", fmt.Errorf("%s: not a RISC-V ELF", path)
	}
	m := newRV32Machine()
	if limit > 0 {
		m.limit = limit
	}
	defer func() {
		for fd, fh := range m.files {
			fh.Close()
			delete(m.files, fd)
		}
	}()
	for _, p := range f.Progs {
		if p.Type != elf.PT_LOAD {
			continue
		}
		data := make([]byte, p.Filesz)
		r := p.Open()
		if _, err := io.ReadFull(r, data); err != nil && err != io.EOF {
			return 0, "", err
		}
		m.writeBytes(uint32(p.Vaddr), data)
	}
	m.pc = uint32(f.Entry)
	m.setupArgs(argv)
	if err := m.run(); err != nil {
		return 0, m.out.String(), err
	}
	return m.result, m.out.String(), nil
}

// setupArgs writes a standard argc/argv block on the guest stack and points
// sp at it. The startup stub loads a0=[sp], a1=sp+4 before calling main.
func (m *rv32Machine) setupArgs(argv []string) {
	strPtr := uint32(0x7ff00000)
	ptrs := make([]uint32, len(argv))
	for i := len(argv) - 1; i >= 0; i-- {
		data := append([]byte(argv[i]), 0)
		strPtr -= uint32(len(data))
		m.writeBytes(strPtr, data)
		ptrs[i] = strPtr
	}
	// argc word + argv pointers + terminating NULL, placed below the strings.
	area := uint32(4 * (len(argv) + 2))
	sp := (strPtr - area) &^ 15
	m.write32(sp, uint32(len(argv)))
	for i, p := range ptrs {
		m.write32(sp+4+uint32(4*i), p)
	}
	m.write32(sp+4+uint32(4*len(argv)), 0)
	m.regs[2] = sp
}

func (m *rv32Machine) guestString(addr uint32) string {
	var b []byte
	for i := 0; i < 4096; i++ {
		c := m.read8(addr + uint32(i))
		if c == 0 {
			break
		}
		b = append(b, c)
	}
	return string(b)
}

func (m *rv32Machine) guestBytes(addr uint32, n int) []byte {
	if n < 0 {
		return nil
	}
	b := make([]byte, n)
	for i := 0; i < n; i++ {
		b[i] = m.read8(addr + uint32(i))
	}
	return b
}

func (m *rv32Machine) handleSyscall(sysno uint32) error {
	a0 := int32(m.regs[10])
	a1 := m.regs[11]
	a2 := m.regs[12]
	ret := int32(-1)
	switch sysno {
	case 1024: // open(path) read-only
		path := m.guestString(uint32(a0))
		f, err := os.Open(path)
		if err == nil {
			fd := m.nextFD
			m.nextFD++
			m.files[fd] = f
			ret = int32(fd)
		}
	case 1025: // create(path)
		path := m.guestString(uint32(a0))
		f, err := os.Create(path)
		if err == nil {
			fd := m.nextFD
			m.nextFD++
			m.files[fd] = f
			ret = int32(fd)
		}
	case 1026: // close(fd)
		fd := int(a0)
		if f, ok := m.files[fd]; ok {
			f.Close()
			delete(m.files, fd)
			ret = 0
		} else if fd >= 0 && fd <= 2 {
			ret = 0
		}
	case 1027: // read(fd, buf, len)
		fd := int(a0)
		n := int(int32(a2))
		if f, ok := m.files[fd]; ok && n >= 0 {
			buf := make([]byte, n)
			got, _ := f.Read(buf)
			for i := 0; i < got; i++ {
				m.write8(a1+uint32(i), buf[i])
			}
			ret = int32(got)
		}
	case 1028: // write(fd, buf, len)
		fd := int(a0)
		n := int(int32(a2))
		if n >= 0 {
			b := m.guestBytes(a1, n)
			if fd == 1 || fd == 2 {
				m.out.Write(b)
				ret = int32(n)
			} else if f, ok := m.files[fd]; ok {
				got, err := f.Write(b)
				if err == nil {
					ret = int32(got)
				}
			}
		}
	case 1029: // lseek(fd, off, whence)
		fd := int(a0)
		off := int64(int32(a1))
		whence := int(int32(a2))
		if f, ok := m.files[fd]; ok {
			pos, err := f.Seek(off, whence)
			if err == nil {
				ret = int32(pos)
			}
		}
	case 1030: // unlink(path)
		path := m.guestString(uint32(a0))
		if err := os.Remove(path); err == nil {
			ret = 0
		}
	case 1031: // stat(path, tos_stat_t*)
		path := m.guestString(uint32(a0))
		if info, err := os.Stat(path); err == nil {
			m.write32(a1, uint32(info.Size()))
			typ := byte(0)
			if info.IsDir() {
				typ = 1
			}
			m.write8(a1+4, typ)
			ret = 0
		}
	case 1038: // uptime()
		ret = 0
	case 1039: // sleep(ms)
		ret = 0
	default:
		ret = -1
	}
	m.regs[10] = uint32(ret)
	return nil
}

func sext32(v uint32, bits uint) int32 {
	return int32(v<<(32-bits)) >> (32 - bits)
}

func sextVal(v uint32, bits uint) int32 {
	return int32(v<<(32-bits)) >> (32 - bits)
}

// stepCompressed executes one 16-bit RV32C instruction and returns the next
// pc. Floating-point compressed encodings are not used by rv32imc and are
// rejected. Encodings are expanded to their base-ISA semantics inline.
func (m *rv32Machine) stepCompressed(inst uint32) (uint32, error) {
	nextPC := m.pc + 2
	op := inst & 0x3
	f3 := (inst >> 13) & 7
	rd := (inst >> 7) & 0x1f
	rs2 := (inst >> 2) & 0x1f
	rdp := 8 + ((inst >> 2) & 7)
	rs1p := 8 + ((inst >> 7) & 7)
	rs2p := 8 + ((inst >> 2) & 7)
	reg := func(i uint32) uint32 { return m.regs[i] }
	setReg := func(i, v uint32) {
		if i != 0 {
			m.regs[i] = v
		}
	}
	switch op {
	case 0: // quadrant 0
		switch f3 {
		case 0: // C.ADDI4SPN
			uimm := ((inst >> 11) & 0x3) << 4 // [5:4] = inst[12:11]
			uimm |= ((inst >> 7) & 0xf) << 6  // [9:6] = inst[10:7]
			uimm |= ((inst >> 6) & 0x1) << 2  // [2] = inst[6]
			uimm |= ((inst >> 5) & 0x1) << 3  // [3] = inst[5]
			setReg(rdp, reg(2)+uimm)
		case 2: // C.LW
			uimm := ((inst >> 10) & 7) << 3 // [5:3] = inst[12:10]
			uimm |= ((inst >> 6) & 1) << 2  // [2] = inst[6]
			uimm |= ((inst >> 5) & 1) << 6  // [6] = inst[5]
			setReg(rdp, m.read32(reg(rs1p)+uimm))
		case 6: // C.SW
			uimm := ((inst >> 10) & 7) << 3
			uimm |= ((inst >> 6) & 1) << 2
			uimm |= ((inst >> 5) & 1) << 6
			m.write32(reg(rs1p)+uimm, reg(rs2p))
		case 4: // Zcb byte/halfword loads and stores
			switch (inst >> 10) & 3 {
			case 0: // C.LBU rd', uimm(rs1')
				uimm := ((inst >> 5) & 1) << 1
				uimm |= (inst >> 6) & 1
				setReg(rdp, uint32(m.read8(reg(rs1p)+uimm)))
			case 1: // C.LHU / C.LH rd', uimm(rs1')
				uimm := ((inst >> 5) & 1) << 1
				if (inst>>6)&1 != 0 {
					setReg(rdp, uint32(int32(int16(m.read16(reg(rs1p)+uimm)))))
				} else {
					setReg(rdp, uint32(m.read16(reg(rs1p)+uimm)))
				}
			case 2: // C.SB rs2', uimm(rs1')
				uimm := ((inst >> 5) & 1) << 1
				uimm |= (inst >> 6) & 1
				m.write8(reg(rs1p)+uimm, byte(reg(rs2p)))
			case 3: // C.SH rs2', uimm(rs1')
				uimm := ((inst >> 5) & 1) << 1
				m.write16(reg(rs1p)+uimm, uint16(reg(rs2p)))
			}
		default:
			return 0, fmt.Errorf("RV32C: unsupported quadrant-0 instruction 0x%04x at pc=0x%08x", inst, m.pc)
		}
	case 1: // quadrant 1
		switch f3 {
		case 0: // C.NOP / C.ADDI
			imm6 := (((inst >> 12) & 1) << 5) | ((inst >> 2) & 0x1f)
			imm := uint32(sextVal(imm6, 6))
			setReg(rd, reg(rd)+imm)
		case 1: // C.JAL
			imm := ((inst >> 12) & 1) << 11
			imm |= ((inst >> 11) & 1) << 4
			imm |= ((inst >> 9) & 3) << 8
			imm |= ((inst >> 8) & 1) << 10
			imm |= ((inst >> 7) & 1) << 6
			imm |= ((inst >> 6) & 1) << 7
			imm |= ((inst >> 3) & 7) << 1
			imm |= ((inst >> 2) & 1) << 5
			off := uint32(sextVal(imm, 12))
			setReg(1, nextPC)
			nextPC = m.pc + off
		case 2: // C.LI
			imm6 := (((inst >> 12) & 1) << 5) | ((inst >> 2) & 0x1f)
			imm := uint32(sextVal(imm6, 6))
			setReg(rd, imm)
		case 3: // C.ADDI16SP / C.LUI
			if rd == 2 {
				imm := ((inst >> 12) & 1) << 9
				imm |= ((inst >> 6) & 1) << 4
				imm |= ((inst >> 5) & 1) << 6
				imm |= ((inst >> 3) & 3) << 7
				imm |= ((inst >> 2) & 1) << 5
				setReg(2, reg(2)+uint32(sextVal(imm, 10)))
			} else {
				imm6 := (((inst >> 12) & 1) << 5) | ((inst >> 2) & 0x1f)
				v := sextVal(imm6, 6)
				setReg(rd, uint32(v)<<12)
			}
		case 4: // arithmetic on rd' / rs2'
			f2 := (inst >> 10) & 3
			switch f2 {
			case 0: // C.SRLI
				sh := ((inst >> 12) & 1) << 5
				sh |= (inst >> 2) & 0x1f
				setReg(rs1p, reg(rs1p)>>(sh&31))
			case 1: // C.SRAI
				sh := ((inst >> 12) & 1) << 5
				sh |= (inst >> 2) & 0x1f
				setReg(rs1p, uint32(int32(reg(rs1p))>>(sh&31)))
			case 2: // C.ANDI
				imm6 := (((inst >> 12) & 1) << 5) | ((inst >> 2) & 0x1f)
				imm := uint32(sextVal(imm6, 6))
				setReg(rs1p, reg(rs1p)&imm)
			case 3:
				if (inst>>12)&1 != 0 {
					if (inst>>10)&3 != 3 {
						return 0, fmt.Errorf("RV32C: unsupported word arithmetic 0x%04x at pc=0x%08x", inst, m.pc)
					}
					switch (inst >> 5) & 3 {
					case 2: // C.MUL rd', rs2'
						setReg(rs1p, reg(rs1p)*reg(rs2p))
					case 3: // Zcb unary: C.ZEXT.B/C.SEXT.B/C.ZEXT.H/C.SEXT.H/C.NOT
						switch (inst >> 2) & 7 {
						case 0: // C.ZEXT.B
							setReg(rs1p, reg(rs1p)&0xff)
						case 1: // C.SEXT.B
							setReg(rs1p, uint32(int32(int8(reg(rs1p)))))
						case 2: // C.ZEXT.H
							setReg(rs1p, reg(rs1p)&0xffff)
						case 3: // C.SEXT.H
							setReg(rs1p, uint32(int32(int16(reg(rs1p)))))
						case 5: // C.NOT
							setReg(rs1p, ^reg(rs1p))
						default:
							return 0, fmt.Errorf("RV32C: unsupported Zcb unary 0x%04x at pc=0x%08x", inst, m.pc)
						}
					default:
						return 0, fmt.Errorf("RV32C: unsupported Zcb arithmetic 0x%04x at pc=0x%08x", inst, m.pc)
					}
					break
				}
				switch (inst >> 5) & 3 {
				case 0: // C.SUB
					setReg(rs1p, reg(rs1p)-reg(rs2p))
				case 1: // C.XOR
					setReg(rs1p, reg(rs1p)^reg(rs2p))
				case 2: // C.OR
					setReg(rs1p, reg(rs1p)|reg(rs2p))
				case 3: // C.AND
					setReg(rs1p, reg(rs1p)&reg(rs2p))
				}
			}
		case 5: // C.J
			imm := ((inst >> 12) & 1) << 11
			imm |= ((inst >> 11) & 1) << 4
			imm |= ((inst >> 9) & 3) << 8
			imm |= ((inst >> 8) & 1) << 10
			imm |= ((inst >> 7) & 1) << 6
			imm |= ((inst >> 6) & 1) << 7
			imm |= ((inst >> 3) & 7) << 1
			imm |= ((inst >> 2) & 1) << 5
			nextPC = m.pc + uint32(sextVal(imm, 12))
		case 6, 7: // C.BEQZ / C.BNEZ
			imm := ((inst >> 12) & 1) << 8
			imm |= ((inst >> 10) & 3) << 3
			imm |= ((inst >> 5) & 3) << 6
			imm |= ((inst >> 3) & 3) << 1
			imm |= ((inst >> 2) & 1) << 5
			off := uint32(sextVal(imm, 9))
			z := reg(rs1p) == 0
			if (f3 == 6 && z) || (f3 == 7 && !z) {
				nextPC = m.pc + off
			}
		}
	case 2: // quadrant 2
		switch f3 {
		case 0: // C.SLLI
			sh := ((inst >> 12) & 1) << 5
			sh |= (inst >> 2) & 0x1f
			setReg(rd, reg(rd)<<(sh&31))
		case 2: // C.LWSP
			if rd == 0 {
				return 0, fmt.Errorf("RV32C: reserved C.LWSP rd=0 at pc=0x%08x", m.pc)
			}
			uimm := ((inst >> 12) & 1) << 5
			uimm |= ((inst >> 4) & 7) << 2
			uimm |= ((inst >> 2) & 3) << 6
			setReg(rd, m.read32(reg(2)+uimm))
		case 4: // C.JR / C.MV / C.EBREAK / C.JALR / C.ADD
			bit12 := (inst >> 12) & 1
			if bit12 == 0 {
				if rs2 == 0 { // C.JR
					target := reg(rd) &^ 1
					nextPC = target
				} else { // C.MV
					setReg(rd, reg(rs2))
				}
			} else {
				if rs2 == 0 {
					if rd == 0 {
						return 0, fmt.Errorf("RV32 emulator: compressed ebreak at pc=0x%08x", m.pc)
					}
					target := reg(rd) &^ 1
					setReg(1, nextPC)
					nextPC = target
				} else { // C.ADD
					setReg(rd, reg(rd)+reg(rs2))
				}
			}
		case 6: // C.SWSP
			uimm := ((inst >> 9) & 0xf) << 2
			uimm |= ((inst >> 7) & 3) << 6
			m.write32(reg(2)+uimm, reg(rs2))
		case 5: // Zcmp cm.push/cm.pop/cm.popret/cm.popretz, cm.mvsa01/cm.mva01s
			if inst&0xfc03 == 0xac02 {
				variant := (inst >> 5) & 3
				s1i := (inst >> 7) & 7
				s2i := (inst >> 2) & 7
				if s1i == s2i {
					return 0, fmt.Errorf("Zcmp: mvsa01/mva01s duplicate s register at pc=0x%08x", m.pc)
				}
				sregs := [8]uint32{8, 9, 18, 19, 20, 21, 22, 23}
				switch variant {
				case 1: // cm.mvsa01 sD0, sD1: sD0=a0, sD1=a1
					setReg(sregs[s1i], reg(10))
					setReg(sregs[s2i], reg(11))
				case 3: // cm.mva01s sA0, sA1: a0=sA0, a1=sA1
					setReg(10, reg(sregs[s1i]))
					setReg(11, reg(sregs[s2i]))
				default:
					return 0, fmt.Errorf("Zcmp: bad s-register move 0x%04x at pc=0x%08x", inst, m.pc)
				}
				break
			}
			top := inst & 0xff00
			switch top {
			case 0xb800, 0xba00, 0xbc00, 0xbe00:
			default:
				return 0, fmt.Errorf("RV32C: unsupported quadrant-2 instruction 0x%04x at pc=0x%08x", inst, m.pc)
			}
			rlist := (inst >> 4) & 0xf
			if rlist < 4 {
				return 0, fmt.Errorf("Zcmp: reserved rlist %d at pc=0x%08x", rlist, m.pc)
			}
			nreg := int(rlist) - 3
			if rlist == 15 {
				nreg = 13
			}
			baseAdj := 0
			switch {
			case rlist <= 7:
				baseAdj = 16
			case rlist <= 11:
				baseAdj = 32
			case rlist <= 14:
				baseAdj = 48
			default:
				baseAdj = 64
			}
			stackAdj := uint32(baseAdj + int((inst>>2)&3)*16)
			zregs := [13]uint32{1, 8, 9, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27}
			oldSP := reg(2)
			if top == 0xb800 { // cm.push
				base := oldSP - uint32(nreg*4)
				for i := 0; i < nreg; i++ {
					m.write32(base+uint32(i*4), reg(zregs[i]))
				}
				m.regs[2] = oldSP - stackAdj
			} else {
				// cm.pop / cm.popret / cm.popretz restore the saved area at
				// the top of the current frame before releasing stackAdj bytes.
				base := oldSP + stackAdj - uint32(nreg*4)
				var vals [13]uint32
				for i := 0; i < nreg; i++ {
					vals[i] = m.read32(base + uint32(i*4))
				}
				for i := 0; i < nreg; i++ {
					setReg(zregs[i], vals[i])
				}
				m.regs[2] = oldSP + stackAdj
				switch top {
				case 0xbe00: // cm.popret
					nextPC = reg(1) &^ 1
				case 0xbc00: // cm.popretz
					setReg(10, 0)
					nextPC = reg(1) &^ 1
				}
			}
		default:
			return 0, fmt.Errorf("RV32C: unsupported quadrant-2 instruction 0x%04x at pc=0x%08x", inst, m.pc)
		}
	default:
		return 0, fmt.Errorf("RV32C: invalid compressed instruction 0x%04x at pc=0x%08x", inst, m.pc)
	}
	return nextPC, nil
}

func (m *rv32Machine) run() error {
	for !m.exited {
		if m.steps >= m.limit {
			return fmt.Errorf("RV32 emulator step limit exceeded (pc=0x%08x)", m.pc)
		}
		m.steps++
		half := m.read16(m.pc)
		if half&3 != 3 {
			nextPC, err := m.stepCompressed(uint32(half))
			if err != nil {
				return err
			}
			m.pc = nextPC
			continue
		}
		inst := m.read32(m.pc)
		nextPC := m.pc + 4
		op := inst & 0x7f
		rd := (inst >> 7) & 31
		f3 := (inst >> 12) & 7
		rs1 := (inst >> 15) & 31
		rs2 := (inst >> 20) & 31
		f7 := (inst >> 25) & 0x7f
		a := m.regs[rs1]
		b := m.regs[rs2]
		set := func(v uint32) {
			if rd != 0 {
				m.regs[rd] = v
			}
		}
		switch op {
		case 0x37: // LUI
			set(inst & 0xfffff000)
		case 0x17: // AUIPC
			set(m.pc + (inst & 0xfffff000))
		case 0x6f: // JAL
			imm := ((inst >> 31) & 1) << 20
			imm |= ((inst >> 12) & 0xff) << 12
			imm |= ((inst >> 20) & 1) << 11
			imm |= ((inst >> 21) & 0x3ff) << 1
			off := uint32(sext32(imm, 21))
			set(nextPC)
			nextPC = m.pc + off
		case 0x67: // JALR
			imm := uint32(sext32(inst>>20, 12))
			target := (a + imm) &^ 1
			set(nextPC)
			nextPC = target
		case 0x63: // branches
			imm := ((inst >> 31) & 1) << 12
			imm |= ((inst >> 7) & 1) << 11
			imm |= ((inst >> 25) & 0x3f) << 5
			imm |= ((inst >> 8) & 0xf) << 1
			off := uint32(sext32(imm, 13))
			take := false
			switch f3 {
			case 0:
				take = a == b
			case 1:
				take = a != b
			case 4:
				take = int32(a) < int32(b)
			case 5:
				take = int32(a) >= int32(b)
			case 6:
				take = a < b
			case 7:
				take = a >= b
			default:
				return fmt.Errorf("RV32 emulator: bad branch at pc=0x%08x", m.pc)
			}
			if take {
				nextPC = m.pc + off
			}
		case 0x03: // loads
			imm := uint32(sext32(inst>>20, 12))
			addr := a + imm
			switch f3 {
			case 0:
				set(uint32(int32(int8(m.read8(addr)))))
			case 1:
				set(uint32(int32(int16(m.read16(addr)))))
			case 2:
				set(m.read32(addr))
			case 4:
				set(uint32(m.read8(addr)))
			case 5:
				set(uint32(m.read16(addr)))
			default:
				return fmt.Errorf("RV32 emulator: bad load at pc=0x%08x", m.pc)
			}
		case 0x23: // stores
			imm := ((inst >> 25) << 5) | ((inst >> 7) & 0x1f)
			addr := a + uint32(sext32(imm, 12))
			switch f3 {
			case 0:
				m.write8(addr, byte(b))
			case 1:
				m.write16(addr, uint16(b))
			case 2:
				m.write32(addr, b)
			default:
				return fmt.Errorf("RV32 emulator: bad store at pc=0x%08x", m.pc)
			}
		case 0x13: // OP-IMM
			imm := uint32(sext32(inst>>20, 12))
			shamt := (inst >> 20) & 31
			f7 := (inst >> 25) & 0x7f
			top12 := (inst >> 20) & 0xfff
			if f3 == 1 && f7 == 0x30 { // Zbb clz/ctz/cpop/sext.b/sext.h
				switch top12 {
				case 0x600:
					set(uint32(bits.LeadingZeros32(a)))
				case 0x601:
					set(uint32(bits.TrailingZeros32(a)))
				case 0x602:
					set(uint32(bits.OnesCount32(a)))
				case 0x604:
					set(uint32(int32(int8(a))))
				case 0x605:
					set(uint32(int32(int16(a))))
				default:
					return fmt.Errorf("RV32 emulator: bad Zbb unary instruction 0x%08x at pc=0x%08x", inst, m.pc)
				}
			} else if f3 == 1 && (f7 == 0x14 || f7 == 0x24 || f7 == 0x34) { // Zbs bseti/bclri/binvi
				bit := uint32(1) << shamt
				switch f7 {
				case 0x14:
					set(a | bit)
				case 0x24:
					set(a &^ bit)
				case 0x34:
					set(a ^ bit)
				}
			} else if f3 == 5 && f7 == 0x14 && top12 == 0x287 { // Zbb orc.b
				out := uint32(0)
				for i := uint(0); i < 32; i += 8 {
					if (a>>i)&0xff != 0 {
						out |= 0xff << i
					}
				}
				set(out)
			} else if f3 == 5 && f7 == 0x30 { // Zbb rori
				set(bits.RotateLeft32(a, -int(shamt)))
			} else if f3 == 5 && f7 == 0x34 && top12 == 0x698 { // Zbb rev8
				set(bits.ReverseBytes32(a))
			} else if f3 == 5 && f7 == 0x24 { // Zbs bexti
				set((a >> shamt) & 1)
			} else {
				switch f3 {
				case 0:
					set(a + imm)
				case 2:
					if int32(a) < int32(imm) {
						set(1)
					} else {
						set(0)
					}
				case 3:
					if a < imm {
						set(1)
					} else {
						set(0)
					}
				case 4:
					set(a ^ imm)
				case 6:
					set(a | imm)
				case 7:
					set(a & imm)
				case 1:
					set(a << shamt)
				case 5:
					if (inst>>25)&0x20 != 0 {
						set(uint32(int32(a) >> shamt))
					} else {
						set(a >> shamt)
					}
				default:
					return fmt.Errorf("RV32 emulator: bad OP-IMM at pc=0x%08x", m.pc)
				}
			}
		case 0x33: // OP
			if f7 == 0x04 && f3 == 4 && rs2 == 0 { // Zbb zext.h
				set(a & 0xffff)
				break
			}
			if f7 == 0x14 && f3 == 1 { // Zbs bset
				set(a | (uint32(1) << (b & 31)))
				break
			}
			if f7 == 0x24 && f3 == 1 { // Zbs bclr
				set(a &^ (uint32(1) << (b & 31)))
				break
			}
			if f7 == 0x34 && f3 == 1 { // Zbs binv
				set(a ^ (uint32(1) << (b & 31)))
				break
			}
			if f7 == 0x24 && f3 == 5 { // Zbs bext
				set((a >> (b & 31)) & 1)
				break
			}
			if f7 == 0x20 && (f3 == 4 || f3 == 6 || f3 == 7) { // Zbb andn/orn/xnor
				switch f3 {
				case 4:
					set(^(a ^ b))
				case 6:
					set(a | ^b)
				case 7:
					set(a & ^b)
				}
				break
			}
			if f7 == 0x05 { // Zbb min/minu/max/maxu
				switch f3 {
				case 4:
					if int32(a) < int32(b) {
						set(a)
					} else {
						set(b)
					}
				case 5:
					if a < b {
						set(a)
					} else {
						set(b)
					}
				case 6:
					if int32(a) > int32(b) {
						set(a)
					} else {
						set(b)
					}
				case 7:
					if a > b {
						set(a)
					} else {
						set(b)
					}
				default:
					return fmt.Errorf("RV32 emulator: bad Zbb min/max instruction 0x%08x at pc=0x%08x", inst, m.pc)
				}
				break
			}
			if f7 == 0x30 && (f3 == 1 || f3 == 5) { // Zbb rol/ror
				if f3 == 1 {
					set(bits.RotateLeft32(a, int(b&31)))
				} else {
					set(bits.RotateLeft32(a, -int(b&31)))
				}
				break
			}
			if f7 == 0x10 { // Zba address generation
				switch f3 {
				case 2: // SH1ADD
					set((a << 1) + b)
				case 4: // SH2ADD
					set((a << 2) + b)
				case 6: // SH3ADD
					set((a << 3) + b)
				default:
					return fmt.Errorf("RV32 emulator: bad Zba instruction 0x%08x at pc=0x%08x", inst, m.pc)
				}
				break
			}
			if f7 == 0x01 { // M extension
				switch f3 {
				case 0: // MUL
					set(uint32(int32(a) * int32(b)))
				case 1: // MULH
					set(uint32(int32((int64(int32(a)) * int64(int32(b))) >> 32)))
				case 2: // MULHSU
					p := int64(int32(a)) * int64(uint64(b))
					set(uint32(int32(p >> 32)))
				case 3: // MULHU
					set(uint32((uint64(a) * uint64(b)) >> 32))
				case 4: // DIV
					switch {
					case b == 0:
						set(0xffffffff)
					case int32(a) == -2147483648 && int32(b) == -1:
						set(a)
					default:
						set(uint32(int32(a) / int32(b)))
					}
				case 5: // DIVU
					if b == 0 {
						set(0xffffffff)
					} else {
						set(a / b)
					}
				case 6: // REM
					switch {
					case b == 0:
						set(a)
					case int32(a) == -2147483648 && int32(b) == -1:
						set(0)
					default:
						set(uint32(int32(a) % int32(b)))
					}
				case 7: // REMU
					if b == 0 {
						set(a)
					} else {
						set(a % b)
					}
				}
				break
			}
			switch f3 {
			case 0:
				if f7 == 0x20 {
					set(a - b)
				} else {
					set(a + b)
				}
			case 1:
				set(a << (b & 31))
			case 2:
				if int32(a) < int32(b) {
					set(1)
				} else {
					set(0)
				}
			case 3:
				if a < b {
					set(1)
				} else {
					set(0)
				}
			case 4:
				set(a ^ b)
			case 5:
				if f7 == 0x20 {
					set(uint32(int32(a) >> (b & 31)))
				} else {
					set(a >> (b & 31))
				}
			case 6:
				set(a | b)
			case 7:
				set(a & b)
			default:
				return fmt.Errorf("RV32 emulator: bad OP at pc=0x%08x", m.pc)
			}
		case 0x0f: // FENCE: treat as no-op
		case 0x73: // SYSTEM
			if inst == 0x00000073 { // ECALL
				sysno := m.regs[17]
				if sysno == 93 { // exit
					m.exited = true
					m.result = int32(m.regs[10])
					return nil
				}
				if err := m.handleSyscall(sysno); err != nil {
					return err
				}
			} else if inst == 0x00100073 { // EBREAK
				return fmt.Errorf("RV32 emulator: ebreak at pc=0x%08x", m.pc)
			} else {
				return fmt.Errorf("RV32 emulator: unsupported SYSTEM instruction 0x%08x at pc=0x%08x", inst, m.pc)
			}
		default:
			return fmt.Errorf("RV32 emulator: unsupported opcode 0x%02x at pc=0x%08x (inst=0x%08x)", op, m.pc, inst)
		}
		m.pc = nextPC
	}
	return nil
}
