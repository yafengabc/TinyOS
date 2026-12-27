/* csc prototype: AST -> RIR -> backend interface.
 * Host prototype, not part of the TinyOS tree yet. */
#include "lib.h"
#include <string.h>
#include <stdint.h>

/* O3: names are interned once into name_pool; a NameId is either an offset
 * into name_pool (< 0x8000) or TEXT_ID|offset into the per-function text pool. */
typedef uint16_t NameId;
#define TEXT_ID 0x8000u

TOS_STACK(16 * 1024);

#ifndef SRC_MAX 8192
#define SRC_MAX 8192
#endif
#ifndef NODE_MAX 4096
#define NODE_MAX 4096
#endif
#define SYM_MAX 128
#ifndef IR_MAX 1024
#define IR_MAX 1024
#endif
#ifndef VREG_MAX 256
#define VREG_MAX 256
#endif

#if defined(__riscv) || defined(__arm__)
#undef SRC_MAX
#undef NODE_MAX
#undef IR_MAX
#undef VREG_MAX
#define SRC_MAX 4096
#define NODE_MAX 512
#define IR_MAX 256
#define VREG_MAX 96
#endif

/* Whole-image IR budget of the on-board native compiler.  Must stay in step
 * with the board PC_MAX in rcc/rcc.c: csc stops at compile time instead of
 * emitting an .ir that rcc rejects with a bare "pc out of range".  Host builds
 * leave it undefined (no artificial whole-program ceiling).  Overridable so
 * the guard can be exercised from host tests. */
#if (defined(__riscv) || defined(__arm__)) && !defined(CSC_RCC_PC_BUDGET)
#define CSC_RCC_PC_BUDGET 8192
#endif

typedef struct Node Node;
/* 24 bytes on the 32-bit targets (O3-B: 16-bit child indices + NameId).  The child pointers are overlaid by node
 * kind (IF uses cond/then/els; FOR uses lhs/cond/rhs/body; calls use args;
 * blocks/loops use body), and val/field_off are never live together.  Children
 * are indices rather than pointers, and the 16-bit name id rides in the same
 * word as alen/line, so 512 nodes fit in 12 KiB instead of 20 KiB. */
struct Node {
    union {
        uint16_t lhs;
        uint16_t els;   /* N_IF */
        uint16_t args;  /* calls / printf */
    };
    uint16_t rhs;
    uint16_t cond;      /* if / while / do / for */
    union {
        uint16_t body;  /* blocks / loops / switch cases */
        uint16_t then;  /* N_IF */
    };
    uint16_t next;
    union {
        int val;
        uint32_t field_off; /* dotted field path in text_pool */
    };
    NameId hash;        /* interned name id; N_DECL uses the same id space */
    uint16_t alen;
    uint16_t line;
    uint16_t kind : 6;
    uint16_t stype : 5;
    uint16_t ftype : 1;
    uint16_t ctype : 2;
};
_Static_assert(sizeof(void *) != 4 || sizeof(Node) == 24,
               "Node layout must stay 24 bytes on 32-bit targets");

enum {
    N_NUM, N_VAR, N_ADD, N_SUB, N_MUL, N_DIV, N_MOD,
    N_LT, N_GT, N_EQ, N_NE, N_LE, N_GE,
    N_AND, N_OR,
    N_ASSIGN, N_DECL, N_RETURN,
    N_BLOCK, N_IF, N_WHILE, N_FUNC, N_FOR, N_DO,
    N_BREAK, N_CONTINUE, N_SWITCH, N_CASE,
    N_INDEX, N_ASSIGN_INDEX, N_PRINT, N_CALL,
    N_STR, N_PRINTF, N_PUTS,
    N_MEMBER, N_ASSIGN_MEMBER,
    N_MEMBER_INDEX, N_ASSIGN_MEMBER_INDEX
};
_Static_assert(N_ASSIGN_MEMBER_INDEX < 64, "Node.kind bitfield too narrow");

typedef struct {
    NameId hash;
    int16_t reg;
    uint16_t offset;
    uint16_t alen;
    uint16_t stype : 5;       /* >0 for a struct variable */
    uint16_t global : 1;
    uint16_t is_array : 1;
    uint16_t is_struct : 1;
    uint16_t is_param : 1;    /* struct parameter: reg holds the base offset */
    uint16_t is_float : 1;
    uint16_t is_char : 1;     /* char scalar, still stored in one word */
    uint16_t is_char_array : 1; /* byte array in the string arena */
    uint16_t is_string : 1;   /* word holding a string-arena offset */
    uint16_t is_argv : 1;     /* `char **argv` parameter: argv[i] is a native */
} Sym;
_Static_assert(sizeof(void *) != 4 || sizeof(Sym) == 10,
               "Sym layout must stay 10 bytes on 32-bit targets");

typedef struct {
    NameId name;
    NameId fields[8];
    uint8_t nfields;
    uint8_t ftype[8];   /* 0 = int, >0 = nested struct type id */
    uint8_t foff[8];    /* word offset inside the struct (size <= 64) */
    uint8_t size;       /* total words (checked <= 64) */
} StructType;
_Static_assert(sizeof(StructType) == 36, "StructType layout changed");

#if defined(__riscv) || defined(__arm__)
#define STRUCT_MAX 8
#else
#define STRUCT_MAX 16
#endif
static StructType structs[STRUCT_MAX];
static int nstructs;

typedef struct {
    uint8_t op;
    int a, b;
    int16_t c, d;
} RIR;
_Static_assert(sizeof(RIR) == 16, "RIR layout must stay 16 bytes");

/* Opcode numbering, the container header and the record packer all come from
 * rir8.h: the format has one owner, not one per program. */
#include "rir8.h"

_Static_assert(R_NATIVEC < 256, "RIR.op is a uint8_t");

typedef struct {
    uint16_t name_off;      /* offset into name_pool */
    uint16_t entry_pc;
    signed char nparams;
    signed char rtype;      /* 0 = int, 1 = float, 2 = string */
    signed char rtype_struct; /* >0 when the function returns a struct type */
    signed char ptype[8];   /* 0 = int, -1 = float, -2 = string, -3 = argv, >0 = struct */
} Sig;
_Static_assert(sizeof(Sig) == 16, "Sig layout must stay 16 bytes");

/* The function table is per file, not per function body: pass 2 re-reads the
 * parameter names from the source, so only the type summary has to survive
 * pass 1.  Storing the whole Func (340 B, 75% of it params[8][32]) capped the
 * toolchain at 32 functions, which UFCS-style code reaches immediately. */
#if defined(__riscv) || defined(__arm__)
#define FUNC_MAX 256
/* Every interned name is a source substring, so the pool can never need more
 * than SRC_MAX; keep 512 B of slack and let the existing "name pool full"
 * guard be the backstop.  Measured peak over the suite: 241 B. */
#define NAME_POOL (SRC_MAX + 512)
#else
#define FUNC_MAX 1024
#define NAME_POOL (SRC_MAX + 512)
#endif
static Sig sigs[FUNC_MAX];
static char name_pool[NAME_POOL];
static int name_used;
static int nfuncs;

/* Parameter names of the function being generated (pass 2 only). */
static char cur_params[8][32];

static const char *sig_name(int i)
{
    return name_pool + sigs[i].name_off;
}

#define SBUF 256
static char sbuf[SBUF];
static int slen, spos, seof;
static int src_line = 1;
static int src_fd;
static char tok[64];
static int tok_kind; /* 0 eof, 1 ident, 2 num, 3 punct, 4 string, 5 float */
static int tok_num;
/* String-literal pool.  Sized to the input buffer rcc keeps
 * (RCC_STR_MAX in rcc.c), so csc never emits a string section the native
 * compiler cannot load.  rvm's resident pool is smaller (SMAX 2048): an image
 * past it is still valid RIR8 and is meant to be native-compiled with rcc. */
#define STRPOOL_MAX 4096
static char strpool[STRPOOL_MAX];
static int strsize;

/* Mutable byte arena for char arrays and expression string literals.  Its
 * initial contents are written after the string pool; the VM keeps both the
 * initial image and a working copy so benchmark repetitions start clean. */
/* Matches RCC_ARENA_MAX in rcc.c; rvm's AMAX is 1024, again a runtime window
 * rather than an image-format limit. */
#define ARENA_MAX 2048
static uint8_t arena[ARENA_MAX];
static int arena_next;

static Node nodes[NODE_MAX];

/* 子节点存的是 nodes[] 下标：0 == 空，0 号节点永久保留为哑元，从不分配。
 * 这层间接把 Node 从 32 B 压到 24 B，代价是每次访问多一次乘加。 */
static inline Node *NODE_AT(uint16_t i) { return i ? &nodes[i] : (Node *)0; }
static inline uint16_t NODE_IDX(Node *p) { return p ? (uint16_t)(p - nodes) : 0; }
static int nnode;
static Sym syms[SYM_MAX];
static int nsyms;
#define CONST_MAX 64
typedef struct {
    NameId name;
    int val;
} Const;
_Static_assert(sizeof(Const) == 8, "Const layout changed");
static Const consts[CONST_MAX];
static int nconsts;
static int nlocals;
static int nglobals;
static int gdata_next;
#define GMAX 1024           /* rvm's fixed global word array */

static RIR ir[IR_MAX];
static int nir;
static int vreg;
static int last_type;
static int cur_rtype;
static int cur_rstruct;
static int cur_ret_base = -1;

static void die(const char *s)
{
    puts("csc: ");
    puts(s);
    puts(" at line ");
    putint(src_line);
    puts("\n");
    exit(1);
}

static void die_node(Node *n, const char *s)
{
    puts("csc: ");
    puts(s);
    puts(" at line ");
    putint(n ? n->line : src_line);
    puts("\n");
    exit(1);
}

static int src_fill(void)
{
    if (spos > 0) {
        memmove(sbuf, sbuf + spos, (size_t)(slen - spos));
        slen -= spos;
        spos = 0;
    }
    if (slen >= SBUF)
        return 0;
    {
        int n = read(src_fd, sbuf + slen, SBUF - slen);
        if (n <= 0) {
            seof = 1;
            return 0;
        }
        slen += n;
    }
    return 1;
}

static int src_peek(int k)
{
    while (spos + k >= slen && !seof)
        if (!src_fill())
            break;
    return (spos + k < slen) ? (unsigned char)sbuf[spos + k] : -1;
}

static int src_get(void)
{
    int c = src_peek(0);
    if (c >= 0) {
        spos++;
        if (c == '\n')
            src_line++;
    }
    return c;
}

static void src_rewind(void)
{
    lseek(src_fd, 0, 0);
    slen = 0;
    spos = 0;
    seof = 0;
    src_line = 1;
}

