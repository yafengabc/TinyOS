/* rcc: RIR8 -> native ELF (TinyOS userland), C implementation.
 *
 * This is the board-side counterpart of rvm.  It emits machine code
 * directly, writes an ELF32 ET_DYN image and wraps it in a stored LZ4TOS
 * envelope so exec() accepts it.  No assembler text and no libc are needed.
 */
#include "lib.h"
#include <string.h>
#include <stdint.h>

TOS_STACK(16 * 1024);

/* rcc is a native compiler: its output program is not subject to rvm's fixed
 * global/string/arena/frame windows.  Keep the input-side limits larger than
 * rvm's (4096 B strings, 2048 B arena, 1024 functions), and on the host accept
 * the whole RIR8 instruction range; the board compiler still has to fit its
 * own label tables in a C3 window, so its PC/label caps stay smaller. */
#if defined(__riscv) || defined(__arm__)
#define RIR_MAX   (1 << 20)
#define TEXT_MAX  (128 * 1024)
/* 12,288 labels, not 16,384.  Measured on 41 host-compiled images plus
 * synthetic ones: labels = nir + ~2.05 * nfunc + 35, so the board ceiling
 * (PC_MAX 8192 x FUNC_MAX 1024) needs about 10,300, and a pessimistic 3
 * labels per function still only reaches 11,271.  12,288 keeps ~1,000 slots
 * of headroom and saves 12 KiB of label_off plus 0.5 KiB of bitmaps. */
#define LABEL_MAX 12288
#define PC_MAX    8192
#define FUNC_MAX  1024
#else
#define RIR_MAX   (1 << 20)
#define TEXT_MAX  (1 << 20)
#define LABEL_MAX 131072
#define PC_MAX    65536
#define FUNC_MAX  1024
#endif
#define RCC_STR_MAX   4096
#define RCC_ARENA_MAX 2048
#define PC_LABEL_NONE (-1)
#define TEXT_OFF  0x100

/* Label/PC indices and parser PCs fit 16-bit signed values on the board
 * limits (LABEL_MAX 12288, PC_MAX 8192); the host keeps 32-bit tables because
 * LABEL_MAX/PC_MAX are much larger there. */
#if defined(__riscv) || defined(__arm__)
typedef int16_t func_pc_t;
typedef int16_t label_ref_t;
_Static_assert(LABEL_MAX <= 0x7fff && PC_MAX <= 0x7fff,
               "rcc 16-bit PC/label tables are too narrow");
#else
typedef int32_t func_pc_t;
typedef int32_t label_ref_t;
#endif
_Static_assert(FUNC_MAX <= 0xffff, "func_order is uint16_t");

/* Opcodes, native ids and the container header all come from rir8.h. */
#include "../rir8.h"

/* The RIR8 image is read in 2 KiB blocks.  Both passes scan the instruction
 * array sequentially, so a sliding window is all a compiler this size needs:
 * a 40 KiB image costs about twenty reads per pass, each one a memcpy of the
 * same bytes the 4 KiB window would have copied.  RIR_BLK must stay a power
 * of two (rir_read masks the offset with it).  The function table, string
 * pool and arena are small and are kept separately. */
#define RIR_BLK 2048
static uint8_t rir_blk[RIR_BLK];
static int rir_fd;
static int rir_len;
static int blk_off = -1;
static int blk_len;
static int code_off;
static uint8_t func_tab[FUNC_MAX * 2];
static uint8_t str_buf[RCC_STR_MAX];
static uint8_t arena_buf[RCC_ARENA_MAX];

static int text_len;
static int out_len;
static const char *out_path;
static int emit_pass;
static int rcc_repass;      /* RV32 branch-relaxation layout pass */
static int emit_pc;         /* current IR pc during emit_insn */
static int out_fd;

static int nir;
static int gsize;
static int entry_pc;
static int nfunc;
static const uint8_t *strpool;
static int strsize;
static const uint8_t *arena;
static int dsize;
static int dsize_img;
#define RCC_ARG_MAX  16
#define RCC_ARG_AREA (RCC_ARG_MAX * 4 + 256)
#define RCC_V2_MEM_MAX (64 * 1024 * 1024)
#define RCC_V2_NFRAME 44
static int v2_mode;
static int img_data_off;
static int arena_span;
static int mem_size;
static int v2_arg_base, v2_stack_base;
static int arg_table_off, arg_area_end;

/* Offsets are packed into 24 bits so 12,288 labels cost 36 KiB instead of
 * 48 KiB; board text can reach 128 KiB, which does not fit 16 bits. */
#define LABEL_OFF_NONE 0xFFFFFFu
/* label_off is not written until emission starts; the v2 stack analysis
 * reuses its storage for its two DP layers before that. */
