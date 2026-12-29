package compiler

import (
	"fmt"
	"strconv"
)

type TokKind int

const (
	TEOF TokKind = iota
	TIdent
	TInt
	TChar
	TString
	TFloat

	// keywords
	KInt
	TUnsigned // also used as keyword token
	KSigned
	KVoid
	KIf
	KElse
	KWhile
	KDo
	KFor
	KReturn
	KBreak
	KContinue
	KConst
	KStatic
	KTypedef
	KStruct
	KUnion
	KEnum
	KChar
	KShort
	KLong
	KExtern
	KVolatile
	KInline
	KSizeof
	KSwitch
	KCase
	KDefault
	KGoTo
	KStaticAssert
	KBool
	KRestrict
	KNoreturn
	KAlignof
	KAuto
	KRegister
	KFloat
	KDouble
	KString

	// punctuation / operators
	TLParen
	TRParen
	TLBrace
	TRBrace
	TLBrack
	TRBrack
	TSemi
	TComma
	TAssign // =
	TPlus
	TMinus
	TStar
	TSlash
	TPercent
	TInc
	TDec
	TPlusAssign
	TMinusAssign
	TStarAssign
	TSlashAssign
	TPercentAssign
	TAndAssign
	TOrAssign
	TXorAssign
	TShlAssign
	TShrAssign
	TAmp
	TPipe
	TCaret
	TTilde
	TBang
	TShl
	TShr
	TAndAnd
	TOrOr
	TEq
	TNe
	TLt
	TLe
	TGt
	TGe
	TQuestion
	TColon
	TDot
	TArrow
	TEllipsis
)

var keywords = map[string]TokKind{
	"int":            KInt,
	"unsigned":       TUnsigned,
	"signed":         KSigned,
	"void":           KVoid,
	"if":             KIf,
	"else":           KElse,
	"while":          KWhile,
	"do":             KDo,
	"for":            KFor,
	"return":         KReturn,
	"break":          KBreak,
	"continue":       KContinue,
	"const":          KConst,
	"static":         KStatic,
	"typedef":        KTypedef,
	"struct":         KStruct,
	"union":          KUnion,
	"enum":           KEnum,
	"char":           KChar,
	"short":          KShort,
	"long":           KLong,
	"extern":         KExtern,
	"volatile":       KVolatile,
	"inline":         KInline,
	"sizeof":         KSizeof,
	"switch":         KSwitch,
	"case":           KCase,
	"default":        KDefault,
	"goto":           KGoTo,
	"_Static_assert": KStaticAssert,
	"_Bool":          KBool,
	"restrict":       KRestrict,
	"_Noreturn":      KNoreturn,
	"_Alignof":       KAlignof,
	"alignof":        KAlignof,
	"auto":           KAuto,
	"register":       KRegister,
	"float":          KFloat,
	"double":         KDouble,
	"string":         KString,
}

type Token struct {
	Kind      TokKind
	Lit       string
	Str       string // decoded string literal contents
	IVal      int32
	UIval     uint32
	U64       uint64
	Wide      bool
	Unsigned  bool
	FVal      float64
	FloatKind byte // 0 = double, 'f' = float, 'l' = long double
	Line      int
}

type Lexer struct {
	src  string
	pos  int
	line int
}

func newLexer(src string) *Lexer {
	return &Lexer{src: src, line: 1}
}

func (l *Lexer) errf(line int, format string, args ...any) {
	panic(&CompileError{Line: line, Msg: fmt.Sprintf(format, args...)})
}

func (l *Lexer) peek() byte {
	if l.pos >= len(l.src) {
		return 0
	}
	return l.src[l.pos]
}

func (l *Lexer) peek2() byte {
	if l.pos+1 >= len(l.src) {
		return 0
	}
	return l.src[l.pos+1]
}

func (l *Lexer) advance() byte {
	c := l.src[l.pos]
	l.pos++
	if c == '\n' {
		l.line++
	}
	return c
}