static void next(void)
{
    int c;
    /* Windows editors save UTF-8 with a BOM; skip it once at file start
     * instead of reporting "int expected at line 1" (issue #5). */
    if (spos == 0 && src_peek(0) == 0xEF && src_peek(1) == 0xBB &&
        src_peek(2) == 0xBF) {
        src_get(); src_get(); src_get();
    }
    for (;;) {
        c = src_peek(0);
        if (c < 0) { tok_kind = 0; tok[0] = 0; return; }
        if (c == ' ' || c == '\t' || c == '\r' || c == '\n') { src_get(); continue; }
        if (c == '/' && src_peek(1) == '/') {
            src_get(); src_get();
            while ((c = src_peek(0)) >= 0 && c != '\n') src_get();
            continue;
        }
        if (c == '/' && src_peek(1) == '*') {
            src_get(); src_get();
            while ((c = src_peek(0)) >= 0) {
                if (c == '*' && src_peek(1) == '/') { src_get(); src_get(); break; }
                src_get();
            }
            continue;
        }
        break;
    }
    if ((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_') {
        int n = 0;
        while ((c = src_peek(0)) >= 0) {
            if (!((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
                  (c >= '0' && c <= '9') || c == '_')) break;
            if (n < (int)sizeof(tok) - 1) tok[n++] = (char)c;
            src_get();
        }
        tok[n] = 0; tok_kind = 1;
    } else if (c >= '0' && c <= '9') {
        long long v = 0;
        while ((c = src_peek(0)) >= 0 && c >= '0' && c <= '9') {
            v = v * 10 + (c - '0');
            if (v > 2147483647LL)
                die("integer literal out of range");
            src_get();
        }
        if (src_peek(0) == '.' && src_peek(1) >= '0' && src_peek(1) <= '9') {
            int frac = 0, scale = 1, fd = 0;
            src_get();
            while ((c = src_peek(0)) >= 0 && c >= '0' && c <= '9') {
                if (fd < 4) {
                    frac = frac * 10 + (c - '0');
                    scale *= 10;
                    fd++;
                }
                src_get();
            }
            if (v > 32767)
                die("float literal out of range (Q16.16 max 32767)");
            tok_num = (int)v * 65536 + (frac * 65536 + scale / 2) / scale;
            tok_kind = 5;
        } else {
            tok_num = v;
            tok_kind = 2;
        }
    } else if (c == '"') {
        int start = strsize;
        src_get();
        while ((c = src_peek(0)) >= 0 && c != '"') {
            char ch = (char)src_get();
            if (ch == '\\') {
                int e = src_get();
                if (e == 'n') ch = '\n';
                else if (e == 't') ch = '\t';
                else if (e == 'r') ch = '\r';
                else if (e >= 0) ch = (char)e;
            }
            if (strsize >= (int)sizeof(strpool) - 1)
                die("string pool full");
            strpool[strsize++] = ch;
        }
        if (src_peek(0) == '"') src_get();
        if (strsize < (int)sizeof(strpool))
            strpool[strsize++] = 0;
        tok_num = start;
        tok_kind = 4;
    } else if (c == '\'') {
        int v;
        src_get();
        if (src_peek(0) < 0) die("unterminated character literal");
        v = (unsigned char)src_get();
        if (v == '\\') {
            int e = src_get();
            if (e == 'n') v = '\n';
            else if (e == 't') v = '\t';
            else if (e == 'r') v = '\r';
            else if (e == '0') v = 0;
            else if (e >= 0) v = e;
        }
        if (src_peek(0) == '\'') src_get();
        tok_num = v;
        tok_kind = 2;
    } else {
        char a = (char)src_get();
        char b = (char)src_peek(0);
        int two = 0;
        if ((a == '=' || a == '!' || a == '<' || a == '>') && b == '=')
            two = 1;
        else if ((a == '+' || a == '-' || a == '*' || a == '/' || a == '%') && b == '=')
            two = 1;
        else if ((a == '+' || a == '-') && b == a)
            two = 1;
        else if ((a == '&' || a == '|') && b == a)
            two = 1;
        if (two) {
            tok[0] = a; tok[1] = b; tok[2] = 0; src_get();
        } else { tok[0] = a; tok[1] = 0; }
        tok_kind = 3;
    }
}

static int accept(const char *s)
{
    if (tok_kind == 3 && !strcmp(tok, s)) { next(); return 1; }
    return 0;
}

static void expect(const char *s)
{
    if (!accept(s)) { puts("csc: expected "); puts(s); puts("\n"); exit(1); }
}

static int is_kw(const char *s) { return tok_kind == 1 && !strcmp(tok, s); }

/* Intern a name and return its NameId (a byte offset into name_pool).  Names are
 * deduplicated by full strcmp, so every table that keys on a NameId compares
 * exact strings with one integer compare -- there is no hash and therefore no
 * collision that could merge two different identifiers.  The pool cannot grow
 * past SRC_MAX (every name is a source substring) plus 512 B of slack. */
static NameId str_hash(const char *s)
{
    int off = 0;
    while (off < name_used) {
        if (!strcmp(name_pool + off, s)) return (NameId)off;
        off += (int)strlen(name_pool + off) + 1;
    }
    {
        int n = (int)strlen(s) + 1;
        NameId id;
        if (name_used + n > NAME_POOL || name_used + n > (int)TEXT_ID)
            die("name pool full");
        id = (NameId)name_used;
        memcpy(name_pool + name_used, s, (size_t)n);
        name_used += n;
        return id;
    }
}

static int hash_is(NameId h, const char *s)
{
    return h == str_hash(s);
}

/* Per-function scratch text.  Identifier *references* are NameIds, but two
 * things still need the bytes: N_DECL (declare_locals and gen_stmt bind the
 * symbol by name) and struct field paths ("in.y" cannot be split from an id).
 * Both are parsed into this pool and dropped when the function is done. */
#define TEXT_POOL 3072
static char text_pool[TEXT_POOL];
static int text_used;

static uint32_t text_add(const char *name)
{
    int n = (int)strlen(name) + 1;
    uint32_t off;
    if (text_used + n > TEXT_POOL)
        die("function text pool full");
    off = TEXT_ID | (uint32_t)text_used;
    memcpy(text_pool + text_used, name, (size_t)n);
    text_used += n;
    return off;
}

static const char *text_at(uint32_t off)
{
    if (off & TEXT_ID) return text_pool + (off & ~TEXT_ID);
    return name_pool + off;   /* interned name id */
}

static Node *node(int kind)
{
    if (nnode >= NODE_MAX) die("AST full");
    Node *n = &nodes[nnode++];
    memset(n, 0, sizeof *n);
    n->kind = kind;
    n->line = src_line;
    return n;
}

static Sym *sym_find(const char *name)
{
    /* Search newest first so locals shadow globals.  The stored key is the
     * interned name id, so a hit is exact: no strcmp, no truncation at 31. */
    NameId h = str_hash(name);
    for (int i = nsyms - 1; i >= 0; i--)
        if (syms[i].hash == h) return &syms[i];
    return NULL;
}

static Sym *sym_find_hash(NameId h)
{
    for (int i = nsyms - 1; i >= 0; i--)
        if (syms[i].hash == h) return &syms[i];
    return NULL;
}

static Sym *sym_add(const char *name, int global)
{
    NameId h;
    int i;
    if (nsyms >= SYM_MAX) die("symbol table full");
    h = str_hash(name);
    for (i = 0; i < nsyms; i++) {
        /* The key is the interned id itself, so equal ids *are* equal names:
         * the old 64-bit "hash collision" branch cannot be reached any more. */
        if (syms[i].hash == h) {
            /* No block scope yet (issue #3): a second local of the same name
             * would silently capture every earlier reference.  Reject it
             * instead of computing with the wrong variable. */
            if (!global && !syms[i].global)
                die("duplicate local variable (block scope not supported)");
        }
    }
    Sym *s = &syms[nsyms++];
    memset(s, 0, sizeof *s);
    s->hash = h;
    s->global = global;
    s->reg = global ? -1 : nlocals++;
    return s;
}

static int global_alloc(int n)
{
    if (n < 0 || n > GMAX - gdata_next)
        die("global data exceeds the 1024-word script limit; use toscc");
    {
        int off = gdata_next;
        gdata_next += n;
        return off;
    }
}

static Sym *sym_add_global(const char *name)
{
    Sym *s = sym_add(name, 1);
    s->offset = global_alloc(1);
    return s;
}

static Sym *sym_add_array(const char *name, int len, int is_global)
{
    Sym *s = sym_add(name, is_global);
    s->is_array = 1;
    s->alen = len;
    s->offset = global_alloc(len);
    return s;
}

static int struct_lookup(const char *name)
{
    NameId h = str_hash(name);
    for (int i = 0; i < nstructs; i++)
        if (structs[i].name == h) return i + 1;
    return 0;
}

static int struct_field(int stype, const char *name)
{
    if (stype <= 0 || stype > nstructs) return -1;
    stype--;
    {
        NameId h = str_hash(name);
        for (int i = 0; i < structs[stype].nfields; i++)
            if (structs[stype].fields[i] == h) return i;
    }
    return -1;
}

/* Resolve a dotted field path such as "in.y".  Returns the final field type
 * (0 int, >0 struct) and accumulates the word offset. */
static int struct_path(int sid, const char *path, int *off)
{
    int cur = sid, total = 0;
    const char *p = path;

    if (cur <= 0)
        return -1;
    while (*p) {
        char seg[32];
        int n = 0, fi;

        while (*p && *p != '.') {
            if (n < (int)sizeof(seg) - 1)
                seg[n++] = *p;
            p++;
        }
        seg[n] = 0;
        if (*p == '.')
            p++;
        fi = struct_field(cur, seg);
        if (fi < 0)
            die("unknown struct field");
        total += structs[cur - 1].foff[fi];
        cur = structs[cur - 1].ftype[fi];
        if (*p && cur <= 0)
            die("field is not a struct");
    }
    *off = total;
    return cur;
}

static Sym *sym_add_struct(const char *name, int stype, int global)
{
    Sym *s = sym_add(name, global);
    s->is_struct = 1;
    s->stype = stype;
    s->offset = global_alloc(structs[stype - 1].size);
    if (!global) {
        s->reg = -1;
        nlocals--;
    }
    return s;
}

static Sym *sym_add_struct_array(const char *name, int stype, int len, int global)
{
    Sym *s = sym_add(name, global);
    s->is_struct = 1;
    s->is_array = 1;
    s->stype = stype;
    s->alen = len;
    if (len < 0 || len > GMAX)
        die("global data exceeds the 1024-word script limit; use toscc");
    s->offset = global_alloc(structs[stype - 1].size * len);
    if (!global) {
        s->reg = -1;
        nlocals--;
    }
    return s;
}

static Sym *sym_add_float(const char *name, int global)
{
    Sym *s = sym_add(name, global);
    s->is_float = 1;
    if (global)
        s->offset = global_alloc(1);
    return s;
}

static int arena_reserve(int len)
{
    int off = arena_next;

    if (len < 0 || arena_next + len > ARENA_MAX)
        die("string data too large; use toscc");
    memset(arena + arena_next, 0, (size_t)len);
    arena_next += len;
    return off;
}

static Sym *sym_add_char(const char *name, int global)
{
    Sym *s = sym_add(name, global);
    s->is_char = 1;
    if (global)
        s->offset = global_alloc(1);
    return s;
}

static Sym *sym_add_string(const char *name, int global)
{
    Sym *s = sym_add(name, global);
    s->is_string = 1;
    if (global)
        s->offset = global_alloc(1);
    return s;
}

static Sym *sym_add_char_array(const char *name, int len, int global)
{
    Sym *s = sym_add(name, global);
    s->is_char_array = 1;
    s->alen = len;
    s->offset = arena_reserve(len);
    if (!global) {
        s->reg = -1;      /* no word slot; the arena holds the bytes */
        nlocals--;
    }
    return s;
}

/* Copy a literal into a reserved arena region, always NUL-terminated. */
static void arena_set_literal(int off, int cap, int spoff)
{
    int len = (int)strlen(strpool + spoff);
    int n = len < cap - 1 ? len : cap - 1;

    if (cap <= 0)
        return;
    memcpy(arena + off, strpool + spoff, (size_t)n);
    arena[off + n] = 0;
}

static int arena_literal(int spoff)
{
    int len = (int)strlen(strpool + spoff) + 1;
    int off = arena_reserve(len);

    memcpy(arena + off, strpool + spoff, (size_t)len);
    return off;
}

static int const_lookup(const char *name, int *out)
{
    NameId h = str_hash(name);
    for (int i = nconsts - 1; i >= 0; i--)
        if (consts[i].name == h) {
            *out = consts[i].val;
            return 1;
        }
    return 0;
}

static int const_lookup_hash(NameId h, int *out)
{
    for (int i = nconsts - 1; i >= 0; i--)
        if (consts[i].name == h) {
            *out = consts[i].val;
            return 1;
        }
    return 0;
}

static void const_add(const char *name, int val)
{
    if (nconsts >= CONST_MAX) die("too many enum constants");
    memset(&consts[nconsts], 0, sizeof consts[nconsts]);
    consts[nconsts].name = str_hash(name);
    consts[nconsts].val = val;
    nconsts++;
}

static int new_temp(void)
{
    if (vreg >= VREG_MAX) die("out of virtual registers");
    return vreg++;
}

static Node *parse_expr(void);

static void read_field_path(char *out, int cap)
{
    int n = 0;

    for (;;) {
        int i;
        if (tok_kind != 1)
            die("field name expected");
        if (n > 0 && n < cap - 1)
            out[n++] = '.';
        for (i = 0; tok[i] && n < cap - 1; i++)
            out[n++] = tok[i];
        next();
        if (!(tok_kind == 3 && !strcmp(tok, ".")))
            break;
        next();
    }
    out[n] = 0;
}

static Node *parse_primary(void)
{
    if (tok_kind == 2) {
        Node *n = node(N_NUM); n->val = tok_num; next(); return n;
    }
    if (tok_kind == 5) {
        Node *n = node(N_NUM); n->val = tok_num; n->ftype = 1; next(); return n;
    }
    if (tok_kind == 4) {
        Node *n = node(N_STR);
        n->val = tok_num;
        n->alen = (int)strlen(strpool + tok_num);
        next();
        return n;
    }
    if (tok_kind == 1) {
        char name[32];
        strncpy(name, tok, sizeof(name) - 1);
        name[sizeof(name) - 1] = 0;
        next();
        if (accept("(")) {
            Node *n = node(N_CALL);
            n->hash = str_hash(name);
            if (!accept(")")) {
                uint16_t *p = &n->args;
                for (;;) {
                    *p = NODE_IDX(parse_expr());
                    p = &nodes[*p].next;
                    if (accept(")")) break;
                    expect(",");
                }
            }
            return n;
        }
        if (accept("[")) {
            Node *idx = parse_expr();
            expect("]");
            if (accept(".")) {
                char member[32];
                Node *n;
                read_field_path(member, sizeof member);
                n = node(N_MEMBER_INDEX);
                n->hash = str_hash(name);
                n->field_off = text_add(member);
                n->lhs =NODE_IDX( idx);
                return n;
            }
            {
                Node *n = node(N_INDEX);
                n->hash = str_hash(name);
                n->lhs =NODE_IDX( idx);
                return n;
            }
        }
        if (accept(".")) {
            char member[32];
            read_field_path(member, sizeof member);
            if (accept("(")) {
                if (strchr(member, '.'))
                    die("method name cannot be dotted");
                Node *call = node(N_CALL);
                Node *base = node(N_VAR);
                uint16_t *p = &base->next;
                call->hash = str_hash(member);
                base->hash = str_hash(name);
                call->args =NODE_IDX( base);
                if (!accept(")")) {
                    for (;;) {
                        *p = NODE_IDX(parse_expr());
                        p = &nodes[*p].next;
                        if (accept(")")) break;
                        expect(",");
                    }
                }
                return call;
            }
            Node *n = node(N_MEMBER);
            n->hash = str_hash(name);
            n->field_off = text_add(member);
            return n;
        }
        Node *n = node(N_VAR);
        n->hash = str_hash(name);
        return n;
    }
    if (accept("(")) {
        Node *n = parse_expr();
        expect(")");
        return n;
    }
    die("expression expected");
    return NULL;
}

static Node *parse_unary(void)
{
    if (accept("-")) {
        Node *z = node(N_NUM);
        Node *x = node(N_SUB);
        z->val = 0;
        x->lhs =NODE_IDX( z);
        x->rhs =NODE_IDX( parse_unary());
        return x;
    }
    if (accept("+"))
        return parse_unary();
    if (accept("!")) {
        Node *z = node(N_NUM);
        Node *x = node(N_EQ);
        z->val = 0;
        x->lhs =NODE_IDX( parse_unary());
        x->rhs =NODE_IDX( z);
        return x;
    }
    return parse_primary();
}

static Node *parse_mul(void)
{
    Node *n = parse_unary();
    for (;;) {
        if (accept("*")) { Node *x = node(N_MUL); x->lhs =NODE_IDX( n); x->rhs =NODE_IDX( parse_unary()); n = x; }
        else if (accept("/")) { Node *x = node(N_DIV); x->lhs =NODE_IDX( n); x->rhs =NODE_IDX( parse_unary()); n = x; }
        else if (accept("%")) { Node *x = node(N_MOD); x->lhs =NODE_IDX( n); x->rhs =NODE_IDX( parse_unary()); n = x; }
        else break;
    }
    return n;
}

static Node *parse_add(void)
{
    Node *n = parse_mul();
    for (;;) {
        if (accept("+")) { Node *x = node(N_ADD); x->lhs =NODE_IDX( n); x->rhs =NODE_IDX( parse_mul()); n = x; }
        else if (accept("-")) { Node *x = node(N_SUB); x->lhs =NODE_IDX( n); x->rhs =NODE_IDX( parse_mul()); n = x; }
        else break;
    }
    return n;
}

static Node *parse_rel(void)
{
    Node *n = parse_add();
    for (;;) {
        if (accept("<=")) { Node *x = node(N_LE); x->lhs =NODE_IDX( n); x->rhs =NODE_IDX( parse_add()); n = x; }
        else if (accept(">=")) { Node *x = node(N_GE); x->lhs =NODE_IDX( n); x->rhs =NODE_IDX( parse_add()); n = x; }
        else if (accept("!=")) { Node *x = node(N_NE); x->lhs =NODE_IDX( n); x->rhs =NODE_IDX( parse_add()); n = x; }
        else if (accept("<")) { Node *x = node(N_LT); x->lhs =NODE_IDX( n); x->rhs =NODE_IDX( parse_add()); n = x; }
        else if (accept(">")) { Node *x = node(N_GT); x->lhs =NODE_IDX( n); x->rhs =NODE_IDX( parse_add()); n = x; }
        else if (accept("==")) { Node *x = node(N_EQ); x->lhs =NODE_IDX( n); x->rhs =NODE_IDX( parse_add()); n = x; }
        else break;
    }
    return n;
}

static Node *parse_land(void)
{
    Node *n = parse_rel();
    while (accept("&&")) {
        Node *x = node(N_AND);
        x->lhs =NODE_IDX( n);
        x->rhs =NODE_IDX( parse_rel());
        n = x;
    }
    return n;
}

static Node *parse_lor(void)
{
    Node *n = parse_land();
    while (accept("||")) {
        Node *x = node(N_OR);
        x->lhs =NODE_IDX( n);
        x->rhs =NODE_IDX( parse_land());
        n = x;
    }
    return n;
}

static int to_fix(int v)
{
    return (int)((uint32_t)v << 16);
}

/* Same Q16.16 arithmetic as rvm's fmul16/fdiv16, so compile-time folding
 * and runtime results agree bit for bit. */
static int fix_mul(int a, int b)
{
    uint32_t ua, ub, a0, a1, b0, b1, p0, p1, p2, p3, mid, hi, r;
    int neg = (a < 0) != (b < 0);

    ua = a < 0 ? (uint32_t)0 - (uint32_t)a : (uint32_t)a;
    ub = b < 0 ? (uint32_t)0 - (uint32_t)b : (uint32_t)b;
    a0 = ua & 0xFFFFu; a1 = ua >> 16;
    b0 = ub & 0xFFFFu; b1 = ub >> 16;
    p0 = a0 * b0; p1 = a0 * b1; p2 = a1 * b0; p3 = a1 * b1;
    mid = (p0 >> 16) + (p1 & 0xFFFFu) + (p2 & 0xFFFFu);
    hi = p3 + (p1 >> 16) + (p2 >> 16) + (mid >> 16);
    r = (hi << 16) | (mid & 0xFFFFu);
    return (int)(neg ? (uint32_t)0 - r : r);
}

static int fix_div(int a, int b)
{
    uint32_t ua, ub, q, r, frac, carry;
    int neg, i;

    if (b == 0)
        return a < 0 ? (int)0x80000000 : 0x7fffffff;
    neg = (a < 0) != (b < 0);
    ua = a < 0 ? (uint32_t)0 - (uint32_t)a : (uint32_t)a;
    ub = b < 0 ? (uint32_t)0 - (uint32_t)b : (uint32_t)b;
    q = ua / ub;
    r = ua % ub;
    if (q > 0x7FFFu)
        return neg ? (int)0x80000000 : 0x7fffffff;
    frac = 0;
    for (i = 0; i < 16; i++) {
        carry = r >> 31;
        r <<= 1;
        if (carry || r >= ub) {
            r -= ub;
            frac |= 1u << (15 - i);
        }
    }
    q = (q << 16) | frac;
    return (int)(neg ? (uint32_t)0 - q : q);
}

static Node *fold_const(Node *n)
{
    if (!n)
        return n;
    n->lhs =NODE_IDX( fold_const(NODE_AT(n->lhs)));
    n->rhs =NODE_IDX( fold_const(NODE_AT(n->rhs)));
    if (NODE_AT(n->lhs) && NODE_AT(n->rhs) &&
        NODE_AT(n->lhs)->kind == N_NUM && NODE_AT(n->rhs)->kind == N_NUM &&
        (n->kind == N_ADD || n->kind == N_SUB || n->kind == N_MUL ||
         n->kind == N_DIV || n->kind == N_MOD ||
         n->kind == N_LT || n->kind == N_GT || n->kind == N_EQ ||
         n->kind == N_NE || n->kind == N_LE || n->kind == N_GE ||
         n->kind == N_AND || n->kind == N_OR)) {
        int isf = NODE_AT(n->lhs)->ftype || NODE_AT(n->rhs)->ftype;
        int a = NODE_AT(n->lhs)->val, b = NODE_AT(n->rhs)->val, v = 0, rfloat = 0;

        if (isf) {
            if (!NODE_AT(n->lhs)->ftype) a = to_fix(a);
            if (!NODE_AT(n->rhs)->ftype) b = to_fix(b);
        }
        if (n->kind == N_ADD) { v = a + b; rfloat = isf; }
        else if (n->kind == N_SUB) { v = a - b; rfloat = isf; }
        else if (n->kind == N_MUL) { v = isf ? fix_mul(a, b) : a * b; rfloat = isf; }
        else if (n->kind == N_DIV) {
            /* Divide by zero is defined as 0 in rvm/rcc; keep the node so
             * the backend applies the same rule (issue #2).  INT_MIN / -1
             * overflows in C, so fold it to the same saturated result the
             * RV32/ARM divide instructions produce. */
            if (b == 0)
                return n;
            if (!isf && a == INT32_MIN && b == -1)
                v = INT32_MIN;
            else
                v = isf ? fix_div(a, b) : a / b;
            rfloat = isf;
        } else if (n->kind == N_MOD) {
            if (isf || b == 0)
                return n;
            /* INT_MIN % -1 overflows in C; the native backends define 0. */
            if (a == INT32_MIN && b == -1)
                v = 0;
            else
                v = a % b;
        } else if (n->kind == N_LT) v = a < b;
        else if (n->kind == N_GT) v = a > b;
        else if (n->kind == N_EQ) v = a == b;
        else if (n->kind == N_NE) v = a != b;
        else if (n->kind == N_LE) v = a <= b;
        else if (n->kind == N_GE) v = a >= b;
        else if (n->kind == N_AND) v = (a != 0) && (b != 0);
        else v = (a != 0) || (b != 0);
        n->kind = N_NUM;
        n->val = v;
        n->ftype = rfloat;
        n->lhs = n->rhs = 0;
    }
    return n;
}

static Node *parse_expr(void)
{
    return fold_const(parse_lor());
}

static int parse_const_expr(void)
{
    int sign = 1;
    int v = 0;

    if (accept("-"))
        sign = -1;
    if (tok_kind == 2) {
        v = tok_num;
        next();
    } else if (tok_kind == 1) {
        if (!const_lookup(tok, &v))
            die("constant expected");
        next();
    } else {
        die("constant expected");
    }
    return sign * v;
}

/* ---- lvalue helpers for compound assignment and ++/-- ------------------ */

static Node *mk_one(void)
{
    Node *n = node(N_NUM);
    n->val = 1;
    return n;
}

static Node *mk_bin(int kind, Node *a, Node *b)
{
    Node *n = node(kind);
    n->lhs =NODE_IDX( a);
    n->rhs =NODE_IDX( b);
    return n;
}

/* Build the assignment that writes `value` back to the same place as `load`. */
static Node *assign_from_load(Node *load, Node *value)
{
    Node *n;

    switch (load->kind) {
    case N_VAR:
        n = node(N_ASSIGN);
        n->hash = load->hash;
        n->lhs =NODE_IDX( value);
        break;
    case N_MEMBER:
        n = node(N_ASSIGN_MEMBER);
        n->hash = load->hash;
        n->field_off = load->field_off;
        n->lhs =NODE_IDX( value);
        break;
    case N_INDEX:
        n = node(N_ASSIGN_INDEX);
        n->hash = load->hash;
        n->lhs =NODE_IDX( NODE_AT(load->lhs));
        n->rhs =NODE_IDX( value);
        break;
    case N_MEMBER_INDEX:
        n = node(N_ASSIGN_MEMBER_INDEX);
        n->hash = load->hash;
        n->field_off = load->field_off;
        n->lhs =NODE_IDX( NODE_AT(load->lhs));
        n->rhs =NODE_IDX( value);
        break;
    default:
        die_node(load, "invalid assignment target");
    }
    return n;
}

static int compound_kind(void)
{
    if (tok_kind != 3)
        return 0;
    if (!strcmp(tok, "+=")) return N_ADD;
    if (!strcmp(tok, "-=")) return N_SUB;
    if (!strcmp(tok, "*=")) return N_MUL;
    if (!strcmp(tok, "/=")) return N_DIV;
    if (!strcmp(tok, "%=")) return N_MOD;
    return 0;
}

/* Parse an optional postfix ++/-- or compound operator after `load`.  The
 * caller has already parsed the place.  Returns NULL when the token is a
 * plain '=' (or another statement form). */
static Node *parse_place_tail(Node *load, int semi)
{
    int ck = compound_kind();

    if (ck) {
        next();
        return assign_from_load(load, mk_bin(ck, load, parse_expr()));
    }
    if (accept("++"))
        return assign_from_load(load, mk_bin(N_ADD, load, mk_one()));
    if (accept("--"))
        return assign_from_load(load, mk_bin(N_SUB, load, mk_one()));
    (void)semi;
    return NULL;
}

/* Declaration or assignment, optionally consuming the trailing semicolon.
 * Used by normal statements and by for(init; cond; step). */
static Node *parse_simple(int semi)
{
    if (tok_kind == 3 && (!strcmp(tok, "++") || !strcmp(tok, "--"))) {
        int inc = tok[0] == '+';
        char name[32];
        Node *load, *val, *as;
        next();
        if (tok_kind != 1) die("variable expected");
        strncpy(name, tok, sizeof(name) - 1);
        name[sizeof(name) - 1] = 0;
        next();
        if (accept(".")) {
            char member[32];
            read_field_path(member, sizeof member);
            load = node(N_MEMBER);
            load->hash = str_hash(name);
            load->field_off = text_add(member);
        } else if (accept("[")) {
            Node *idx = parse_expr();
            expect("]");
            if (accept(".")) {
                char member[32];
                read_field_path(member, sizeof member);
                load = node(N_MEMBER_INDEX);
                load->hash = str_hash(name);
                load->field_off = text_add(member);
                load->lhs =NODE_IDX( idx);
            } else {
                load = node(N_INDEX);
                load->hash = str_hash(name);
                load->lhs =NODE_IDX( idx);
            }
        } else {
            load = node(N_VAR);
            load->hash = str_hash(name);
        }
        val = mk_bin(inc ? N_ADD : N_SUB, load, mk_one());
        as = assign_from_load(load, val);
        if (semi) expect(";");
        return as;
    }
    if (is_kw("char")) {
        Node *n;
        next();
        if (tok_kind != 1) die("name expected");
        n = node(N_DECL);
        n->ctype = 1;
        n->hash = str_hash(tok);
        next();
        if (accept("[")) {
            if (tok_kind != 2) die("array length expected");
            n->alen = tok_num;
            n->ctype = 2;
            next();
            expect("]");
        }
        if (accept("=")) {
            if (n->ctype == 2) {
                if (tok_kind != 4) die("string initializer expected");
                {
                    Node *lit = node(N_STR);
                    lit->val = tok_num;
                    lit->alen = (int)strlen(strpool + tok_num);
                    next();
                    n->lhs =NODE_IDX( lit);
                }
            } else {
                n->lhs =NODE_IDX( parse_expr());
            }
        }
        if (semi) expect(";");
        return n;
    }
    if (is_kw("string")) {
        Node *n;
        next();
        if (tok_kind != 1) die("name expected");
        n = node(N_DECL);
        n->ctype = 3;
        n->hash = str_hash(tok);
        next();
        if (accept("="))
            n->lhs =NODE_IDX( parse_expr());
        if (semi) expect(";");
        return n;
    }
    if (is_kw("struct")) {
        int sid;
        Node *n;
        next();
        if (tok_kind != 1) die("struct type expected");
        sid = struct_lookup(tok);
        if (sid <= 0) die("unknown struct type");
        next();
        if (tok_kind != 1) die("variable name expected");
        n = node(N_DECL);
        n->stype = sid;
        n->hash = str_hash(tok);
        next();
        if (accept("[")) {
            if (tok_kind != 2) die("struct array length expected");
            n->alen = tok_num;
            next();
            expect("]");
        }
        if (semi) expect(";");
        return n;
    }
    if (is_kw("float")) {
        Node *n;
        next();
        if (tok_kind != 1) die("name expected");
        n = node(N_DECL);
        n->ftype = 1;
        n->hash = str_hash(tok);
        next();
        if (accept("="))
            n->lhs =NODE_IDX( parse_expr());
        if (semi) expect(";");
        return n;
    }
    if (is_kw("int")) {
        Node *n;
        next();
        if (tok_kind != 1) die("name expected");
        n = node(N_DECL);
        n->hash = str_hash(tok);
        next();
        if (accept("[")) {
            if (tok_kind != 2) die("array length expected");
            n->alen = tok_num;
            next();
            expect("]");
        }
        if (accept("=")) {
            if (n->alen) die("array initializer unsupported");
            n->lhs =NODE_IDX( parse_expr());
        }
        if (semi) expect(";");
        return n;
    }
    if (tok_kind == 1) {
        char name[32];
        strncpy(name, tok, sizeof(name) - 1);
        name[sizeof(name) - 1] = 0;
        next();
        if (accept(".")) {
            char member[32];
            read_field_path(member, sizeof member);
            if (accept("(")) {
                if (strchr(member, '.'))
                    die("method name cannot be dotted");
                Node *call = node(N_CALL);
                Node *base = node(N_VAR);
                uint16_t *p = &base->next;
                call->hash = str_hash(member);
                base->hash = str_hash(name);
                call->args =NODE_IDX( base);
                if (!accept(")")) {
                    for (;;) {
                        *p = NODE_IDX(parse_expr());
                        p = &nodes[*p].next;
                        if (accept(")")) break;
                        expect(",");
                    }
                }
                if (semi) expect(";");
                return call;
            }
            {
                Node *load = node(N_MEMBER);
                Node *tail;
                load->hash = str_hash(name);
                load->field_off = text_add(member);
                tail = parse_place_tail(load, semi);
                if (tail) {
                    if (semi) expect(";");
                    return tail;
                }
            }
            expect("=");
            {
                Node *n = node(N_ASSIGN_MEMBER);
                n->hash = str_hash(name);
                n->field_off = text_add(member);
                n->lhs =NODE_IDX( parse_expr());
                if (semi) expect(";");
                return n;
            }
        }
        if (accept("(")) {
            Node *n = node(N_CALL);
            n->hash = str_hash(name);
            if (!accept(")")) {
                uint16_t *p = &n->args;
                for (;;) {
                    *p = NODE_IDX(parse_expr());
                    p = &nodes[*p].next;
                    if (accept(")")) break;
                    expect(",");
                }
            }
            if (semi) expect(";");
            return n;
        }
        if (accept("[")) {
            Node *idx = parse_expr();
            expect("]");
            if (accept(".")) {
                char member[32];
                Node *n;
                read_field_path(member, sizeof member);
                {
                    Node *load = node(N_MEMBER_INDEX);
                    Node *tail;
                    load->hash = str_hash(name);
                    load->field_off = text_add(member);
                    load->lhs =NODE_IDX( idx);
                    tail = parse_place_tail(load, semi);
                    if (tail) {
                        if (semi) expect(";");
                        return tail;
                    }
                }
                expect("=");
                n = node(N_ASSIGN_MEMBER_INDEX);
                n->hash = str_hash(name);
                n->field_off = text_add(member);
                n->lhs =NODE_IDX( idx);
                n->rhs =NODE_IDX( parse_expr());
                if (semi) expect(";");
                return n;
            }
            {
                Node *load = node(N_INDEX);
                Node *tail;
                load->hash = str_hash(name);
                load->lhs =NODE_IDX( idx);
                tail = parse_place_tail(load, semi);
                if (tail) {
                    if (semi) expect(";");
                    return tail;
                }
            }
            {
                Node *n = node(N_ASSIGN_INDEX);
                n->hash = str_hash(name);
                n->lhs =NODE_IDX( idx);
                expect("=");
                n->rhs =NODE_IDX( parse_expr());
                if (semi) expect(";");
                return n;
            }
        }
        {
            Node *n = node(N_ASSIGN);
            Node *v = node(N_VAR);
            n->hash = str_hash(name);
            v->hash = str_hash(name);
            if (tok_kind == 3 &&
                (!strcmp(tok, "+=") || !strcmp(tok, "-=") ||
                 !strcmp(tok, "*=") || !strcmp(tok, "/=") ||
                 !strcmp(tok, "%="))) {
                char op = tok[0];
                Node *x;
                next();
                if (op == '+') x = node(N_ADD);
                else if (op == '-') x = node(N_SUB);
                else if (op == '*') x = node(N_MUL);
                else if (op == '/') x = node(N_DIV);
                else x = node(N_MOD);
                x->lhs =NODE_IDX( v);
                x->rhs =NODE_IDX( parse_expr());
                n->lhs =NODE_IDX( x);
            } else if (accept("++")) {
                Node *x = node(N_ADD);
                Node *one = node(N_NUM);
                one->val = 1;
                x->lhs =NODE_IDX( v);
                x->rhs =NODE_IDX( one);
                n->lhs =NODE_IDX( x);
            } else if (accept("--")) {
                Node *x = node(N_SUB);
                Node *one = node(N_NUM);
                one->val = 1;
                x->lhs =NODE_IDX( v);
                x->rhs =NODE_IDX( one);
                n->lhs =NODE_IDX( x);
            } else {
                expect("=");
                n->lhs =NODE_IDX( parse_expr());
            }
            if (semi) expect(";");
            return n;
        }
    }
    die("statement expected");
    return NULL;
}

static Node *parse_stmt(void)
{
    if (accept("{")) {
        Node *b = node(N_BLOCK);
        uint16_t *p = &b->body;
        while (!accept("}")) {
            if (tok_kind == 0) die("unterminated block");
            *p = NODE_IDX(parse_stmt());
            p = &nodes[*p].next;
        }
        return b;
    }
    if (is_kw("print")) {
        next(); expect("(");
        Node *n = node(N_PRINT);
        n->lhs =NODE_IDX( parse_expr());
        expect(")");
        expect(";");
        return n;
    }
    if (is_kw("printf")) {
        next(); expect("(");
        if (tok_kind != 4) die("printf format string expected");
        Node *n = node(N_PRINTF);
        n->val = tok_num;
        n->alen = (int)strlen(strpool + tok_num);
        next();
        if (accept(","))
            n->args =NODE_IDX( parse_expr());
        expect(")");
        expect(";");
        return n;
    }
    if (is_kw("puts")) {
        next(); expect("(");
        if (tok_kind != 4) die("string expected");
        Node *n = node(N_PUTS);
        n->val = tok_num;
        n->alen = (int)strlen(strpool + tok_num);
        next();
        expect(")");
        expect(";");
        return n;
    }
    if (is_kw("return")) {
        next();
        Node *n = node(N_RETURN);
        n->lhs =NODE_IDX( parse_expr());
        expect(";");
        return n;
    }
    if (is_kw("if")) {
        next(); expect("(");
        Node *n = node(N_IF);
        n->cond =NODE_IDX( parse_expr()); expect(")");
        n->then =NODE_IDX( parse_stmt());
        if (is_kw("else")) { next(); n->els =NODE_IDX( parse_stmt()); }
        return n;
    }
    if (is_kw("while")) {
        next(); expect("(");
        Node *n = node(N_WHILE);
        n->cond =NODE_IDX( parse_expr()); expect(")");
        n->body =NODE_IDX( parse_stmt());
        return n;
    }
    if (is_kw("break")) {
        next(); expect(";");
        return node(N_BREAK);
    }
    if (is_kw("continue")) {
        next(); expect(";");
        return node(N_CONTINUE);
    }
    if (is_kw("switch")) {
        Node *n = node(N_SWITCH);
        uint16_t *tail;
        next(); expect("(");
        n->lhs =NODE_IDX( parse_expr());
        expect(")");
        expect("{");
        tail = &n->body;
        while (!accept("}")) {
            Node *c;
            int isdef = 0, cval = 0;
            uint16_t *st;
            if (is_kw("case")) {
                next();
                cval = parse_const_expr();
                expect(":");
            } else if (is_kw("default")) {
                next();
                expect(":");
                isdef = 1;
            } else {
                die("case/default expected");
            }
            c = node(N_CASE);
            c->val = cval;
            c->stype = isdef;
            st = &c->body;
            while (!is_kw("case") && !is_kw("default") &&
                   !(tok_kind == 3 && !strcmp(tok, "}"))) {
                if (tok_kind == 0) die("unterminated switch");
                *st = NODE_IDX(parse_stmt());
                st = &nodes[*st].next;
            }
            *tail = NODE_IDX(c);
            tail = &c->next;
        }
        return n;
    }
    if (is_kw("do")) {
        Node *n = node(N_DO);
        next();
        n->body =NODE_IDX( parse_stmt());
        if (!is_kw("while")) die("while expected after do");
        next(); expect("(");
        n->cond =NODE_IDX( parse_expr());
        expect(")");
        expect(";");
        return n;
    }
    if (is_kw("for")) {
        Node *n = node(N_FOR);
        next(); expect("(");
        if (accept(";")) n->lhs =NODE_IDX( NULL);
        else { n->lhs =NODE_IDX( parse_simple(0)); expect(";"); }
        if (accept(";")) n->cond =NODE_IDX( NULL);
        else { n->cond =NODE_IDX( parse_expr()); expect(";"); }
        if (accept(")")) n->rhs =NODE_IDX( NULL);
        else { n->rhs =NODE_IDX( parse_simple(0)); expect(")"); }
        n->body =NODE_IDX( parse_stmt());
        return n;
    }
    return parse_simple(1);
}

static int emit(int op, int a, int b, int c, int d)
{
    if (nir >= IR_MAX) die("RIR full");
    ir[nir] = (RIR){ op, a, b, c, d };
    return nir++;
}

static int func_lookup(const char *name)
{
    for (int i = 0; i < nfuncs; i++)
        if (!strcmp(sig_name(i), name)) return i;
    return -1;
}

static int func_lookup_hash(NameId h)
{
    for (int i = 0; i < nfuncs; i++)
        if (str_hash(sig_name(i)) == h) return i;
    return -1;
}

/* Native ids shared with rvm and rcc: numbered in rir8.h. */

static int native_lookup_hash(NameId h, int *nargs, int *hasret)
{
    static const struct { const char *name; int id, nargs, hasret; } tab[] = {
        { "gpio_count", NAT_GPIO_COUNT, 0, 1 },
        { "gpio_mode",  NAT_GPIO_MODE,  2, 0 },
        { "gpio_write", NAT_GPIO_WRITE, 2, 0 },
        { "gpio_read",  NAT_GPIO_READ,  1, 1 },
        { "adc_count",  NAT_ADC_COUNT,  0, 1 },
        { "adc_read",   NAT_ADC_READ,   1, 1 },
        { "pwm_count",  NAT_PWM_COUNT,  0, 1 },
        { "pwm_set",    NAT_PWM_SET,    3, 0 },
        { "pwm_off",    NAT_PWM_OFF,    1, 0 },
        { "sleep",      NAT_SLEEP,      1, 0 },
        { "uptime",     NAT_UPTIME,     0, 1 },
        { "run",        NAT_RUN,        1, 1 },
        { "open",       NAT_OPEN,       1, 1 },
        { "create",     NAT_CREATE,     1, 1 },
        { "read",       NAT_READ,       3, 1 },
        { "write",      NAT_WRITE,      3, 1 },
        { "close",      NAT_CLOSE,      1, 1 },
        { "unlink",     NAT_UNLINK,     1, 1 },
        { "capture",    NAT_CAPTURE,    3, 1 },
        { "readdir",    NAT_READDIR,    3, 1 },
        { "isdir",      NAT_ISDIR,      1, 1 },
        { "yield",      NAT_YIELD,      0, 1 },
        { "ready",      NAT_READY,      1, 1 },
        { "argc",       NAT_ARGC,       0, 1 },
        { "argv",       NAT_ARGV,       1, 1 },
    };
    for (unsigned i = 0; i < sizeof(tab) / sizeof(tab[0]); i++)
        if (str_hash(tab[i].name) == h) {
            *nargs = tab[i].nargs;
            *hasret = tab[i].hasret;
            return tab[i].id;
        }
    return -1;
}

/* Reserve registers for every local declaration in the function body. */
static void declare_locals(Node *n)
{
    for (; n; n = NODE_AT(n->next)) {
        /* Diagnostics from sym_add* should name the declaration, not the
         * end of the function after the whole body was parsed. */
        int saved_line = src_line;

        src_line = n->line;
        switch (n->kind) {
        case N_BLOCK:
            declare_locals(NODE_AT(n->body));
            break;
        case N_DECL:
            if (n->ctype == 2) sym_add_char_array(text_at((uint32_t)n->hash), n->alen, 0);
            else if (n->ctype == 3) sym_add_string(text_at((uint32_t)n->hash), 0);
            else if (n->ctype == 1) sym_add_char(text_at((uint32_t)n->hash), 0);
            else if (n->stype > 0) {
                if (n->alen > 0) sym_add_struct_array(text_at((uint32_t)n->hash), n->stype, n->alen, 0);
                else sym_add_struct(text_at((uint32_t)n->hash), n->stype, 0);
            }
            else if (n->ftype) sym_add_float(text_at((uint32_t)n->hash), 0);
            else if (n->alen > 0) sym_add_array(text_at((uint32_t)n->hash), n->alen, 0);
            else sym_add(text_at((uint32_t)n->hash), 0);
            break;
        case N_IF:
            declare_locals(NODE_AT(n->then));
            declare_locals(NODE_AT(n->els));
            break;
        case N_WHILE:
            declare_locals(NODE_AT(n->body));
            break;
        case N_DO:
            declare_locals(NODE_AT(n->body));
            break;
        case N_SWITCH:
            for (Node *c = NODE_AT(n->body); c; c = NODE_AT(c->next))
                declare_locals(NODE_AT(c->body));
            break;
        case N_FOR:
            declare_locals(NODE_AT(n->lhs));
            declare_locals(NODE_AT(n->rhs));
            declare_locals(NODE_AT(n->body));
            break;
        default:
            break;
        }
        src_line = saved_line;
    }
}

static int gen_expr_into(Node *n, int dst);
static int gen_expr(Node *n);

/* A value that can be used in place, without copying a plain local. */
static int node_float_hint(Node *n)
{
    if (!n) return 0;
    if (n->kind == N_NUM) return n->ftype ? 1 : 0;
    if (n->kind == N_STR) return -1;
    if (n->kind == N_VAR) {
        Sym *s = sym_find_hash(n->hash);
        if (s && (s->is_string || s->is_char_array)) return -1;
        return (s && s->is_float) ? 1 : 0;
    }
    if (n->kind == N_INDEX || n->kind == N_MEMBER) return 0;
    if (n->kind == N_AND || n->kind == N_OR) return 0;
    if (n->kind == N_ADD || n->kind == N_SUB || n->kind == N_MUL ||
        n->kind == N_DIV || n->kind == N_MOD ||
        n->kind == N_LT || n->kind == N_GT || n->kind == N_EQ ||
        n->kind == N_NE || n->kind == N_LE || n->kind == N_GE) {
        int l = node_float_hint(NODE_AT(n->lhs)), r = node_float_hint(NODE_AT(n->rhs));
        if (l == 1 || r == 1) return 1;
        if (l == 0 && r == 0) return 0;
    }
    return -1;   /* composite: the result type is known after codegen */
}

static int coerce_to(int v, int from, int to)
{
    int d;
    if (from == 2 || to == 2)
        die("string used as a number");
    if (from == to) return v;
    d = new_temp();
    emit(to ? R_SHLI : R_SHRI, v, 16, 0, d);
    return d;
}

static int gen_value(Node *n)
{
    if (n->kind == N_VAR) {
        Sym *s = sym_find_hash(n->hash);
        if (!s) {
            int v;
            if (const_lookup_hash(n->hash, &v)) {
                int d = new_temp();
                emit(R_CONST, v, 0, 0, d);
                last_type = 0;
                return d;
            }
            die_node(n, "unknown variable");
        }
        if (s->is_char_array) {
            int d = new_temp();
            emit(R_CONST, s->offset, 0, 0, d);
            last_type = 2;
            return d;
        }
        if (s->is_string) {
            int d;
            if (!s->global) {
                last_type = 2;
                return s->reg;
            }
            d = new_temp();
            emit(R_LOADG, s->offset, 0, 0, d);
            last_type = 2;
            return d;
        }
        if (s->is_char) {
            int d;
            if (!s->global) {
                last_type = 0;
                return s->reg;
            }
            d = new_temp();
            emit(R_LOADG, s->offset, 0, 0, d);
            last_type = 0;
            return d;
        }
        if (s->is_array) die_node(n, "array used as value");
        if (s->is_struct) {
            int d;
            last_type = 0;
            if (s->is_param) return s->reg;
            d = new_temp();
            emit(R_CONST, s->offset, 0, 0, d);
            return d;
        }
        if (!s->global) {
            last_type = s->is_float;
            return s->reg;
        }
    }
    return gen_expr(n);
}

/* Base register of a struct object, or of one element when idx >= 0. */
static int struct_base(Sym *s, int idx)
{
    if (idx < 0) {
        int d;
        if (s->is_param) return s->reg;
        d = new_temp();
        emit(R_CONST, s->offset, 0, 0, d);
        return d;
    }
    {
        int nf = structs[s->stype - 1].size;
        int t = new_temp();
        emit(R_MULI, idx, nf, 0, t);
        emit(R_ADDI, t, s->offset, 0, t);
        return t;
    }
}

static int node_struct_type(Node *n)
{
    if (!n) return 0;
    if (n->kind == N_VAR) {
        Sym *s = sym_find_hash(n->hash);
        return (s && s->is_struct) ? s->stype : 0;
    }
    if (n->kind == N_MEMBER || n->kind == N_MEMBER_INDEX) {
        Sym *s = sym_find_hash(n->hash);
        int off;
        if (!s || !s->is_struct) return 0;
        return struct_path(s->stype, text_at(n->field_off), &off);
    }
    if (n->kind == N_CALL) {
        int fid = func_lookup_hash(n->hash);
        return fid >= 0 ? sigs[fid].rtype_struct : 0;
    }
    return 0;
}

/* Emit a register holding the word base of a struct-valued expression. */
static int gen_struct_ref(Node *n)
{
    Sym *s;
    int poff, ptype;

    if (n->kind == N_VAR) {
        s = sym_find_hash(n->hash);
        if (!s || !s->is_struct) die_node(n, "struct value expected");
        if (s->is_param) return s->reg;
        {
            int d = new_temp();
            emit(R_CONST, s->offset, 0, 0, d);
            return d;
        }
    }
    if (n->kind == N_MEMBER) {
        s = sym_find_hash(n->hash);
        if (!s || !s->is_struct) die_node(n, "struct value expected");
        ptype = struct_path(s->stype, text_at(n->field_off), &poff);
        if (ptype <= 0) die_node(n, "field is not a struct");
        {
            int base = s->is_param ? s->reg : new_temp();
            if (!s->is_param) emit(R_CONST, s->offset, 0, 0, base);
            if (poff) {
                int t = new_temp();
                emit(R_ADDI, base, poff, 0, t);
                return t;
            }
            return base;
        }
    }
    if (n->kind == N_MEMBER_INDEX) {
        int idx, base;
        s = sym_find_hash(n->hash);
        if (!s || !s->is_struct || !s->is_array) die_node(n, "struct array expected");
        ptype = struct_path(s->stype, text_at(n->field_off), &poff);
        if (ptype <= 0) die_node(n, "field is not a struct");
        idx = gen_value(NODE_AT(n->lhs));
        idx = coerce_to(idx, last_type, 0);
        emit(R_BOUNDS, idx, s->alen, 0, 0);
        base = struct_base(s, idx);
        if (poff) {
            int t = new_temp();
            emit(R_ADDI, base, poff, 0, t);
            return t;
        }
        return base;
    }
    die_node(n, "struct value expected");
    return 0;
}

static int member_base(Sym *s, int poff)
{
    int base;

    if (s->is_param) {
        if (!poff)
            return s->reg;
        base = new_temp();
        emit(R_ADDI, s->reg, poff, 0, base);
        return base;
    }
    base = new_temp();
    emit(R_CONST, s->offset + poff, 0, 0, base);
    return base;
}

static void copy_struct_words(int dstbase, int srcbase, int nw)
{
    for (int i = 0; i < nw; i++) {
        int v = new_temp();
        emit(R_LOADD, srcbase, i, 0, v);
        emit(R_STORED, dstbase, i, v, 0);
    }
}

static void emit_struct_call(int fid, Node *args, int dstbase)
{
    int argc = 0;
    int av[16];

    for (Node *p = args; p; p = NODE_AT(p->next)) {
        int v, pt;
        if (argc >= sigs[fid].nparams)
            die_node(p, "too many arguments");
        if (argc >= 16)
            die_node(p, "too many arguments");
        pt = sigs[fid].ptype[argc];
        if (pt > 0) {
            v = gen_struct_ref(p);
        } else {
            v = gen_value(p);
            if (pt == -2) {
                if (last_type != 2)
                    die_node(p, "string argument expected");
            } else {
                v = coerce_to(v, last_type, pt < 0 ? 1 : 0);
            }
        }
        av[argc++] = v;
    }
    if (argc != sigs[fid].nparams)
        die_node(args, "wrong argument count");
    if (argc >= 16)
        die_node(args, "too many arguments");
    av[argc++] = dstbase;
    for (int i = 0; i < argc; i++)
        emit(R_ARG, i, av[i], 0, 0);
    emit(R_CALL, fid, new_temp(), argc, 0);
}

static Node *arg_at(Node *a, int i)
{
    while (a && i-- > 0)
        a = NODE_AT(a->next);
    return a;
}

static int arg_count(Node *a)
{
    int n = 0;
    for (; a; a = NODE_AT(a->next))
        n++;
    return n;
}

/* Emit a value that denotes an arena offset: a literal, a char array, a
 * string variable, or a call that returns a string. */
static int gen_string_value(Node *n)
{
    Sym *s;
    int v;

    if (n->kind == N_STR) {
        v = new_temp();
        emit(R_CONST, arena_literal(n->val), 0, 0, v);
        last_type = 2;
        return v;
    }
    if (n->kind == N_VAR) {
        s = sym_find_hash(n->hash);
        if (s && s->is_char_array) {
            v = new_temp();
            emit(R_CONST, s->offset, 0, 0, v);
            last_type = 2;
            return v;
        }
        if (s && s->is_string) {
            if (!s->global) {
                last_type = 2;
                return s->reg;
            }
            v = new_temp();
            emit(R_LOADG, s->offset, 0, 0, v);
            last_type = 2;
            return v;
        }
    }
    v = gen_value(n);
    if (last_type != 2)
        die_node(n, "string expression expected");
    return v;
}

static int arith_op(int kind)
{
    switch (kind) {
    case N_ADD: return R_ADD;
    case N_SUB: return R_SUB;
    case N_MUL: return R_MUL;
    case N_DIV: return R_DIV;
    case N_MOD: return R_MOD;
    case N_LT:  return R_LT;
    case N_GT:  return R_GT;
    case N_EQ:  return R_EQ;
    case N_NE:  return R_NE;
    case N_LE:  return R_LE;
    case N_GE:  return R_GE;
    default:    return R_EQ;
    }
}

static int gen_expr(Node *n)
{
    return gen_expr_into(n, new_temp());
}

static int gen_expr_into(Node *n, int dst)
{
    int a, b;
    Sym *s;

    switch (n->kind) {
    case N_NUM:
        emit(R_CONST, n->val, 0, 0, dst);
        last_type = n->ftype;
        return dst;
    case N_VAR:
        s = sym_find_hash(n->hash);
        if (!s) {
            int v;
            if (const_lookup_hash(n->hash, &v)) {
                emit(R_CONST, v, 0, 0, dst);
                last_type = 0;
                return dst;
            }
            die_node(n, "unknown variable");
        }
        if (s->is_char_array) {
            emit(R_CONST, s->offset, 0, 0, dst);
            last_type = 2;
            return dst;
        }
        if (s->is_string) {
            if (s->global)
                emit(R_LOADG, s->offset, 0, 0, dst);
            else if (s->reg != dst)
                emit(R_MOV, s->reg, 0, 0, dst);
            last_type = 2;
            return dst;
        }
        if (s->is_char) {
            if (s->global)
                emit(R_LOADG, s->offset, 0, 0, dst);
            else if (s->reg != dst)
                emit(R_MOV, s->reg, 0, 0, dst);
            last_type = 0;
            return dst;
        }
        if (s->is_array) die_node(n, "array used as value");
        if (s->is_struct) die_node(n, "struct used as scalar");
        if (s->global) {
            emit(R_LOADG, s->offset, 0, 0, dst);
        } else if (s->reg != dst) {
            emit(R_MOV, s->reg, 0, 0, dst);
        }
        last_type = s->is_float;
        return dst;
    case N_INDEX:
        s = sym_find_hash(n->hash);
        if (!s) die_node(n, "unknown array");
        if (s->is_argv) {
            a = gen_value(NODE_AT(n->lhs));
            a = coerce_to(a, last_type, 0);
            emit(R_ARG, 0, a, 0, 0);
            emit(R_NATIVEC, NAT_ARGV, dst, 0, 0);
            last_type = 2;
            return dst;
        }
        if (s->is_char_array) {
            a = gen_value(NODE_AT(n->lhs));
            a = coerce_to(a, last_type, 0);
            emit(R_BOUNDS, a, s->alen, 0, 0);
            emit(R_LOADB, s->offset, a, 0, dst);
            last_type = 0;
            return dst;
        }
        if (!s->is_array) die_node(n, "array expected");
        if (s->is_struct) die_node(n, "struct array element needs a field");
        a = gen_value(NODE_AT(n->lhs));
        a = coerce_to(a, last_type, 0);
        emit(R_LOADA, s->offset, a, s->alen, dst);
        last_type = 0;
        return dst;
    case N_MEMBER: {
        int poff, ptype;
        s = sym_find_hash(n->hash);
        if (!s || !s->is_struct) die_node(n, "struct variable expected");
        ptype = struct_path(s->stype, text_at(n->field_off), &poff);
        if (ptype != 0)
            die_node(n, "struct field used as scalar");
        if (s->is_param) emit(R_LOADD, s->reg, poff, 0, dst);
        else emit(R_LOADG, s->offset + poff, 0, 0, dst);
        last_type = 0;
        return dst;
    }
    case N_ASSIGN_MEMBER: {
        int poff, ptype;
        s = sym_find_hash(n->hash);
        if (!s || !s->is_struct) die_node(n, "struct variable expected");
        ptype = struct_path(s->stype, text_at(n->field_off), &poff);
        if (ptype > 0) {
            int base = member_base(s, poff), fid, src;
            if (NODE_AT(n->lhs)->kind == N_CALL) {
                fid = func_lookup_hash(NODE_AT(n->lhs)->hash);
                if (fid < 0 || sigs[fid].rtype_struct != ptype)
                    die_node(n, "struct-returning function expected");
                emit_struct_call(fid, NODE_AT(NODE_AT(n->lhs)->args), base);
            } else {
                if (node_struct_type(NODE_AT(n->lhs)) != ptype)
                    die_node(n, "struct type mismatch");
                src = gen_struct_ref(NODE_AT(n->lhs));
                copy_struct_words(base, src, structs[ptype - 1].size);
            }
            last_type = 0;
            return 0;
        }
        a = gen_value(NODE_AT(n->lhs));
        a = coerce_to(a, last_type, 0);
        if (s->is_param) emit(R_STORED, s->reg, poff, a, 0);
        else emit(R_STOREG, s->offset + poff, a, 0, 0);
        last_type = 0;
        return a;
    }
    case N_MEMBER_INDEX: {
        int poff, ptype, base;
        s = sym_find_hash(n->hash);
        if (!s || !s->is_struct || !s->is_array) die_node(n, "struct array expected");
        ptype = struct_path(s->stype, text_at(n->field_off), &poff);
        if (ptype != 0)
            die_node(n, "struct field used as scalar");
        a = gen_value(NODE_AT(n->lhs));
        a = coerce_to(a, last_type, 0);
        emit(R_BOUNDS, a, s->alen, 0, 0);
        base = struct_base(s, a);
        emit(R_LOADD, base, poff, 0, dst);
        last_type = 0;
        return dst;
    }
    case N_ASSIGN_MEMBER_INDEX: {
        int poff, ptype, base;
        s = sym_find_hash(n->hash);
        if (!s || !s->is_struct || !s->is_array) die_node(n, "struct array expected");
        ptype = struct_path(s->stype, text_at(n->field_off), &poff);
        a = gen_value(NODE_AT(n->lhs));
        a = coerce_to(a, last_type, 0);
        emit(R_BOUNDS, a, s->alen, 0, 0);
        base = struct_base(s, a);
        if (poff) {
            int t = new_temp();
            emit(R_ADDI, base, poff, 0, t);
            base = t;
        }
        if (ptype > 0) {
            int fid, src;
            if (NODE_AT(n->rhs)->kind == N_CALL) {
                fid = func_lookup_hash(NODE_AT(n->rhs)->hash);
                if (fid < 0 || sigs[fid].rtype_struct != ptype)
                    die_node(n, "struct-returning function expected");
                emit_struct_call(fid, NODE_AT(NODE_AT(n->rhs)->args), base);
            } else {
                if (node_struct_type(NODE_AT(n->rhs)) != ptype)
                    die_node(n, "struct type mismatch");
                src = gen_struct_ref(NODE_AT(n->rhs));
                copy_struct_words(base, src, structs[ptype - 1].size);
            }
            last_type = 0;
            return 0;
        }
        b = gen_value(NODE_AT(n->rhs));
        b = coerce_to(b, last_type, 0);
        emit(R_STORED, base, 0, b, 0);
        last_type = 0;
        return b;
    }
    case N_ASSIGN:
        s = sym_find_hash(n->hash);
        if (!s) die_node(n, "unknown variable");
        if (s->is_struct) {
            int nf, i, srcbase, stype, fid;
            if (s->is_array) die_node(n, "struct assignment target");
            if (NODE_AT(n->lhs)->kind == N_CALL) {
                fid = func_lookup_hash(NODE_AT(n->lhs)->hash);
                if (fid < 0 || sigs[fid].rtype_struct != s->stype)
                    die_node(n, "struct-returning function expected");
                srcbase = s->is_param ? s->reg : new_temp();
                if (!s->is_param)
                    emit(R_CONST, s->offset, 0, 0, srcbase);
                emit_struct_call(fid, NODE_AT(NODE_AT(n->lhs)->args), srcbase);
                last_type = 0;
                return 0;
            }
            if (s->is_param) die_node(n, "struct assignment target");
            stype = node_struct_type(NODE_AT(n->lhs));
            if (stype != s->stype)
                die_node(n, "struct type mismatch");
            srcbase = gen_struct_ref(NODE_AT(n->lhs));
            nf = structs[s->stype - 1].size;
            for (i = 0; i < nf; i++) {
                int v = new_temp();
                emit(R_LOADD, srcbase, i, 0, v);
                emit(R_STOREG, s->offset + i, v, 0, 0);
            }
            last_type = 0;
            return 0;
        }
        if (s->is_char_array)
            die_node(n, "char array assignment; use strlcpy");
        if (s->is_string) {
            a = gen_value(NODE_AT(n->lhs));
            if (last_type != 2)
                die_node(n, "string value expected");
            if (s->global)
                emit(R_STOREG, s->offset, a, 0, 0);
            else if (a != s->reg)
                emit(R_MOV, a, 0, 0, s->reg);
            last_type = 2;
            return a;
        }
        if (s->is_array) die_node(n, "scalar assignment expected");
        if (s->global) {
            a = gen_value(NODE_AT(n->lhs));
            a = coerce_to(a, last_type, s->is_float);
            emit(R_STOREG, s->offset, a, 0, 0);
            last_type = s->is_float;
            return a;
        }
        if (!s->is_float && node_float_hint(NODE_AT(n->lhs)) == 0) {
            a = gen_expr_into(NODE_AT(n->lhs), s->reg);
            last_type = 0;
            return s->reg;
        }
        a = gen_value(NODE_AT(n->lhs));
        a = coerce_to(a, last_type, s->is_float);
        if (a != s->reg) emit(R_MOV, a, 0, 0, s->reg);
        last_type = s->is_float;
        return s->reg;
    case N_ASSIGN_INDEX:
        s = sym_find_hash(n->hash);
        if (!s) die_node(n, "unknown array");
        if (s->is_char_array) {
            a = gen_value(NODE_AT(n->lhs));
            a = coerce_to(a, last_type, 0);
            emit(R_BOUNDS, a, s->alen, 0, 0);
            b = gen_value(NODE_AT(n->rhs));
            b = coerce_to(b, last_type, 0);
            emit(R_STOREB, s->offset, a, b, 0);
            last_type = 0;
            return b;
        }
        if (!s->is_array) die_node(n, "array assignment expected");
        if (s->is_struct) die_node(n, "struct array element needs a field");
        a = gen_value(NODE_AT(n->lhs));
        a = coerce_to(a, last_type, 0);
        if (NODE_AT(n->rhs)->kind == N_NUM && !NODE_AT(n->rhs)->ftype) {
            if (NODE_AT(n->rhs)->val < -32768 || NODE_AT(n->rhs)->val > 32767) {
                int t = new_temp();
                emit(R_CONST, NODE_AT(n->rhs)->val, 0, 0, t);
                emit(R_STOREA, s->offset, a, t, s->alen);
            } else {
                emit(R_STOREA_I, s->offset, a, NODE_AT(n->rhs)->val, s->alen);
            }
        } else {
            b = gen_value(NODE_AT(n->rhs));
            b = coerce_to(b, last_type, 0);
            emit(R_STOREA, s->offset, a, b, s->alen);
        }
        last_type = 0;
        return a;
    case N_PRINT:
        a = gen_value(NODE_AT(n->lhs));
        if (last_type == 2)
            emit(R_PRINTSTR, a, 0, 0, 0);
        else
            emit(last_type ? R_PRINTFIX : R_PRINT, a, 0, 0, 0);
        return a;
    case N_CALL: {
        int argc = 0, fid, nid, nargs, hasret;
        NameId h = n->hash;

        if (hash_is(h, "strlen") || hash_is(h, "atoi") ||
            hash_is(h, "strcmp") || hash_is(h, "strlcpy") ||
            hash_is(h, "strlcat")) {
            int want = hash_is(h, "strcmp") ? 2 :
                       (hash_is(h, "strlcpy") || hash_is(h, "strlcat")) ? 3 : 1;
            if (arg_count(NODE_AT(n->args)) != want)
                die_node(n, "wrong string builtin argument count");
            if (hash_is(h, "strlen")) {
                int s = gen_string_value(arg_at(NODE_AT(n->args), 0));
                emit(R_STRLEN, s, 0, 0, dst);
            } else if (hash_is(h, "atoi")) {
                int s = gen_string_value(arg_at(NODE_AT(n->args), 0));
                emit(R_ATOI, s, 0, 0, dst);
            } else if (hash_is(h, "strcmp")) {
                int s0 = gen_string_value(arg_at(NODE_AT(n->args), 0));
                int s1 = gen_string_value(arg_at(NODE_AT(n->args), 1));
                emit(R_STRCMP, s0, s1, 0, dst);
            } else {
                int d = gen_string_value(arg_at(NODE_AT(n->args), 0));
                int s = gen_string_value(arg_at(NODE_AT(n->args), 1));
                int cap = gen_value(arg_at(NODE_AT(n->args), 2));
                cap = coerce_to(cap, last_type, 0);
                emit(hash_is(h, "strlcpy") ? R_STRCPY : R_STRCAT,
                     d, s, cap, dst);
            }
            last_type = 0;
            return dst;
        }

        nid = native_lookup_hash(n->hash, &nargs, &hasret);
        if (nid >= 0) {
            int a0 = -1, a1 = -1, a2 = -1;
            /* Bit i: argument i is a string (an arena offset), not an int.
             * Paths are argument 0; read/write take the buffer as argument 1. */
            int strargs = 0;
            switch (nid) {
            case NAT_RUN: case NAT_OPEN: case NAT_CREATE: case NAT_UNLINK:
                strargs = 1;
                break;
            case NAT_READ: case NAT_WRITE:
                strargs = 2;
                break;
            case NAT_CAPTURE:
                strargs = 3;    /* path + buffer */
                break;
            case NAT_ISDIR:
                strargs = 1;
                break;
            case NAT_READDIR:
                strargs = 2;    /* name buffer */
                break;
            }
            for (Node *p = NODE_AT(n->args); p; p = NODE_AT(p->next)) {
                int v = gen_value(p);
                if (strargs & (1 << argc)) {
                    if (last_type != 2)
                        die_node(p, "string argument expected");
                } else {
                    v = coerce_to(v, last_type, 0);
                }
                if (argc == 0) a0 = v;
                else if (argc == 1) a1 = v;
                else if (argc == 2) a2 = v;
                argc++;
            }
            if (argc != nargs) die_node(n, "native argument count");
            if (nid >= NAT_OPEN) {
                /* Three arguments plus a result do not fit NATIVER; stage them
                 * in the shared argument buffer and use the NATIVEC form. */
                if (nargs > 0) emit(R_ARG, 0, a0, 0, 0);
                if (nargs > 1) emit(R_ARG, 1, a1, 0, 0);
                if (nargs > 2) emit(R_ARG, 2, a2, 0, 0);
                emit(R_NATIVEC, nid, hasret ? dst : -1, 0, 0);
            } else if (hasret) {
                emit(R_NATIVER, nid, a0, a1, dst);
            } else {
                emit(R_NATIVE, nid, a0, a1, a2);
            }
            last_type = nid == NAT_ARGV ? 2 : 0;
            return dst;
        }
        fid = func_lookup_hash(n->hash);
        if (fid < 0) die_node(n, "unknown function");
        if (sigs[fid].rtype_struct > 0)
            die_node(n, "struct-returning call needs an assignment target");
        {
            int av[16];
            for (Node *p = NODE_AT(n->args); p; p = NODE_AT(p->next)) {
                int v, to, pt;
                if (argc >= sigs[fid].nparams) die_node(n, "too many arguments");
                if (argc >= 16) die_node(n, "too many arguments");
                pt = sigs[fid].ptype[argc];
                if (pt > 0) {
                    v = gen_struct_ref(p);
                } else {
                    v = gen_value(p);
                    if (pt == -2) {
                        if (last_type != 2)
                            die_node(p, "string argument expected");
                    } else {
                        to = pt < 0 ? 1 : 0;
                        if (to >= 0) v = coerce_to(v, last_type, to);
                    }
                }
                av[argc++] = v;
            }
            if (argc != sigs[fid].nparams) die_node(n, "wrong argument count");
            for (int i = 0; i < argc; i++)
                emit(R_ARG, i, av[i], 0, 0);
        }
        emit(R_CALL, fid, dst, argc, 0);
        last_type = sigs[fid].rtype;
        return dst;
    }
    case N_STR: {
        int off = arena_literal(n->val);
        emit(R_CONST, off, 0, 0, dst);
        last_type = 2;
        return dst;
    }
    case N_PRINTF:
    case N_PUTS:
        die_node(n, "printf/puts not allowed in expression");
    case N_AND: {
        int j1, j2, jend;
        a = gen_value(NODE_AT(n->lhs));
        if (last_type == 2)
            die_node(n, "string in logical expression");
        j1 = emit(R_JZ, a, 0, 0, 0);
        b = gen_value(NODE_AT(n->rhs));
        if (last_type == 2)
            die_node(n, "string in logical expression");
        j2 = emit(R_JZ, b, 0, 0, 0);
        emit(R_CONST, 1, 0, 0, dst);
        jend = emit(R_JMP, 0, 0, 0, 0);
        ir[j1].b = nir;
        ir[j2].b = nir;
        emit(R_CONST, 0, 0, 0, dst);
        ir[jend].a = nir;
        last_type = 0;
        return dst;
    }
    case N_OR: {
        int j1, jend1, j2, jend2;
        a = gen_value(NODE_AT(n->lhs));
        if (last_type == 2)
            die_node(n, "string in logical expression");
        j1 = emit(R_JZ, a, 0, 0, 0);
        emit(R_CONST, 1, 0, 0, dst);
        jend1 = emit(R_JMP, 0, 0, 0, 0);
        ir[j1].b = nir;
        b = gen_value(NODE_AT(n->rhs));
        if (last_type == 2)
            die_node(n, "string in logical expression");
        j2 = emit(R_JZ, b, 0, 0, 0);
        emit(R_CONST, 1, 0, 0, dst);
        jend2 = emit(R_JMP, 0, 0, 0, 0);
        ir[j2].b = nir;
        emit(R_CONST, 0, 0, 0, dst);
        ir[jend1].a = nir;
        ir[jend2].a = nir;
        last_type = 0;
        return dst;
    }
    case N_ADD: case N_SUB: case N_MUL: case N_DIV: case N_MOD:
    case N_LT: case N_GT: case N_EQ: case N_NE: case N_LE: case N_GE:
        /* Destination hint removes the temporary + MOV around assignments.
         * Immediate forms are kept for definitely-int operands. */
        if (node_float_hint(NODE_AT(n->lhs)) == 0 && node_float_hint(NODE_AT(n->rhs)) == 0 &&
            NODE_AT(n->rhs)->kind == N_NUM && !NODE_AT(n->rhs)->ftype &&
            (n->kind == N_ADD || n->kind == N_SUB || n->kind == N_MUL)) {
            a = gen_value(NODE_AT(n->lhs));
            if (n->kind == N_ADD && NODE_AT(n->rhs)->val == 1)
                emit(R_INC, a, 0, 0, dst);
            else if (n->kind == N_SUB && NODE_AT(n->rhs)->val == 1)
                emit(R_DEC, a, 0, 0, dst);
            else
                emit(n->kind == N_ADD ? R_ADDI : n->kind == N_SUB ? R_SUBI : R_MULI,
                     a, NODE_AT(n->rhs)->val, 0, dst);
            last_type = 0;
            return dst;
        }
        if (node_float_hint(NODE_AT(n->lhs)) == 0 && node_float_hint(NODE_AT(n->rhs)) == 0 &&
            NODE_AT(n->lhs)->kind == N_NUM && !NODE_AT(n->lhs)->ftype &&
            (n->kind == N_ADD || n->kind == N_MUL)) {
            b = gen_value(NODE_AT(n->rhs));
            emit(n->kind == N_ADD ? R_ADDI : R_MULI, b, NODE_AT(n->lhs)->val, 0, dst);
            last_type = 0;
            return dst;
        }
        a = gen_value(NODE_AT(n->lhs));
        {
            int at = last_type;
            b = gen_value(NODE_AT(n->rhs));
            {
                int bt = last_type;
                if (at == 2 || bt == 2)
                    die_node(n, "string in arithmetic");
                if (at || bt) {
                    if (n->kind == N_MOD)
                        die_node(n, "% needs integer operands");
                    a = coerce_to(a, at, 1);
                    b = coerce_to(b, bt, 1);
                    if (n->kind == N_ADD) emit(R_ADD, a, b, 0, dst);
                    else if (n->kind == N_SUB) emit(R_SUB, a, b, 0, dst);
                    else if (n->kind == N_MUL) emit(R_FMUL, a, b, 0, dst);
                    else if (n->kind == N_DIV) emit(R_FDIV, a, b, 0, dst);
                    else {
                        emit(arith_op(n->kind), a, b, 0, dst);
                        last_type = 0;
                        return dst;
                    }
                    last_type = 1;
                    return dst;
                }
            }
        }
        emit(arith_op(n->kind), a, b, 0, dst);
        last_type = 0;
        return dst;
    default:
        a = gen_expr(n);
        if (a != dst) emit(R_MOV, a, 0, 0, dst);
        return dst;
    }
}

static int branch_is_fused(int op)
{
    return op >= R_JLT && op <= R_JNE_I;
}

/* True for the comparison forms whose false branch can compare against a
 * register or an immediate in one IR instruction. */
static int cond_has_int_imm(Node *c)
{
    return (c->kind == N_LT || c->kind == N_GT || c->kind == N_EQ ||
            c->kind == N_NE || c->kind == N_LE || c->kind == N_GE) &&
           NODE_AT(c->rhs)->kind == N_NUM && !NODE_AT(c->rhs)->ftype &&
           node_float_hint(NODE_AT(c->lhs)) == 0;
}

/* Branch to target when the condition is false.  If constreg >= 0 it holds
 * the condition's immediate RHS and was hoisted out of a loop. */
static int gen_cond_false_pre(Node *c, int constreg)
{
    int a, b;

    if (c->kind == N_LT || c->kind == N_GT || c->kind == N_EQ ||
        c->kind == N_NE || c->kind == N_LE || c->kind == N_GE) {
        if (cond_has_int_imm(c)) {
            if (constreg >= 0) {
                a = gen_value(NODE_AT(c->lhs));
                return emit(c->kind == N_LT ? R_JGE :
                            c->kind == N_GT ? R_JLE :
                            c->kind == N_EQ ? R_JNE :
                            c->kind == N_NE ? R_JEQ :
                            c->kind == N_LE ? R_JGT : R_JLT,
                            a, constreg, 0, 0);
            }
            a = gen_value(NODE_AT(c->lhs));
            return emit(c->kind == N_LT ? R_JGE_I :
                        c->kind == N_GT ? R_JLE_I :
                        c->kind == N_EQ ? R_JNE_I :
                        c->kind == N_NE ? R_JEQ_I :
                        c->kind == N_LE ? R_JGT_I : R_JLT_I,
                        a, NODE_AT(c->rhs)->val, 0, 0);
        }
        a = gen_value(NODE_AT(c->lhs));
        {
            int at = last_type;
            b = gen_value(NODE_AT(c->rhs));
            if (at || last_type) {
                a = coerce_to(a, at, 1);
                b = coerce_to(b, last_type, 1);
            }
        }
        return emit(c->kind == N_LT ? R_JGE :
                    c->kind == N_GT ? R_JLE :
                    c->kind == N_EQ ? R_JNE :
                    c->kind == N_NE ? R_JEQ :
                    c->kind == N_LE ? R_JGT : R_JLT,
                    a, b, 0, 0);
    }
    a = gen_expr(c);
    return emit(R_JZ, a, 0, 0, 0);
}

static int gen_cond_false(Node *c)
{
    return gen_cond_false_pre(c, -1);
}

static void set_branch_target(int idx, int target)
{
    if (branch_is_fused(ir[idx].op)) ir[idx].c = target;
    else ir[idx].b = target;
}

#define LOOP_MAX 16

typedef struct {
    uint16_t brk[32];
    uint16_t cont[32];
    int nbrk, ncont;
    int cont_target;
} LoopCtx;

typedef struct {
    uint16_t brk[32];
    int nbrk;
} SwitchCtx;

typedef struct {
    int16_t idx;
    uint8_t is_switch;
} BreakRef;

static LoopCtx loops[LOOP_MAX];
static int nloop;
static SwitchCtx switches[8];
static int nswitch;
static BreakRef brk_stack[LOOP_MAX + 8];
static int nbrk_stack;

static void brk_push(int is_switch, int idx)
{
    if (nbrk_stack >= (int)(sizeof brk_stack / sizeof brk_stack[0]))
        die("break contexts too deep");
    brk_stack[nbrk_stack].is_switch = is_switch;
    brk_stack[nbrk_stack].idx = idx;
    nbrk_stack++;
}

static void brk_pop(void)
{
    if (nbrk_stack > 0)
        nbrk_stack--;
}

static void switch_push(void)
{
    if (nswitch >= (int)(sizeof switches / sizeof switches[0]))
        die("switch nested too deeply");
    switches[nswitch].nbrk = 0;
    brk_push(1, nswitch);
    nswitch++;
}

static void switch_end(int break_target)
{
    SwitchCtx *s = &switches[nswitch - 1];
    for (int i = 0; i < s->nbrk; i++)
        ir[s->brk[i]].a = break_target;
    nswitch--;
    brk_pop();
}

static void loop_push(int cont_target)
{
    if (nloop >= LOOP_MAX) die("loops nested too deeply");
    loops[nloop].nbrk = 0;
    loops[nloop].ncont = 0;
    loops[nloop].cont_target = cont_target;
    brk_push(0, nloop);
    nloop++;
}

static int loop_jump(uint16_t *list, int *n)
{
    int j = emit(R_JMP, 0, 0, 0, 0);
    if (*n >= 32) die("too many break/continue in one loop");
    list[(*n)++] = (uint16_t)j;
    return j;
}

static void loop_set_cont(int target)
{
    LoopCtx *c = &loops[nloop - 1];
    for (int i = 0; i < c->ncont; i++)
        ir[c->cont[i]].a = target;
    c->ncont = 0;
    c->cont_target = target;
}

static void loop_end(int break_target)
{
    LoopCtx *c = &loops[nloop - 1];
    for (int i = 0; i < c->nbrk; i++)
        ir[c->brk[i]].a = break_target;
    for (int i = 0; i < c->ncont; i++)
        ir[c->cont[i]].a = (c->cont_target >= 0) ? c->cont_target : break_target;
    nloop--;
    brk_pop();
}

static void gen_stmt(Node *n)
{
    if (!n) return;
    switch (n->kind) {
    case N_BLOCK:
        for (Node *s = NODE_AT(n->body); s; s = NODE_AT(s->next)) {
            int save = vreg;
            gen_stmt(s);
            vreg = save;   /* temps are dead at statement boundaries */
        }
        break;
    case N_DECL: {
        Sym *s = sym_find(text_at((uint32_t)n->hash));
        if (!s) die("declaration lost");
        if (n->ctype == 2) {
            if (NODE_AT(n->lhs)) {
                int d = new_temp();
                int src = gen_string_value(NODE_AT(n->lhs));
                int cap = new_temp();
                int tmp = new_temp();
                emit(R_CONST, s->offset, 0, 0, d);
                emit(R_CONST, n->alen, 0, 0, cap);
                emit(R_STRCPY, d, src, cap, tmp);
            }
            break;
        }
        if (n->ctype == 3)
            emit(R_CONST, -1, 0, 0, s->reg);   /* null string */
        else if (!s->is_array && !s->is_struct)
            emit(R_CONST, 0, 0, 0, s->reg);
        if (NODE_AT(n->lhs)) {
            Node tmp;
            memset(&tmp, 0, sizeof tmp);
            tmp.kind = N_ASSIGN;
            tmp.hash = str_hash(text_at((uint32_t)n->hash));
            tmp.lhs = n->lhs;
            gen_expr(&tmp);
        }
        break;
    }
    case N_BREAK: {
        BreakRef *r;
        if (nbrk_stack == 0) die("break outside loop/switch");
        r = &brk_stack[nbrk_stack - 1];
        if (r->is_switch)
            loop_jump(switches[r->idx].brk, &switches[r->idx].nbrk);
        else
            loop_jump(loops[r->idx].brk, &loops[r->idx].nbrk);
        break;
    }
    case N_CONTINUE: {
        if (nloop == 0) die("continue outside loop");
        loop_jump(loops[nloop - 1].cont, &loops[nloop - 1].ncont);
        break;
    }
    case N_RETURN: {
        int v;
        if (cur_rstruct > 0) {
            if (NODE_AT(n->lhs)->kind == N_CALL) {
                int fid = func_lookup_hash(NODE_AT(n->lhs)->hash);
                if (fid < 0 || sigs[fid].rtype_struct != cur_rstruct)
                    die_node(n, "struct-returning function expected");
                emit_struct_call(fid, NODE_AT(NODE_AT(n->lhs)->args), cur_ret_base);
            } else {
                int src, nw;
                if (node_struct_type(NODE_AT(n->lhs)) != cur_rstruct)
                    die_node(n, "struct return value mismatch");
                src = gen_struct_ref(NODE_AT(n->lhs));
                nw = structs[cur_rstruct - 1].size;
                for (int i = 0; i < nw; i++) {
                    int t = new_temp();
                    emit(R_LOADD, src, i, 0, t);
                    emit(R_STORED, cur_ret_base, i, t, 0);
                }
            }
            v = new_temp();
            emit(R_CONST, 0, 0, 0, v);
            emit(R_RET, v, 0, 0, 0);
            break;
        }
        v = gen_value(NODE_AT(n->lhs));
        if (cur_rtype == 2) {
            if (last_type != 2)
                die_node(n, "string return value expected");
        } else {
            v = coerce_to(v, last_type, cur_rtype);
        }
        emit(R_RET, v, 0, 0, 0);
        break;
    }
    case N_ASSIGN:
    case N_ASSIGN_INDEX:
    case N_ASSIGN_MEMBER:
    case N_ASSIGN_MEMBER_INDEX:
    case N_PRINT:
    case N_CALL:
        gen_expr(n);
        break;
    case N_PUTS:
        emit(R_PRINTS, n->val, 0, 0, 0);
        break;
    case N_PRINTF: {
        int off = n->val, len = n->alen, p = -1, prec = -1, after = -1;
        char conv = 0;
        for (int i = 0; i + 1 < len; i++)
            if (strpool[off + i] == '%') {
                int j = i + 1;
                if (j < len && strpool[off + j] == '.') {
                    j++;
                    prec = 0;
                    while (j < len && strpool[off + j] >= '0' && strpool[off + j] <= '9')
                        prec = prec * 10 + (strpool[off + j++] - '0');
                }
                if (j < len) {
                    conv = strpool[off + j];
                    after = j + 1;
                    p = i;
                }
                break;
            }
        if (p < 0) {
            emit(R_PRINTN, off, len, 0, 0);
        } else {
            int v;
            if (!NODE_AT(n->args))
                die_node(n, "printf conversion needs an argument");
            if (p > 0) emit(R_PRINTN, off, p, 0, 0);
            v = gen_value(NODE_AT(n->args));
            if (conv == 'f') {
                v = coerce_to(v, last_type, 1);
                if (prec >= 0) emit(R_PRINTFIXN, v, prec, 0, 0);
                else emit(R_PRINTFIXV, v, 0, 0, 0);
            } else if (conv == 'd' || conv == 'i' || conv == 'u') {
                v = coerce_to(v, last_type, 0);
                emit(R_PRINTV, v, 0, 0, 0);
            } else if (conv == 's') {
                if (last_type != 2)
                    die_node(NODE_AT(n->args), "printf %s needs a string");
                emit(R_PRINTSTR, v, 0, 0, 0);
            } else {
                die("printf: unsupported conversion");
            }
            if (after >= 0 && after < len) emit(R_PRINTN, off + after, len - after, 0, 0);
        }
        break;
    }
    case N_IF: {
        int br = gen_cond_false(NODE_AT(n->cond));
        gen_stmt(NODE_AT(n->then));
        if (NODE_AT(n->els)) {
            int jmp = emit(R_JMP, 0, 0, 0, 0);
            set_branch_target(br, nir);
            gen_stmt(NODE_AT(n->els));
            ir[jmp].a = nir;
        } else {
            set_branch_target(br, nir);
        }
        break;
    }
    case N_WHILE: {
        int start;
        int br;
        int hoist = -1;
        /* Keep a loop-invariant comparison bound in a register instead of
         * rematerializing it on every iteration (especially wide immediates
         * such as 10,000,000 on their own RIR8 record). */
        if (cond_has_int_imm(NODE_AT(n->cond))) {
            hoist = new_temp();
            emit(R_CONST, NODE_AT(NODE_AT(n->cond)->rhs)->val, 0, 0, hoist);
        }
        start = nir;
        loop_push(start);
        br = gen_cond_false_pre(NODE_AT(n->cond), hoist);
        gen_stmt(NODE_AT(n->body));
        emit(R_JMP, start, 0, 0, 0);
        set_branch_target(br, nir);
        loop_end(nir);
        break;
    }
    case N_FOR: {
        int save = vreg;
        int start, br = -1;
        int hoist = -1;
        if (NODE_AT(n->lhs)) {
            int s2 = vreg;
            gen_stmt(NODE_AT(n->lhs));
            vreg = s2;
        }
        /* Hoist a loop-invariant integer comparison bound out of `for` loops
         * too, not just `while` loops. */
        if (NODE_AT(n->cond) && cond_has_int_imm(NODE_AT(n->cond))) {
            hoist = new_temp();
            emit(R_CONST, NODE_AT(NODE_AT(n->cond)->rhs)->val, 0, 0, hoist);
        }
        loop_push(-1);
        start = nir;
        if (NODE_AT(n->cond))
            br = gen_cond_false_pre(NODE_AT(n->cond), hoist);
        gen_stmt(NODE_AT(n->body));
        loop_set_cont(nir);
        if (NODE_AT(n->rhs)) {
            int s3 = vreg;
            gen_stmt(NODE_AT(n->rhs));
            vreg = s3;
        }
        emit(R_JMP, start, 0, 0, 0);
        if (br >= 0)
            set_branch_target(br, nir);
        loop_end(nir);
        vreg = save;
        break;
    }
    case N_DO: {
        int save = vreg;
        int start;
        int br;
        loop_push(-1);
        start = nir;
        gen_stmt(NODE_AT(n->body));
        loop_set_cont(nir);
        br = gen_cond_false(NODE_AT(n->cond));
        emit(R_JMP, start, 0, 0, 0);
        set_branch_target(br, nir);
        loop_end(nir);
        vreg = save;
        break;
    }
    case N_SWITCH: {
        Node *cases[64];
        int labels[64], jumps[64];
        int ncase = 0, defidx = -1, defjump = -1, nomatch, exit;
        int v = gen_value(NODE_AT(n->lhs));
        v = coerce_to(v, last_type, 0);

        for (Node *c = NODE_AT(n->body); c; c = NODE_AT(c->next)) {
            if (ncase >= 64) die("too many switch cases");
            cases[ncase] = c;
            if (c->stype) defidx = ncase;
            ncase++;
        }
        for (int i = 0; i < ncase; i++) {
            if (cases[i]->stype)
                jumps[i] = -1;
            else
                jumps[i] = emit(R_JEQ_I, v, cases[i]->val, 0, 0);
        }
        if (defidx >= 0)
            defjump = emit(R_JMP, 0, 0, 0, 0);
        nomatch = emit(R_JMP, 0, 0, 0, 0);

        switch_push();
        for (int i = 0; i < ncase; i++) {
            labels[i] = nir;
            if (cases[i]->stype)
                ir[defjump].a = labels[i];
            else
                ir[jumps[i]].c = labels[i];
            for (Node *s = NODE_AT(cases[i]->body); s; s = NODE_AT(s->next)) {
                int sv = vreg;
                gen_stmt(s);
                vreg = sv;
            }
        }
        exit = nir;
        ir[nomatch].a = exit;
        switch_end(exit);
        break;
    }
    default:
        die_node(n, "bad statement");
    }
}

/* ---- Register allocation: liveness intervals + linear scan + spill ---- */

#define NPHYS 16
#define NSCRATCH 3          /* physical 13,14,15 reserved for spill reloads/stores */

static uint8_t func_phys[VREG_MAX];    /* physical reg or 0xff sentinel */
static int16_t func_slot[VREG_MAX];    /* spill slot or -1 */
static uint8_t func_remat[VREG_MAX];
static int func_cval[VREG_MAX];
static RIR newir[IR_MAX];

static int rir_get(const RIR *q, int f)
{
    switch (f) {
    case 0: return q->a;
    case 1: return q->b;
    case 2: return q->c;
    case 3: return q->d;
    default: return 0;
    }
}

static void rir_put(RIR *q, int f, int v)
{
    switch (f) {
    case 0: q->a = v; break;
    case 1: q->b = v; break;
    case 2: q->c = v; break;
    case 3: q->d = v; break;
    }
}

/* Field indices of vreg operands used by the instruction. */
static int rir_uses(const RIR *q, int *f)
{
    switch (q->op) {
    case R_MOV: case R_JZ: case R_RET: case R_PRINT: case R_PRINTV:
        f[0] = 0; return 1;
    case R_ADD: case R_SUB: case R_MUL: case R_DIV: case R_MOD:
    case R_LT: case R_GT: case R_EQ: case R_NE: case R_LE: case R_GE:
        f[0] = 0; f[1] = 1; return 2;
    case R_STOREG: case R_LOADA: case R_ARG: f[0] = 1; return 1;
    case R_STOREA: f[0] = 1; f[1] = 2; return 2;
    case R_STOREL: f[0] = 0; return 1;
    case R_INC: case R_DEC:
    case R_ADDI: case R_SUBI: case R_MULI:
        f[0] = 0; return 1;
    case R_JLT: case R_JGE: case R_JGT: case R_JLE: case R_JEQ: case R_JNE:
        f[0] = 0; f[1] = 1; return 2;
    case R_JLT_I: case R_JGE_I: case R_JGT_I: case R_JLE_I: case R_JEQ_I: case R_JNE_I:
        f[0] = 0; return 1;
    case R_STOREA_I: f[0] = 1; return 1;
    case R_NATIVE: f[0] = 1; f[1] = 2; f[2] = 3; return 3;
    case R_NATIVER: f[0] = 1; f[1] = 2; return 2;
    case R_NATIVEC: return 0;   /* arguments come from ARG */
    case R_LOADD: f[0] = 0; return 1;
    case R_STORED: f[0] = 0; f[1] = 2; return 2;
    case R_SHLI: case R_SHRI: f[0] = 0; return 1;
    case R_FMUL: case R_FDIV: f[0] = 0; f[1] = 1; return 2;
    case R_PRINTFIX: case R_PRINTFIXV: f[0] = 0; return 1;
    case R_BOUNDS: case R_PRINTFIXN: f[0] = 0; return 1;
    case R_STRLEN: case R_ATOI: case R_PRINTSTR:
        f[0] = 0; return 1;
    case R_LOADB:
        f[0] = 1; return 1;
    case R_STOREB: f[0] = 1; f[1] = 2; return 2;
    case R_STRCMP:
        f[0] = 0; f[1] = 1; return 2;
    case R_STRCPY: case R_STRCAT:
        f[0] = 0; f[1] = 1; f[2] = 2; return 3;
    default: return 0;
    }
}

/* Field index of the vreg destination, or -1. */
static int rir_dest_field(const RIR *q)
{
    switch (q->op) {
    case R_CONST: case R_MOV: case R_ADD: case R_SUB: case R_MUL: case R_DIV: case R_MOD:
    case R_LT: case R_GT: case R_EQ: case R_NE: case R_LE: case R_GE: case R_LOADG: case R_LOADA: case R_LOADL:
    case R_INC: case R_DEC:
    case R_ADDI: case R_SUBI: case R_MULI:
        return 3;   /* d */
    case R_CALL:
        return 1;   /* return value goes to b */
    case R_NATIVER:
        return 3;   /* d */
    case R_NATIVEC:
        return 1;   /* b: dst, or -1 */
    case R_LOADD:
        return 3;   /* d */
    case R_SHLI: case R_SHRI: case R_FMUL: case R_FDIV:
    case R_LOADB: case R_STRCPY: case R_STRCAT:
    case R_STRLEN: case R_STRCMP: case R_ATOI:
        return 3;   /* d */
    default:
        return -1;
    }
}

/* Mark instruction indices that can be entered from a branch. */
static void mark_targets(char *target)
{
    memset(target, 0, IR_MAX);
    for (int i = 0; i < nir; i++) {
        int op = ir[i].op;
        int t = -1;
        if (op == R_JMP) t = ir[i].a;
        else if (op == R_JZ) t = ir[i].b;
        else if (branch_is_fused(op)) t = ir[i].c;
        if (t >= 0 && t < IR_MAX)
            target[t] = 1;
    }
}

/* Straight-line copy propagation: after `MOV src, dst`, rewrite later reads
 * of dst to src until dst/src is redefined, a basic-block boundary, or a
 * branch target.  The MOV is left in place; DCE removes it if it becomes
 * unread.  Conservative by construction: it never rewrites across a target. */
static void copy_prop(void)
{
    char target[IR_MAX];
    int i, j;

    mark_targets(target);
    for (i = 0; i < nir; i++) {
        int src, dst;

        if (ir[i].op != R_MOV)
            continue;
        src = ir[i].a;
        dst = ir[i].d;
        if (src < 0 || src >= VREG_MAX || dst < 0 || dst >= VREG_MAX)
            continue;
        if (src == dst) {
            ir[i].op = R_NOP;
            continue;
        }
        for (j = i + 1; j < nir; j++) {
            int f[3], n, k, dfield, dv;

            if (target[j])
                break;
            n = rir_uses(&ir[j], f);
            for (k = 0; k < n; k++)
                if (rir_get(&ir[j], f[k]) == dst)
                    rir_put(&ir[j], f[k], src);
            if (ir[j].op == R_JMP || ir[j].op == R_JZ ||
                ir[j].op == R_RET || ir[j].op == R_HALT ||
                branch_is_fused(ir[j].op))
                break;
            dfield = rir_dest_field(&ir[j]);
            if (dfield >= 0) {
                dv = rir_get(&ir[j], dfield);
                if (dv == dst || dv == src)
                    break;
            }
        }
    }
}

/* Straight-line dead-store elimination.  Keeps indexes stable by replacing
 * the instruction with NOP instead of removing it. */
static int rir_pure(int op);

/* Clear straight-line code after an unconditional transfer until the next
 * possible branch target.  This removes unreachable default returns and the
 * code after them without changing target indexes. */
static void trim_unreachable(void)
{
    char target[IR_MAX];
    int dead = 0;

    mark_targets(target);
    for (int i = 0; i < nir; i++) {
        if (target[i])
            dead = 0;
        if (dead) {
            ir[i].op = R_NOP;
            continue;
        }
        if (ir[i].op == R_JMP || ir[i].op == R_RET || ir[i].op == R_HALT)
            dead = 1;
    }
}

static void peephole(void)
{
    char target[IR_MAX];
    int i, j;

    mark_targets(target);

    for (i = 0; i < nir; i++) {
        int d = rir_dest_field(&ir[i]);
        int v, f[3], n;

        if (ir[i].op == R_JMP && ir[i].a == i + 1) {
            ir[i].op = R_NOP;
            continue;
        }
        if (ir[i].op == R_JZ && ir[i].b == i + 1) {
            ir[i].op = R_NOP;
            continue;
        }
        if (branch_is_fused(ir[i].op) && ir[i].c == i + 1) {
            ir[i].op = R_NOP;
            continue;
        }
        if (d < 0) continue;
        if (!rir_pure(ir[i].op)) continue;   /* never drop stores/calls/prints */
        v = rir_get(&ir[i], d);
        if (v < 0 || v >= VREG_MAX || target[i]) continue;

        for (j = i + 1; j < nir; j++) {
            int dj, read = 0;

            if (target[j]) break;
            n = rir_uses(&ir[j], f);
            for (int k = 0; k < n; k++)
                if (rir_get(&ir[j], f[k]) == v) read = 1;
            if (read) break;
            dj = rir_dest_field(&ir[j]);
            if (dj >= 0 && rir_get(&ir[j], dj) == v) {
                ir[i].op = R_NOP;
                break;
            }
            if (ir[j].op == R_JMP || ir[j].op == R_JZ ||
                ir[j].op == R_RET || ir[j].op == R_HALT ||
                branch_is_fused(ir[j].op))
                break;
        }
    }
}

static int rir_pure(int op)
{
    switch (op) {
    case R_CONST: case R_MOV:
    case R_ADD: case R_SUB: case R_MUL: case R_MOD:
    case R_LT: case R_GT: case R_EQ: case R_NE: case R_LE: case R_GE:
    case R_ADDI: case R_SUBI: case R_MULI:
    case R_INC: case R_DEC:
    case R_SHLI: case R_SHRI:
    case R_LOADG: case R_LOADL:
    case R_FMUL: case R_FDIV:
    case R_LOADA: case R_LOADD: case R_LOADB:
    case R_STRLEN: case R_STRCMP: case R_ATOI:
        return 1;
    default:
        return 0;
    }
}

/* Conservative DCE: if a virtual register has no readers anywhere in the
 * function, a pure definition of it is dead.  Vregs reused for unrelated
 * values stay untouched, so this cannot drop a live definition. */
static void dce(void)
{
    uint8_t used[VREG_MAX];

    memset(used, 0, sizeof used);
    for (int i = 0; i < nir; i++) {
        int f[3], n = rir_uses(&ir[i], f);
        for (int k = 0; k < n; k++) {
            int v = rir_get(&ir[i], f[k]);
            if (v >= 0 && v < VREG_MAX)
                used[v] = 1;
        }
    }
    for (int i = 0; i < nir; i++) {
        int d = rir_dest_field(&ir[i]);
        if (d < 0 || !rir_pure(ir[i].op))
            continue;
        {
            int v = rir_get(&ir[i], d);
            if (v >= 0 && v < VREG_MAX && !used[v])
                ir[i].op = R_NOP;
        }
    }
}

/* Drop NOPs and remap branch targets.  A target that lands on a NOP maps to
 * the next real instruction; jumping to the end maps to the new end. */
static void compact(void)
{
    int map[IR_MAX + 1];
    int old_nir = nir;
    int out = 0;

    for (int i = 0; i < old_nir; i++) {
        map[i] = out;
        if (ir[i].op != R_NOP)
            newir[out++] = ir[i];
    }
    map[old_nir] = out;

    for (int i = 0; i < out; i++) {
        RIR *q = &newir[i];
        if (q->op == R_JMP && q->a >= 0 && q->a <= old_nir) q->a = map[q->a];
        else if (q->op == R_JZ && q->b >= 0 && q->b <= old_nir) q->b = map[q->b];
        else if (branch_is_fused(q->op) && q->c >= 0 && q->c <= old_nir)
            q->c = map[q->c];
    }
    memcpy(ir, newir, (size_t)out * sizeof(RIR));
    nir = out;
}

/* Loop-invariant code motion for constant temporaries and immediate operands.
 * Runs before compact(); the original constant becomes a NOP so branch target
 * indices are remapped by compact() afterwards. */
static int branch_target_field(int op)
{
    if (op == R_JMP) return 0;
    if (op == R_JZ) return 1;
    if (branch_is_fused(op)) return 2;
    return -1;
}

static int insert_ir_before(int pos, RIR q)
{
    if (nir >= IR_MAX)
        return 0;
    for (int j = nir; j > pos; j--)
        ir[j] = ir[j - 1];
    nir++;
    ir[pos] = q;
    for (int j = 0; j < nir; j++) {
        int tf = branch_target_field(ir[j].op), t;
        if (tf < 0)
            continue;
        t = rir_get(&ir[j], tf);
        if (t >= pos)
            rir_put(&ir[j], tf, t + 1);
    }
    return 1;
}

static int loop_has_outside_entry(int start, int back)
{
    for (int j = 0; j < nir; j++) {
        int tf = branch_target_field(ir[j].op), t;
        if (tf < 0)
            continue;
        t = rir_get(&ir[j], tf);
        if ((j < start || j > back) && t >= start && t <= back)
            return 1;
    }
    return 0;
}

static int loop_writes_reg(int start, int back, int v)
{
    for (int j = start; j <= back; j++) {
        int df = rir_dest_field(&ir[j]);
        if (df >= 0 && rir_get(&ir[j], df) == v)
            return 1;
    }
    return 0;
}

static int find_preheader_const(int start, int back, int val, int *reg_out)
{
    for (int j = start - 1; j >= 0 && ir[j].op == R_CONST; j--) {
        if (ir[j].a == val && !loop_writes_reg(start, back, ir[j].d)) {
            *reg_out = ir[j].d;
            return 1;
        }
    }
    return 0;
}

/* True when virtual register v may be read on some path starting at pc
 * before it is overwritten.  Used by the loop strength-reduction pass to
 * prove that an expression temporary is dead after its loop. */
static int vreg_live_at(int pc, int v)
{
    uint8_t seen[IR_MAX];
    uint16_t work[IR_MAX];
    int sp = 0;

    if (pc < 0 || pc >= nir)
        return 0;
    memset(seen, 0, sizeof seen);
    seen[pc] = 1;
    work[sp++] = (uint16_t)pc;
    while (sp) {
        int i = work[--sp];
        int op = ir[i].op, f[3], n, df, t;

        n = rir_uses(&ir[i], f);
        for (int k = 0; k < n; k++)
            if (rir_get(&ir[i], f[k]) == v)
                return 1;
        df = rir_dest_field(&ir[i]);
        if (df >= 0 && rir_get(&ir[i], df) == v)
            continue;
        if (op == R_RET || op == R_HALT)
            continue;
        if (op == R_JMP) {
            t = ir[i].a;
            if (t >= 0 && t < nir && !seen[t]) {
                seen[t] = 1;
                work[sp++] = (uint16_t)t;
            }
            continue;
        }
        if (op == R_JZ || branch_is_fused(op)) {
            t = (op == R_JZ) ? ir[i].b : ir[i].c;
            if (t >= 0 && t < nir && !seen[t]) {
                seen[t] = 1;
                work[sp++] = (uint16_t)t;
            }
        }
        if (i + 1 < nir && !seen[i + 1]) {
            seen[i + 1] = 1;
            work[sp++] = (uint16_t)(i + 1);
        }
    }
    return 0;
}

/* Loop induction strength reduction for straight-line canonical loops.
 *
 * For `for (i = 0; ...; i = i + 1)` bodies containing `(i * c) + inv`
 * where inv is loop-invariant, maintain acc = i*c + inv across iterations:
 * initialise acc = inv in the preheader, replace the expression result with
 * acc, and add c to acc before the back-edge.  This removes the multiply and
 * add from the loop.  Only simple branch-free bodies with a unique back-edge
 * and a zero preheader initialiser are transformed. */
static int max_ir_vreg(void)
{
    int maxv = -1;
    for (int i = 0; i < nir; i++) {
        int f[3], n = rir_uses(&ir[i], f), df;
        for (int k = 0; k < n; k++) {
            int v = rir_get(&ir[i], f[k]);
            if (v > maxv && v < VREG_MAX)
                maxv = v;
        }
        df = rir_dest_field(&ir[i]);
        if (df >= 0) {
            int v = rir_get(&ir[i], df);
            if (v > maxv && v < VREG_MAX)
                maxv = v;
        }
    }
    return maxv;
}

static void strength_reduce_loops(void)
{
    int changed = 1;

    while (changed) {
        changed = 0;
        for (int back = 0; back < nir && !changed; back++) {
            int h, idx, bound, exit_pc, init_pc = -1, j, bad = 0;

            if (ir[back].op != R_JMP)
                continue;
            h = ir[back].a;
            if (h < 0 || h >= back || ir[h].op != R_JGE)
                continue;
            idx = ir[h].a;
            bound = ir[h].b;
            exit_pc = ir[h].c;
            if (idx < 0 || idx >= VREG_MAX || back - 1 <= h)
                continue;
            if (ir[back - 1].op != R_INC ||
                ir[back - 1].a != idx || ir[back - 1].d != idx)
                continue;
            if (loop_has_outside_entry(h, back))
                continue;

            /* Simple straight-line body: no inner branch or direct exit. */
            for (j = h + 1; j < back - 1; j++) {
                int op = ir[j].op;
                if (op == R_JMP || op == R_JZ || op == R_RET ||
                    op == R_HALT || branch_is_fused(op)) {
                    bad = 1;
                    break;
                }
            }
            if (bad)
                continue;

            /* Latest preheader initialiser for the index must be zero. */
            {
                for (j = h - 1; j >= 0 && ir[j].op == R_CONST; j--) {
                    if (ir[j].d == idx) {
                        if (ir[j].a == 0)
                            init_pc = j;
                        break;
                    }
                }
                if (init_pc < 0)
                    continue;
                /* No branch may enter after the initialiser except the
                 * loop's own back-edge to the header. */
                for (j = 0; j < nir; j++) {
                    int tf = branch_target_field(ir[j].op), t;
                    if (tf < 0)
                        continue;
                    t = rir_get(&ir[j], tf);
                    if (t > init_pc && t <= h) {
                        if (j == back && t == h)
                            continue;
                        bad = 1;
                        break;
                    }
                }
                if (bad)
                    continue;
            }

            /* Only the canonical tail R_INC may rewrite the index. */
            for (j = h; j <= back; j++) {
                int df = rir_dest_field(&ir[j]);
                if (df >= 0 && rir_get(&ir[j], df) == idx && j != back - 1) {
                    bad = 1;
                    break;
                }
            }
            if (bad)
                continue;

            /* Find one `R_MULI idx,c -> t; R_ADD t,inv -> val` pair. */
            {
                int mul_pc = -1, add_pc = -1, val = -1;
                int inv = -1, c = 0;

                for (j = h + 1; j + 1 < back - 1 && !bad; j++) {
                    int mt, mv, minv, val_uses = 0, ok = 1;
                    if (ir[j].op != R_MULI || ir[j].a != idx)
                        continue;
                    if (ir[j + 1].op != R_ADD)
                        continue;
                    mt = ir[j].d;
                    mv = ir[j + 1].d;
                    if (mt < 0 || mt >= VREG_MAX || mv < 0 || mv >= VREG_MAX ||
                        mt == mv)
                        continue;
                    if (ir[j + 1].a == mt)
                        minv = ir[j + 1].b;
                    else if (ir[j + 1].b == mt)
                        minv = ir[j + 1].a;
                    else
                        continue;
                    if (minv < 0 || minv >= VREG_MAX || minv == idx ||
                        loop_writes_reg(h, back, minv))
                        continue;
                    if (ir[j].b == 0 || mv == bound)
                        continue;
                    for (int k = init_pc; k < h && ok; k++) {
                        int df = rir_dest_field(&ir[k]);
                        if (df >= 0 && rir_get(&ir[k], df) == minv)
                            ok = 0;
                    }
                    if (!ok)
                        continue;

                    /* t must be read only by this ADD inside the loop and
                     * dead after it. */
                    for (int k = h + 1; k < back; k++) {
                        int f[3], n = rir_uses(&ir[k], f);
                        for (int q = 0; q < n; q++)
                            if (rir_get(&ir[k], f[q]) == mt && k != j + 1)
                                ok = 0;
                    }
                    if (!ok || vreg_live_at(exit_pc, mt))
                        continue;

                    /* val must not be read before the ADD (including the
                     * header) and must be rewritten after it. */
                    for (int k = h; k <= j + 1; k++) {
                        int f[3], n = rir_uses(&ir[k], f);
                        for (int q = 0; q < n; q++)
                            if (rir_get(&ir[k], f[q]) == mv)
                                ok = 0;
                    }
                    for (int k = j + 2; k < back && ok; k++) {
                        int f[3], n = rir_uses(&ir[k], f), df;
                        df = rir_dest_field(&ir[k]);
                        if (df >= 0 && rir_get(&ir[k], df) == mv)
                            ok = 0;
                        for (int q = 0; q < n; q++)
                            if (rir_get(&ir[k], f[q]) == mv)
                                val_uses++;
                    }
                    if (!ok || val_uses == 0 || vreg_live_at(exit_pc, mv))
                        continue;
                    mul_pc = j;
                    add_pc = j + 1;
                    val = mv;
                    inv = minv;
                    c = ir[j].b;
                    break;
                }
                if (mul_pc < 0)
                    continue;

                if (nir + 2 > IR_MAX)
                    continue;
                {
                    int acc = max_ir_vreg() + 1;
                    if (acc >= VREG_MAX)
                        continue;

                    for (j = add_pc + 1; j < back; j++) {
                        int f[3], n = rir_uses(&ir[j], f);
                        for (int q = 0; q < n; q++)
                            if (rir_get(&ir[j], f[q]) == val)
                                rir_put(&ir[j], f[q], acc);
                    }
                    ir[mul_pc].op = R_NOP;
                    ir[add_pc].op = R_NOP;
                    /* Keep R_INC immediately before the back-edge JMP so
                     * rcc's canonical loop-tail recognition still applies. */
                    if (!insert_ir_before(back - 1,
                            (RIR){ R_ADDI, acc, c, 0, acc }))
                        die("RIR overflow in strength reduction");
                    /* Insert before the preheader constant run so rcc's
                     * preheader-constant recognition still sees it. */
                    if (!insert_ir_before(init_pc,
                            (RIR){ R_MOV, inv, 0, 0, acc }))
                        die("RIR overflow in strength reduction");
                    changed = 1;
                    break;
                }
            }
        }
    }
}

/* 2x unroll branch-free canonical loops whose bound is a positive even
 * constant.  Pairs of iterations stay in range because the index increments
 * by exactly one and the loop always starts at zero. */
static void unroll_loops(void)
{
    int changed = 1;

    while (changed) {
        changed = 0;
        for (int back = 0; back < nir; back++) {
            int h, idx, bound, exit, body_count, init_pc = -1;
            int bound_val = 0, bad = 0, j;

            if (ir[back].op != R_JMP)
                continue;
            h = ir[back].a;
            if (h < 0 || h >= back || ir[h].op != R_JGE)
                continue;
            idx = ir[h].a;
            bound = ir[h].b;
            exit = ir[h].c;
            if (exit != back + 1 || back - 1 <= h)
                continue;
            if (ir[back - 1].op != R_INC ||
                ir[back - 1].a != idx || ir[back - 1].d != idx)
                continue;
            if (loop_has_outside_entry(h, back))
                continue;
            body_count = back - h - 2;
            if (body_count <= 0)
                continue;
            for (j = h + 1; j < back - 1; j++) {
                int op = ir[j].op;
                if (op == R_RET || op == R_HALT) {
                    bad = 1;
                    break;
                }
                if (op == R_JMP || op == R_JZ || branch_is_fused(op)) {
                    int tf = branch_target_field(op);
                    int t = rir_get(&ir[j], tf);
                    if (t < h + 1 || t > back - 1) {
                        bad = 1;
                        break;
                    }
                }
                if (op == R_INC && ir[j].a == idx && ir[j].d == idx) {
                    bad = 1;
                    break;
                }
            }
            if (bad)
                continue;
            for (j = h; j <= back; j++) {
                int df = rir_dest_field(&ir[j]);
                if (df < 0)
                    continue;
                {
                    int v = rir_get(&ir[j], df);
                    if (v == bound) {
                        bad = 1;
                        break;
                    }
                    if (v == idx && j != back - 1) {
                        bad = 1;
                        break;
                    }
                }
            }
            if (bad)
                continue;
            {
                int found_idx = 0, found_bound = 0;
                for (j = h - 1; j >= 0 && ir[j].op == R_CONST; j--) {
                    int v = ir[j].a, dst = ir[j].d;
                    if (dst == idx) {
                        if (v == 0) {
                            found_idx = 1;
                            init_pc = j;
                        } else {
                            bad = 1;
                        }
                    } else if (dst == bound && !found_bound) {
                        found_bound = 1;
                        bound_val = v;
                    }
                }
                if (bad || !found_idx || !found_bound ||
                    bound_val < 2 || (bound_val & 1))
                    continue;
            }
            for (j = 0; j < nir; j++) {
                int tf = branch_target_field(ir[j].op), t;
                if (tf < 0)
                    continue;
                t = rir_get(&ir[j], tf);
                if (t > init_pc && t <= h) {
                    if (j == back && t == h)
                        continue;
                    bad = 1;
                    break;
                }
            }
            if (bad)
                continue;
            {
                int factor = 2, k;
                if ((bound_val & 3) == 0 && body_count <= 12)
                    factor = 4;
                if (nir + (factor - 1) * (body_count + 1) > IR_MAX)
                    continue;
                {
                    int pos = back;
                    for (k = 1; k < factor; k++) {
                        int copy_start = pos;
                        for (j = 0; j < body_count; j++) {
                            RIR q = ir[h + 1 + j];
                            if (!insert_ir_before(pos, q))
                                die("RIR overflow in loop unroll");
                            pos++;
                        }
                        if (!insert_ir_before(pos, ir[back - 1]))
                            die("RIR overflow in loop unroll");
                        pos++;
                        for (j = 0; j < body_count; j++) {
                            RIR *q = &ir[copy_start + j];
                            int tf = branch_target_field(q->op), t;
                            if (tf < 0)
                                continue;
                            t = rir_get(q, tf);
                            if (t >= h + 1 && t <= back - 1)
                                rir_put(q, tf, t + (copy_start - (h + 1)));
                        }
                    }
                }
            }
            changed = 1;
            break;
        }
    }
}

static void hoist_loop_consts(void)
{
    int maxv = -1, nextv, changed = 1;

    for (int i = 0; i < nir; i++) {
        int f[3], n = rir_uses(&ir[i], f), df;
        for (int k = 0; k < n; k++) {
            int v = rir_get(&ir[i], f[k]);
            if (v > maxv && v < VREG_MAX)
                maxv = v;
        }
        df = rir_dest_field(&ir[i]);
        if (df >= 0) {
            int v = rir_get(&ir[i], df);
            if (v > maxv && v < VREG_MAX)
                maxv = v;
        }
    }
    nextv = maxv + 1;

    while (changed) {
        changed = 0;
        for (int pc = 0; pc < nir; pc++) {
            int op = ir[pc].op;
            int start = -1, back = -1, best = 0x7fffffff;
            int val = -1, field = -1, newop = -1;

            if (op == R_CONST) {
                /* handled below */
            } else {
                switch (op) {
                case R_ADDI:
                    if (ir[pc].b >= -2048 && ir[pc].b <= 2047)
                        continue;
                    val = ir[pc].b; field = 1; newop = R_ADD; break;
                case R_SUBI:
                    if (ir[pc].b >= -2047 && ir[pc].b <= 2048)
                        continue;
                    val = ir[pc].b; field = 1; newop = R_SUB; break;
                case R_MULI:
                    val = ir[pc].b; field = 1; newop = R_MUL; break;
                case R_JLT_I: val = ir[pc].b; field = 1; newop = R_JLT; break;
                case R_JGE_I: val = ir[pc].b; field = 1; newop = R_JGE; break;
                case R_JGT_I: val = ir[pc].b; field = 1; newop = R_JGT; break;
                case R_JLE_I: val = ir[pc].b; field = 1; newop = R_JLE; break;
                case R_JEQ_I: val = ir[pc].b; field = 1; newop = R_JEQ; break;
                case R_JNE_I: val = ir[pc].b; field = 1; newop = R_JNE; break;
                case R_STOREA_I:
                    if (ir[pc].c == 0)
                        continue;
                    val = ir[pc].c; field = 2; newop = R_STOREA; break;
                default:
                    continue;
                }
            }
            for (int j = 0; j < nir; j++) {
                int t;
                if (ir[j].op != R_JMP)
                    continue;
                t = ir[j].a;
                if (t < 0 || t > j || t > pc || pc > j)
                    continue;
                if (j - t < best) {
                    best = j - t;
                    start = t;
                    back = j;
                }
            }
            if (start < 0 || loop_has_outside_entry(start, back))
                continue;

            if (op == R_CONST) {
                int df = rir_dest_field(&ir[pc]), v, defs = 0, bad_use = 0;
                if (df < 0)
                    continue;
                v = rir_get(&ir[pc], df);
                if (v < 0 || v >= VREG_MAX)
                    continue;
                for (int j = start; j <= back && !bad_use; j++) {
                    int f[3], n = rir_uses(&ir[j], f), dfj;
                    for (int k = 0; k < n; k++) {
                        if (rir_get(&ir[j], f[k]) == v && j < pc) {
                            bad_use = 1;
                            break;
                        }
                    }
                    dfj = rir_dest_field(&ir[j]);
                    if (dfj >= 0 && rir_get(&ir[j], dfj) == v)
                        defs++;
                }
                if (bad_use || defs != 1)
                    continue;
                if (!insert_ir_before(start, ir[pc]))
                    continue;
                ir[pc + 1].op = R_NOP;
                changed = 1;
                break;
            }
            {
                int temp = -1;
                if (!find_preheader_const(start, back, val, &temp)) {
                    if (nextv >= VREG_MAX)
                        continue;
                    temp = nextv++;
                    if (!insert_ir_before(start, (RIR){ R_CONST, val, 0, 0, temp }))
                        continue;
                    pc++;
                }
                ir[pc].op = newop;
                rir_put(&ir[pc], field, temp);
                changed = 1;
                break;
            }
        }
    }
}

static void allocate_func(int fi, int lo, int hi)
{
    int16_t first[VREG_MAX], last[VREG_MAX], defcnt[VREG_MAX];
    uint8_t isconst[VREG_MAX];
    uint16_t order[VREG_MAX];
    int cval[VREG_MAX], m = 0;
    int reg_end[NPHYS];
    uint8_t *phys = func_phys;
    int16_t *slot = func_slot;
    int nparams = sigs[fi].nparams + (sigs[fi].rtype_struct > 0 ? 1 : 0);

    for (int v = 0; v < VREG_MAX; v++) {
        first[v] = -1; last[v] = -1; phys[v] = 0xff; slot[v] = -1;
        defcnt[v] = 0; isconst[v] = 1; cval[v] = 0;
        func_remat[v] = 0;
    }
    for (int pc = lo; pc < hi; pc++) {
        int f[3], n = rir_uses(&ir[pc], f);
        for (int k = 0; k < n; k++) {
            int v = rir_get(&ir[pc], f[k]);
            if (v < 0 || v >= VREG_MAX) continue;
            if (first[v] < 0) first[v] = pc;
            last[v] = pc;
        }
        int d = rir_dest_field(&ir[pc]);
        if (d >= 0) {
            int v = rir_get(&ir[pc], d);
            if (v >= 0 && v < VREG_MAX) {
                if (first[v] < 0) first[v] = pc;
                last[v] = pc;
                defcnt[v]++;
                if (ir[pc].op == R_CONST) cval[v] = ir[pc].a;
                else isconst[v] = 0;
            }
        }
    }
    /* A linear [first, last] interval is not a live range across a loop
     * back edge: the header runs again and re-reads values whose last
     * textual use is before a temporary defined later in the body.  Extend
     * every vreg read anywhere in [target, branch] to the branch so the
     * allocator cannot hand its register to such a temporary. */
    for (int pc = lo; pc < hi; pc++) {
        int t = -1;
        if (ir[pc].op == R_JMP)
            t = ir[pc].a;
        else if (ir[pc].op == R_JZ)
            t = ir[pc].b;
        else if (branch_is_fused(ir[pc].op))
            t = ir[pc].c;
        if (t < lo || t > pc)
            continue;
        for (int j = t; j <= pc; j++) {
            int f[3], n = rir_uses(&ir[j], f);
            for (int k = 0; k < n; k++) {
                int v = rir_get(&ir[j], f[k]);
                if (v >= 0 && v < VREG_MAX && last[v] < pc)
                    last[v] = pc;
            }
        }
    }
    for (int v = 0; v < VREG_MAX; v++) if (first[v] >= 0) order[m++] = v;
    /* sort by interval start (insertion sort, small n) */
    for (int i = 1; i < m; i++) {
        int x = order[i], j = i - 1;
        while (j >= 0 && first[order[j]] > first[x]) { order[j + 1] = order[j]; j--; }
        order[j + 1] = x;
    }
    for (int r = 0; r < NPHYS; r++) reg_end[r] = -1;
    /* parameters are precolored to r0..r(nparams-1) and reserved */
    for (int p = 0; p < nparams; p++) {
        phys[p] = p;
        reg_end[p] = hi;    /* stay reserved for the whole function */
    }
    int nspill = 0;
    for (int i = 0; i < m; i++) {
        int v = order[i];
        if (v < nparams) continue;
        int r;
        for (r = nparams; r < NPHYS - NSCRATCH; r++)
            if (reg_end[r] < first[v]) reg_end[r] = -1;   /* expired */
        for (r = nparams; r < NPHYS - NSCRATCH; r++)
            if (reg_end[r] == -1) break;
        if (r < NPHYS - NSCRATCH) {
            phys[v] = (uint8_t)r;
            reg_end[r] = last[v];
        } else {
            phys[v] = 0xff;
            /* rvm has a fixed 32-slot frame and will reject slots >= 32 at
             * runtime; rcc sizes its frame from maxslot, so csc must NOT
             * reject large functions here (large files use csc -> rcc). */
            slot[v] = (int16_t)nspill++;
        }
    }
    for (int v = 0; v < VREG_MAX; v++)
        if (phys[v] == 0xff && defcnt[v] == 1 && isconst[v] && v >= nparams) {
            func_remat[v] = 1;
            func_cval[v] = cval[v];
        }
}

static void rewrite_one(int fi)
{
    int map[IR_MAX];
    int out = 0;

    for (int pc = 0; pc < nir; pc++) {
        int extra = 0;
        map[pc] = out;
        {
            int f[3], n = rir_uses(&ir[pc], f);
            for (int k = 0; k < n; k++) {
                int v = rir_get(&ir[pc], f[k]);
                if (v >= 0 && v < VREG_MAX && func_phys[v] == 0xff) extra++;
            }
            int d = rir_dest_field(&ir[pc]);
            if (d >= 0) {
                int v = rir_get(&ir[pc], d);
                if (v >= 0 && v < VREG_MAX && func_phys[v] == 0xff) extra++;
            }
        }
        out += 1 + extra;
    }
    if (out > IR_MAX) die("RIR overflow after spill");

    out = 0;
    for (int pc = 0; pc < nir; pc++) {
        RIR q = ir[pc];
        int d, df, f[3], n;

        n = rir_uses(&q, f);
        for (int k = 0; k < n; k++) {
            int v = rir_get(&q, f[k]);
            if (v >= 0 && v < VREG_MAX && func_phys[v] == 0xff) {
                int sc = NPHYS - NSCRATCH + k;   /* 13 for first, 14 for second */
                if (func_remat[v])
                    newir[out++] = (RIR){ R_CONST, func_cval[v], 0, 0, sc };
                else
                    newir[out++] = (RIR){ R_LOADL, func_slot[v], 0, 0, sc };
                rir_put(&q, f[k], sc);
            } else if (v >= 0 && v < VREG_MAX) {
                rir_put(&q, f[k], func_phys[v]);
            }
        }
        d = rir_dest_field(&q);
        df = -1;
        if (d >= 0) {
            int v = rir_get(&q, d);
            if (v >= 0 && v < VREG_MAX && func_phys[v] == 0xff) {
                if (!func_remat[v])
                    df = func_slot[v];
                rir_put(&q, d, NPHYS - 1);       /* 15 */
            } else if (v >= 0 && v < VREG_MAX) {
                rir_put(&q, d, func_phys[v]);
            }
        }
        newir[out++] = q;
        if (df >= 0)
            newir[out++] = (RIR){ R_STOREL, NPHYS - 1, df, 0, 0 };
    }

    for (int i = 0; i < out; i++) {
        if (newir[i].op == R_JMP) newir[i].a = map[newir[i].a];
        else if (newir[i].op == R_JZ) newir[i].b = map[newir[i].b];
        else if (branch_is_fused(newir[i].op)) newir[i].c = map[newir[i].c];
    }
    memcpy(ir, newir, (size_t)out * sizeof(RIR));
    nir = out;
}

static void regalloc_one(int fi)
{
    allocate_func(fi, 0, nir);
    rewrite_one(fi);
}

/* ---- streaming output: RIR8 ------------------------------------------- */

#define OUT_HDR 32      /* RIR8: 8-byte record stream aligned after header */

static int out_fd;
static int out_nir;

static void put32(uint8_t *p, int v)
{
    p[0] = (uint8_t)v;
    p[1] = (uint8_t)(v >> 8);
    p[2] = (uint8_t)(v >> 16);
    p[3] = (uint8_t)(v >> 24);
}

static void write_u32(int fd, int v)
{
    uint8_t b[4];
    put32(b, v);
    write_all(fd, b, 4);
}

static void write_ir(const RIR *q)
{
    uint32_t w0, w1;
    if (rir8_pack(q->op, q->a, q->b, q->c, q->d, &w0, &w1) != 0)
        die("RIR8 operand out of range");
    write_u32(out_fd, (int)w0);
    write_u32(out_fd, (int)w1);
}

static int out_begin(const char *path)
{
    uint8_t z[OUT_HDR];
    memset(z, 0, sizeof z);
    out_fd = create(path);
    if (out_fd < 0)
        return -1;
    return write_all(out_fd, z, OUT_HDR) == OUT_HDR ? 0 : -1;
}

static int out_finish(int mainid)
{
    uint8_t h[OUT_HDR];

    for (int i = 0; i < nfuncs; i++) {
        uint8_t b[2];
        int pc = sigs[i].entry_pc;
        if (pc < 0 || pc > 0xffff)
            die("function entry pc out of range");
        b[0] = (uint8_t)pc;
        b[1] = (uint8_t)(pc >> 8);
        write_all(out_fd, b, 2);
    }
    if (strsize > 0)
        write_all(out_fd, strpool, strsize);
    if (arena_next > 0)
        write_all(out_fd, arena, arena_next);

    memset(h, 0, sizeof h);
    {
        rir8_hdr_t hd;
        hd.nir = out_nir;
        hd.gsize = gdata_next;
        hd.entry = sigs[mainid].entry_pc;
        hd.nfunc = nfuncs;
        hd.strsize = strsize;
        hd.dsize = arena_next;
        rir8_make_hdr(h, &hd);
    }

    if (lseek(out_fd, 0, 0) < 0)
        return -1;
    if (write_all(out_fd, h, OUT_HDR) != OUT_HDR)
        return -1;
    close(out_fd);
    return 0;
}

/* Skip a balanced { ... } in pass 1, without collecting strings or building
 * AST nodes.  The current token must be '{'. */
static void skip_balanced(void)
{
    int depth = 1;
    int c;

    if (!accept("{"))
        die("block expected");
    while (depth > 0) {
        c = src_get();
        if (c < 0)
            die("unterminated block");
        if (c == '"') {
            while ((c = src_get()) >= 0) {
                if (c == '\\') { src_get(); continue; }
                if (c == '"') break;
            }
        } else if (c == '/' && src_peek(0) == '/') {
            while ((c = src_peek(0)) >= 0 && c != '\n')
                src_get();
        } else if (c == '/' && src_peek(0) == '*') {
            src_get();
            while ((c = src_get()) >= 0) {
                if (c == '*' && src_peek(0) == '/') { src_get(); break; }
            }
        } else if (c == '{') {
            depth++;
        } else if (c == '}') {
            depth--;
        }
    }
    next();
}

/* Parse and emit one function.  The return type and name are already
 * consumed; the current token is '('.  In pass 1 the body is skipped. */
static void parse_function(int pass, int rtype, int rstruct, const char *name, int *fi)
{
    Sig *f;
    Node *body;

    expect("(");
    if (pass == 1) {
        if (nfuncs >= FUNC_MAX) die("too many functions");
        f = &sigs[nfuncs++];
        memset(f, 0, sizeof *f);
        f->rtype = rtype;
        f->rtype_struct = rstruct;
        {
            int n = (int)strlen(name) + 1;
            if (name_used + n > NAME_POOL) die("too many function names");
            f->name_off = name_used;
            memcpy(name_pool + name_used, name, (size_t)n);
            name_used += n;
        }
    } else {
        if (*fi >= nfuncs) die("function table mismatch");
        f = &sigs[*fi];
        if (strcmp(sig_name(*fi), name)) die("function order mismatch");
        if (f->rtype_struct != rstruct) die("function return type mismatch");
        f->nparams = 0;
    }

    if (!accept(")")) {
        for (;;) {
            int ptype = 0, pi, char_param = 0, char_ptr = 0;
            if (is_kw("string")) {
                next();
                ptype = -2;
            } else if (is_kw("char")) {
                next();
                char_param = 1;
                if (accept("*")) {
                    char_ptr = 1;
                    ptype = -2;
                    if (accept("*"))
                        ptype = -3;
                }
            } else if (is_kw("struct")) {
                next();
                if (tok_kind != 1) die("struct type expected");
                ptype = struct_lookup(tok);
                if (ptype <= 0) die("unknown struct type");
                next();
            } else if (is_kw("float")) {
                next();
                ptype = -1;
            } else {
                if (!is_kw("int")) die("int parameter expected");
                next();
            }
            if (tok_kind != 1) die("parameter name expected");
            if (f->nparams >= 8) die("too many parameters");
            pi = f->nparams++;
            strncpy(cur_params[pi], tok, 32 - 1);
            f->ptype[pi] = ptype;
            next();
            if (char_param && accept("[")) {
                expect("]");
                f->ptype[pi] = char_ptr ? -3 : -2;
            }
            if (accept(")")) break;
            expect(",");
        }
    }

    if (pass == 1) {
        skip_balanced();
        return;
    }

    nnode = 1;   /* 0 号是哑元 */
    text_used = 0;
    body = parse_stmt();

    nsyms = nglobals;
    nlocals = 0;
    nir = 0;
    for (int p = 0; p < f->nparams; p++) {
        Sym *ps = sym_add(cur_params[p], 0);
        if (f->ptype[p] > 0) {
            ps->is_struct = 1;
            ps->stype = f->ptype[p];
            ps->is_param = 1;
        } else if (f->ptype[p] == -3) {
            ps->is_argv = 1;
        } else if (f->ptype[p] == -2) {
            ps->is_string = 1;
        } else if (f->ptype[p] < 0) {
            ps->is_float = 1;
        }
    }
    if (f->rtype_struct > 0)
        nlocals++;            /* hidden destination base at r[nparams] */
    declare_locals(body);
    vreg = nlocals;
    cur_rtype = f->rtype;
    cur_rstruct = f->rtype_struct;
    cur_ret_base = f->rtype_struct > 0 ? f->nparams : -1;
    gen_stmt(body);
    {
        int z = new_temp();
        emit(R_CONST, 0, 0, 0, z);
        emit(R_RET, z, 0, 0, 0);
    }
    copy_prop();
    trim_unreachable();
    peephole();
    dce();
    strength_reduce_loops();
    hoist_loop_consts();
    unroll_loops();
    compact();
    regalloc_one(*fi);
    if (out_nir > 0xffff)
        die("function entry pc out of range");
#ifdef CSC_RCC_PC_BUDGET
    if (out_nir + nir > CSC_RCC_PC_BUDGET) {
        puts("csc: ");
        putint(out_nir + nir);
        puts(" IR instructions exceed the on-board rcc budget of ");
        putint(CSC_RCC_PC_BUDGET);
        puts("; build the source with toscc on the PC\n");
        exit(1);
    }
#endif
    f->entry_pc = (uint16_t)out_nir;

    for (int pc = 0; pc < nir; pc++) {
        RIR q = ir[pc];
        /* RIR8 branches are relative to the next instruction. */
        if (q.op == R_JMP)
            q.a = q.a - (pc + 1);
        else if (q.op == R_JZ)
            q.b = q.b - (pc + 1);
        else if (branch_is_fused(q.op))
            q.c = q.c - (pc + 1);
        write_ir(&q);
    }
    out_nir += nir;
    (*fi)++;
}

/* pass 1: struct/global layout + function signatures, bodies skipped.
 * pass 2: function bodies parsed and emitted one at a time. */
static void parse_program(int pass)
{
    int fi = 0;

    next();
    for (;;) {
        if (tok_kind == 0)
            break;

        if (is_kw("enum")) {
            int val = 0;
            next();
            if (tok_kind == 1) next();       /* optional tag */
            expect("{");
            for (;;) {
                char cname[32];
                if (accept("}")) break;
                if (tok_kind != 1) die("enum name expected");
                strncpy(cname, tok, sizeof(cname) - 1);
                cname[sizeof(cname) - 1] = 0;
                next();
                if (accept("="))
                    val = parse_const_expr();
                if (pass == 1)
                    const_add(cname, val);
                val++;
                if (accept(","))
                    continue;
                expect("}");
                break;
            }
            expect(";");
            continue;
        }

        if (is_kw("struct")) {
            char sname[32], vname[32];
            int sid;
            next();
            if (tok_kind != 1) die("struct name expected");
            strncpy(sname, tok, sizeof(sname) - 1);
            sname[sizeof(sname) - 1] = 0;
            next();

            if (tok_kind == 3 && !strcmp(tok, "{")) {
                if (pass == 1) {
                    StructType *st;
                    if (nstructs >= STRUCT_MAX) die("too many struct types");
                    st = &structs[nstructs];
                    memset(st, 0, sizeof *st);
                    st->name = str_hash(sname);
                    accept("{");
                    while (!accept("}")) {
                        int ftype = 0, fsize = 1;
                        if (is_kw("int")) {
                            next();
                        } else if (is_kw("struct")) {
                            int fsid;
                            next();
                            if (tok_kind != 1) die("struct type expected");
                            fsid = struct_lookup(tok);
                            if (fsid <= 0) die("unknown struct type");
                            ftype = fsid;
                            fsize = structs[fsid - 1].size;
                            next();
                        } else {
                            die("int or struct field expected");
                        }
                        if (tok_kind != 1) die("field name expected");
                        if (st->nfields >= 8) die("too many fields");
                        st->ftype[st->nfields] = ftype;
                        st->foff[st->nfields] = st->size;
                        st->fields[st->nfields++] = str_hash(tok);
                        st->size += fsize;
                        if (st->size > 64) die("struct too large");
                        next();
                        expect(";");
                    }
                    expect(";");
                    nstructs++;
                } else {
                    skip_balanced();
                    expect(";");
                }
                continue;
            }

            sid = struct_lookup(sname);
            if (sid <= 0) die("unknown struct type");
            if (tok_kind != 1) die("variable name expected");
            strncpy(vname, tok, sizeof(vname) - 1);
            vname[sizeof(vname) - 1] = 0;
            next();
            if (tok_kind == 3 && !strcmp(tok, "(")) {
                parse_function(pass, 0, sid, vname, &fi);
                continue;
            }
            if (accept("[")) {
                int len;
                if (tok_kind != 2) die("struct array length expected");
                len = tok_num;
                next();
                expect("]");
                if (pass == 1)
                    sym_add_struct_array(vname, sid, len, 1);
            } else if (pass == 1) {
                sym_add_struct(vname, sid, 1);
            }
            expect(";");
            continue;
        }

        if (is_kw("char") || is_kw("string")) {
            int is_str = is_kw("string");
            char name[32];
            int len = 0, has_init = 0, lit = 0;

            next();
            if (tok_kind != 1) die("variable name expected");
            strncpy(name, tok, sizeof(name) - 1);
            name[sizeof(name) - 1] = 0;
            next();
            if (!is_str && accept("[")) {
                if (tok_kind != 2) die("char array length expected");
                len = tok_num;
                next();
                expect("]");
            }
            if (tok_kind == 3 && !strcmp(tok, "(")) {
                if (!is_str)
                    die("char return type is not supported");
                parse_function(pass, 2, 0, name, &fi);
                continue;
            }
            if (accept("=")) {
                if (tok_kind != 4) die("string initializer expected");
                lit = tok_num;
                has_init = 1;
                next();
            }
            expect(";");
            if (pass == 1) {
                if (is_str) {
                    if (has_init) die("global string initializer unsupported");
                    sym_add_string(name, 1);
                } else if (len) {
                    Sym *s = sym_add_char_array(name, len, 1);
                    if (has_init)
                        arena_set_literal(s->offset, len, lit);
                } else {
                    if (has_init) die("global char initializer unsupported");
                    sym_add_char(name, 1);
                }
            }
            continue;
        }

        {
            int rtype = 0;
            char name[32];

            if (is_kw("float")) { rtype = 1; next(); }
            else if (is_kw("string")) { rtype = 2; next(); }
            else {
                if (!is_kw("int")) die("int expected");
                next();
            }
            if (tok_kind != 1) die("name expected");
            strncpy(name, tok, sizeof(name) - 1);
            name[sizeof(name) - 1] = 0;
            next();

            if (tok_kind == 3 && !strcmp(tok, "(")) {
                parse_function(pass, rtype, 0, name, &fi);
                continue;
            }

            /* global int/float variable */
            if (accept("[")) {
                int len;
                if (rtype) die("float arrays not supported");
                if (tok_kind != 2) die("global array length expected");
                len = tok_num;
                next();
                expect("]");
                if (pass == 1)
                    sym_add_array(name, len, 1);
            } else if (pass == 1) {
                if (rtype) sym_add_float(name, 1);
                else sym_add_global(name);
            }
            expect(";");
        }
    }

    if (pass == 2 && fi != nfuncs)
        die("function table mismatch");
}

int main(int argc, char **argv)
{
    const char *in, *out, *be = "ir";
    if (argc >= 2 && !strcmp(argv[1], "-S")) {
        puts("Node="); putint((int)sizeof(Node));
        puts(" Sym="); putint((int)sizeof(Sym));
        puts(" IR="); putint((int)sizeof(RIR));
        puts(" SYMS_MAX="); putint(SYM_MAX);
        puts(" NODE_MAX="); putint(NODE_MAX);
        puts("\n");
        return 0;
    }
    int ai = 1;

    if (argc < 3) {
        puts("usage: csc [-b ir|mc] input output\n");
        return 2;
    }
    if (!strcmp(argv[ai], "-b")) {
        if (argc < 5) {
            puts("usage: csc [-b ir|mc] input output\n");
            return 2;
        }
        be = argv[ai + 1];
        ai += 2;
    }
    if (ai + 1 >= argc) {
        puts("usage: csc [-b ir|mc] input output\n");
        return 2;
    }
    in = argv[ai];
    out = argv[ai + 1];

    if (strcmp(be, "ir")) {
        if (!strcmp(be, "mc"))
            puts("csc: machine-code backend not implemented yet\n");
        else
            puts("csc: unknown backend\n");
        return 1;
    }

    src_fd = open(in);
    if (src_fd < 0)
        die("cannot open input");

    parse_program(1);
    nglobals = nsyms;
    src_rewind();
    if (out_begin(out) != 0)
        die("cannot create output");
    parse_program(2);

    {
        int mainid = func_lookup("main");
        if (mainid < 0) die("main required");
        if (out_finish(mainid) != 0) die("write failed");
    }

    puts("csc: ");
    puts(in);
    puts(" -> ");
    puts(out);
    puts("\n");
    return 0;
}