static union {
    uint8_t bytes[LABEL_MAX * 3];
    int ints[(LABEL_MAX * 3) / 4];
} label_mem;
#define label_off label_mem.bytes
#define v2_dp label_mem.ints
#define v2_ndp (label_mem.ints + FUNC_MAX)
static int label_off_get(int l)
{
    const uint8_t *p = label_off + (unsigned)l * 3;
    uint32_t v = (uint32_t)p[0] | ((uint32_t)p[1] << 8) |
                 ((uint32_t)p[2] << 16);
    return v == LABEL_OFF_NONE ? -1 : (int)v;
}
static void label_off_set(int l, int v)
{
    uint8_t *p = label_off + (unsigned)l * 3;
    uint32_t u = v < 0 ? LABEL_OFF_NONE : (uint32_t)v;
    p[0] = (uint8_t)u;
    p[1] = (uint8_t)(u >> 8);
    p[2] = (uint8_t)(u >> 16);
}
/* Per-label pass-2 flags used to be a byte each; bit-packing cuts 12 KiB to
 * 1.5 KiB per set on the board.  Labels are always < LABEL_MAX. */
#define LABEL_BITSET_BYTES ((LABEL_MAX + 7) / 8)
static uint8_t label_seen[LABEL_BITSET_BYTES];
static uint8_t label_used[LABEL_BITSET_BYTES]; /* referenced by emitted code */
#define LABEL_BIT(set, l) ((set)[(l) >> 3] & (uint8_t)(1u << ((l) & 7)))
#define LABEL_SET(set, l) ((set)[(l) >> 3] |= (uint8_t)(1u << ((l) & 7)))
static int label_next;
static int label_total;
static int label_base;
static label_ref_t pc_label[PC_MAX];
static label_ref_t func_label[FUNC_MAX];
#if defined(__riscv) || defined(__arm__)
#define PC_LABEL_SHORT_BIT 0x4000u
#define PC_LABEL_INDEX_MASK 0x3fffu
#else
#define PC_LABEL_SHORT_BIT 0x40000000u
#define PC_LABEL_INDEX_MASK 0x3fffffffu
#endif
#define PC_LABEL_GET(pc) ((int)((unsigned)pc_label[(pc)] & PC_LABEL_INDEX_MASK))
#define PC_LABEL_IS_SHORT(pc) (((unsigned)pc_label[(pc)] & PC_LABEL_SHORT_BIT) != 0)

static void die(const char *s)
{
    puts("rcc: ");
    puts(s);
    puts("\n");
    exit(1);
}

static int write_all_fd(int fd, const uint8_t *p, int n);

static uint32_t get32(const uint8_t *p)
{
    return (uint32_t)p[0] | ((uint32_t)p[1] << 8) |
           ((uint32_t)p[2] << 16) | ((uint32_t)p[3] << 24);
}

static void put32(uint8_t *p, uint32_t v)
{
    p[0] = (uint8_t)v;
    p[1] = (uint8_t)(v >> 8);
    p[2] = (uint8_t)(v >> 16);
    p[3] = (uint8_t)(v >> 24);
}

static void put16(uint8_t *p, uint16_t v)
{
    p[0] = (uint8_t)v;
    p[1] = (uint8_t)(v >> 8);
}

static void rir_read(void *dst, int off, int len)
{
    uint8_t *p = dst;
    if (off < 0 || len < 0 || off > rir_len - len)
        die("short RIR8 image");
    while (len > 0) {
        int avail, k;
        if (off < blk_off || off >= blk_off + blk_len) {
            blk_off = off & ~(RIR_BLK - 1);
            if (lseek(rir_fd, blk_off, 0) < 0)
                die("seek failed");
            blk_len = read(rir_fd, rir_blk, RIR_BLK);
            if (blk_len <= 0)
                die("read failed");
        }
        avail = blk_off + blk_len - off;
        k = len < avail ? len : avail;
        memcpy(p, rir_blk + (off - blk_off), (size_t)k);
        p += k;
        off += k;
        len -= k;
    }
}

/* Decode one RIR8 record and cache it: the analysis and both emit passes ask
 * for op/a/b/c/d repeatedly on the same pc.  Relative RIR8 branch targets are
 * converted to the absolute PCs the native backends expect. */
static int rir_cached_pc = -1;
static int rir_opv, rir_av, rir_bv, rir_cv, rir_dv;

static void rir_fetch(int pc)
{
    uint8_t raw[8];
    uint32_t w0, w1;
    int op, a, b, c, d;

    if (pc == rir_cached_pc)
        return;
    rir_read(raw, code_off + pc * 8, 8);
    w0 = get32(raw);
    w1 = get32(raw + 4);
    rir8_unpack(w0, w1, &op, &a, &b, &c, &d);
    if (op == R_JMP)
        a += pc + 1;
    else if (op == R_JZ)
        b += pc + 1;
    else if (op >= R_JLT && op <= R_JNE_I)
        c += pc + 1;
    rir_cached_pc = pc;
    rir_opv = op; rir_av = a; rir_bv = b; rir_cv = c; rir_dv = d;
}

static int ir_a(int pc) { rir_fetch(pc); return rir_av; }
static int ir_b(int pc) { rir_fetch(pc); return rir_bv; }
static int ir_c(int pc) { rir_fetch(pc); return rir_cv; }
static int ir_d(int pc) { rir_fetch(pc); return rir_dv; }
static int ir_op(int pc) { rir_fetch(pc); return rir_opv; }

