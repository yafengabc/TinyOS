package compiler

// Constant evaluation rules shared by the frontend and IR optimizer. All
// arithmetic is on 32-bit bit patterns; shifts mask the count with 31 (matching
// both RV32 hardware and RIR8), and division/modulo by zero evaluate to 0 in
// the generated code paths (C leaves it undefined; tests avoid it).
func u32(x int32) uint32 { return uint32(x) }
func i32(x uint32) int32 { return int32(x) }

func foldBinIR(op OpKind, x, y int32, unsigned bool) (int32, bool) {
	switch op {
	case OpAdd:
		return i32(u32(x) + u32(y)), true
	case OpSub:
		return i32(u32(x) - u32(y)), true
	case OpMul:
		return i32(u32(x) * u32(y)), true
	case OpDiv:
		if unsigned {
			if u32(y) == 0 {
				return 0, true
			}
			return i32(u32(x) / u32(y)), true
		}
		if y == 0 {
			return 0, true
		}
		if x == -2147483648 && y == -1 {
			return x, true
		}
		return x / y, true
	case OpMod:
		if unsigned {
			if u32(y) == 0 {
				return 0, true
			}
			return i32(u32(x) % u32(y)), true
		}
		if y == 0 {
			return 0, true
		}
		if x == -2147483648 && y == -1 {
			return 0, true
		}
		return x % y, true
	case OpAnd:
		return x & y, true
	case OpOr:
		return x | y, true
	case OpXor:
		return x ^ y, true
	case OpShl:
		return i32(u32(x) << (u32(y) & 31)), true
	case OpShr:
		return i32(u32(x) >> (u32(y) & 31)), true
	case OpAshr:
		return x >> (u32(y) & 31), true
	}
	return 0, false
}

func foldCmpIR(cond CmpCond, x, y int32, unsigned bool) bool {
	if unsigned {
		a, b := u32(x), u32(y)
		switch cond {
		case CmpEq:
			return a == b
		case CmpNe:
			return a != b
		case CmpLt:
			return a < b
		case CmpLe:
			return a <= b
		case CmpGt:
			return a > b
		case CmpGe:
			return a >= b
		}
	}
	switch cond {
	case CmpEq:
		return x == y
	case CmpNe:
		return x != y
	case CmpLt:
		return x < y
	case CmpLe:
		return x <= y
	case CmpGt:
		return x > y
	case CmpGe:
		return x >= y
	}
	return false
}

func signedDivPowerOfTwo(op OpKind, y int32) (shift int, ok bool) {
	if y > 0 && (y&(y-1)) == 0 && (op == OpDiv || op == OpMod) {
		s := 0
		for v := y; v > 1; v >>= 1 {
			s++
		}
		return s, true
	}
	return 0, false
}
