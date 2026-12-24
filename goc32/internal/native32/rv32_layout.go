package native32

import "strings"

// Conditional branch mnemonics emitted by the RV32 backend and their
// inverses.  Pseudo-branches (beqz/bnez) count too because the emitter and
// rv32FuseSetcc produce them.
var rv32BranchInv = map[string]string{
	"beq": "bne", "bne": "beq",
	"blt": "bge", "bge": "blt",
	"bltu": "bgeu", "bgeu": "bltu",
	"beqz": "bnez", "bnez": "beqz",
}

// rv32SplitCondBranch splits "blt a0, a1, .L1" into the mnemonic, the
// operand text before the target ("a0, a1"), and the target label.
func rv32SplitCondBranch(body string) (mn, args, target string, ok bool) {
	sp := strings.IndexByte(body, ' ')
	if sp <= 0 {
		return "", "", "", false
	}
	mn = body[:sp]
	if _, known := rv32BranchInv[mn]; !known {
		return "", "", "", false
	}
	rest := strings.TrimSpace(body[sp+1:])
	comma := strings.LastIndexByte(rest, ',')
	if comma <= 0 {
		return "", "", "", false
	}
	args = strings.TrimSpace(rest[:comma])
	target = strings.TrimSpace(rest[comma+1:])
	if args == "" || target == "" || strings.ContainsAny(target, " \t") {
		return "", "", "", false
	}
	return mn, args, target, true
}

func rv32BlockEndsFlow(mn string) bool {
	if mn == "j" || mn == "ret" || mn == "jr" || mn == "jal" || mn == "jalr" ||
		mn == "call" || mn == "tail" {
		return true
	}
	_, cond := rv32BranchInv[mn]
	return cond
}

// rv32BranchTargets counts direct branch/jump references to label.
func rv32BranchTargets(lines []string, label string) int {
	n := 0
	for _, line := range lines {
		body, _, ok := rv32Body(line)
		if !ok {
			continue
		}
		if strings.HasPrefix(body, "j ") {
			if strings.TrimSpace(strings.TrimPrefix(body, "j ")) == label {
				n++
			}
			continue
		}
		if _, _, t, ok := rv32SplitCondBranch(body); ok && t == label {
			n++
		}
	}
	return n
}

// rv32RotateLoops is the RV32 equivalent of armRotateLoops.  After
// rv32InvertBranches the typical loop header is
//
//	L1:
//	  <condition setup>
//	  b<!cc> ... exit      (falls through into L2)
//	L2:
//	  <body>
//	  j L1
//	Lexit:
//
// Rotating clones the condition at the back edge so the hot path only runs
// one conditional branch per iteration and falls through on the latch.  The
// original header remains as an entry guard.  Only small straight-line header
// conditions are handled; anything unusual is left alone.
func rv32RotateLoops(lines []string) []string {
	for pass := 0; pass < 32; pass++ {
		changed := false
		for i := 0; i < len(lines) && !changed; i++ {
			body, _, ok := rv32Body(lines[i])
			if !ok || !strings.HasPrefix(body, "j ") {
				continue
			}
			H := strings.TrimSpace(strings.TrimPrefix(body, "j "))
			if H == "" {
				continue
			}
			hPos := -1
			count := 0
			for j, l := range lines {
				if name, ok := armIsLabelName(l); ok && name == H {
					hPos, count = j, count+1
				}
			}
			if count != 1 || rv32BranchTargets(lines, H) != 1 {
				continue
			}
			// Find the latch label directly above the back edge.
			ls := i
			for ls > 0 {
				if _, ok := armIsLabelName(lines[ls-1]); ok {
					break
				}
				ls--
			}
			if ls == 0 {
				continue
			}
			latchLabel, ok := armIsLabelName(lines[ls-1])
			if !ok || latchLabel == H || hPos > ls {
				continue
			}
			// Small loops only: keeps the cloned conditional branch within
			// RISC-V's +-4 KiB branch range.
			if ls-hPos > 300 {
				continue
			}
			hEnd := len(lines)
			for j := hPos + 1; j < len(lines); j++ {
				if _, ok := armIsLabelName(lines[j]); ok {
					hEnd = j
					break
				}
			}
			if hEnd == len(lines) {
				continue
			}
			var condBody []string
			good := true
			for j := hPos + 1; j < hEnd; j++ {
				line := lines[j]
				if strings.TrimSpace(line) == "" {
					continue
				}
				ib, _, ok := rv32Body(line)
				if !ok {
					good = false
					break
				}
				condBody = append(condBody, ib)
			}
			if !good || len(condBody) < 1 {
				continue
			}
			lastBody := condBody[len(condBody)-1]
			condBody = condBody[:len(condBody)-1]
			cc, cargs, T, ok := rv32SplitCondBranch(lastBody)
			if !ok {
				continue
			}
			for _, ib := range condBody {
				mn := strings.Fields(ib)[0]
				if rv32BlockEndsFlow(mn) || mn == "bl" || mn == "blx" {
					good = false
					break
				}
			}
			if !good {
				continue
			}
			F, ok := armIsLabelName(lines[hEnd])
			if !ok {
				continue
			}
			// Require fallthrough entry into the header.
			prev := hPos - 1
			for prev >= 0 && strings.TrimSpace(lines[prev]) == "" {
				prev--
			}
			if prev >= 0 {
				if _, isLab := armIsLabelName(lines[prev]); isLab {
					continue
				}
				if pb, _, ok := rv32Body(lines[prev]); ok {
					if mn := strings.Fields(pb)[0]; rv32BlockEndsFlow(mn) || mn == "bl" || mn == "blx" {
						continue
					}
				}
			}
			// Label that follows the latch in layout order.
			next := ""
			for j := i + 1; j < len(lines); j++ {
				if strings.TrimSpace(lines[j]) == "" {
					continue
				}
				if name, ok := armIsLabelName(lines[j]); ok {
					next = name
				}
				break
			}
			inv := rv32BranchInv[cc]
			out := make([]string, 0, len(lines)+len(condBody)+2)
			out = append(out, lines[:i]...)
			for _, ib := range condBody {
				out = append(out, "\t"+ib)
			}
			switch next {
			case T:
				out = append(out, "\t"+inv+" "+cargs+", "+F)
			case F:
				out = append(out, "\t"+cc+" "+cargs+", "+T)
			default:
				out = append(out, "\t"+inv+" "+cargs+", "+F)
				out = append(out, "\tj "+T)
			}
			out = append(out, lines[i+1:]...)
			lines = out
			changed = true
		}
		if !changed {
			break
		}
	}
	return lines
}
