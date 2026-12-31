package tinyos

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type tinyOSTarget struct {
	Name     string
	Board    string
	Arch     string // "rv32" or "arm"
	March    string
	Thumb1   bool
	UserRVC  string // "", "auto", "no"
	AppGrain int
}

var tinyOSTargetAliases = map[string]string{
	"esp32c3":          "esp32c3-generic",
	"esp32c6":          "esp32c6-generic",
	"rp2350rv":         "rp2350rv-generic",
	"rp2350rv-generic": "rp2350rv-generic",
	"rp2040":           "rpi-pico",
	"rp2350":           "rpi-pico2",
}

// readTinyOSINI parses the flat [section] key = value files in targets/ and
// board/.  Only the keys the driver needs are consulted.
func readTinyOSINI(path string) (map[string]map[string]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	out := map[string]map[string]string{}
	sec := ""
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			sec = strings.ToLower(strings.TrimSpace(line[1 : len(line)-1]))
			if out[sec] == nil {
				out[sec] = map[string]string{}
			}
			continue
		}
		if sec == "" {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		out[sec][strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
	}
	return out, nil
}

func buildConfigGrain(root, target string) int {
	paths := []string{
		filepath.Join(root, "build", "build-config-"+target+".txt"),
	}
	if target == "rv32" {
		paths = append(paths, filepath.Join(root, "build", "build-config.txt"))
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			f := strings.Fields(line)
			if len(f) >= 2 && f[0] == "check-grain" {
				if n, err := strconv.Atoi(f[1]); err == nil && n > 0 {
					return n
				}
			}
		}
	}
	return 0
}

func resolveTinyOSTarget(root, target string) (tinyOSTarget, error) {
	if target == "" {
		target = "rv32"
	}
	if canonical, ok := tinyOSTargetAliases[target]; ok {
		target = canonical
	}
	targetPath := filepath.Join(root, "targets", target+".conf")
	vals, err := readTinyOSINI(targetPath)
	if err != nil {
		return tinyOSTarget{}, fmt.Errorf("unknown TinyOS target %q: %w", target, err)
	}
	tsec := vals["target"]
	if tsec == nil {
		return tinyOSTarget{}, fmt.Errorf("targets/%s.conf: missing [target]", target)
	}
	t := tinyOSTarget{
		Name:  tsec["name"],
		Board: tsec["board"],
		Arch:  tsec["arch"],
		March: tsec["march"],
	}
	if t.Name == "" {
		t.Name = target
	}
	if t.Arch != "rv32" && t.Arch != "arm" {
		return tinyOSTarget{}, fmt.Errorf("TinyOS target %q has unsupported arch %q (toscc supports rv32 and arm)", t.Name, t.Arch)
	}
	if t.Arch == "arm" {
		t.Thumb1 = strings.EqualFold(tsec["rcc_arch"], "thumb1")
	} else if t.March == "" {
		t.March = "rv32imc"
	}
	if t.Board != "" {
		if bpath := filepath.Join(root, "board", t.Board, "board.conf"); bpath != "" {
			if bvals, berr := readTinyOSINI(bpath); berr == nil {
				if u := bvals["user"]; u != nil {
					switch strings.ToLower(u["rvc"]) {
					case "auto":
						t.UserRVC = "auto"
					case "no", "0":
						t.UserRVC = "no"
					}
				}
			}
		}
	}
	t.AppGrain = buildConfigGrain(root, t.Name)
	return t, nil
}

// isCodeSizeExtension reports whether an underscore-separated -march
// extension token belongs to the compressed Zc* family (Zca/Zcb/Zcmp/Zcmt/
// Zce/Zcf/Zcd/Zclsd...). These extensions can emit 16-bit instructions even
// when the single-letter C extension is not in the base ISA string.
func isCodeSizeExtension(ext string) bool {
	return strings.HasPrefix(strings.ToLower(ext), "zc")
}

// withoutRVC removes the C extension and every Zc* compressed extension from
// a target march string, preserving other extensions (e.g.
// rv32imac_zba_zcb -> rv32ima_zba). If there is no compressed extension it
// returns march unchanged.
func withoutRVC(march string) string {
	if march == "" {
		return "rv32im"
	}
	base, ext, hasExt := strings.Cut(march, "_")
	changed := false
	if i := strings.IndexByte(base, 'c'); i >= 0 {
		base = base[:i] + base[i+1:]
		changed = true
	}
	var kept []string
	if hasExt {
		for _, e := range strings.Split(ext, "_") {
			if e == "" {
				continue
			}
			if isCodeSizeExtension(e) {
				changed = true
				continue
			}
			kept = append(kept, e)
		}
	}
	if !changed {
		return march
	}
	if len(kept) > 0 {
		return base + "_" + strings.Join(kept, "_")
	}
	return base
}

func hasRVC(march string) bool {
	base, ext, hasExt := strings.Cut(march, "_")
	if strings.IndexByte(base, 'c') >= 0 {
		return true
	}
	if hasExt {
		for _, e := range strings.Split(ext, "_") {
			if isCodeSizeExtension(e) {
				return true
			}
		}
	}
	return false
}