/* Register argument passing is an internal rcc calling convention.  It is
 * enabled only when every R_ARG belongs to a contiguous ARG* group followed
 * directly by CALL or NATIVEC, as csc emits; hand-written/non-canonical
 * images keep the shared data_argbuf convention instead. */
static int rcc_reg_args;
static int rcc_main_argc;

static int scan_reg_arg_groups(void)
{
    int pc;
    for (pc = 0; pc < nir; pc++) {
        int op = ir_op(pc), j;
        if (op != R_ARG)
            continue;
        j = pc + 1;
        while (j < nir && ir_op(j) == R_ARG)
            j++;
        if (j >= nir)
            return 0;
        op = ir_op(j);
        if (op != R_CALL && op != R_NATIVEC)
            return 0;
    }
    return 1;
}

/* True when the ARG group containing pc ends in a function CALL and all its
 * argument indices fit the backend's argument registers. */
static int arg_group_uses_regs(int pc, int nregs)
{
    int lo = pc, j;
    if (!rcc_reg_args)
        return 0;
    while (lo > 0 && ir_op(lo - 1) == R_ARG)
        lo--;
    j = lo;
    while (j < nir && ir_op(j) == R_ARG) {
        int a = ir_a(j);
        if (a < 0 || a >= nregs)
            return 0;
        j++;
    }
    return j < nir && ir_op(j) == R_CALL;
}

static void e32(uint32_t v)
{
    uint8_t b[4];
    if (text_len + 4 > TEXT_MAX)
        die("text overflow");
    if (emit_pass == 2) {
        put32(b, v);
        if (write_all_fd(out_fd, b, 4) < 0)
            die("write failed");
    }
    text_len += 4;
}

static void e_bytes(const uint8_t *p, int n)
{
    if (text_len + n > TEXT_MAX)
        die("text overflow");
    if (emit_pass == 2 && write_all_fd(out_fd, p, n) < 0)
        die("write failed");
    text_len += n;
}

/* ---- labels and fixups ---------------------------------------------- */

static int alloc_label(void)
{
    int l = label_next++;
    if (l >= LABEL_MAX)
        die("too many labels");
    if ((emit_pass == 2 || rcc_repass) && l >= label_total)
        die("label order mismatch");
    if (l >= label_total) {
        label_off_set(l, -1);
        label_total = l + 1;
    }
    return l;
}

static int new_label(void)
{
    return alloc_label();
}

static void bind_label(int l)
{
    label_off_set(l, text_len);
    if (emit_pass == 2 || rcc_repass)
        LABEL_SET(label_seen, l);
}

static int data_strpool, data_arena, data_g, data_argbuf, data_pwmreq;
static int data_statbuf, data_rir_argc;
static int data_v2_sp, data_v2_fb, data_callr_target;
static int data_va;

/* ---- RIR program analysis ------------------------------------------- */

static func_pc_t func_start[FUNC_MAX];
static func_pc_t func_end[FUNC_MAX];
static uint16_t func_order[FUNC_MAX];
static uint16_t max_argc[FUNC_MAX];
static int main_fid = -1;

/* Opcodes whose native expansion may call a runtime helper or another
 * function and therefore clobber the link register.  The list is
 * conservative across backends (Thumb-1 divides call helpers, RV32 divides
 * inline). */
static int ir_clobbers_lr(int op)
{
    switch (op) {
    case R_CALL:
    case R_NATIVE: case R_NATIVER: case R_NATIVEC:
    case R_PRINT: case R_PRINTV: case R_PRINTSTR:
    case R_PRINTFIX: case R_PRINTFIXV: case R_PRINTFIXN:
    case R_BOUNDS:
    case R_LOADA: case R_STOREA: case R_STOREA_I:
    case R_LOADB: case R_STOREB:
    case R_STRLEN: case R_STRCMP: case R_STRCPY: case R_STRCAT:
    case R_ATOI: case R_FMUL: case R_FDIV:
    case R_DIV: case R_MOD: case R_DIVU: case R_MODU:
    case R_CALLR:
        return 1;
    default:
        return 0;
    }
}

static int func_clobbers_lr(int fid)
{
    int pc;
    for (pc = func_start[fid]; pc < func_end[fid]; pc++)
        if (ir_clobbers_lr(ir_op(pc)))
            return 1;
    return 0;
}

static int func_has_spills(int fid)
{
    int pc;
    for (pc = func_start[fid]; pc < func_end[fid]; pc++) {
        int op = ir_op(pc);
        if (op == R_LOADL || op == R_STOREL)
            return 1;
    }
    return 0;
}

/* Which runtime helpers the image actually uses.  Emitting all of them costs
 * about 2.5 KiB of text that a small program never calls; the backend binds
 * only the groups selected here.  Dependencies are folded in by the scan
 * (a string compare needs the length helper, float printing needs the
 * integer printer). */
