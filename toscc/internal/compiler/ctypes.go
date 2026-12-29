package compiler

import "fmt"

// Helpers for the full-C front end. The legacy subset lowering only ever sees
// 32-bit integers; the helpers below give the full path uniform ILP32 layout
// and conversion rules for pointers, arrays, structs/unions and small ints.

// plainCharType returns the target's plain char type. RISC-V follows the
// clang/GCC bare-metal default where plain char is unsigned.
func plainCharType(prog *Program) Type {
	if prog == nil {
		return Type{Kind: TypeChar}
	}
	return Type{Kind: TypeChar, Unsigned: prog.CharUnsigned}
}

func typeIsUnsignedInt(t Type) bool {
	if t.Kind == TypeArray {
		if t.Elem != nil {
			return typeIsUnsignedInt(*t.Elem)
		}
		return t.Unsigned
	}
	if t.Kind == TypeBool {
		return true
	}
	switch t.Kind {
	case TypeInt, TypeChar, TypeShort, TypeLong, TypeLongLong, TypeEnum:
		return t.Unsigned
	}
	return false
}

func typeIsInteger(t Type) bool {
	switch t.Kind {
	case TypeBool, TypeChar, TypeShort, TypeInt, TypeLong, TypeLongLong, TypeEnum:
		return true
	}
	return false
}

func typeIsFloat(t Type) bool {
	return t.Kind == TypeFloat || t.Kind == TypeDouble || t.Kind == TypeLongDouble
}

func typeIsPtr(t Type) bool { return t.Kind == TypePtr }

func typeIsArray(t Type) bool { return t.Kind == TypeArray || (t.Kind == TypeInt && t.ArrayLen > 0) }

func typeIsAggregate(t Type) bool {
	return t.Kind == TypeStruct || t.Kind == TypeUnion || typeIsArray(t)
}

func typeIsScalar32(t Type) bool {
	if t.Kind == TypePtr {
		return true
	}
	switch t.Kind {
	case TypeInt, TypeLong, TypeEnum, TypeFloat, TypeDouble, TypeLongDouble:
		return true
	}
	return false
}

// typeIsSSAScalar reports whether a scalar local can live in one 32-bit SSA
// variable. char/short values are kept sign/zero-extended in 32 bits.
func typeIsSSAScalar(t Type) bool {
	if typeIsScalar32(t) {
		return true
	}
	return t.Kind == TypeBool || t.Kind == TypeChar || t.Kind == TypeShort
}

func typeArrayElem(t Type) Type {
	if t.Kind == TypeArray {
		if len(t.Dims) > 1 {
			d := append([]int(nil), t.Dims[1:]...)
			var elem Type
			if t.Elem != nil {
				elem = *t.Elem
			} else {
				elem = Type{Kind: TypeInt}
			}
			return Type{Kind: TypeArray, Elem: &elem, Dims: d, ArrayLen: d[0], Unsigned: t.Unsigned}
		}
		if t.Elem != nil {
			return *t.Elem
		}
		return Type{Kind: TypeInt}
	}
	if t.Kind == TypeInt && t.ArrayLen > 0 {
		return Type{Kind: TypeInt, Unsigned: t.Unsigned}
	}
	return Type{Kind: TypeInt}
}

func typeArrayLen(t Type) int {
	if t.Kind == TypeArray {
		n := 1
		if len(t.Dims) > 0 {
			for _, d := range t.Dims {
				n *= d
			}
			return n
		}
		return t.ArrayLen
	}
	return t.ArrayLen
}

// typeDecay converts an array type to a pointer to its first element type and
// a function type to a pointer to the function.
func typeDecay(t Type) Type {
	if typeIsArray(t) {
		e := typeArrayElem(t)
		return ptrTo(e)
	}
	if t.Kind == TypeFunc {
		return ptrTo(t)
	}
	return t
}

// typePromote applies the C integer promotions used by our 32-bit ILP32
// target: char/short/enum values always fit in int, so they promote to int.
func typePromote(t Type) Type {
	switch t.Kind {
	case TypeBool, TypeChar, TypeShort, TypeEnum:
		return Type{Kind: TypeInt}
	}
	return t
}