func (l *Lexer) skipSpaceAndComments() {
	if l.pos == 0 && len(l.src) >= 3 && l.src[0] == 0xEF && l.src[1] == 0xBB && l.src[2] == 0xBF {
		l.pos = 3
	}
	for l.pos < len(l.src) {
		c := l.peek()
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\f' || c == '\v' {
			l.advance()
			continue
		}
		if c == '/' && l.peek2() == '/' {
			for l.pos < len(l.src) && l.peek() != '\n' {
				l.advance()
			}
			continue
		}
		if c == '/' && l.peek2() == '*' {
			startLine := l.line
			l.advance()
			l.advance()
			closed := false
			for l.pos < len(l.src) {
				if l.peek() == '*' && l.peek2() == '/' {
					l.advance()
					l.advance()
					closed = true
					break
				}
				l.advance()
			}
			if !closed {
				l.errf(startLine, "unterminated block comment")
			}
			continue
		}
		if c == '#' {
			// No preprocessor in this validation compiler. Accept a leading
			// preprocessor line as a no-op so simple test headers can be ignored.
			for l.pos < len(l.src) && l.peek() != '\n' {
				l.advance()
			}
			continue
		}
		break
	}
}

func isIdentStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isIdentPart(c byte) bool {
	return isIdentStart(c) || (c >= '0' && c <= '9')
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// next returns the next token. It panics with *CompileError on malformed input.
func (l *Lexer) next() Token {
	l.skipSpaceAndComments()
	if l.pos >= len(l.src) {
		return Token{Kind: TEOF, Line: l.line}
	}
	line := l.line
	c := l.peek()
	if isIdentStart(c) {
		start := l.pos
		for l.pos < len(l.src) && isIdentPart(l.peek()) {
			l.advance()
		}
		lit := l.src[start:l.pos]
		if kw, ok := keywords[lit]; ok {
			return Token{Kind: kw, Lit: lit, Line: line}
		}
		return Token{Kind: TIdent, Lit: lit, Line: line}
	}
	if c == '"' || c == '\'' {
		quote := c
		l.advance()
		var buf []byte
		for {
			if l.pos >= len(l.src) {
				l.errf(line, "unterminated literal")
			}
			ch := l.advance()
			if ch == quote {
				break
			}
			if ch == '\\' {
				if l.pos >= len(l.src) {
					l.errf(line, "unterminated escape")
				}
				esc := l.advance()
				// C octal escapes: 1-3 octal digits.
				if esc >= '0' && esc <= '7' {
					v := int(esc - '0')
					for n := 1; n < 3 && l.pos < len(l.src); n++ {
						h := l.peek()
						if h < '0' || h > '7' {
							break
						}
						l.advance()
						v = v*8 + int(h-'0')
					}
					buf = append(buf, byte(v))
					continue
				}
				switch esc {
				case 'n':
					buf = append(buf, '\n')
				case 'r':
					buf = append(buf, '\r')
				case 't':
					buf = append(buf, '\t')
				case 'a':
					buf = append(buf, '\a')
				case 'b':
					buf = append(buf, '\b')
				case 'f':
					buf = append(buf, '\f')
				case 'v':
					buf = append(buf, '\v')
				case 'e':
					buf = append(buf, 27) // GNU extension
				case '\\', '\'', '"', '?':
					buf = append(buf, esc)
				case 'x':
					v := 0
					n := 0
					for l.pos < len(l.src) {
						h := l.peek()
						var d int
						switch {
						case h >= '0' && h <= '9':
							d = int(h - '0')
						case h >= 'a' && h <= 'f':
							d = int(h-'a') + 10
						case h >= 'A' && h <= 'F':
							d = int(h-'A') + 10
						default:
							goto doneHex
						}
						l.advance()
						v = v*16 + d
						n++
					}
				doneHex:
					if n == 0 {
						l.errf(line, "bad \\x escape")
					}
					buf = append(buf, byte(v))
				default:
					l.errf(line, "unsupported escape \\%c", esc)
				}
				continue
			}
			if ch == '\n' {
				l.errf(line, "newline in literal")
			}
			buf = append(buf, ch)
		}
		if quote == '\'' {
			if len(buf) != 1 {
				l.errf(line, "character literal must be a single byte")
			}
			return Token{Kind: TChar, Lit: string(buf), IVal: int32(int8(buf[0])), UIval: uint32(buf[0]), Line: line}
		}
		return Token{Kind: TString, Lit: string(buf), Str: string(buf), Line: line}
	}
	if isDigit(c) || (c == '.' && isDigit(l.peek2())) {
		start := l.pos
		// Floating constants: digits '.' digits? exponent? suffix, or
		// '.' digits exponent? suffix. Hex floats are C99 and not handled.
		if c == '.' {
			l.advance()
			for isDigit(l.peek()) {
				l.advance()
			}
			if l.peek() == 'e' || l.peek() == 'E' {
				l.advance()
				if l.peek() == '+' || l.peek() == '-' {
					l.advance()
				}
				if !isDigit(l.peek()) {
					l.errf(line, "exponent has no digits")
				}
				for isDigit(l.peek()) {
					l.advance()
				}
			}
			fk := byte(0)
			if l.peek() == 'f' || l.peek() == 'F' {
				fk = 'f'
				l.advance()
			} else if l.peek() == 'l' || l.peek() == 'L' {
				fk = 'l'
				l.advance()
			}
			if isIdentPart(l.peek()) {
				l.errf(line, "invalid floating literal suffix")
			}
			lit := l.src[start:l.pos]
			num := lit
			if fk != 0 {
				num = lit[:len(lit)-1]
			}
			v, err := strconv.ParseFloat(num, 64)
			if err != nil {
				l.errf(line, "invalid floating literal: %s", lit)
			}
			return Token{Kind: TFloat, Lit: lit, FVal: v, FloatKind: fk, Line: line}
		}
		isHex := c == '0' && (l.peek2() == 'x' || l.peek2() == 'X')
		if isHex {
			for isIdentPart(l.peek()) {
				l.advance()
			}
		} else {
			for isDigit(l.peek()) {
				l.advance()
			}
			hasDot := false
			hasExp := false
			if l.peek() == '.' {
				hasDot = true
				l.advance()
				for isDigit(l.peek()) {
					l.advance()
				}
			}
			if l.peek() == 'e' || l.peek() == 'E' {
				hasExp = true
				l.advance()
				if l.peek() == '+' || l.peek() == '-' {
					l.advance()
				}
				if !isDigit(l.peek()) {
					l.errf(line, "exponent has no digits")
				}
				for isDigit(l.peek()) {
					l.advance()
				}
			}
			if hasDot || hasExp {
				fk := byte(0)
				if l.peek() == 'f' || l.peek() == 'F' {
					fk = 'f'
					l.advance()
				} else if l.peek() == 'l' || l.peek() == 'L' {
					fk = 'l'
					l.advance()
				}
				if isIdentPart(l.peek()) {
					l.errf(line, "invalid floating literal suffix")
				}
				lit := l.src[start:l.pos]
				num := lit
				if fk != 0 {
					num = lit[:len(lit)-1]
				}
				v, err := strconv.ParseFloat(num, 64)
				if err != nil {
					l.errf(line, "invalid floating literal: %s", lit)
				}
				return Token{Kind: TFloat, Lit: lit, FVal: v, FloatKind: fk, Line: line}
			}
			for isIdentPart(l.peek()) {
				l.advance()
			}
		}
		lit := l.src[start:l.pos]
		unsigned := false
		body := lit
		for len(body) > 0 {
			last := body[len(body)-1]
			if last == 'u' || last == 'U' {
				unsigned = true
				body = body[:len(body)-1]
				continue
			}
			if last == 'l' || last == 'L' {
				// long is 32-bit in the ilp32 target; accept and strip.
				body = body[:len(body)-1]
				continue
			}
			break
		}
		u, err := strconv.ParseUint(body, 0, 64)
		if err != nil {
			l.errf(line, "invalid integer literal: %s", lit)
		}
		wide := u > 0xffffffff
		if isHex && u > 0x7fffffff {
			unsigned = true
		}
		return Token{Kind: TInt, Lit: lit, IVal: int32(uint32(u)), UIval: uint32(u), U64: u, Wide: wide, Unsigned: unsigned, Line: line}
	}
	// two/three character operators first
	rest := l.src[l.pos:]
	two := ""
	if len(rest) >= 2 {
		two = rest[:2]
	}
	three := ""
	if len(rest) >= 3 {
		three = rest[:3]
	}
	switch three {
	case "<<=":
		l.pos += 3
		return Token{Kind: TShlAssign, Lit: three, Line: line}
	case ">>=":
		l.pos += 3
		return Token{Kind: TShrAssign, Lit: three, Line: line}
	case "...":
		l.pos += 3
		return Token{Kind: TEllipsis, Lit: three, Line: line}
	}
	switch two {
	case "++":
		l.pos += 2
		return Token{Kind: TInc, Lit: two, Line: line}
	case "--":
		l.pos += 2
		return Token{Kind: TDec, Lit: two, Line: line}
	case "+=":
		l.pos += 2
		return Token{Kind: TPlusAssign, Lit: two, Line: line}
	case "-=":
		l.pos += 2
		return Token{Kind: TMinusAssign, Lit: two, Line: line}
	case "*=":
		l.pos += 2
		return Token{Kind: TStarAssign, Lit: two, Line: line}
	case "/=":
		l.pos += 2
		return Token{Kind: TSlashAssign, Lit: two, Line: line}
	case "%=":
		l.pos += 2
		return Token{Kind: TPercentAssign, Lit: two, Line: line}
	case "&=":
		l.pos += 2
		return Token{Kind: TAndAssign, Lit: two, Line: line}
	case "|=":
		l.pos += 2
		return Token{Kind: TOrAssign, Lit: two, Line: line}
	case "^=":
		l.pos += 2
		return Token{Kind: TXorAssign, Lit: two, Line: line}
	case "==":
		l.pos += 2
		return Token{Kind: TEq, Lit: two, Line: line}
	case "!=":
		l.pos += 2
		return Token{Kind: TNe, Lit: two, Line: line}
	case "<=":
		l.pos += 2
		return Token{Kind: TLe, Lit: two, Line: line}
	case ">=":
		l.pos += 2
		return Token{Kind: TGe, Lit: two, Line: line}
	case "<<":
		l.pos += 2
		return Token{Kind: TShl, Lit: two, Line: line}
	case ">>":
		l.pos += 2
		return Token{Kind: TShr, Lit: two, Line: line}
	case "&&":
		l.pos += 2
		return Token{Kind: TAndAnd, Lit: two, Line: line}
	case "||":
		l.pos += 2
		return Token{Kind: TOrOr, Lit: two, Line: line}
	case "->":
		l.pos += 2
		return Token{Kind: TArrow, Lit: two, Line: line}
	}
	l.pos++
	tok := Token{Lit: string(c), Line: line}
	switch c {
	case '(':
		tok.Kind = TLParen
	case ')':
		tok.Kind = TRParen
	case '{':
		tok.Kind = TLBrace
	case '}':
		tok.Kind = TRBrace
	case '[':
		tok.Kind = TLBrack
	case ']':
		tok.Kind = TRBrack
	case ';':
		tok.Kind = TSemi
	case ',':
		tok.Kind = TComma
	case '=':
		tok.Kind = TAssign
	case '+':
		tok.Kind = TPlus
	case '-':
		tok.Kind = TMinus
	case '*':
		tok.Kind = TStar
	case '/':
		tok.Kind = TSlash
	case '%':
		tok.Kind = TPercent
	case '&':
		tok.Kind = TAmp
	case '|':
		tok.Kind = TPipe
	case '^':
		tok.Kind = TCaret
	case '~':
		tok.Kind = TTilde
	case '!':
		tok.Kind = TBang
	case '<':
		tok.Kind = TLt
	case '>':
		tok.Kind = TGt
	case '?':
		tok.Kind = TQuestion
	case ':':
		tok.Kind = TColon
	case '.':
		tok.Kind = TDot
	default:
		l.errf(line, "unexpected character %q", c)
	}
	return tok
}

// lexAll tokenizes the whole source for the parser.
func lexAll(src string) []Token {
	l := newLexer(src)
	var toks []Token
	for {
		t := l.next()
		toks = append(toks, t)
		if t.Kind == TEOF {
			break
		}
	}
	return toks
}