static struct {
    unsigned capture : 1, bounds : 1, pint : 1, pin : 1, print_str : 1;
    unsigned slen : 1, scmp : 1, scpy : 1, scat : 1, atoi : 1;
    unsigned fmul : 1, fdiv : 1, fix : 1, fixn0 : 1, fixn : 1;
    unsigned div : 1, argv : 1, callr : 1;
} needs;

/* NAT_CAPTURE / NAT_ARGC / NAT_ARGV come from rir8.h, which also pins every
 * id the backends dispatch on. */

static void scan_needs(void)
{
    int i;

    memset(&needs, 0, sizeof needs);
    for (i = 0; i < nir; i++) {
        int op = ir_op(i);

        switch (op) {
        case R_PRINT:      needs.pint = 1; break;
        case R_PRINTV:     needs.pin = 1; break;
        case R_PRINTSTR:   needs.print_str = 1; break;
        case R_BOUNDS:
        case R_LOADB:
        case R_STOREB:
        case R_LOADA:
        case R_STOREA:
        case R_STOREA_I:   needs.bounds = 1; break;
        case R_STRLEN:     needs.slen = 1; break;
        case R_DIV:
        case R_MOD:
        case R_DIVU:
        case R_MODU:       needs.div = 1; break;
        case R_CALLR:      needs.callr = needs.bounds = 1; break;
        case R_STRCMP:     needs.scmp = 1; break;
        case R_STRCPY:     needs.scpy = needs.slen = 1; break;
        case R_STRCAT:     needs.scat = needs.slen = 1; break;
        case R_ATOI:       needs.atoi = 1; break;
        case R_FMUL:       needs.fmul = 1; break;
        case R_FDIV:       needs.fdiv = 1; break;
        case R_PRINTFIX:   needs.fix = needs.pin = 1; break;
        case R_PRINTFIXV:  needs.fixn0 = needs.pin = 1; break;
        case R_PRINTFIXN:  needs.fixn = needs.pin = 1; break;
        case R_NATIVEC:
            if (ir_a(i) == NAT_CAPTURE)
                needs.capture = 1;
            if (ir_a(i) == NAT_ARGC || ir_a(i) == NAT_ARGV)
                needs.argv = 1;
            break;
        case R_NATIVE:
        case R_NATIVER:
            if (ir_a(i) == NAT_ARGC || ir_a(i) == NAT_ARGV)
                needs.argv = 1;
            break;
        default:
            break;
        }
    }
}

static void analyze(void)
{
    int i, j;
    if (nir <= 0 || nfunc <= 0 || nfunc > FUNC_MAX)
        die("bad image header");
    if (entry_pc < 0 || entry_pc >= nir)
        die("bad entry pc");
    for (i = 0; i < nfunc; i++)
        func_start[i] = (int)func_tab[i * 2] | ((int)func_tab[i * 2 + 1] << 8);
    for (i = 0; i < nfunc; i++) {
        func_end[i] = nir;
        for (j = 0; j < nfunc; j++)
            if (func_start[j] > func_start[i] && func_start[j] < func_end[i])
                func_end[i] = func_start[j];
        if (func_start[i] < 0 || func_start[i] >= func_end[i])
            die("bad function range");
        if (func_start[i] == entry_pc)
            main_fid = i;
        max_argc[i] = 0;
    }
    if (main_fid < 0)
        die("entry is not a function start");
    for (i = 0; i < nfunc; i++)
        func_order[i] = i;
    for (i = 1; i < nfunc; i++) {
        int x = func_order[i];
        j = i - 1;
        while (j >= 0 && func_start[func_order[j]] > func_start[x]) {
            func_order[j + 1] = func_order[j];
            j--;
        }
        func_order[j + 1] = x;
    }
    {
        int max_cr = 0;
        for (i = 0; i < nir; i++) {
            if (ir_op(i) == R_CALL) {
                int fid = ir_a(i), argc = ir_c(i);
                if (fid < 0 || fid >= nfunc)
                    die("bad CALL target");
                if (argc > max_argc[fid])
                    max_argc[fid] = argc;
            } else if (ir_op(i) == R_CALLR) {
                if (ir_c(i) > max_cr)
                    max_cr = ir_c(i);
            }
        }
        if (max_cr > 0) {
            for (i = 0; i < nfunc; i++)
                if (i != main_fid && max_argc[i] < max_cr)
                    max_argc[i] = max_cr;
        }
    }
    for (i = 0; i < PC_MAX; i++)
        pc_label[i] = PC_LABEL_NONE;
    for (i = 0; i < FUNC_MAX; i++)
        func_label[i] = -1;
}

/* RIR registers above VREG_IN_REG spill to the frame; R_LOADL/R_STOREL slots
 * start right after them.  Keep this in step with the backend's LOCAL_BASE. */
#if defined(RCC_ARCH_THUMB1)
#define RIR_SLOT_BYTES 48      /* 12 slots: RIR 4..15 */
#else
#define RIR_SLOT_BYTES 36      /*  9 slots: RIR 7..15 */
#endif

