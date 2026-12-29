package compiler

import "math"

// Native ids shared with tinyos-script's rir8.h. rv32c treats the same names
// as compiler builtins so it is a superset of csc's script language.
const (
	NAT_GPIO_COUNT  = 0
	NAT_GPIO_MODE   = 1
	NAT_GPIO_WRITE  = 2
	NAT_GPIO_READ   = 3
	NAT_ADC_COUNT   = 4
	NAT_ADC_READ    = 5
	NAT_PWM_COUNT   = 6
	NAT_PWM_SET     = 7
	NAT_PWM_OFF     = 8
	NAT_SLEEP       = 9
	NAT_UPTIME      = 10
	NAT_RUN         = 11
	NAT_OPEN        = 12
	NAT_CREATE      = 13
	NAT_READ        = 14
	NAT_WRITE       = 15
	NAT_CLOSE       = 16
	NAT_UNLINK      = 17
	NAT_CAPTURE     = 18
	NAT_READDIR     = 19
	NAT_ISDIR       = 20
	NAT_YIELD       = 21
	NAT_READY       = 22
	NAT_ARGC        = 23
	NAT_ARGV        = 24
)

type nativeDesc struct {
	id      int
	name    string
	nargs   int
	hasret  bool
	strargs uint // bit i: argument i is a string
}

var cscNativeTable = []nativeDesc{
	{NAT_GPIO_COUNT, "gpio_count", 0, true, 0},
	{NAT_GPIO_MODE, "gpio_mode", 2, false, 0},
	{NAT_GPIO_WRITE, "gpio_write", 2, false, 0},
	{NAT_GPIO_READ, "gpio_read", 1, true, 0},
	{NAT_ADC_COUNT, "adc_count", 0, true, 0},
	{NAT_ADC_READ, "adc_read", 1, true, 0},
	{NAT_PWM_COUNT, "pwm_count", 0, true, 0},
	{NAT_PWM_SET, "pwm_set", 3, false, 0},
	{NAT_PWM_OFF, "pwm_off", 1, false, 0},
	{NAT_SLEEP, "sleep", 1, false, 0},
	{NAT_UPTIME, "uptime", 0, true, 0},
	{NAT_RUN, "run", 1, true, 1},
	{NAT_OPEN, "open", 1, true, 1},
	{NAT_CREATE, "create", 1, true, 1},
	{NAT_READ, "read", 3, true, 2},
	{NAT_WRITE, "write", 3, true, 2},
	{NAT_CLOSE, "close", 1, true, 0},
	{NAT_UNLINK, "unlink", 1, true, 1},
	{NAT_CAPTURE, "capture", 3, true, 3},
	{NAT_READDIR, "readdir", 3, true, 2},
	{NAT_ISDIR, "isdir", 1, true, 1},
	{NAT_YIELD, "yield", 0, true, 0},
	{NAT_READY, "ready", 1, true, 0},
	{NAT_ARGC, "argc", 0, true, 0},
	{NAT_ARGV, "argv", 1, true, 0},
}

var cscNativeByName = func() map[string]nativeDesc {
	m := map[string]nativeDesc{}
	for _, d := range cscNativeTable {
		m[d.name] = d
	}
	return m
}()

var cscNativeByID = func() map[int]nativeDesc {
	m := map[int]nativeDesc{}
	for _, d := range cscNativeTable {
		m[d.id] = d
	}
	return m
}()

var cscStringCalls = map[string]bool{
	"strlen": true, "strcmp": true, "strlcpy": true, "strlcat": true, "atoi": true,
}

var cscPrintCalls = map[string]bool{
	"print": true, "printf": true, "puts": true,
}

func isCSCBuiltinName(name string) bool {
	if cscPrintCalls[name] || cscStringCalls[name] {
		return true
	}
	_, ok := cscNativeByName[name]
	return ok
}

// ---- Q16.16 helpers matching csc/rvm bit for bit ----

func fixedFromFloat64(v float64) int32 {
	return int32(math.Round(v * 65536.0))
}

func fixMul(a, b int32) int32 {
	ua := uint32(a)
	if a < 0 {
		ua = uint32(-int64(a))
	}
	ub := uint32(b)
	if b < 0 {
		ub = uint32(-int64(b))
	}
	a0, a1 := ua&0xFFFF, ua>>16
	b0, b1 := ub&0xFFFF, ub>>16
	p0 := a0 * b0
	p1 := a0 * b1
	p2 := a1 * b0
	p3 := a1 * b1
	mid := (p0 >> 16) + (p1 & 0xFFFF) + (p2 & 0xFFFF)
	hi := p3 + (p1 >> 16) + (p2 >> 16) + (mid >> 16)
	r := (hi << 16) | (mid & 0xFFFF)
	neg := (a < 0) != (b < 0)
	if neg {
		return int32(uint32(0) - r)
	}
	return int32(r)
}

