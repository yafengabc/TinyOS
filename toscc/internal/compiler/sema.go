package compiler

import "fmt"

// Semantic/layout pass for the full-C front end (rvm/csc/rcc bring-up).
// It computes ILP32 sizes/alignments for the richer type system and performs
// the basic declaration checks needed before lowering. Expression-level type
// checking and IR lowering for the full-C path are still separate steps.

type Layout struct {
	Size  int
	Align int
}

func alignUp(v, a int) int {
	if a <= 1 {
		return v
	}
	return (v + a - 1) &^ (a - 1)
}

func typeLayout(t Type) (Layout, error) {
	switch t.Kind {
	case TypeVoid:
		return Layout{Size: 1, Align: 1}, nil // GNU sizeof(void) convention
	case TypeBool, TypeChar:
		return Layout{1, 1}, nil
	case TypeShort:
		return Layout{2, 2}, nil
	case TypeInt, TypeLong, TypeEnum, TypeFloat:
		return Layout{4, 4}, nil
	case TypeDouble, TypeLongDouble:
		return Layout{8, 8}, nil
	case TypeLongLong:
		return Layout{8, 8}, nil
	case TypePtr:
		return Layout{4, 4}, nil
	case TypeArray:
		elem := Type{Kind: TypeInt}
		if t.Elem != nil {
			elem = *t.Elem
		}
		el, err := typeLayout(elem)
		if err != nil {
			return Layout{}, err
		}
		n := 1
		if len(t.Dims) > 0 {
			for _, d := range t.Dims {
				n *= d
			}
		} else {
			n = t.ArrayLen
		}
		return Layout{Size: el.Size * n, Align: el.Align}, nil
	case TypeStruct, TypeUnion:
		_, l, err := structFieldLayouts(t)
		return l, err
	case TypeFunc:
		return Layout{Size: 1, Align: 1}, nil
	}
	return Layout{}, fmt.Errorf("cannot size type kind %d", int(t.Kind))
}

type SemaStats struct {
	Functions int
	Globals   int
	GlobBytes int
	Externs   int
}

func analyzeProgram(prog *Program) (SemaStats, error) {
	var st SemaStats
	st.Functions = len(prog.Funcs)
	st.Globals = len(prog.Globals)
	for _, g := range prog.Globals {
		if g.IsExtern {
			st.Externs++
			continue
		}
		if g.Type.Kind == 0 && !g.Type.Unsigned && g.ArrayLen == 0 && len(g.Type.Dims) == 0 && g.Type.Kind != TypeInt && g.Type.Kind != TypeVoid {
			// zero Type should not escape the new parser
		}
		if g.Type.Kind == TypeFunc {
			return st, &CompileError{Line: g.Line, Msg: fmt.Sprintf("global %q has function type", g.Name)}
		}
		l, err := typeLayout(g.Type)
		if err != nil {
			return st, &CompileError{Line: g.Line, Msg: err.Error()}
		}
		sz := l.Size
		if g.ArrayLen > 0 && g.Type.Kind == TypeInt {
			sz = 4 * g.ArrayLen
		}
		st.GlobBytes += alignUp(sz, l.Align)
	}
	for _, f := range prog.Funcs {
		if f.Name == "main" && f.Body != nil {
			// rvm-style main(argc, argv) is valid; the subset backend keeps
			// its own main(void) restriction separately.
			if f.RetType.Kind != TypeInt && !f.RetVoid {
				return st, &CompileError{Line: f.Line, Msg: "invalid main return type"}
			}
		}
	}
	return st, nil
}