// typeFloatRank orders the three C floating types.
func typeFloatRank(t Type) int {
	switch t.Kind {
	case TypeFloat:
		return 1
	case TypeDouble:
		return 2
	case TypeLongDouble:
		return 3
	}
	return 0
}

func typeIsUnsigned(t Type) bool {
	if t.Kind == TypeBool {
		return true
	}
	switch t.Kind {
	case TypeInt, TypeLong, TypeChar, TypeShort, TypeLongLong, TypeEnum:
		return t.Unsigned
	}
	return false
}

// constCastInt applies the target type conversion to an integer constant.
func constCastInt(v int32, t Type) int32 {
	switch t.Kind {
	case TypeBool:
		if v != 0 {
			return 1
		}
		return 0
	case TypeChar:
		if t.Unsigned {
			return int32(uint32(v) & 0xff)
		}
		return int32(int8(byte(v)))
	case TypeShort:
		if t.Unsigned {
			return int32(uint32(v) & 0xffff)
		}
		return int32(int16(uint16(v)))
	}
	return v
}

// typeUsualArith applies the integer promotions and usual arithmetic
// conversions. Pointers are left alone (callers handle pointer arithmetic).
func typeUsualArith(a, b Type) Type {
	if typeIsFloat(a) || typeIsFloat(b) {
		ra, rb := typeFloatRank(a), typeFloatRank(b)
		if ra == 0 {
			a = typePromote(a)
		}
		if rb == 0 {
			b = typePromote(b)
		}
		ra, rb = typeFloatRank(a), typeFloatRank(b)
		if ra >= rb {
			return Type{Kind: a.Kind}
		}
		return Type{Kind: b.Kind}
	}
	a = typePromote(a)
	b = typePromote(b)
	unsigned := typeIsUnsigned(a) || typeIsUnsigned(b)
	if a.Kind == TypeLongLong || b.Kind == TypeLongLong {
		return Type{Kind: TypeLongLong, Unsigned: unsigned}
	}
	return Type{Kind: TypeInt, Unsigned: unsigned}
}

func typeLayoutOrErr(t Type, line int) Layout {
	l, err := typeLayout(t)
	if err != nil {
		panic(&CompileError{Line: line, Msg: err.Error()})
	}
	return l
}

func typeSize(t Type) int {
	l, err := typeLayout(t)
	if err != nil {
		return 4
	}
	return l.Size
}

func typeAlignOf(t Type) int {
	l, err := typeLayout(t)
	if err != nil {
		return 4
	}
	return l.Align
}

type fieldLayout struct {
	Name        string
	Type        Type
	Offset      int
	BitOffset   int
	BitWidth    int
	StorageSize int
	Line        int
}

