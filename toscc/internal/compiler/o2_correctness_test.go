package compiler

import "testing"

// TestO2AndSizeSemanticsCases runs a broader set of full-C programs in both
// default size mode and -O2. The cases deliberately exercise loops, arrays,
// structs by value, function pointers, signed/unsigned arithmetic, large
// globals, switch, volatile and byte loads; expected values are computed
// independently of the compiler.
func TestO2AndSizeSemanticsCases(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want int32
	}{
		{
			name: "nested_loops",
			src: `
int main(void) {
    int s = 0;
    for (int i = 0; i < 12; i++) {
        for (int j = 0; j < 10; j++) {
            if ((i + j) % 3 == 0) continue;
            if (i * j > 60) break;
            s += i * j - i + j;
        }
    }
    return s & 255;
}
`,
			want: 163,
		},
		{
			name: "sort_array",
			src: `
int main(void) {
    int a[12];
    int seed = 7;
    for (int i = 0; i < 12; i++) {
        seed = seed * 5 + 3;
        a[i] = seed & 255;
    }
    for (int i = 0; i < 12; i++)
        for (int j = i + 1; j < 12; j++)
            if (a[j] < a[i]) {
                int t = a[i];
                a[i] = a[j];
                a[j] = t;
            }
    int s = 0;
    for (int i = 0; i < 12; i++) s = s * 3 + a[i];
    return s & 255;
}
`,
			want: 34,
		},
		{
			name: "struct_by_value",
			src: `
struct pair { int a; int b; };
struct pair addp(struct pair p, int d) {
    p.a += d;
    p.b -= d;
    return p;
}
int main(void) {
    struct pair p;
    p.a = 10;
    p.b = 20;
    for (int i = 0; i < 5; i++) p = addp(p, i);
    return (p.a * 31 + p.b) & 255;
}
`,
			want: 118,
		},
		{
			name: "function_pointers",
			src: `
int f1(int x) { return x * 3 + 1; }
int f2(int x) { return x * x - 5; }
int apply(int (*f)(int), int x) { return f(x); }
int main(void) {
    int s = 0;
    for (int i = 0; i < 20; i++)
        s += (i & 1) ? apply(f1, i) : apply(f2, i);
    return s & 255;
}
`,
			want: 120,
		},
		{
			name: "signed_unsigned_arith",
			src: `
int main(void) {
    int s = 0;
    for (int i = -30; i <= 30; i++) {
        int a = (i * 17) / 3;
        int b = (i * 17) % 5;
        unsigned u = (unsigned)i * 13u;
        s += a + b + (int)(u / 7u) + (int)(u % 9u);
        unsigned u2 = (unsigned)i;
        s ^= (int)((u2 << (u2 & 7)) ^ (u2 >> (u2 & 31)));
    }
    return s & 255;
}
`,
			want: 154,
		},
		{
			name: "large_globals",
			src: `
static int big_a[700];
static int big_b[700];
int main(void) {
    for (int i = 0; i < 700; i++) {
        big_a[i] = i * 3 + 1;
        big_b[i] = i ^ 5;
    }
    int s = 0;
    for (int i = 0; i < 700; i++)
        s += big_a[i] - big_b[i] + big_a[699 - i];
    return s & 255;
}
`,
			want: 186,
		},
		{
			name: "switch_state",
			src: `
int step(int state, int x) {
    switch (state) {
    case 0: return x + 1;
    case 1: return x * 2;
    case 2: return x - 3;
    default: return x ^ 7;
    }
}
int main(void) {
    int s = 1;
    for (int i = 0; i < 50; i++) s = step(i % 4, s);
    return s & 255;
}
`,
			want: 18,
		},
		{
			name: "volatile_alias",
			src: `
volatile int vol;
int main(void) {
    vol = 1;
    int s = 0;
    for (int i = 0; i < 25; i++) {
        vol = vol * 3 + i;
        int t = vol;
        s += t;
        if ((t & 7) == 3) continue;
        s += vol;
    }
    return s & 255;
}
`,
			want: 146,
		},
		{
			name: "chars_bytes",
			src: `
int main(void) {
    char buf[10];
    for (int i = 0; i < 10; i++) buf[i] = (char)('A' + i);
    unsigned s = 0;
    for (int i = 0; i < 10; i++) s = s * 7 + (unsigned char)buf[i];
    return (int)(s & 255);
}
`,
			want: 173,
		},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			for _, speed := range []bool{false, true} {
				elf, asm := buildFullCELFSpeed(t, tc.src, speed)
				res, out, err := RunRV32ELFArgs(elf, []string{"prog"})
				if err != nil || res != tc.want {
					t.Fatalf("speed=%v res=%d want=%d out=%q err=%v\n%s",
						speed, res, tc.want, out, err, asm)
				}
			}
		})
	}
}