static int frame_for(int fid)
{
    int pc, maxslot = -1, frame;
    for (pc = func_start[fid]; pc < func_end[fid]; pc++) {
        int op = ir_op(pc);
        if (op == R_LOADL && ir_a(pc) > maxslot)
            maxslot = ir_a(pc);
        if (op == R_STOREL && ir_b(pc) > maxslot)
            maxslot = ir_b(pc);
    }
    frame = 20 + RIR_SLOT_BYTES + 4 * (maxslot + 1);
    if (frame < 64)
        frame = 64;
    return (frame + 15) & ~15;
}

/* Field indices of register operands read by an RIR instruction.  This is
 * the backend-independent half of csc's register-use map; func_used_mask
 * also marks the destination fields so every callee-saved slot a function
 * touches is preserved. */
static int ir_used_fields(int op, int *f)
{
    switch (op) {
    case R_MOV: case R_JZ: case R_RET: case R_PRINT: case R_PRINTV:
        f[0] = 0; return 1;
    case R_ADD: case R_SUB: case R_MUL: case R_DIV: case R_MOD:
    case R_LT: case R_GT: case R_EQ: case R_NE: case R_LE: case R_GE:
    case R_AND: case R_OR: case R_XOR:
    case R_SHL: case R_SHRU: case R_SHR:
    case R_LTU: case R_LEU: case R_GTU: case R_GEU:
    case R_DIVU: case R_MODU:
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
    case R_NOT: case R_LSRI: case R_PUTC: f[0] = 0; return 1;
    case R_LD8: case R_LD8U: case R_LD16: case R_LD16U: case R_LD32:
    case R_MEMSET0: f[0] = 0; return 1;
    case R_ST8: case R_ST16: case R_ST32: f[0] = 0; f[1] = 2; return 2;
    case R_CALLR: case R_MEMCPY: case R_MEMSET:
        f[0] = 0; f[1] = 1; return 2;
    case R_ENTER: case R_LOCAL: return 0;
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

/* Field index of the destination register, or -1. */
static int ir_dest_field(int op)
{
    switch (op) {
    case R_CONST: case R_MOV: case R_ADD: case R_SUB: case R_MUL: case R_DIV: case R_MOD:
    case R_LT: case R_GT: case R_EQ: case R_NE: case R_LE: case R_GE:
    case R_LOADG: case R_LOADA: case R_LOADL:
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
    case R_AND: case R_OR: case R_XOR: case R_NOT:
    case R_SHL: case R_SHRU: case R_SHR: case R_LSRI:
    case R_LTU: case R_LEU: case R_GTU: case R_GEU:
    case R_DIVU: case R_MODU:
    case R_LD8: case R_LD8U: case R_LD16: case R_LD16U: case R_LD32:
    case R_LOCAL:
        return 3;   /* d */
    case R_CALLR:
        return 1;   /* b */
    default:
        return -1;
    }
}

/* RIR registers a function can touch: every operand plus the argument slots
 * its prologue writes (and main's argc slot).  The backend intersects this
 * with the RIR registers that live in machine registers. */
static uint16_t func_used_mask(int fid)
{
    uint16_t mask = 0;
    int pc, i, n, vals[4], f[3], d;

    for (pc = func_start[fid]; pc < func_end[fid]; pc++) {
        int op = ir_op(pc);
        vals[0] = ir_a(pc); vals[1] = ir_b(pc);
        vals[2] = ir_c(pc); vals[3] = ir_d(pc);
        n = ir_used_fields(op, f);
        for (i = 0; i < n; i++) {
            int v = vals[f[i]];
            if (v >= 0 && v < 16)
                mask |= (uint16_t)(1u << v);
        }
        d = ir_dest_field(op);
        if (d >= 0) {
            int v = vals[d];
            if (v >= 0 && v < 16)
                mask |= (uint16_t)(1u << v);
        }
    }
    n = max_argc[fid];
    if (n > 16) n = 16;
    for (i = 0; i < n; i++)
        mask |= (uint16_t)(1u << i);
    if (fid == main_fid && rcc_main_argc)
        mask |= 1u;             /* prologue initializes RIR0 from argc */
    return mask;
}

/* The prologue loads data_rir_argc into RIR0 only for main.  If main's first
 * instruction writes RIR0 without reading it, the entry value is dead. */
static int main_entry_argc_live(void)
{
    int pc, op, vals[4], f[3], n, i, d;

    if (main_fid < 0 || func_start[main_fid] >= func_end[main_fid])
        return 1;
    pc = func_start[main_fid];
    op = ir_op(pc);
    vals[0] = ir_a(pc);
    vals[1] = ir_b(pc);
    vals[2] = ir_c(pc);
    vals[3] = ir_d(pc);
    n = ir_used_fields(op, f);
    for (i = 0; i < n; i++)
        if (vals[f[i]] == 0)
            return 1;
    d = ir_dest_field(op);
    if (d >= 0 && vals[d] == 0)
        return 0;
    return 1;
}

#if defined(__riscv) || defined(RCC_ARCH_RV32)
#include "rv32.inc"
#elif defined(RCC_ARCH_THUMB1)
#include "thumb1.inc"
#elif defined(__arm__) || defined(RCC_ARCH_THUMB2)
#include "thumb2.inc"
#else
#error "rcc: no backend selected (RCC_ARCH_RV32 / RCC_ARCH_THUMB1 / RCC_ARCH_THUMB2)"
#endif

static void write_elf_header(int data_off, int data_filesz, int data_memsz)
{
    uint8_t h[TEXT_OFF];
    memset(h, 0, sizeof h);
    h[0] = 0x7f; h[1] = 'E'; h[2] = 'L'; h[3] = 'F';
    h[4] = 1; h[5] = 1; h[6] = 1;
    put16(h + 16, 3);                      /* ET_DYN */
    put16(h + 18, (uint16_t)rcc_arch_machine());                    /* EM_RISCV */
    put32(h + 20, 1);
    put32(h + 24, 0);                      /* entry */
    put32(h + 28, 52);                     /* phoff */
    put32(h + 32, 0);                      /* shoff */
    put32(h + 36, rcc_arch_flags());
    put16(h + 40, 52);
    put16(h + 42, 32);
    put16(h + 44, 2);
    put16(h + 46, 0);
    put16(h + 48, 0);
    put16(h + 50, 0);

    /* PT_LOAD text */
    put32(h + 52, 1);
    put32(h + 56, TEXT_OFF);
    put32(h + 60, 0);
    put32(h + 64, 0);
    put32(h + 68, (uint32_t)text_len);
    put32(h + 72, (uint32_t)text_len);
    put32(h + 76, 5);
    put32(h + 80, 16);

    /* PT_LOAD data+bss */
    put32(h + 84, 1);
    put32(h + 88, (uint32_t)data_off);
    put32(h + 92, (uint32_t)data_va);
    put32(h + 96, (uint32_t)data_va);
    put32(h + 100, (uint32_t)data_filesz);
    put32(h + 104, (uint32_t)data_memsz);
    put32(h + 108, 6);
    put32(h + 112, 16);

    if (write_all_fd(out_fd, h, TEXT_OFF) < 0)
        die("write failed");
}

static int lz4_size(int n)
{
    if (n < 15)
        return 1 + n;
    return 1 + 1 + (n - 15) / 255 + n;
}

static int write_all_fd(int fd, const uint8_t *p, int n)
{
    int off = 0;
    while (off < n) {
        int w = write(fd, p + off, n - off);
        if (w <= 0)
            return -1;
        off += w;
    }
    return 0;
}

static int lz4_token(int fd, int n)
{
    /* Stream the extended length one byte at a time.  A fixed 256-byte
     * buffer overflowed once the output passed ~65 KB (issue #6): the token
     * itself is 2 + (n-15)/255 bytes long. */
    uint8_t b;
    int rem;

    if (n < 15) {
        b = (uint8_t)(n << 4);
        return write_all_fd(fd, &b, 1);
    }
    b = 0xf0;
    if (write_all_fd(fd, &b, 1) < 0)
        return -1;
    rem = n - 15;
    b = 255;
    while (rem >= 255) {
        if (write_all_fd(fd, &b, 1) < 0)
            return -1;
        rem -= 255;
    }
    b = (uint8_t)rem;
    return write_all_fd(fd, &b, 1);
}

static int load_rir(const char *path)
{
    rir_fd = open(path);
    if (rir_fd < 0)
        return -1;
    rir_len = lseek(rir_fd, 0, 2);      /* SEEK_END */
    if (rir_len < 28)
        return -1;
    blk_off = -1;
    blk_len = 0;
    return 0;
}

static void parse_rir(void)
{
    uint8_t h[RIR8_HDR];
    rir8_hdr_t hd;
    int func_off, str_off, arena_off;
    if (rir_len < RIR8_HDR)
        die("short RIR8 header");
    if (rir_len > RIR_MAX)
        die("RIR8 image too large");
    rir_read(h, 0, RIR8_HDR);
    if (rir8_parse_hdr(h, &hd) != 0)
        die("not a RIR8 image");
    v2_mode = (hd.version >= 2);
    nir = hd.nir;
    gsize = hd.gsize;
    entry_pc = hd.entry;
    nfunc = hd.nfunc;
    strsize = hd.strsize;
    dsize = hd.dsize;
    dsize_img = dsize;
    if (nfunc > FUNC_MAX ||
        strsize > (int)sizeof str_buf ||
        (!v2_mode && dsize > (int)sizeof arena_buf))
        die("bad RIR8 header");
    if (v2_mode) {
        int64_t bss_start = ((int64_t)dsize + 3) & ~3;
        int64_t static_end = bss_start + gsize;
        int64_t ab = (static_end + 15) & ~15;
        int64_t sb = (ab + RCC_ARG_AREA + 15) & ~15;
        if (dsize > RCC_V2_MEM_MAX || static_end > RCC_V2_MEM_MAX ||
            sb > RCC_V2_MEM_MAX)
            die("RIR8 v2 memory too large");
        v2_arg_base = (int)ab;
        v2_stack_base = (int)sb;
        arg_table_off = v2_arg_base;
        arg_area_end = v2_stack_base;
    }
    if (nir > PC_MAX)
        die("pc out of range");
    code_off = RIR8_HDR;
    func_off = code_off + nir * 8;
    str_off = func_off + nfunc * 2;
    arena_off = str_off + strsize;
    img_data_off = arena_off;
    if ((int64_t)arena_off + dsize > (int64_t)rir_len)
        die("truncated RIR8 image");
    rir_read(func_tab, func_off, nfunc * 2);
    if (strsize > 0)
        rir_read(str_buf, str_off, strsize);
    if (!v2_mode && dsize > 0)
        rir_read(arena_buf, arena_off, dsize);
    strpool = str_buf;
    arena = arena_buf;
    rir_cached_pc = -1;
}

static int align16(int v) { return (v + 15) & ~15; }
static int align4k(int v) { return (v + 4095) & ~4095; }

static void write_zeros(int fd, int n)
{
    static const uint8_t z[64];
    while (n > 0) {
        int k = n > (int)sizeof z ? (int)sizeof z : n;
        if (write_all_fd(fd, z, k) < 0)
            die("write failed");
        n -= k;
    }
}

static int v2_clamp_add(int a, int b)
{
    if (a >= RCC_V2_MEM_MAX || b >= RCC_V2_MEM_MAX - a)
        return RCC_V2_MEM_MAX;
    return a + b;
}

/* Bound the v2 arena stack area from the IR: each function's R_ENTER frame
 * sizes plus the deepest call chain (up to max(44, nfunc) activations, so
 * rvm's 44-frame limit and any acyclic chain in the image are covered).
 * Indirect calls conservatively may target any function except main. */
static int v2_stack_need(void)
{
    int depth = nfunc > RCC_V2_NFRAME ? nfunc : RCC_V2_NFRAME;
    int f, pc, d, changed;

    for (f = 0; f < nfunc; f++)
        v2_dp[f] = 0;
    for (d = 0; d < depth; d++) {
        int top1 = 0, top2 = 0, top1_id = -1;
        for (f = 0; f < nfunc; f++) {
            int v = v2_dp[f];
            if (v > top1) {
                top2 = top1;
                top1 = v;
                top1_id = f;
            } else if (v > top2) {
                top2 = v;
            }
        }
        changed = 0;
        for (f = 0; f < nfunc; f++) {
            int frame = 0, best = 0, has_callr = 0;
            for (pc = func_start[f]; pc < func_end[f]; pc++) {
                int op = ir_op(pc);
                if (op == R_ENTER && ir_a(pc) > 0)
                    frame = v2_clamp_add(frame, ir_a(pc));
                else if (op == R_CALL) {
                    int tf = ir_a(pc);
                    if (tf >= 0 && tf < nfunc && v2_dp[tf] > best)
                        best = v2_dp[tf];
                } else if (op == R_CALLR) {
                    has_callr = 1;
                }
            }
            if (has_callr) {
                int v = (top1_id == main_fid) ? top2 : top1;
                if (v > best)
                    best = v;
            }
            v2_ndp[f] = v2_clamp_add(frame, best);
            if (v2_ndp[f] != v2_dp[f])
                changed = 1;
        }
        for (f = 0; f < nfunc; f++)
            v2_dp[f] = v2_ndp[f];
        if (!changed)
            break;
    }
    return v2_dp[main_fid];
}

static void generate(void)
{
    int data_off, data_filesz, bss, g_bytes, arena_bytes, argbuf_off, pwm_off;
    int text_final, span, blen, fd;

    data_strpool = new_label();
    data_arena = new_label();
    data_g = new_label();
    data_argbuf = new_label();
    data_pwmreq = new_label();
    data_statbuf = new_label();
    data_rir_argc = new_label();
    data_v2_sp = new_label();
    data_v2_fb = new_label();
    data_callr_target = new_label();
    analyze();
    if (v2_mode) {
        int need = v2_stack_need();
        if (v2_stack_base > RCC_V2_MEM_MAX - need)
            die("RIR8 v2 memory too large");
        arena_span = v2_stack_base + need;
        if (arena_span < 16)
            arena_span = 16;
        mem_size = arena_span;
    }
    rcc_reg_args = v2_mode ? 0 : scan_reg_arg_groups();
    rcc_main_argc = main_entry_argc_live();
    scan_needs();
    if (!v2_mode) {
        if (needs.argv) {
            if (dsize_img + RCC_ARG_AREA > (int)sizeof arena_buf)
                die("arena too large for command-line arguments");
            dsize = dsize_img + RCC_ARG_AREA;
        }
        mem_size = dsize;
        arg_table_off = dsize_img;
        arg_area_end = dsize;
    }

    rcc_arch_init_labels();

    label_base = label_next;

    emit_pass = 1;
    rcc_repass = 0;
    rcc_arch_emit_body();
#if defined(__riscv) || defined(RCC_ARCH_RV32)
    rcc_arch_relax_branches();
    rcc_repass = 1;
    label_next = label_base;
    memset(label_seen, 0, sizeof label_seen);
    memset(label_used, 0, sizeof label_used);
    rcc_arch_emit_body();
    rcc_repass = 0;
#endif
    text_final = text_len;

    {
        int da = rcc_arch_data_align();
        data_va = (text_final + da - 1) & ~(da - 1);
        data_off = (TEXT_OFF + text_final + da - 1) & ~(da - 1);
    }
    if (v2_mode) {
        arena_bytes = (dsize_img + 3) & ~3;
    } else {
        arena_bytes = (dsize + 3) & ~3;
        arena_span = arena_bytes;
    }
    data_filesz = arena_bytes;
    g_bytes = v2_mode ? 4 : gsize * 4;
    if (g_bytes <= 0)
        g_bytes = 4;
    argbuf_off = (g_bytes + 3) & ~3;
    pwm_off = argbuf_off + 64;
    bss = pwm_off + 12 + 8 + 4;
    if (v2_mode)
        bss += 12;

    label_off_set(data_arena, data_va);
    label_off_set(data_g, data_va + arena_span);
    label_off_set(data_argbuf, data_va + arena_span + argbuf_off);
    label_off_set(data_pwmreq, data_va + arena_span + pwm_off);
    label_off_set(data_statbuf, data_va + arena_span + pwm_off + 12);
    label_off_set(data_rir_argc, data_va + arena_span + pwm_off + 20);
    if (v2_mode) {
        label_off_set(data_v2_sp, data_va + arena_span + pwm_off + 24);
        label_off_set(data_v2_fb, data_va + arena_span + pwm_off + 28);
        label_off_set(data_callr_target, data_va + arena_span + pwm_off + 32);
    }
    data_bss_size = bss;

    out_len = data_off + data_filesz;
    /* The LZ4 header carries a 32-bit length, but generating a multi-GB
     * image is a bug rather than a useful outcome. */
    if (out_len > 64 * 1024 * 1024)
        die("output too large (over 64 MiB)");
    span = align4k(data_va + arena_span + bss);
    blen = lz4_size(out_len);

    fd = create(out_path);
    if (fd < 0)
        die("cannot create output");
    out_fd = fd;
    {
        uint8_t hdr[28];
        memset(hdr, 0, sizeof hdr);
        memcpy(hdr, "LZ4TOS", 6);
        put16(hdr + 6, 1);
        put32(hdr + 8, (uint32_t)out_len);
        put32(hdr + 12, (uint32_t)blen);
        put32(hdr + 16, (uint32_t)span);
        put32(hdr + 20, 0);
        put32(hdr + 24, 0);
        if (write_all_fd(fd, hdr, 28) < 0)
            die("write failed");
    }
    if (lz4_token(fd, out_len) < 0)
        die("write failed");
    text_len = text_final;
    write_elf_header(data_off, data_filesz, arena_span + bss);

    emit_pass = 2;
    label_next = label_base;
    memset(label_seen, 0, sizeof label_seen);
    memset(label_used, 0, sizeof label_used);
    rcc_arch_emit_body();
    if (text_len != text_final)
        die("pass size mismatch");
    {
        /* A helper that is pruned but still called would silently jump to
         * its pass-1 offset.  Make that a compile error. */
        int l;

        for (l = 0; l < label_total; l++)
            if (LABEL_BIT(label_used, l) && !LABEL_BIT(label_seen, l)) {
                puts("rcc: unbound label ");
                putint(l);
                puts("\n");
                die("emitted code calls a label that was not bound");
            }
    }
    write_zeros(fd, data_off - (TEXT_OFF + text_final));
    if (v2_mode) {
        int off = 0;
        while (off < dsize_img) {
            int k = dsize_img - off;
            if (k > (int)sizeof arena_buf)
                k = (int)sizeof arena_buf;
            rir_read(arena_buf, img_data_off + off, k);
            if (write_all_fd(fd, arena_buf, k) < 0)
                die("write failed");
            off += k;
        }
        write_zeros(fd, data_filesz - dsize_img);
    } else {
        if (dsize > 0 && write_all_fd(fd, arena, dsize) < 0)
            die("write failed");
        write_zeros(fd, arena_bytes - dsize);
    }
    close(fd);

    puts("rcc: ");
    putint(text_final);
    puts(" text, ");
    putint(out_len);
    puts(" elf, ");
    putint(blen + 28);
    puts(" tos, ");
    putint(rcc_arch_labels());
    puts(" labels\n");
}

int main(int argc, char **argv)
{
    if (argc < 3) {
        puts("usage: rcc input.rir output.tos\n");
        return 2;
    }
    out_path = argv[2];
    if (load_rir(argv[1]) < 0)
        die("cannot read input");
    parse_rir();
    generate();
    return 0;
}