// structFieldLayouts computes ILP32 offsets (including C bit-field packing
// and anonymous struct/union members) for a struct or union type.
func structFieldLayouts(t Type) ([]fieldLayout, Layout, error) {
	if t.Kind != TypeStruct && t.Kind != TypeUnion {
		return nil, Layout{}, fmt.Errorf("%s is not a struct or union", t.String())
	}
	var out []fieldLayout
	if t.Kind == TypeUnion {
		sz := 0
		maxAlign := 1
		for _, f := range t.Fields {
			fl, err := typeLayout(f.Type)
			if err != nil {
				return nil, Layout{}, err
			}
			e := fieldLayout{Name: f.Name, Type: f.Type, Offset: 0, Line: f.Line}
			if f.BitWidth != nil {
				e.BitWidth = f.BitWidthVal
				e.BitOffset = 0
				e.StorageSize = fl.Size
			}
			out = append(out, e)
			if fl.Size > sz {
				sz = fl.Size
			}
			if fl.Align > maxAlign {
				maxAlign = fl.Align
			}
		}
		return out, Layout{Size: alignUp(sz, maxAlign), Align: maxAlign}, nil
	}
	off := 0
	maxAlign := 1
	curUnitOff := -1
	curUsed := 0
	curUnitSize := 0
	curAlign := 0
	for _, f := range t.Fields {
		fl, err := typeLayout(f.Type)
		if err != nil {
			return nil, Layout{}, err
		}
		if fl.Align < 1 {
			fl.Align = 1
		}
		if f.BitWidth != nil {
			bw := f.BitWidthVal
			align := fl.Align
			unitSize := fl.Size
			if unitSize <= 0 {
				unitSize = 4
			}
			if bw <= 0 {
				// Zero-width bit-field: close the unit and align the next one.
				curUnitOff = -1
				curUsed = 0
				curUnitSize = 0
				curAlign = 0
				off = alignUp(off, align)
				if align > maxAlign {
					maxAlign = align
				}
				continue
			}
			if !(curUnitOff >= 0 && curAlign == align && curUnitSize == unitSize && curUsed+bw <= unitSize*8) {
				off = alignUp(off, align)
				curUnitOff = off
				off += unitSize
				curUnitSize = unitSize
				curAlign = align
				curUsed = 0
			}
			out = append(out, fieldLayout{
				Name: f.Name, Type: f.Type, Offset: curUnitOff,
				BitOffset: curUsed, BitWidth: bw, StorageSize: unitSize, Line: f.Line,
			})
			curUsed += bw
			if align > maxAlign {
				maxAlign = align
			}
			continue
		}
		curUnitOff = -1
		curUsed = 0
		curUnitSize = 0
		curAlign = 0
		off = alignUp(off, fl.Align)
		out = append(out, fieldLayout{Name: f.Name, Type: f.Type, Offset: off, Line: f.Line})
		off += fl.Size
		if fl.Align > maxAlign {
			maxAlign = fl.Align
		}
	}
	return out, Layout{Size: alignUp(off, maxAlign), Align: maxAlign}, nil
}

// typeFieldInfo searches a struct/union, descending into anonymous
// struct/union members, and returns bit-field metadata when present.
func typeFieldInfo(t Type, name string) (fieldLayout, bool) {
	if name == "" || (t.Kind != TypeStruct && t.Kind != TypeUnion) {
		return fieldLayout{}, false
	}
	fields, _, err := structFieldLayouts(t)
	if err != nil {
		return fieldLayout{}, false
	}
	for _, f := range fields {
		if f.Name == name {
			return f, true
		}
	}
	for _, f := range fields {
		if f.Name == "" && (f.Type.Kind == TypeStruct || f.Type.Kind == TypeUnion) {
			if sub, ok := typeFieldInfo(f.Type, name); ok {
				sub.Offset += f.Offset
				return sub, true
			}
		}
	}
	return fieldLayout{}, false
}

// typeField returns the byte offset and type of a struct/union member.
func typeField(t Type, name string) (int, Type, bool) {
	f, ok := typeFieldInfo(t, name)
	if !ok {
		return 0, Type{}, false
	}
	return f.Offset, f.Type, true
}

func typeElemOr(t Type) Type {
	if t.Elem != nil {
		return *t.Elem
	}
	return Type{Kind: TypeInt}
}

func (t Type) String() string {
	switch t.Kind {
	case TypeVoid:
		return "void"
	case TypeBool:
		return "_Bool"
	case TypeChar:
		if t.Unsigned {
			return "unsigned char"
		}
		return "char"
	case TypeShort:
		if t.Unsigned {
			return "unsigned short"
		}
		return "short"
	case TypeInt:
		if t.Unsigned {
			return "unsigned int"
		}
		return "int"
	case TypeLong:
		if t.Unsigned {
			return "unsigned long"
		}
		return "long"
	case TypeLongLong:
		if t.Unsigned {
			return "unsigned long long"
		}
		return "long long"
	case TypeEnum:
		return "enum"
	case TypeFloat:
		return "float"
	case TypeDouble:
		return "double"
	case TypeLongDouble:
		return "long double"
	case TypePtr:
		return t.StringElem() + "*"
	case TypeArray:
		return fmt.Sprintf("%s[%v]", t.StringElem(), t.Dims)
	case TypeStruct:
		return "struct " + t.Tag
	case TypeUnion:
		return "union " + t.Tag
	case TypeFunc:
		return "function"
	}
	return "?"
}

func (t Type) StringElem() string {
	if t.Elem != nil {
		return t.Elem.String()
	}
	return "?"
}