// constEvalFixedExpr evaluates a constant expression using csc's Q16.16
// semantics. isFloat reports whether the result itself is a fixed value;
// integer operands are converted with <<16 when mixed with a float.
func constEvalFixedExpr(enums map[string]int32, typeOf func(Expr) (Type, bool), e Expr) (int32, bool, bool) {
	toFixed := func(v int32) int32 { return int32(uint32(v) << 16) }
	switch x := e.(type) {
	case *FloatLit:
		return fixedFromFloat64(x.Val), true, true
	case *IntLit:
		return x.Val, false, true
	case *CharLit:
		return x.Val, false, true
	case *Ident:
		if v, ok := enums[x.Name]; ok {
			return v, false, true
		}
		return 0, false, false
	case *CastExpr:
		if typeIsFloat(x.Type) {
			if v, isf, ok := constEvalFixedExpr(enums, typeOf, x.X); ok {
				if !isf {
					v = toFixed(v)
				}
				return v, true, true
			}
			return 0, false, false
		}
		v, isf, ok := constEvalFixedExpr(enums, typeOf, x.X)
		if !ok {
			return 0, false, false
		}
		if isf {
			v = v >> 16
		}
		if x.Type.Kind == TypeBool {
			if v != 0 {
				v = 1
			}
		} else {
			v = int32(constIntCast(uint32(v), x.Type))
		}
		return v, false, true
	case *CompoundLit:
		if typeIsAggregate(x.Type) {
			return 0, false, false
		}
		return constEvalFixedExpr(enums, typeOf, x.Init)
	case *SizeofExpr, *AlignofExpr:
		if v, _, ok := constEvalIntTyped(enums, typeOf, e); ok {
			return int32(v), false, true
		}
		return 0, false, false
	case *UnaryExpr:
		v, isf, ok := constEvalFixedExpr(enums, typeOf, x.X)
		if !ok {
			return 0, false, false
		}
		switch x.Op {
		case TPlus:
			return v, isf, true
		case TMinus:
			return -v, isf, true
		case TTilde:
			if isf {
				return 0, false, false
			}
			return ^v, false, true
		case TBang:
			if v == 0 {
				return 1, false, true
			}
			return 0, false, true
		}
	case *BinaryExpr:
		if !constExprHasFloat(x) {
			if v, _, ok := constEvalIntTyped(enums, typeOf, x); ok {
				return int32(v), false, true
			}
		}
		if x.Op == TComma {
			if _, _, ok := constEvalFixedExpr(enums, typeOf, x.X); !ok {
				return 0, false, false
			}
			return constEvalFixedExpr(enums, typeOf, x.Y)
		}
		a, fa, oka := constEvalFixedExpr(enums, typeOf, x.X)
		b, fb, okb := constEvalFixedExpr(enums, typeOf, x.Y)
		if !oka || !okb {
			return 0, false, false
		}
		switch x.Op {
		case TAndAnd:
			if a != 0 && b != 0 {
				return 1, false, true
			}
			return 0, false, true
		case TOrOr:
			if a != 0 || b != 0 {
				return 1, false, true
			}
			return 0, false, true
		}
		if fa || fb {
			if !fa {
				a = toFixed(a)
			}
			if !fb {
				b = toFixed(b)
			}
			switch x.Op {
			case TPlus:
				return a + b, true, true
			case TMinus:
				return a - b, true, true
			case TStar:
				return fixMul(a, b), true, true
			case TSlash:
				return fixDiv(a, b), true, true
			case TEq:
				if a == b {
					return 1, false, true
				}
				return 0, false, true
			case TNe:
				if a != b {
					return 1, false, true
				}
				return 0, false, true
			case TLt:
				if a < b {
					return 1, false, true
				}
				return 0, false, true
			case TLe:
				if a <= b {
					return 1, false, true
				}
				return 0, false, true
			case TGt:
				if a > b {
					return 1, false, true
				}
				return 0, false, true
			case TGe:
				if a >= b {
					return 1, false, true
				}
				return 0, false, true
			}
			return 0, false, false
		}
		if v, _, ok := constEvalIntTyped(enums, typeOf, x); ok {
			return int32(v), false, true
		}
	case *CondExpr:
		c, _, ok := constEvalFixedExpr(enums, typeOf, x.Cond)
		if !ok {
			return 0, false, false
		}
		if c != 0 {
			return constEvalFixedExpr(enums, typeOf, x.Then)
		}
		return constEvalFixedExpr(enums, typeOf, x.Else)
	}
	return 0, false, false
}

func fixDiv(a, b int32) int32 {
	if b == 0 {
		if a < 0 {
			return int32(-0x80000000)
		}
		return 0x7fffffff
	}
	neg := (a < 0) != (b < 0)
	ua := uint32(a)
	if a < 0 {
		ua = uint32(-int64(a))
	}
	ub := uint32(b)
	if b < 0 {
		ub = uint32(-int64(b))
	}
	q := ua / ub
	r := ua % ub
	if q > 0x7fff {
		if neg {
			return int32(-0x80000000)
		}
		return 0x7fffffff
	}
	var frac uint32
	for i := 0; i < 16; i++ {
		carry := r >> 31
		r <<= 1
		if carry != 0 || r >= ub {
			r -= ub
			frac |= 1 << uint(15-i)
		}
	}
	q = (q << 16) | frac
	if neg {
		return int32(uint32(0) - q)
	}
	return int32(q)
}
