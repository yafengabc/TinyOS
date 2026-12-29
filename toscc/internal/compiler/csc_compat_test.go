package compiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func runRIR8FixedOutput(t *testing.T, rvm, src string, args ...string) (int32, string) {
	t.Helper()
	m, err := CompileForBackendRIR8(src)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	img, _, err := GenerateRIR8(m)
	if err != nil {
		t.Fatalf("generate RIR8: %v", err)
	}
	path := filepath.Join(t.TempDir(), "prog.rir")
	if err := os.WriteFile(path, img, 0644); err != nil {
		t.Fatal(err)
	}
	runArgs := append([]string{path}, args...)
	out, err := exec.Command(rvm, runArgs...).CombinedOutput()
	if err != nil {
		t.Fatalf("rvm failed: %v\n%s", err, out)
	}
	runArgsS := append([]string{"-s", path}, args...)
	outS, err := exec.Command(rvm, runArgsS...).CombinedOutput()
	if err != nil {
		t.Fatalf("rvm -s failed: %v\n%s", err, outS)
	}
	re := regexp.MustCompile(`result=(-?\d+)`)
	mm := re.FindSubmatch(outS)
	if mm == nil {
		t.Fatalf("no result in rvm output: %s", outS)
	}
	v, _ := strconv.Atoi(string(mm[1]))
	return int32(v), strings.ReplaceAll(string(out), "\r\n", "\n")
}

func TestCSCBuiltinsAndFixedRIR8(t *testing.T) {
	rvm := buildRIR8FullRVM(t)
	cases := []struct {
		name   string
		src    string
		args   []string
		want   int32
		stdout string
	}{
		{
			name: "strings",
			src: `
int main(void) {
    char b[8];
    string s;
    s = "ab";
    strlcpy(b, "cd", 8);
    strlcat(b, "!", 8);
    print(s);
    printf("|%s|%d|", b, strlen(b));
    print(atoi("-42"));
    return strcmp(b, "cd!") + (int)strlen(s);
}
`,
			want:   2,
			stdout: "ab|cd!|3|-42\n",
		},
		{
			name: "fixed_point",
			src: `
float f;
int main() {
    f = 1.5;
    f = f * 2.0;
    print(f);
    printf("%.2f %.0f %d\n", f / 4.0, 2.5, (int)(f * 10));
    return (int)(f * 2);
}
`,
			want:   6,
			stdout: "3.0\n0.75 3 30\n",
		},
		{
			name: "builtin_args",
			src: `
int main() {
    int i;
    for (i = 1; i < argc(); i = i + 1)
        printf("%s;", argv(i));
    printf("%d", argc());
    return argc();
}
`,
			args:   []string{"-a", "b"},
			want:   3,
			stdout: "-a;b;3",
		},
		{
			name: "main_args",
			src: `
int main(int argc, char **argv) {
    printf("%s:%d", argv[1], argc);
    return argc;
}
`,
			args:   []string{"ok"},
			want:   2,
			stdout: "ok:2",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, out := runRIR8FixedOutput(t, rvm, tc.src, tc.args...)
			if got != tc.want {
				t.Fatalf("result=%d want %d (stdout %q)", got, tc.want, out)
			}
			if out != tc.stdout {
				t.Fatalf("stdout=%q want %q", out, tc.stdout)
			}
		})
	}
}

func TestCSCBuiltinsRV32(t *testing.T) {
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("clang not available")
	}
	if _, err := exec.LookPath("ld.lld"); err != nil {
		t.Skip("ld.lld not available")
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	srcPath := filepath.Join(dir, "prog.c")
	src := `
int main(int argc, char **argv) {
    char b[8];
    string s = "hi";
    float f = 1.5;
    f = f * 2.0;
    strlcpy(b, argv[1], 8);
    print(s);
    printf(":%s:%d:", b, argc);
    print(f);
    printf("%.2f\n", f / 4.0);
    return (int)(f * 2);
}
`
	if err := os.WriteFile(srcPath, []byte(src), 0644); err != nil {
		t.Fatal(err)
	}
	elf := buildFullCElf(t, root, srcPath, nil, nil, dir, "csctest")
	res, out, err := RunRV32ELFArgs(elf, []string{"prog", "ok"})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res != 6 {
		t.Fatalf("result=%d want 6", res)
	}
	want := "hi:ok:2:3.0\n0.75\n"
	if out != want {
		t.Fatalf("stdout=%q want %q", out, want)
	}
}
