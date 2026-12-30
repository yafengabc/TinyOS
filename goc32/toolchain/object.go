package toolchain

import (
	"bytes"
	"encoding/gob"
	"fmt"
	"os"

	"goc32/internal/obj"
)

const objectMagic = "GOC32OBJ1\n"

type objectDTO struct {
	Secs []secDTO
	Syms []symDTO
}

type secDTO struct {
	Name   string
	Flags  uint32
	Type   uint32
	Align  int
	Size   int
	Data   []byte
	Relocs []relocDTO
}

type relocDTO struct {
	Off      int
	Off2     int
	Kind     uint8
	Sym      string
	Sym2     string
	Addend   int64
	FromCall bool
}

type symDTO struct {
	Name   string
	Sec    int // -1 when undefined
	Value  int
	Global bool
	Func   bool
}

// SaveObject writes an assembled object to path in toscc's compact on-disk
// object form.  The format is private to this build path; it exists so
// multi-file builds can keep their per-TU .o artifacts on disk and link them
// again later without an external assembler.
func SaveObject(path string, o *Object) error {
	if o == nil {
		return fmt.Errorf("save object: nil object")
	}
	idx := make(map[*obj.Sec]int, len(o.Secs))
	var dto objectDTO
	for i, s := range o.Secs {
		idx[s] = i
		sd := secDTO{
			Name: s.Name, Flags: s.Flags, Type: s.Type,
			Align: s.Align, Size: s.Size, Data: s.Data,
		}
		for _, r := range s.Relocs {
			sd.Relocs = append(sd.Relocs, relocDTO{
				Off: r.Off, Off2: r.Off2, Kind: uint8(r.Kind),
				Sym: r.Sym, Sym2: r.Sym2, Addend: r.Addend, FromCall: r.FromCall,
			})
		}
		dto.Secs = append(dto.Secs, sd)
	}
	for _, s := range o.Syms {
		si := -1
		if s.Sec != nil {
			i, ok := idx[s.Sec]
			if !ok {
				return fmt.Errorf("save object: symbol %q refers to unknown section", s.Name)
			}
			si = i
		}
		dto.Syms = append(dto.Syms, symDTO{
			Name: s.Name, Sec: si, Value: s.Value, Global: s.Global, Func: s.Func,
		})
	}
	var buf bytes.Buffer
	buf.WriteString(objectMagic)
	if err := gob.NewEncoder(&buf).Encode(&dto); err != nil {
		return err
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

// LoadObject reads an object written by SaveObject.  ELF relocatable objects
// from external toolchains are rejected with an explicit diagnostic instead
// of being misread as toscc objects.
func LoadObject(path string) (*Object, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if !bytes.HasPrefix(data, []byte(objectMagic)) {
		if len(data) >= 4 && string(data[:4]) == "\x7fELF" {
			return nil, fmt.Errorf("%s: external ELF object files are not supported by the built-in linker; pass C sources to toscc instead", path)
		}
		return nil, fmt.Errorf("%s: not a toscc object file", path)
	}
	var dto objectDTO
	if err := gob.NewDecoder(bytes.NewReader(data[len(objectMagic):])).Decode(&dto); err != nil {
		return nil, fmt.Errorf("%s: read object: %w", path, err)
	}
	o := obj.New(path)
	secs := make([]*obj.Sec, len(dto.Secs))
	for i, sd := range dto.Secs {
		s := o.Sec(sd.Name, sd.Flags, sd.Type, sd.Align)
		s.Size = sd.Size
		if len(sd.Data) > 0 {
			s.Data = append([]byte(nil), sd.Data...)
		}
		for _, rd := range sd.Relocs {
			s.Relocs = append(s.Relocs, obj.Reloc{
				Off: rd.Off, Off2: rd.Off2, Kind: obj.RelKind(rd.Kind),
				Sym: rd.Sym, Sym2: rd.Sym2, Addend: rd.Addend, FromCall: rd.FromCall,
			})
		}
		secs[i] = s
	}
	for _, sy := range dto.Syms {
		s := o.Sym(sy.Name)
		if sy.Sec >= 0 {
			if sy.Sec >= len(secs) {
				return nil, fmt.Errorf("%s: symbol %q has invalid section index", path, sy.Name)
			}
			s.Sec = secs[sy.Sec]
		}
		s.Value = sy.Value
		s.Global = sy.Global
		s.Func = sy.Func
	}
	return o, nil
}
