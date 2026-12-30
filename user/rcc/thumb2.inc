/* Thumb-2 backend (ARMv7-M / ARMv8-M Mainline).  Included by rcc.c when the
 * target is Cortex-M3/M33.  Stage 1 of the port: integer core, calls,
 * globals/arrays, print int and bounds.  Strings, floats and the native
 * syscalls are still refused with a diagnostic so a half-built backend cannot
 * pretend to have compiled a program.
 *
 * ABI chosen here: the first seven RIR registers live in r4..r10 (callee
 * saved), RIR 7..15 live in frame slots, r0..r3/r12 are scratch and r0 is the
 * return value.  Arguments travel through the same `data_argbuf` word array
 * the RV32 backend uses, so no argument registers have to survive a nested
 * call.
 */
#if defined(__arm__) || defined(RCC_ARCH_THUMB2)

#define ARM_SCRATCH0 0
#define ARM_SCRATCH1 1
#define ARM_SCRATCH2 2
#define ARM_SCRATCH3 3
#define ARM_TMP      12
#define ARM_SP       13
#define ARM_LR       14
#define ARM_PC       15

#define VREG_IN_REG 8          /* RIR 0..6 -> r4..r10, 7 -> r12        */
#define SLOT_BYTES 40          /* 9 slots (RIR 7..15) + alignment      */

/* ---- instruction encoders ------------------------------------------- */

static void e16(uint16_t v)
{
    uint8_t b[2];
    b[0] = (uint8_t)v;
    b[1] = (uint8_t)(v >> 8);
    e_bytes(b, 2);
}

static void e_add_imm(int rd, int rn, int imm);
static void e_sub_imm(int rd, int rn, int imm);

static void e32h(uint16_t a, uint16_t b)
{
    e16(a);
    e16(b);
}

static void e_movw(int rd, uint32_t v)
{
    e32h((uint16_t)(0xF240 | (((v >> 11) & 1) << 10) | ((v >> 12) & 0xF)),
         (uint16_t)((((v >> 8) & 7) << 12) | ((rd & 0xF) << 8) | (v & 0xFF)));
}

static void e_movt(int rd, uint32_t v)
{
    e32h((uint16_t)(0xF2C0 | (((v >> 27) & 1) << 10) | ((v >> 28) & 0xF)),
         (uint16_t)((((v >> 24) & 7) << 12) | ((rd & 0xF) << 8) |
                    ((v >> 16) & 0xFF)));
}

static void e_li(int rd, uint32_t v)
{
    e_movw(rd, v);
    if (v > 0xFFFFu)
        e_movt(rd, v);
}

static void e_mov_w(int rd, int rm)
{
    e32h((uint16_t)(0xEA4F), (uint16_t)((rd << 8) | (rm & 0xF)));
}

static void e_add_reg(int rd, int rn, int rm)
{
    e32h((uint16_t)(0xEB00 | (rn & 0xF)), (uint16_t)((rd << 8) | (rm & 0xF)));
}

static void e_sub_reg(int rd, int rn, int rm)
{
    e32h((uint16_t)(0xEBA0 | (rn & 0xF)), (uint16_t)((rd << 8) | (rm & 0xF)));
}

static void e_add_imm(int rd, int rn, int imm)
{
    if (imm < 0) {
        e_sub_imm(rd, rn, -imm);
        return;
    }
    if (imm == 0) {
        e_mov_w(rd, rn);
        return;
    }
    if (imm <= 0xFFF) {
        /* ADDW (immediate) T4: plain 12-bit immediate, no flags.  The
         * modified-immediate T3 form only covers rotated 8-bit constants; a
         * raw imm12 placed in that encoding silently decoded to the wrong
         * value past ~255 (e.g. b[0] at offset 1200 in bigarray). */
        e32h((uint16_t)(0xF200 | (((imm >> 11) & 1) << 10) | (rn & 0xF)),
             (uint16_t)((((imm >> 8) & 7) << 12) | ((rd & 0xF) << 8) | (imm & 0xFF)));
        return;
    }
    e_li(ARM_TMP, (uint32_t)imm);
    e_add_reg(rd, rn, ARM_TMP);
}

static void e_sub_imm(int rd, int rn, int imm)
{
    if (imm < 0) {
        e_add_imm(rd, rn, -imm);
        return;
    }
    if (imm == 0) {
        e_mov_w(rd, rn);
        return;
    }
    if (imm <= 0xFFF) {
        e32h((uint16_t)(0xF2A0 | (((imm >> 11) & 1) << 10) | (rn & 0xF)),
             (uint16_t)((((imm >> 8) & 7) << 12) | ((rd & 0xF) << 8) | (imm & 0xFF)));
        return;
    }
    e_li(ARM_TMP, (uint32_t)imm);
    e_sub_reg(rd, rn, ARM_TMP);
}

static void e_subs_imm(int rd, int rn, int imm)
{
    e32h((uint16_t)(0xF1B0 | (((imm >> 11) & 1) << 10) | (rn & 0xF)),
         (uint16_t)((((imm >> 8) & 7) << 12) | ((rd & 0xF) << 8) | (imm & 0xFF)));
}

static void e_mul(int rd, int rn, int rm)
{
    e32h((uint16_t)(0xFB00 | (rn & 0xF)),
         (uint16_t)(0xF000 | ((rd & 0xF) << 8) | (rm & 0xF)));
}

static void e_sdiv(int rd, int rn, int rm)
{
    e32h((uint16_t)(0xFB90 | (rn & 0xF)),
         (uint16_t)(0xF0F0 | ((rd & 0xF) << 8) | (rm & 0xF)));
}

static void e_udiv(int rd, int rn, int rm)
{
    e32h((uint16_t)(0xFBB0 | (rn & 0xF)),
         (uint16_t)(0xF0F0 | ((rd & 0xF) << 8) | (rm & 0xF)));
}

static void e_mls(int rd, int rn, int rm, int ra)
{
    e32h((uint16_t)(0xFB00 | (rn & 0xF)),
         (uint16_t)(((ra & 0xF) << 12) | ((rd & 0xF) << 8) | 0x10 | (rm & 0xF)));
}

static void e_cmp(int rn, int rm)
{
    e32h((uint16_t)(0xEBB0 | (rn & 0xF)), (uint16_t)(0x0F00 | (rm & 0xF)));
}

static void e_cmp_zero(int rn)
{
    e32h((uint16_t)(0xF1B0 | (rn & 0xF)), 0x0F00);
}

static void e_shift_imm(int rd, int rm, int sh, int type)
{
    e32h(0xEA4F,
         (uint16_t)(((sh >> 2) << 12) | ((rd & 0xF) << 8) |
                    ((sh & 3) << 6) | (type << 4) | (rm & 0xF)));
}

static void e_lsl_imm(int rd, int rm, int sh) { e_shift_imm(rd, rm, sh, 0); }
static void e_lsr_imm(int rd, int rm, int sh) { e_shift_imm(rd, rm, sh, 1); }
static void e_asr_imm(int rd, int rm, int sh) { e_shift_imm(rd, rm, sh, 2); }

static void e_ldr_imm(int rd, int rn, int off)
{
    e32h((uint16_t)(0xF8D0 | (rn & 0xF)),
         (uint16_t)(((rd & 0xF) << 12) | (off & 0xFFF)));
}

static void e_str_imm(int rd, int rn, int off)
{
    e32h((uint16_t)(0xF8C0 | (rn & 0xF)),
         (uint16_t)(((rd & 0xF) << 12) | (off & 0xFFF)));
}

static void e_ldrb_imm(int rd, int rn, int off)
{
    e32h((uint16_t)(0xF890 | (rn & 0xF)),
         (uint16_t)(((rd & 0xF) << 12) | (off & 0xFFF)));
}

static void e_strb_imm(int rd, int rn, int off)
{
    e32h((uint16_t)(0xF880 | (rn & 0xF)),
         (uint16_t)(((rd & 0xF) << 12) | (off & 0xFFF)));
}

static void e_ldrsb_imm(int rd, int rn, int off)
{
    e32h((uint16_t)(0xF990 | (rn & 0xF)),
         (uint16_t)(((rd & 0xF) << 12) | (off & 0xFFF)));
}

static void e_ldrsh_imm(int rd, int rn, int off)
{
    e32h((uint16_t)(0xF9B0 | (rn & 0xF)),
         (uint16_t)(((rd & 0xF) << 12) | (off & 0xFFF)));
}

static void e_ldrh_imm(int rd, int rn, int off)
{
    e32h((uint16_t)(0xF8B0 | (rn & 0xF)),
         (uint16_t)(((rd & 0xF) << 12) | (off & 0xFFF)));
}

static void e_strh_imm(int rd, int rn, int off)
{
    e32h((uint16_t)(0xF8A0 | (rn & 0xF)),
         (uint16_t)(((rd & 0xF) << 12) | (off & 0xFFF)));
}

static void e_ldrb_reg(int rd, int rn, int rm)
{
    e32h((uint16_t)(0xF810 | (rn & 0xF)),
         (uint16_t)(((rd & 0xF) << 12) | (rm & 0xF)));
}

static void e_strb_reg(int rd, int rn, int rm)
{
    e32h((uint16_t)(0xF800 | (rn & 0xF)),
         (uint16_t)(((rd & 0xF) << 12) | (rm & 0xF)));
}

static void e_ldr_reg_shift(int rd, int rn, int rm, int sh)
{
    e32h((uint16_t)(0xF850 | (rn & 0xF)),
         (uint16_t)(((rd & 0xF) << 12) | ((sh & 3) << 4) | (rm & 0xF)));
}

static void e_str_reg_shift(int rd, int rn, int rm, int sh)
{
    e32h((uint16_t)(0xF840 | (rn & 0xF)),
         (uint16_t)(((rd & 0xF) << 12) | ((sh & 3) << 4) | (rm & 0xF)));
}

static void e_orr(int rd, int rn, int rm)
{
    e32h((uint16_t)(0xEA40 | (rn & 0xF)), (uint16_t)((rd << 8) | (rm & 0xF)));
}

static void e_eor(int rd, int rn, int rm)
{
    e32h((uint16_t)(0xEA80 | (rn & 0xF)), (uint16_t)((rd << 8) | (rm & 0xF)));
}

static void e_and(int rd, int rn, int rm)
{
    e32h((uint16_t)(0xEA00 | (rn & 0xF)), (uint16_t)((rd << 8) | (rm & 0xF)));
}

static void e_lsl_reg(int rd, int rn, int rm)
{
    e32h((uint16_t)(0xFA00 | (rn & 0xF)),
         (uint16_t)(0xF000 | ((rd & 0xF) << 8) | (rm & 0xF)));
}

static void e_lsr_reg(int rd, int rn, int rm)
{
    e32h((uint16_t)(0xFA20 | (rn & 0xF)),
         (uint16_t)(0xF000 | ((rd & 0xF) << 8) | (rm & 0xF)));
}

static void e_asr_reg(int rd, int rn, int rm)
{
    e32h((uint16_t)(0xFA40 | (rn & 0xF)),
         (uint16_t)(0xF000 | ((rd & 0xF) << 8) | (rm & 0xF)));
}

static void e_smull(int lo, int hi, int rn, int rm)
{
    e32h((uint16_t)(0xFB80 | (rn & 0xF)),
         (uint16_t)(((lo & 0xF) << 12) | ((hi & 0xF) << 8) | (rm & 0xF)));
}

static void e_umull(int lo, int hi, int rn, int rm)
{
    e32h((uint16_t)(0xFBA0 | (rn & 0xF)),
         (uint16_t)(((lo & 0xF) << 12) | ((hi & 0xF) << 8) | (rm & 0xF)));
}

static void e_bic_imm(int rd, int rn, int imm)
{
    e32h((uint16_t)(0xF020 | (((imm >> 11) & 1) << 10) | (rn & 0xF)),
         (uint16_t)((((imm >> 8) & 7) << 12) | ((rd & 0xF) << 8) | (imm & 0xFF)));
}

static void e_push(void)  { e32h(0xE92D, 0x5FF0); }   /* {r4-r12, lr} */
static void e_pop(void)   { e32h(0xE8BD, 0x9FF0); }   /* {r4-r12, pc} */

/* Prologue/epilogue subset: RIR 0..6 map to r4..r10.  Push/pop still take
 * one instruction; only the transferred register list shrinks.  A subset
 * within r4..r7 uses the 16-bit PUSH/POP encoding. */
static void e_push_mask(int save)
{
    uint16_t regs = (uint16_t)((save & 0x7f) << 4);
    if (save & 0x80)
        regs |= (uint16_t)(1u << 12);              /* RIR7 -> r12 */
    if (regs & 0x1700)
        e32h(0xE92D, (uint16_t)(0x4000 | regs));   /* lr + r4..r12 subset */
    else
        e16((uint16_t)(0xB500 | regs));            /* 16-bit push {r4..r7, lr} */
}

static void e_pop_mask(int save)
{
    uint16_t regs = (uint16_t)((save & 0x7f) << 4);
    if (save & 0x80)
        regs |= (uint16_t)(1u << 12);              /* RIR7 -> r12 */
    if (regs & 0x1700)
        e32h(0xE8BD, (uint16_t)(0x8000 | regs));   /* pc + r4..r12 subset */
    else
        e16((uint16_t)(0xBD00 | regs));            /* 16-bit pop {r4..r7, pc} */
}
static void e_svc0(void)  { e16(0xDF00); }
static void e_movs_imm8(int rd, int imm) { e16((uint16_t)(0x2000 | ((rd & 7) << 8) | (imm & 0xFF))); }
static void e_b_self(void) { e16(0xE7FE); }

/* Branch offset: label_off is a link-time address, PC reads as insn+4. */
static int32_t br_off(int label)
{
    return (int32_t)label_off_get(label) - (int32_t)(text_len + 4);
}

static void e_b(int label)
{
    uint32_t u = (uint32_t)br_off(label);
    uint32_t s = (u >> 24) & 1, i1 = (u >> 23) & 1, i2 = (u >> 22) & 1;
    uint32_t j1 = (~(i1 ^ s)) & 1, j2 = (~(i2 ^ s)) & 1;
    e32h((uint16_t)(0xF000 | (s << 10) | ((u >> 12) & 0x3FF)),
         (uint16_t)(0x9000 | (j1 << 13) | (j2 << 11) | ((u >> 1) & 0x7FF)));
}

static void e_bl(int label)
{
    uint32_t u = (uint32_t)br_off(label);
    uint32_t s = (u >> 24) & 1, i1 = (u >> 23) & 1, i2 = (u >> 22) & 1;
    uint32_t j1 = (~(i1 ^ s)) & 1, j2 = (~(i2 ^ s)) & 1;
    e32h((uint16_t)(0xF000 | (s << 10) | ((u >> 12) & 0x3FF)),
         (uint16_t)(0xD000 | (j1 << 13) | (j2 << 11) | ((u >> 1) & 0x7FF)));
}

/* Conditional branch, cond is the ARM condition code (EQ=0, NE=1, ...). */
static void e_bcond(int cond, int label)
{
    uint32_t u = (uint32_t)br_off(label);
    uint32_t s = (u >> 24) & 1;
    uint32_t j2 = (u >> 23) & 1, j1 = (u >> 22) & 1;
    e32h((uint16_t)(0xF000 | (s << 10) | ((uint32_t)cond << 6) | ((u >> 12) & 0x3F)),
         (uint16_t)(0x8000 | (j1 << 13) | (j2 << 11) | ((u >> 1) & 0x7FF)));
}

/* Materialise a label address without relocations: the BL records the address
 * of the next instruction in LR, and the label is a link-time offset from
 * there.  LR is saved by every prologue/helper, so clobbering it is safe. */
static void e_la(int rd, int label)
{
    uint32_t here = (uint32_t)(text_len + 4);
    int32_t delta = (int32_t)label_off_get(label) - (int32_t)here;
    e32h(0xF000, 0xF800);            /* bl .+4  -> lr = here */
    e_bic_imm(rd, ARM_LR, 1);
    e_movw(ARM_LR, (uint32_t)delta);
    e_movt(ARM_LR, (uint32_t)delta);
    e_add_reg(rd, rd, ARM_LR);
}

static int pc_label_for(int pc)
{
    int l;
    if (pc < 0 || pc >= PC_MAX)
        die("pc out of range");
    if (pc_label[pc] != PC_LABEL_NONE) {
        int lbl = PC_LABEL_GET(pc);
        if (emit_pass == 2 && !LABEL_BIT(label_seen, lbl)) {
            l = alloc_label();
            LABEL_SET(label_seen, lbl);
            if (l != lbl)
                die("label order mismatch");
        }
        return lbl;
    }
    l = alloc_label();
    pc_label[pc] = (label_ref_t)l;
    return l;
}

/* ---- RIR register mapping ------------------------------------------- */

static void die_unsupported(const char *what)
{
    puts("rcc: thumb2: ");
    puts(what);
    puts(" not implemented yet\n");
    exit(1);
}

static void emit_native(int op, int id, int a0, int a1, int a2, int dst);

static int vreg_ok(int v)
{
    if (v < 0 || v > 15)
        die("bad RIR register");
    return v;
}

static int vreg_phys(int v)
{
    if (v >= 0 && v < 7)
        return 4 + v;
    return 12;                       /* RIR7 -> r12, still callee-saved */
}

static void ld_vreg(int tmp, int v)
{
    vreg_ok(v);
    if (v < VREG_IN_REG)
        e_mov_w(tmp, vreg_phys(v));
    else
        e_ldr_imm(tmp, ARM_SP, 4 * (v - VREG_IN_REG));
}

static void st_vreg(int v, int src)
{
    vreg_ok(v);
    if (v < VREG_IN_REG)
        e_mov_w(vreg_phys(v), src);
    else
        e_str_imm(src, ARM_SP, 4 * (v - VREG_IN_REG));
}

/* RIR 0..6 live in r4..r10 and can be used directly as instruction
 * operands.  Anything above 6 is still a frame slot and must be loaded into
 * a low scratch register first.  r11 is reserved as the fixed data_g base. */
static int t2_reg(int v, int tmp)
{
    if (v >= 0 && v < VREG_IN_REG)
        return vreg_phys(v);
    ld_vreg(tmp, v);
    return tmp;
}

static int t2_dst_reg(int d, int tmp)
{
    return (d >= 0 && d < VREG_IN_REG) ? vreg_phys(d) : tmp;
}

static void t2_store_dst(int d, int reg)
{
    if (d >= 0 && d < VREG_IN_REG) {
        int p = vreg_phys(d);
        if (reg != p)
            e_mov_w(p, reg);
    } else {
        st_vreg(d, reg);
    }
}

/* Thumb-2 CMP (immediate) for an 8-bit unsigned constant, else materialise in
 * r1 (callers keep r1 free for that fallback). */
static void t2_cmp_imm(int rn, int imm)
{
    if (imm >= 0 && imm <= 255) {
        e32h((uint16_t)(0xF1B0 | (rn & 0xF)),
             (uint16_t)(0x0F00 | (imm & 0xFF)));
    } else {
        e_li(ARM_SCRATCH1, (uint32_t)imm);
        e_cmp(rn, ARM_SCRATCH1);
    }
}

static void t2_li(int rd, uint32_t v)
{
    if (rd >= 0 && rd < 8 && v <= 255u)
        e_movs_imm8(rd, (int)v);
    else
        e_li(rd, v);
}

/* Address of a fixed data label, relative to the r11 data_g base when it
 * fits an immediate, otherwise the old PC-relative sequence. */
static void t2_la_data(int rd, int label)
{
    int g_bytes, argbuf_off, rel = 0, known = 1;

    if (label == data_g) {
        rel = 0;
    } else if (label == data_arena) {
        rel = -arena_span;
    } else if (label == data_argbuf || label == data_pwmreq ||
               label == data_statbuf || label == data_rir_argc ||
               label == data_v2_sp || label == data_v2_fb ||
               label == data_callr_target) {
        g_bytes = v2_mode ? 4 : gsize * 4;
        if (g_bytes <= 0)
            g_bytes = 4;
        argbuf_off = (g_bytes + 3) & ~3;
        if (label == data_argbuf) rel = argbuf_off;
        else if (label == data_pwmreq) rel = argbuf_off + 64;
        else if (label == data_statbuf) rel = argbuf_off + 76;
        else if (label == data_rir_argc) rel = argbuf_off + 84;
        else if (label == data_v2_sp) rel = argbuf_off + 88;
        else if (label == data_v2_fb) rel = argbuf_off + 92;
        else rel = argbuf_off + 96;
    } else {
        known = 0;
    }
    if (!known) {
        e_la(rd, label);
        return;
    }
    if (rd == 11 && rel == 0)
        return;
    if (rel >= -4095 && rel <= 4095) {
        if (rel >= 0)
            e_add_imm(rd, 11, rel);
        else
            e_sub_imm(rd, 11, -rel);
    } else {
        e_li(rd, (uint32_t)rel);
        e_add_reg(rd, 11, rd);
    }
}

/* ---- labels and per-function emission ------------------------------- */

static int L_bounds, L_pi, L_pin, L_picommon, L_capture, rodata_msg;
static int L_slen, L_scmp, L_scpy, L_scat, L_atoi, L_par, L_callr;
static int L_fmul, L_fdiv, L_fix, L_fixn0, L_fixn, rodata_p10;
static int rodata_empty;
static int data_bss_size;
static label_ref_t func_epi[FUNC_MAX];

static int func_label_for(int fid)
{
    int l;
    if (func_label[fid] >= 0) {
        if (emit_pass == 2 && !LABEL_BIT(label_seen, func_label[fid])) {
            l = alloc_label();
            LABEL_SET(label_seen, func_label[fid]);
            if (l != func_label[fid])
                die("label order mismatch");
        }
        return func_label[fid];
    }
    l = alloc_label();
    func_label[fid] = l;
    return l;
}

static void emit_prologue(int fid, int argc, int frame, uint16_t save)
{
    int i;
    e_push_mask(save);
    if (frame)
        e_sub_imm(ARM_SP, ARM_SP, frame);
    if (fid == main_fid && rcc_main_argc) {
        t2_la_data(ARM_SCRATCH0, data_rir_argc);
        e_ldr_imm(ARM_SCRATCH1, ARM_SCRATCH0, 0);
        st_vreg(0, ARM_SCRATCH1);
    }
    if (argc > 0) {
        int n = argc > 9 ? 9 : argc;
        if (rcc_reg_args && n <= 4) {
            for (i = 0; i < n; i++)
                st_vreg(i, i);          /* r0..r3 -> RIR 0..3 */
        } else {
            e_la(ARM_SCRATCH0, data_argbuf);
            for (i = 0; i < n; i++) {
                e_ldr_imm(ARM_SCRATCH1, ARM_SCRATCH0, 4 * i);
                st_vreg(i, ARM_SCRATCH1);
            }
        }
    }
}

static void emit_epilogue(int fid, int frame, uint16_t save)
{
    bind_label(func_epi[fid]);
    if (frame)
        e_add_imm(ARM_SP, ARM_SP, frame);
    e_pop_mask(save);
}

/* ---- instruction selection ------------------------------------------ */

static int inv_cond(int c)
{
    switch (c) {
    case 0:  return 1;    /* EQ <-> NE  */
    case 1:  return 0;
    case 10: return 11;   /* GE <-> LT  */
    case 11: return 10;
    case 12: return 13;   /* GT <-> LE  */
    case 13: return 12;
    default: return c ^ 1;
    }
}

/* compare a,b and leave 1/0 in tmp */
static void emit_setcc(int cond, int tmp, int ra, int rb)
{
    int done = new_label();
    t2_li(tmp, 0);
    e_cmp(ra, rb);
    e_bcond(inv_cond(cond), done);
    t2_li(tmp, 1);
    bind_label(done);
}


static void emit_native_argbuf(int id, int dst)
{
    switch (id) {
    case NAT_OPEN: /* open(path) */
    case NAT_CREATE: /* create(path) */
    case NAT_UNLINK: /* unlink(path) */
        e_la(0, data_argbuf);
        e_ldr_imm(1, 0, 0);
        e_la(0, data_arena);
        e_add_reg(1, 0, 1);
        e_li(0, id == 12 ? 4 : id == 13 ? 11 : 31);
        e_svc0();
        break;
    case NAT_READDIR: /* readdir(index, buf, len) */
        e_la(0, data_argbuf);
        e_ldr_imm(1, 0, 0);
        e_ldr_imm(2, 0, 4);
        e_ldr_imm(3, 0, 8);
        e_la(0, data_arena);
        e_add_reg(2, 0, 2);
        e_li(0, 6); e_svc0();
        break;
    case NAT_ISDIR: { /* isdir(path) */
        int no = new_label(), yes = new_label(), done = new_label();
        e_la(0, data_argbuf);
        e_ldr_imm(1, 0, 0);
        e_la(0, data_arena);
        e_add_reg(1, 0, 1);
        e_la(2, data_statbuf);
        e_li(0, 18); e_svc0();          /* SYS_STAT */
        e_cmp_zero(0);
        e_bcond(11, no);
        e_la(2, data_statbuf);
        e_ldrb_imm(3, 2, 4);
        e_li(1, 1);
        e_cmp(3, 1);
        e_bcond(0, yes);
        e_li(0, 0);
        e_b(done);
        bind_label(no);
        e_li(0, 0xFFFFFFFFu);
        e_b(done);
        bind_label(yes);
        e_li(0, 1);
        bind_label(done);
        break;
    }
    case NAT_CAPTURE: /* capture(path, buf, cap) */
        e_la(0, data_argbuf);
        e_ldr_imm(1, 0, 0);
        e_ldr_imm(2, 0, 4);
        e_ldr_imm(3, 0, 8);
        e_la(0, data_arena);
        e_add_reg(1, 0, 1);
        e_add_reg(2, 0, 2);
        e_mov_w(0, 1);
        e_mov_w(1, 2);
        e_mov_w(2, 3);
        e_bl(L_capture);
        break;
    case NAT_READ: /* read(fd, buf, len) */
    case NAT_WRITE: /* write(fd, buf, len) */
        e_la(0, data_argbuf);
        e_ldr_imm(1, 0, 0);        /* fd  */
        e_ldr_imm(2, 0, 4);        /* buf */
        e_ldr_imm(3, 0, 8);        /* len */
        e_la(0, data_arena);
        e_add_reg(2, 0, 2);
        e_li(0, id == 14 ? 2 : 1);
        e_svc0();
        break;
    case NAT_CLOSE: /* close(fd) */
        e_la(0, data_argbuf);
        e_ldr_imm(1, 0, 0);
        e_li(0, 5);
        e_svc0();
        break;
    case NAT_YIELD: /* yield() */
        e_li(0, 13); e_svc0();
        e_li(0, 0);
        break;
    case NAT_READY: /* ready(fd): one non-blocking poll */
        e_la(0, data_argbuf);
        e_ldr_imm(1, 0, 0);
        e_sub_imm(ARM_SP, ARM_SP, 8);
        e_str_imm(1, ARM_SP, 0);
        e_li(1, 1); e_str_imm(1, ARM_SP, 4);
        e_add_imm(1, ARM_SP, 0);
        e_li(2, 1);
        e_li(0, 37); e_svc0();
        e_ldrb_imm(0, ARM_SP, 6);
        e_add_imm(ARM_SP, ARM_SP, 8);
        break;
    case NAT_ARGC: /* argc() */
        e_la(0, data_rir_argc);
        e_ldr_imm(0, 0, 0);
        break;
    case NAT_ARGV: { /* argv(i): offset in the arena table copied at startup */
        int bad = new_label(), done = new_label();
        e_la(0, data_argbuf);
        e_ldr_imm(0, 0, 0);
        e_cmp_zero(0);
        e_bcond(11 /* LT */, bad);
        e_la(1, data_rir_argc);
        e_ldr_imm(1, 1, 0);
        e_cmp(0, 1);
        e_bcond(10 /* GE */, bad);
        e_li(1, RCC_ARG_MAX);
        e_cmp(0, 1);
        e_bcond(10 /* GE */, bad);
        e_la(1, data_arena);
        e_li(2, arg_table_off);
        e_add_reg(2, 1, 2);
        e_lsl_imm(0, 0, 2);
        e_add_reg(0, 2, 0);
        e_ldr_imm(0, 0, 0);
        e_b(done);
        bind_label(bad);
        e_li(0, 0xFFFFFFFFu);
        bind_label(done);
        break;
    }
    default:
        die("bad argbuf native");
    }
    if (dst >= 0)
        st_vreg(dst, 0);
}

static int t2_index_bounded(int fid, int pc, int idx, int lim)
{
    int h, j;

    if (lim <= 0)
        return 0;
    for (h = func_start[fid]; h < pc; h++) {
        int exit, bound, bad = 0, pre = h;
        int found_init = 0, found_bound = 0;
        if (ir_op(h) != R_JGE || ir_a(h) != idx)
            continue;
        exit = ir_c(h);
        if (exit <= pc || exit >= func_end[fid] || exit - 2 <= h)
            continue;
        if (ir_op(exit - 1) != R_JMP || ir_a(exit - 1) != h)
            continue;
        if (ir_op(exit - 2) != R_INC ||
            ir_a(exit - 2) != idx || ir_d(exit - 2) != idx)
            continue;
        bound = ir_b(h);
        if (idx == bound)
            continue;
        for (j = h - 1; j >= func_start[fid] && ir_op(j) == R_CONST; j--) {
            int v = ir_a(j), dst = ir_d(j);
            if (dst == idx) {
                if (v == 0)
                    found_init = 1;
                else
                    bad = 1;
            } else if (dst == bound) {
                if (found_bound || v != lim)
                    bad = 1;
                else
                    found_bound = 1;
            }
            pre = j;
        }
        if (bad || !found_init || !found_bound)
            continue;
        /* No branch may enter the bound/header except the loop's own back
         * edge, nor enter the loop body from outside its range. */
        for (j = func_start[fid]; j < func_end[fid]; j++) {
            int op = ir_op(j), target = -1;
            if (op == R_JMP) target = ir_a(j);
            else if (op == R_JZ) target = ir_b(j);
            else if (op >= R_JLT && op <= R_JNE_I) target = ir_c(j);
            if (target > pre && target < h) {
                bad = 1;
                break;
            }
            if (target == h && j != exit - 1) {
                bad = 1;
                break;
            }
            if ((j < h || j >= exit) && target > h && target < exit) {
                bad = 1;
                break;
            }
        }
        if (bad)
            continue;
        /* The induction variable and bound must not be rewritten in body. */
        for (j = h + 1; j < exit - 2; j++) {
            int op = ir_op(j), df;
            int vals[4];
            vals[0] = ir_a(j); vals[1] = ir_b(j);
            vals[2] = ir_c(j); vals[3] = ir_d(j);
            df = ir_dest_field(op);
            if (df >= 0) {
                int v = vals[df];
                if (v == bound)
                    bad = 1;
                else if (v == idx &&
                         !(op == R_INC && ir_a(j) == idx && ir_d(j) == idx))
                    bad = 1;
                if (bad)
                    break;
            }
        }
        if (!bad)
            return 1;
    }
    return 0;
}

static int t2_pc_has_branch_target(int fid, int pc)
{
    int i;
    for (i = func_start[fid]; i < func_end[fid]; i++) {
        int op = ir_op(i);
        if (op == R_JMP) {
            if (ir_a(i) == pc) return 1;
        } else if (op == R_JZ) {
            if (ir_b(i) == pc) return 1;
        } else if (op >= R_JLT && op <= R_JNE_I) {
            if (ir_c(i) == pc) return 1;
        }
    }
    return 0;
}

static int t2_loop_const_value(int fid, int pc, int reg, int *val_out)
{
    int back, j;

    for (back = func_start[fid]; back < func_end[fid]; back++) {
        int h, written = 0, bad = 0;
        if (ir_op(back) != R_JMP)
            continue;
        h = ir_a(back);
        if (h < func_start[fid] || h > pc || pc > back)
            continue;
        for (j = h; j <= back; j++) {
            int op = ir_op(j), df;
            int vals[4];
            vals[0] = ir_a(j); vals[1] = ir_b(j);
            vals[2] = ir_c(j); vals[3] = ir_d(j);
            df = ir_dest_field(op);
            if (df >= 0 && vals[df] == reg) {
                written = 1;
                break;
            }
        }
        if (written)
            continue;
        for (j = h - 1; j >= func_start[fid] && ir_op(j) == R_CONST; j--) {
            if (ir_d(j) != reg)
                continue;
            if (ir_a(j) == 0)
                return 0;
            for (int k = func_start[fid]; k < func_end[fid]; k++) {
                int op = ir_op(k), target = -1;
                if (op == R_JMP) target = ir_a(k);
                else if (op == R_JZ) target = ir_b(k);
                else if (op >= R_JLT && op <= R_JNE_I) target = ir_c(k);
                if ((k < h || k > back) && target > j && target <= back) {
                    bad = 1;
                    break;
                }
            }
            if (!bad) {
                *val_out = ir_a(j);
                return 1;
            }
        }
    }
    return 0;
}

static int t2_const_value(int fid, int pc, int reg, int *val_out)
{
    if (pc > func_start[fid]) {
        int prev = pc - 1;
        if (ir_op(prev) == R_CONST && ir_d(prev) == reg &&
            !t2_pc_has_branch_target(fid, pc)) {
            *val_out = ir_a(prev);
            return 1;
        }
    }
    return t2_loop_const_value(fid, pc, reg, val_out);
}

static void t2_udiv_magic(uint32_t d, uint32_t *magic, int *shift);
static int t2_operand_nonnegative(int fid, int pc, int reg);
static int t2_magic_ok, t2_magic_header = -1, t2_magic_back;
static uint32_t t2_magic_value, t2_magic_div;

static void t2_v2_save_state(void)
{
    e_sub_imm(ARM_SP, ARM_SP, 16);
    t2_la_data(1, data_v2_sp);
    e_ldr_imm(2, 1, 0);
    e_str_imm(2, ARM_SP, 0);
    t2_la_data(1, data_v2_fb);
    e_ldr_imm(2, 1, 0);
    e_str_imm(2, ARM_SP, 4);
}

static void t2_v2_restore_state(void)
{
    t2_la_data(1, data_v2_sp);
    e_ldr_imm(2, ARM_SP, 0);
    e_str_imm(2, 1, 0);
    t2_la_data(1, data_v2_fb);
    e_ldr_imm(2, ARM_SP, 4);
    e_str_imm(2, 1, 0);
    e_add_imm(ARM_SP, ARM_SP, 16);
}

static void t2_v2_addr(int a, int b)
{
    int ra;
    e_la(0, data_arena);
    ra = t2_reg(a, 1);
    e_add_reg(0, 0, ra);
    if (b) {
        e_li(2, (uint32_t)b);
        e_add_reg(0, 0, 2);
    }
}

static void emit_insn(int fid, int pc)
{
    int op = ir_op(pc);
    int a = ir_a(pc), b = ir_b(pc), c = ir_c(pc), d = ir_d(pc);

    switch (op) {
    case R_CONST:
        if (d < VREG_IN_REG)
            t2_li(vreg_phys(d), (uint32_t)a);
        else {
            t2_li(0, (uint32_t)a);
            st_vreg(d, 0);
        }
        break;
    case R_MOV:
        if (a == d)
            break;
        if (a < VREG_IN_REG && d < VREG_IN_REG)
            e_mov_w(vreg_phys(d), vreg_phys(a));
        else if (a >= VREG_IN_REG && d < VREG_IN_REG)
            e_ldr_imm(vreg_phys(d), ARM_SP, 4 * (a - VREG_IN_REG));
        else if (a < VREG_IN_REG && d >= VREG_IN_REG)
            e_str_imm(vreg_phys(a), ARM_SP, 4 * (d - VREG_IN_REG));
        else {
            e_ldr_imm(0, ARM_SP, 4 * (a - VREG_IN_REG));
            e_str_imm(0, ARM_SP, 4 * (d - VREG_IN_REG));
        }
        break;
    case R_ADD: {
        int ra = t2_reg(a, 0), rb = t2_reg(b, 1), rd = t2_dst_reg(d, 2);
        e_add_reg(rd, ra, rb);
        t2_store_dst(d, rd);
        break;
    }
    case R_SUB: {
        int ra = t2_reg(a, 0), rb = t2_reg(b, 1), rd = t2_dst_reg(d, 2);
        e_sub_reg(rd, ra, rb);
        t2_store_dst(d, rd);
        break;
    }
    case R_MUL: {
        int ra = t2_reg(a, 0), rb = t2_reg(b, 1), rd = t2_dst_reg(d, 2);
        e_mul(rd, ra, rb);
        t2_store_dst(d, rd);
        break;
    }
    case R_DIV: {
        int ra = t2_reg(a, 0), rd = t2_dst_reg(d, 2), cval;
        if (t2_const_value(fid, pc, b, &cval)) {
            if (cval == 0)
                t2_li(rd, 0);
            else {
                uint32_t dabs = cval < 0 ? (0u - (uint32_t)cval) : (uint32_t)cval;
                if (t2_operand_nonnegative(fid, pc, a) &&
                    (dabs & (dabs - 1u)) != 0) {
                    uint32_t magic;
                    int sh;
                    t2_udiv_magic(dabs, &magic, &sh);
                    if (t2_magic_ok && magic == t2_magic_value &&
                        pc >= t2_magic_header && pc <= t2_magic_back) {
                        e_umull(2, 3, ra, 0);
                    } else {
                        t2_li(1, magic);
                        e_umull(2, 3, ra, 1);
                    }
                    if (sh)
                        e_lsr_imm(3, 3, sh);
                    if (cval < 0) {
                        t2_li(2, 0);
                        e_sub_reg(rd, 2, 3);
                    } else if (rd != 3) {
                        e_mov_w(rd, 3);
                    }
                } else {
                    t2_li(1, (uint32_t)cval);
                    e_sdiv(rd, ra, 1);
                }
            }
        } else {
            int rb = t2_reg(b, 1);
            e_sdiv(rd, ra, rb);
        }
        t2_store_dst(d, rd);
        break;
    }
    case R_MOD: {
        int nz = new_label(), end = new_label(), cval;
        int ra = t2_reg(a, 0);
        int rd = t2_dst_reg(d, 2);
        if (t2_const_value(fid, pc, b, &cval)) {
            if (cval == 0)
                t2_li(rd, 0);
            else {
                uint32_t dabs = cval < 0 ? (0u - (uint32_t)cval) : (uint32_t)cval;
                if (t2_operand_nonnegative(fid, pc, a) &&
                    (dabs & (dabs - 1u)) != 0) {
                    uint32_t magic;
                    int sh;
                    t2_udiv_magic(dabs, &magic, &sh);
                    if (t2_magic_ok && magic == t2_magic_value &&
                        pc >= t2_magic_header && pc <= t2_magic_back) {
                        e_umull(2, 3, ra, 0);
                        if (sh)
                            e_lsr_imm(3, 3, sh);
                    } else {
                        t2_li(1, magic);
                        e_umull(2, 3, ra, 1);
                        if (sh)
                            e_lsr_imm(3, 3, sh);
                        t2_li(1, dabs);
                    }
                    e_mul(2, 3, 1);
                    e_sub_reg(rd, ra, 2);
                } else {
                    t2_li(1, (uint32_t)cval);
                    e_sdiv(2, ra, 1);
                    e_mls(rd, 2, 1, ra);
                }
            }
            if (d >= VREG_IN_REG)
                st_vreg(d, rd);
            break;
        }
        {
            int rb = t2_reg(b, 1);
            e_cmp_zero(rb);
            e_bcond(1 /* NE */, nz);
            t2_li(rd, 0);
            e_b(end);
            bind_label(nz);
            e_sdiv(2, ra, rb);
            e_mls(rd, 2, rb, ra);
            bind_label(end);
        }
        if (d >= VREG_IN_REG)
            st_vreg(d, rd);
        break;
    }
    case R_LT:
    case R_GT:
    case R_EQ:
    case R_NE:
    case R_LE:
    case R_GE: {
        int cond = op == R_LT ? 11 : op == R_GT ? 12 : op == R_EQ ? 0 :
                   op == R_NE ? 1 : op == R_LE ? 13 : 10;
        int ra = t2_reg(a, 0), rb = t2_reg(b, 1), rd = t2_dst_reg(d, 2);
        emit_setcc(cond, rd, ra, rb);
        if (d >= VREG_IN_REG)
            st_vreg(d, rd);
        break;
    }
    case R_AND: {
        int ra = t2_reg(a, 0), rb = t2_reg(b, 1), rd = t2_dst_reg(d, 2);
        e_and(rd, ra, rb);
        t2_store_dst(d, rd);
        break;
    }
    case R_OR: {
        int ra = t2_reg(a, 0), rb = t2_reg(b, 1), rd = t2_dst_reg(d, 2);
        e_orr(rd, ra, rb);
        t2_store_dst(d, rd);
        break;
    }
    case R_XOR: {
        int ra = t2_reg(a, 0), rb = t2_reg(b, 1), rd = t2_dst_reg(d, 2);
        e_eor(rd, ra, rb);
        t2_store_dst(d, rd);
        break;
    }
    case R_NOT: {
        int ra = t2_reg(a, 0), rd = t2_dst_reg(d, 2);
        t2_li(1, 0xFFFFFFFFu);
        e_eor(rd, ra, 1);
        t2_store_dst(d, rd);
        break;
    }
    case R_SHL:
    case R_SHRU:
    case R_SHR: {
        int ra = t2_reg(a, 0), rb = t2_reg(b, 1), rd = t2_dst_reg(d, 2);
        e_mov_w(3, rb);
        e_movs_imm8(2, 31);            /* shift counts mask to 5 bits */
        e_and(3, 3, 2);
        if (op == R_SHL)
            e_lsl_reg(rd, ra, 3);
        else if (op == R_SHRU)
            e_lsr_reg(rd, ra, 3);
        else
            e_asr_reg(rd, ra, 3);
        t2_store_dst(d, rd);
        break;
    }
    case R_LSRI: {
        int src = t2_reg(a, 0), rd = t2_dst_reg(d, 2);
        int sh = b & 31;
        if (sh == 0) {
            if (rd != src)
                e_mov_w(rd, src);
        } else {
            e_lsr_imm(rd, src, sh);
        }
        t2_store_dst(d, rd);
        break;
    }
    case R_LTU:
    case R_LEU:
    case R_GTU:
    case R_GEU: {
        int cond = op == R_LTU ? 3 : op == R_LEU ? 9 :
                   op == R_GTU ? 8 : 2;
        int ra = t2_reg(a, 0), rb = t2_reg(b, 1), rd = t2_dst_reg(d, 2);
        emit_setcc(cond, rd, ra, rb);
        if (d >= VREG_IN_REG)
            st_vreg(d, rd);
        break;
    }
    case R_DIVU: {
        int ra = t2_reg(a, 0), rb = t2_reg(b, 1), rd = t2_dst_reg(d, 2);
        e_udiv(rd, ra, rb);
        t2_store_dst(d, rd);
        break;
    }
    case R_MODU: {
        int nz = new_label(), end = new_label();
        int ra = t2_reg(a, 0), rb = t2_reg(b, 1), rd = t2_dst_reg(d, 2);
        e_cmp_zero(rb);
        e_bcond(1 /* NE */, nz);
        t2_li(rd, 0);
        e_b(end);
        bind_label(nz);
        e_udiv(2, ra, rb);
        e_mls(rd, 2, rb, ra);
        bind_label(end);
        if (d >= VREG_IN_REG)
            st_vreg(d, rd);
        break;
    }
    case R_PUTC: {
        ld_vreg(0, a);
        e_sub_imm(ARM_SP, ARM_SP, 8);
        e_strb_imm(0, ARM_SP, 0);
        e_add_imm(2, ARM_SP, 0);
        e_li(1, 1);
        e_li(3, 1);
        e_li(0, 1);
        e_svc0();
        e_add_imm(ARM_SP, ARM_SP, 8);
        break;
    }
    case R_LD8: case R_LD8U: case R_LD16: case R_LD16U: case R_LD32: {
        int rd;
        t2_v2_addr(a, b);
        rd = t2_dst_reg(d, 1);
        switch (op) {
        case R_LD8:   e_ldrsb_imm(rd, 0, 0); break;
        case R_LD8U:  e_ldrb_imm(rd, 0, 0); break;
        case R_LD16:  e_ldrsh_imm(rd, 0, 0); break;
        case R_LD16U: e_ldrh_imm(rd, 0, 0); break;
        default:      e_ldr_imm(rd, 0, 0); break;
        }
        if (d >= VREG_IN_REG) st_vreg(d, rd);
        break;
    }
    case R_ST8: case R_ST16: case R_ST32: {
        int rv;
        t2_v2_addr(a, b);
        rv = t2_reg(c, 1);
        switch (op) {
        case R_ST8:  e_strb_imm(rv, 0, 0); break;
        case R_ST16: e_strh_imm(rv, 0, 0); break;
        default:     e_str_imm(rv, 0, 0); break;
        }
        break;
    }
    case R_ENTER: {
        t2_la_data(0, data_v2_sp);
        e_ldr_imm(1, 0, 0);
        t2_la_data(2, data_v2_fb);
        e_str_imm(1, 2, 0);
        if (a) {
            e_li(2, (uint32_t)a);
            e_add_reg(1, 1, 2);
            e_str_imm(1, 0, 0);
        }
        break;
    }
    case R_LOCAL: {
        t2_la_data(0, data_v2_fb);
        e_ldr_imm(0, 0, 0);
        if (a) {
            e_li(1, (uint32_t)a);
            e_add_reg(0, 0, 1);
        }
        st_vreg(d, 0);
        break;
    }
    case R_MEMCPY: {
        int loop, ra, rb;
        if (c <= 0) break;
        e_la(3, data_arena);
        ra = t2_reg(a, 0);
        e_add_reg(0, 3, ra);
        rb = t2_reg(b, 1);
        e_add_reg(1, 3, rb);
        e_li(2, (uint32_t)c);
        loop = new_label();
        bind_label(loop);
        e_ldrb_imm(3, 1, 0);
        e_strb_imm(3, 0, 0);
        e_add_imm(0, 0, 1);
        e_add_imm(1, 1, 1);
        e_sub_imm(2, 2, 1);
        e_cmp_zero(2);
        e_bcond(1 /* NE */, loop);
        break;
    }
    case R_MEMSET0:
    case R_MEMSET: {
        int loop, len = (op == R_MEMSET0) ? b : c;
        int ra;
        if (len <= 0) break;
        e_la(0, data_arena);
        ra = t2_reg(a, 1);
        e_add_reg(0, 0, ra);
        if (op == R_MEMSET) {
            int rf = t2_reg(b, 1);
            e_mov_w(3, rf);
        } else {
            e_movs_imm8(3, 0);
        }
        e_li(2, (uint32_t)len);
        loop = new_label();
        bind_label(loop);
        e_strb_imm(3, 0, 0);
        e_add_imm(0, 0, 1);
        e_sub_imm(2, 2, 1);
        e_cmp_zero(2);
        e_bcond(1 /* NE */, loop);
        break;
    }
    case R_JZ: {
        int ra = t2_reg(a, 0);
        e_cmp_zero(ra);
        e_bcond(0 /* EQ */, pc_label_for(b));
        break;
    }
    case R_JMP: e_b(pc_label_for(a)); break;
    case R_RET:
        if (a >= 0 && a < VREG_IN_REG)
            e_mov_w(0, vreg_phys(a));
        else
            e_ldr_imm(0, ARM_SP, 4 * (a - VREG_IN_REG));
        if (pc + 1 < func_end[fid])
            e_b(func_epi[fid]);
        break;
    case R_HALT:
        e_movs_imm8(0, 0);
        e_svc0();
        break;
    case R_LOADG: {
        int off = a * 4, rd = t2_dst_reg(d, 0);
        if (off >= 0 && off <= 4095)
            e_ldr_imm(rd, 11, off);
        else {
            e_li(3, (uint32_t)off);
            e_add_reg(3, 11, 3);
            e_ldr_imm(rd, 3, 0);
        }
        if (d >= VREG_IN_REG)
            st_vreg(d, rd);
        break;
    }
    case R_STOREG: {
        int off = a * 4, rb = t2_reg(b, 0);
        if (off >= 0 && off <= 4095)
            e_str_imm(rb, 11, off);
        else {
            e_li(3, (uint32_t)off);
            e_add_reg(3, 11, 3);
            e_str_imm(rb, 3, 0);
        }
        break;
    }
    case R_LOADA:
    case R_STOREA:
    case R_STOREA_I: {
        int lim = (op == R_LOADA) ? c : d;
        int idxr = t2_reg(b, 1);
        int base = 11;
        if (!t2_index_bounded(fid, pc, b, lim)) {
            int ok = new_label();
            if (lim >= 0 && lim <= 255) {
                e32h((uint16_t)(0xF1B0 | (idxr & 0xF)),
                     (uint16_t)(0x0F00 | (lim & 0xFF)));
            } else {
                e_li(2, (uint32_t)lim);
                e_cmp(idxr, 2);
            }
            e_bcond(3 /* CC: idx < len */, ok);
            e_bl(L_bounds);
            bind_label(ok);
        }
        if (a) {
            int off = a * 4;
            if (off >= 0 && off <= 4095)
                e_add_imm(0, 11, off);
            else {
                e_li(3, (uint32_t)off);
                e_add_reg(0, 11, 3);
            }
            base = 0;
        }
        if (op == R_LOADA) {
            int rd = t2_dst_reg(d, 2);
            e_ldr_reg_shift(rd, base, idxr, 2);
            if (d >= VREG_IN_REG)
                st_vreg(d, rd);
        } else if (op == R_STOREA) {
            int valr = t2_reg(c, 2);
            e_str_reg_shift(valr, base, idxr, 2);
        } else {
            t2_li(2, (uint32_t)c);
            e_str_reg_shift(2, base, idxr, 2);
        }
        break;
    }
    case R_PRINT:
        ld_vreg(0, a);
        e_bl(L_pi);
        break;
    case R_PRINTV:
        ld_vreg(0, a);
        e_bl(L_pin);
        break;
    case R_PRINTN:
    case R_PRINTS: {
        int n = b;
        if (op == R_PRINTS) {
            int off = a;
            n = 0;
            if (off >= 0 && off < strsize)
                while (off + n < strsize && strpool[off + n])
                    n++;
        }
        e_la(1, data_strpool);
        if (a) {
            e_li(2, (uint32_t)a);
            e_add_reg(1, 1, 2);
        }
        e_li(3, (uint32_t)n);   /* len */
        e_mov_w(2, 1);          /* buf */
        e_li(1, 1);             /* fd  */
        e_li(0, 1);             /* SYS_write */
        e_svc0();
        break;
    }
    case R_ARG:
        if (arg_group_uses_regs(pc, 4)) {
            ld_vreg(a, b);              /* r0..r3 */
        } else {
            t2_la_data(ARM_SCRATCH0, data_argbuf);
            ld_vreg(1, b);
            e_str_imm(1, ARM_SCRATCH0, a * 4);
        }
        break;
    case R_CALL:
        if (v2_mode) t2_v2_save_state();
        e_bl(func_label_for(a));
        if (v2_mode) t2_v2_restore_state();
        st_vreg(b, 0);
        break;
    case R_CALLR: {
        int rt = t2_reg(a, 1);
        t2_la_data(0, data_callr_target);
        e_str_imm(rt, 0, 0);
        if (v2_mode) t2_v2_save_state();
        e_bl(L_callr);
        if (v2_mode) t2_v2_restore_state();
        if (b >= 0) st_vreg(b, 0);
        break;
    }
    case R_LOADL: {
        int off = 36 + 4 * a;
        if (d < VREG_IN_REG)
            e_ldr_imm(vreg_phys(d), ARM_SP, off);
        else {
            e_ldr_imm(0, ARM_SP, off);
            st_vreg(d, 0);
        }
        break;
    }
    case R_STOREL:
        if (a < VREG_IN_REG)
            e_str_imm(vreg_phys(a), ARM_SP, 36 + 4 * b);
        else {
            e_ldr_imm(0, ARM_SP, 4 * (a - VREG_IN_REG));
            e_str_imm(0, ARM_SP, 36 + 4 * b);
        }
        break;
    case R_INC:
    case R_DEC: {
        int src = t2_reg(a, 0), rd = t2_dst_reg(d, 2);
        e_add_imm(rd, src, op == R_INC ? 1 : -1);
        t2_store_dst(d, rd);
        break;
    }
    case R_ADDI:
    case R_SUBI: {
        int src = t2_reg(a, 0), rd = t2_dst_reg(d, 2);
        if (b >= -4095 && b <= 4095) {
            if (op == R_ADDI)
                e_add_imm(rd, src, b);
            else
                e_sub_imm(rd, src, b);
        } else {
            t2_li(1, (uint32_t)b);
            if (op == R_ADDI)
                e_add_reg(rd, src, 1);
            else
                e_sub_reg(rd, src, 1);
        }
        t2_store_dst(d, rd);
        break;
    }
    case R_MULI: {
        int src = t2_reg(a, 0), rd = t2_dst_reg(d, 2);
        uint32_t bv = (uint32_t)b;
        if (b == 0)
            t2_li(rd, 0);
        else if (b == 1) {
            if (rd != src)
                e_mov_w(rd, src);
        } else if (b > 0 && (bv & (bv - 1u)) == 0) {
            int sh = 0;
            while ((1u << sh) < bv)
                sh++;
            e_lsl_imm(rd, src, sh);
        } else {
            t2_li(1, bv);
            e_mul(rd, src, 1);
        }
        t2_store_dst(d, rd);
        break;
    }
    case R_JLT:
    case R_JGE:
    case R_JGT:
    case R_JLE:
    case R_JEQ:
    case R_JNE: {
        int cond = op == R_JLT ? 11 : op == R_JGE ? 10 : op == R_JGT ? 12 :
                   op == R_JLE ? 13 : op == R_JEQ ? 0 : 1;
        int ra = t2_reg(a, 0), rb = t2_reg(b, 1);
        e_cmp(ra, rb);
        e_bcond(cond, pc_label_for(c));
        break;
    }
    case R_JLT_I:
    case R_JGE_I:
    case R_JGT_I:
    case R_JLE_I:
    case R_JEQ_I:
    case R_JNE_I: {
        int cond = op == R_JLT_I ? 11 : op == R_JGE_I ? 10 : op == R_JGT_I ? 12 :
                   op == R_JLE_I ? 13 : op == R_JEQ_I ? 0 : 1;
        int ra = t2_reg(a, 0);
        t2_cmp_imm(ra, b);
        e_bcond(cond, pc_label_for(c));
        break;
    }
    case R_NOP: e16(0xBF00); break;
    case R_SHLI:
    case R_SHRI: {
        int src = t2_reg(a, 0), rd = t2_dst_reg(d, 2);
        if (op == R_SHLI)
            e_lsl_imm(rd, src, b);
        else
            e_asr_imm(rd, src, b);
        t2_store_dst(d, rd);
        break;
    }
    case R_LOADD: {
        int idxr = t2_reg(a, 0), rd = t2_dst_reg(d, 2), base = 11;
        if (b) {
            int off = b * 4;
            if (off >= 0 && off <= 4095)
                e_add_imm(3, 11, off);
            else {
                e_li(3, (uint32_t)off);
                e_add_reg(3, 11, 3);
            }
            base = 3;
        }
        e_ldr_reg_shift(rd, base, idxr, 2);
        if (d >= VREG_IN_REG)
            st_vreg(d, rd);
        break;
    }
    case R_STORED: {
        int idxr = t2_reg(a, 0), valr = t2_reg(c, 1), base = 11;
        if (b) {
            int off = b * 4;
            if (off >= 0 && off <= 4095)
                e_add_imm(3, 11, off);
            else {
                e_li(3, (uint32_t)off);
                e_add_reg(3, 11, 3);
            }
            base = 3;
        }
        e_str_reg_shift(valr, base, idxr, 2);
        break;
    }
    case R_LOADB:
    case R_STOREB: {
        int ok = new_label();
        ld_vreg(1, b);
        e_add_imm(1, 1, a);
        e_li(2, mem_size);
        e_cmp(1, 2);
        e_bcond(3 /* CC: a+idx < mem_size */, ok);
        e_bl(L_bounds);
        bind_label(ok);
        t2_la_data(ARM_SCRATCH0, data_arena);
        e_add_reg(ARM_SCRATCH0, ARM_SCRATCH0, 1);
        if (op == R_LOADB) {
            e_ldrb_imm(2, ARM_SCRATCH0, 0);
            st_vreg(d, 2);
        } else {
            ld_vreg(2, c);
            e_strb_imm(2, ARM_SCRATCH0, 0);
        }
        break;
    }
    case R_STRLEN:
        ld_vreg(0, a);
        e_bl(L_slen);
        st_vreg(d, 0);
        break;
    case R_STRCMP:
        ld_vreg(0, a);
        ld_vreg(1, b);
        e_bl(L_scmp);
        st_vreg(d, 0);
        break;
    case R_STRCPY:
        ld_vreg(0, a);
        ld_vreg(1, b);
        ld_vreg(2, c);
        e_bl(L_scpy);
        st_vreg(d, 0);
        break;
    case R_STRCAT:
        ld_vreg(0, a);
        ld_vreg(1, b);
        ld_vreg(2, c);
        e_bl(L_scat);
        st_vreg(d, 0);
        break;
    case R_ATOI:
        ld_vreg(0, a);
        e_bl(L_atoi);
        st_vreg(d, 0);
        break;
    case R_PRINTSTR:
        ld_vreg(0, a);
        e_bl(L_par);
        break;
    case R_FMUL:
        ld_vreg(0, a);
        ld_vreg(1, b);
        e_bl(L_fmul);
        st_vreg(d, 0);
        break;
    case R_FDIV:
        ld_vreg(0, a);
        ld_vreg(1, b);
        e_bl(L_fdiv);
        st_vreg(d, 0);
        break;
    case R_PRINTFIX:
        ld_vreg(0, a);
        e_bl(L_fix);
        break;
    case R_PRINTFIXV:
        ld_vreg(0, a);
        e_bl(L_fixn0);
        break;
    case R_PRINTFIXN:
        ld_vreg(0, a);
        e_li(1, (uint32_t)b);
        e_bl(L_fixn);
        break;
    case R_NATIVEC:
        emit_native_argbuf(a, b);
        break;
    case R_NATIVE:
    case R_NATIVER:
        emit_native(op, a, b, c, op == R_NATIVE ? d : -1,
                    op == R_NATIVER ? d : -1);
        break;
    case R_BOUNDS: {
        int ok = new_label(), ra = t2_reg(a, 0);
        t2_cmp_imm(ra, b);
        e_bcond(3 /* CC: index < len */, ok);
        e_bl(L_bounds);
        bind_label(ok);
        break;
    }
    default:
        {
            char b[8];
            b[0] = (char)('0' + op / 10);
            b[1] = (char)('0' + op % 10);
            b[2] = 0;
            die_unsupported(b);
        }
    }
}

/* Common entry guard `if (arg0 <cmp> imm) return arg0;` on a register-
 * argument function: return directly from r0 before the prologue saves any
 * registers or sets up a frame.  Only an 8-bit positive immediate avoids
 * clobbering argument registers with a materialisation scratch. */
static void t2_udiv_magic(uint32_t d, uint32_t *magic, int *shift)
{
    int s = 0, i;
    uint32_t rem = 1, q = 0;

    while ((1u << (s + 1)) <= d)
        s++;
    for (i = 0; i < 32 + s; i++) {
        rem <<= 1;
        q <<= 1;
        if (rem >= d) {
            rem -= d;
            q |= 1u;
        }
    }
    if (rem)
        q++;
    *magic = q;
    *shift = s;
}

static int t2_operand_nonnegative(int fid, int pc, int reg)
{
    int h, j;

    for (h = func_start[fid]; h < pc; h++) {
        int exit, bound = -1, bound_reg, bad = 0, pre = h;
        int found_init = 0, found_bound = 0;
        if (ir_op(h) != R_JGE || ir_a(h) != reg)
            continue;
        exit = ir_c(h);
        if (exit <= pc || exit >= func_end[fid] || exit - 2 <= h)
            continue;
        if (ir_op(exit - 1) != R_JMP || ir_a(exit - 1) != h)
            continue;
        if (ir_op(exit - 2) != R_INC ||
            ir_a(exit - 2) != reg || ir_d(exit - 2) != reg)
            continue;
        bound_reg = ir_b(h);
        if (reg == bound_reg)
            continue;
        for (j = h - 1; j >= func_start[fid] && ir_op(j) == R_CONST; j--) {
            int v = ir_a(j), dst = ir_d(j);
            if (dst == reg) {
                if (v == 0)
                    found_init = 1;
                else
                    bad = 1;
            } else if (dst == bound_reg) {
                if (found_bound)
                    bad = 1;
                else {
                    found_bound = 1;
                    bound = v;
                }
            }
            pre = j;
        }
        if (bad || !found_init || !found_bound || bound <= 0)
            continue;
        for (j = func_start[fid]; j < func_end[fid]; j++) {
            int op = ir_op(j), target = -1;
            if (op == R_JMP) target = ir_a(j);
            else if (op == R_JZ) target = ir_b(j);
            else if (op >= R_JLT && op <= R_JNE_I) target = ir_c(j);
            if (target > pre && target < h) {
                bad = 1;
                break;
            }
            if (target == h && j != exit - 1) {
                bad = 1;
                break;
            }
            if ((j < h || j >= exit) && target > h && target < exit) {
                bad = 1;
                break;
            }
        }
        if (bad)
            continue;
        for (j = h + 1; j < exit - 2; j++) {
            int op = ir_op(j), df;
            int vals[4];
            vals[0] = ir_a(j); vals[1] = ir_b(j);
            vals[2] = ir_c(j); vals[3] = ir_d(j);
            df = ir_dest_field(op);
            if (df >= 0) {
                int v = vals[df];
                if (v == bound_reg)
                    bad = 1;
                else if (v == reg &&
                         !(op == R_INC && ir_a(j) == reg && ir_d(j) == reg))
                    bad = 1;
                if (bad)
                    break;
            }
        }
        if (!bad)
            return 1;
    }
    return 0;
}

/* Emit one simple RIR value-producing instruction straight into a chosen
 * physical destination register.  Used to fuse single-argument ARG copies and
 * final return producers without bouncing through a frame slot. */
static int t2_into_supported(int op)
{
    switch (op) {
    case R_CONST: case R_MOV: case R_ADD: case R_SUB: case R_MUL:
    case R_DIV: case R_LT: case R_GT: case R_EQ: case R_NE:
    case R_LE: case R_GE:
    case R_INC: case R_DEC: case R_ADDI: case R_SUBI: case R_MULI:
    case R_SHLI: case R_SHRI: case R_LOADG:
        return 1;
    default:
        return 0;
    }
}

static int t2_src_over(int v, int tmp, int ov_v, int ov_reg)
{
    if (ov_v >= 0 && v == ov_v)
        return ov_reg;
    if (v >= 0 && v < VREG_IN_REG)
        return vreg_phys(v);
    ld_vreg(tmp, v);
    return tmp;
}

static void t2_pick_scratch(int dst, int ov_reg, int *s1, int *s2)
{
    int arr[4], n = 0, r;
    for (r = 0; r < 4; r++)
        if (r != dst && (ov_reg < 0 || r != ov_reg))
            arr[n++] = r;
    *s1 = arr[0];
    *s2 = n > 1 ? arr[1] : arr[0];
}

static int t2_emit_into_reg(int pc, int dst, int ov_v, int ov_reg)
{
    int op = ir_op(pc);
    int a = ir_a(pc), b = ir_b(pc), c = ir_c(pc), d = ir_d(pc);
    int s1, s2, ra, rb;

    if (!t2_into_supported(op))
        return 0;
    t2_pick_scratch(dst, ov_reg, &s1, &s2);
    switch (op) {
    case R_CONST:
        t2_li(dst, (uint32_t)a);
        return 1;
    case R_MOV:
        if (ov_v >= 0 && a == ov_v)
            e_mov_w(dst, ov_reg);
        else if (a >= 0 && a < VREG_IN_REG)
            e_mov_w(dst, vreg_phys(a));
        else
            e_ldr_imm(dst, ARM_SP, 4 * (a - VREG_IN_REG));
        return 1;
    case R_ADD:
    case R_SUB:
    case R_MUL:
    case R_DIV:
        ra = t2_src_over(a, s1, ov_v, ov_reg);
        rb = t2_src_over(b, s2, ov_v, ov_reg);
        if (op == R_ADD) e_add_reg(dst, ra, rb);
        else if (op == R_SUB) e_sub_reg(dst, ra, rb);
        else if (op == R_MUL) e_mul(dst, ra, rb);
        else e_sdiv(dst, ra, rb);
        return 1;
    case R_LT: case R_GT: case R_EQ: case R_NE: case R_LE: case R_GE: {
        int cond = op == R_LT ? 11 : op == R_GT ? 12 : op == R_EQ ? 0 :
                   op == R_NE ? 1 : op == R_LE ? 13 : 10;
        ra = t2_src_over(a, s1, ov_v, ov_reg);
        rb = t2_src_over(b, s2, ov_v, ov_reg);
        emit_setcc(cond, dst, ra, rb);
        return 1;
    }
    case R_INC:
    case R_DEC:
        ra = t2_src_over(a, s1, ov_v, ov_reg);
        e_add_imm(dst, ra, op == R_INC ? 1 : -1);
        return 1;
    case R_ADDI:
    case R_SUBI:
        ra = t2_src_over(a, s1, ov_v, ov_reg);
        if (b >= -4095 && b <= 4095) {
            if (op == R_ADDI) e_add_imm(dst, ra, b);
            else e_sub_imm(dst, ra, b);
        } else {
            t2_li(s2, (uint32_t)b);
            if (op == R_ADDI) e_add_reg(dst, ra, s2);
            else e_sub_reg(dst, ra, s2);
        }
        return 1;
    case R_MULI: {
        uint32_t bv = (uint32_t)b;
        ra = t2_src_over(a, s1, ov_v, ov_reg);
        if (b == 0)
            t2_li(dst, 0);
        else if (b == 1) {
            if (dst != ra)
                e_mov_w(dst, ra);
        } else if (b > 0 && (bv & (bv - 1u)) == 0) {
            int sh = 0;
            while ((1u << sh) < bv)
                sh++;
            e_lsl_imm(dst, ra, sh);
        } else {
            t2_li(s2, bv);
            e_mul(dst, ra, s2);
        }
        return 1;
    }
    case R_SHLI:
    case R_SHRI:
        ra = t2_src_over(a, s1, ov_v, ov_reg);
        if (op == R_SHLI) e_lsl_imm(dst, ra, b);
        else e_asr_imm(dst, ra, b);
        return 1;
    case R_LOADG: {
        int off = a * 4;
        if (off >= 0 && off <= 4095)
            e_ldr_imm(dst, 11, off);
        else {
            e_li(s1, (uint32_t)off);
            e_add_reg(s1, 11, s1);
            e_ldr_imm(dst, s1, 0);
        }
        return 1;
    }
    default:
        (void)c; (void)d;
        return 0;
    }
}

/* Conservative forward liveness query for one RIR register, used by the
 * load/consumer fusion.  A bounded queue keeps stack use small; exceeding it
 * conservatively reports live. */
static int t2_reg_live_at(int fid, int pc, int reg)
{
    uint16_t queue[256];
    int head = 0, tail = 0;

    if (pc < func_start[fid] || pc >= func_end[fid])
        return 0;
    queue[tail++] = (uint16_t)pc;
    while (head < tail) {
        int i = queue[head++], op = ir_op(i), vals[4], f[3], n, k, df;
        vals[0] = ir_a(i); vals[1] = ir_b(i);
        vals[2] = ir_c(i); vals[3] = ir_d(i);
        n = ir_used_fields(op, f);
        for (k = 0; k < n; k++)
            if (vals[f[k]] == reg)
                return 1;
        df = ir_dest_field(op);
        if (df >= 0 && vals[df] == reg)
            continue;
        if (op == R_RET || op == R_HALT)
            continue;
        if (op == R_JMP) {
            int t = ir_a(i);
            if (t >= 0 && t < func_end[fid]) {
                int q, seen = 0;
                for (q = 0; q < tail; q++)
                    if (queue[q] == (uint16_t)t) { seen = 1; break; }
                if (!seen) {
                    if (tail >= 256)
                        return 1;
                    queue[tail++] = (uint16_t)t;
                }
            }
            continue;
        }
        {
            int succ[2], ns = 0, q;
            if (op == R_JZ)
                succ[ns++] = ir_b(i);
            else if (op >= R_JLT && op <= R_JNE_I)
                succ[ns++] = ir_c(i);
            if (i + 1 < func_end[fid])
                succ[ns++] = i + 1;
            for (q = 0; q < ns; q++) {
                int t = succ[q], k2, seen = 0;
                if (t < func_start[fid] || t >= func_end[fid])
                    continue;
                for (k2 = 0; k2 < tail; k2++)
                    if (queue[k2] == (uint16_t)t) { seen = 1; break; }
                if (!seen) {
                    if (tail >= 256)
                        return 1;
                    queue[tail++] = (uint16_t)t;
                }
            }
        }
    }
    return 0;
}

/* Fuse a stack-destination R_LOADA with the next simple instruction that
 * consumes it, when the loaded temporary is dead afterwards.  The value is
 * kept in r3 across the consumer instead of round-tripping through its frame
 * slot. */
static int t2_try_fused_load(int fid, int pc, int tail_pc)
{
    int lim, d, op2, f[3], n, k, uses = 0, d2;
    int idxr, base, target;

    if (pc + 1 >= func_end[fid] || ir_op(pc) != R_LOADA)
        return 0;
    if (pc + 1 == tail_pc || t2_pc_has_branch_target(fid, pc + 1))
        return 0;
    d = ir_d(pc);
    if (d < VREG_IN_REG)
        return 0;
    op2 = ir_op(pc + 1);
    if (!t2_into_supported(op2))
        return 0;
    n = ir_used_fields(op2, f);
    for (k = 0; k < n; k++) {
        int vals[4];
        vals[0] = ir_a(pc + 1); vals[1] = ir_b(pc + 1);
        vals[2] = ir_c(pc + 1); vals[3] = ir_d(pc + 1);
        if (vals[f[k]] == d)
            uses++;
    }
    if (uses == 0)
        return 0;
    if (t2_reg_live_at(fid, pc + 2, d))
        return 0;

    lim = ir_c(pc);
    idxr = t2_reg(ir_b(pc), 1);
    if (!t2_index_bounded(fid, pc, ir_b(pc), lim)) {
        int ok = new_label();
        if (lim >= 0 && lim <= 255) {
            e32h((uint16_t)(0xF1B0 | (idxr & 0xF)),
                 (uint16_t)(0x0F00 | (lim & 0xFF)));
        } else {
            e_li(2, (uint32_t)lim);
            e_cmp(idxr, 2);
        }
        e_bcond(3 /* CC */, ok);
        e_bl(L_bounds);
        bind_label(ok);
    }
    base = 11;
    if (ir_a(pc)) {
        int off = ir_a(pc) * 4;
        if (off >= 0 && off <= 4095)
            e_add_imm(0, 11, off);
        else {
            e_li(3, (uint32_t)off);
            e_add_reg(0, 11, 3);
        }
        base = 0;
    }
    e_ldr_reg_shift(3, base, idxr, 2);
    d2 = ir_d(pc + 1);
    target = t2_dst_reg(d2, 2);
    if (!t2_emit_into_reg(pc + 1, target, d, 3))
        return 0;
    t2_store_dst(d2, target);
    return 1;
}

/* Fuse a hoisted-magic constant modulo feeding an immediate ADD:
 *   d = a % C; dst = other + d
 * becomes
 *   q = high32(a * magic) >> sh
 *   dst = other + a; dst = dst - q*C   (using MLS)
 * which removes the separate multiply/subtract/add sequence. */
static int t2_try_fused_mod_add(int fid, int pc, int tail_pc, int *skip_out)
{
    int op = ir_op(pc), a, b, d, cval, a2, b2, d2, other, ra, rs, target;
    uint32_t dabs, magic;
    int sh;

    if (op != R_MOD || pc + 1 >= func_end[fid] || pc + 1 == tail_pc)
        return 0;
    if (!t2_magic_ok || !t2_const_value(fid, pc, ir_b(pc), &cval) ||
        cval == 0)
        return 0;
    dabs = cval < 0 ? (0u - (uint32_t)cval) : (uint32_t)cval;
    if ((dabs & (dabs - 1u)) == 0)
        return 0;
    t2_udiv_magic(dabs, &magic, &sh);
    if (magic != t2_magic_value ||
        pc < t2_magic_header || pc > t2_magic_back)
        return 0;
    a = ir_a(pc);
    if (!t2_operand_nonnegative(fid, pc, a))
        return 0;
    if (ir_op(pc + 1) != R_ADD || t2_pc_has_branch_target(fid, pc + 1))
        return 0;
    a2 = ir_a(pc + 1);
    b2 = ir_b(pc + 1);
    d2 = ir_d(pc + 1);
    d = ir_d(pc);
    if (a2 == d)
        other = b2;
    else if (b2 == d)
        other = a2;
    else
        return 0;
    if (other == d || !t2_into_supported(R_ADD))
        return 0;
    if (t2_reg_live_at(fid, pc + 2, d))
        return 0;
    ra = t2_reg(a, 0);
    e_umull(2, 3, ra, 0);
    if (sh)
        e_lsr_imm(3, 3, sh);
    if (other >= VREG_IN_REG) {
        e_ldr_imm(2, ARM_SP, 4 * (other - VREG_IN_REG));
        rs = 2;
    } else {
        rs = vreg_phys(other);
    }
    target = t2_dst_reg(d2, 2);
    e_add_reg(target, rs, ra);
    e_mls(target, 3, 1, target);       /* r1 still holds hoisted divisor */
    t2_store_dst(d2, target);
    *skip_out = pc + 1;
    return 1;
}

static int t2_try_fused_arg(int fid, int pc)
{
    int op = ir_op(pc), df, d, a, i, vals[4];

    if (!t2_into_supported(op))
        return 0;
    if (pc + 2 >= func_end[fid] || ir_op(pc + 1) != R_ARG ||
        ir_op(pc + 2) != R_CALL)
        return 0;
    if (t2_pc_has_branch_target(fid, pc + 1))
        return 0;
    a = ir_a(pc + 1);
    if (a < 0 || a > 3 || !arg_group_uses_regs(pc + 1, 4))
        return 0;
    vals[0] = ir_a(pc); vals[1] = ir_b(pc);
    vals[2] = ir_c(pc); vals[3] = ir_d(pc);
    df = ir_dest_field(op);
    if (df < 0)
        return 0;
    d = vals[df];
    if (ir_b(pc + 1) != d || ir_b(pc + 2) != d)
        return 0;
    (void)i;
    return t2_emit_into_reg(pc, a, -1, -1);
}

/* Fuse a simple final value producer straight into r0 and skip the final RET;
 * the emitter falls through to the epilogue. */
static int t2_tail_ret_fuse(int fid, int *tail_d_out)
{
    int last, prev, op, df, d, pc;

    if (fid == main_fid || func_end[fid] - func_start[fid] < 2)
        return -1;
    last = func_end[fid] - 1;
    prev = last - 1;
    if (ir_op(last) != R_RET || t2_pc_has_branch_target(fid, last))
        return -1;
    op = ir_op(prev);
    if (!t2_into_supported(op))
        return -1;
    df = ir_dest_field(op);
    if (df < 0)
        return -1;
    d = ir_d(prev);
    if (ir_a(last) != d || d < max_argc[fid] || d < 0 || d > 15)
        return -1;
    for (pc = func_start[fid]; pc < func_end[fid]; pc++) {
        int o, f[3], n, k, vals[4], df2;
        if (pc == prev || pc == last)
            continue;
        o = ir_op(pc);
        vals[0] = ir_a(pc); vals[1] = ir_b(pc);
        vals[2] = ir_c(pc); vals[3] = ir_d(pc);
        n = ir_used_fields(o, f);
        for (k = 0; k < n; k++)
            if (vals[f[k]] == d)
                return -1;
        df2 = ir_dest_field(o);
        if (df2 >= 0 && vals[df2] == d)
            return -1;
    }
    *tail_d_out = d;
    return prev;
}

static int t2_fast_entry(int fid)
{
    int pc0, pc, op, b;

    if (fid == main_fid || !rcc_reg_args || max_argc[fid] < 1 ||
        max_argc[fid] > 4)
        return -1;
    pc0 = func_start[fid];
    if (pc0 + 2 >= func_end[fid])
        return -1;
    op = ir_op(pc0);
    if (op < R_JLT_I || op > R_JNE_I || ir_a(pc0) != 0 ||
        ir_c(pc0) != pc0 + 2)
        return -1;
    if (ir_op(pc0 + 1) != R_RET || ir_a(pc0 + 1) != 0)
        return -1;
    b = ir_b(pc0);
    if (b < 0 || b > 255)
        return -1;
    for (pc = pc0; pc < func_end[fid]; pc++) {
        int o = ir_op(pc), t = -1;
        if (o == R_LOADD || o == R_STORED)
            return -1;
        if (o == R_JMP) t = ir_a(pc);
        else if (o == R_JZ) t = ir_b(pc);
        else if (o >= R_JLT && o <= R_JNE_I) t = ir_c(pc);
        if (t == pc0 || t == pc0 + 1)
            return -1;
    }
    return pc0;
}

/* Minimal 8-byte aligned frame: only RIR 7..15 slots actually touched and
 * R_LOADL/STOREL spill slots need space.  r11 is the permanent data_g base
 * and is never saved because generated functions never write it. */
static int t2_frame_for(int fid)
{
    uint16_t used = func_used_mask(fid);
    int need = 0, maxslot = -1, i, pc;

    for (i = 8; i < 16; i++)
        if (used & (uint16_t)(1u << i))
            need = 4 * (i - 7);
    for (pc = func_start[fid]; pc < func_end[fid]; pc++) {
        int op = ir_op(pc);
        if (op == R_LOADL && ir_a(pc) > maxslot)
            maxslot = ir_a(pc);
        if (op == R_STOREL && ir_b(pc) > maxslot)
            maxslot = ir_b(pc);
    }
    if (maxslot >= 0) {
        int slots = 36 + 4 * (maxslot + 1);
        if (slots > need)
            need = slots;
    }
    return (need + 7) & ~7;
}

/* True when pc is the target of a later branch in the same function, i.e. a
 * loop header.  Starting a hot loop on a 4-byte boundary avoids unnecessary
 * halfword-straddling fetch penalties for 32-bit Thumb-2 instructions. */
static int t2_is_loop_header(int fid, int pc)
{
    int i;
    for (i = pc + 1; i < func_end[fid]; i++) {
        int op = ir_op(i), t = -1;
        if (op == R_JMP) t = ir_a(i);
        else if (op == R_JZ) t = ir_b(i);
        else if (op >= R_JLT && op <= R_JNE_I) t = ir_c(i);
        if (t == pc)
            return 1;
    }
    return 0;
}

/* Check that every instruction in a canonical loop can be emitted without
 * clobbering scratch r0, so r0 can hold a hoisted reciprocal magic across
 * iterations.  Conservative: only direct-register arithmetic/branches. */
static int t2_magic_loop_safe(int fid, int h, int exit)
{
    int j;
    for (j = h; j < exit - 1; j++) {
        int op = ir_op(j), a = ir_a(j), b = ir_b(j), d = ir_d(j);
        int cval;
        switch (op) {
        case R_JMP:
        case R_NOP:
            break;
        case R_JZ:
            if (a >= VREG_IN_REG) return 0;
            break;
        case R_JLT: case R_JGE: case R_JGT: case R_JLE:
        case R_JEQ: case R_JNE:
            if (a >= VREG_IN_REG || b >= VREG_IN_REG) return 0;
            break;
        case R_JLT_I: case R_JGE_I: case R_JGT_I: case R_JLE_I:
        case R_JEQ_I: case R_JNE_I:
            if (a >= VREG_IN_REG || b < 0 || b > 255) return 0;
            break;
        case R_MOV:
            if (a >= VREG_IN_REG || d >= VREG_IN_REG) return 0;
            break;
        case R_CONST:
            if (d >= VREG_IN_REG) return 0;
            break;
        case R_ADD: case R_SUB: case R_MUL:
            if (a >= VREG_IN_REG || b >= VREG_IN_REG) return 0;
            break;
        case R_DIV: case R_MOD:
            if (a < 0 || a >= VREG_IN_REG) return 0;
            if (!t2_const_value(fid, j, b, &cval) && b >= VREG_IN_REG)
                return 0;
            break;
        case R_LT: case R_GT: case R_EQ: case R_NE: case R_LE: case R_GE:
            if (a >= VREG_IN_REG || b >= VREG_IN_REG) return 0;
            break;
        case R_INC: case R_DEC: case R_SHLI: case R_SHRI:
            if (a >= VREG_IN_REG) return 0;
            break;
        case R_ADDI: case R_SUBI:
            if (a >= VREG_IN_REG || b < -4095 || b > 4095) return 0;
            break;
        case R_MULI:
            if (a >= VREG_IN_REG) return 0;
            if (b != 0 && b != 1 &&
                !(b > 0 && (((uint32_t)b) & (((uint32_t)b) - 1u)) == 0))
                return 0;
            break;
        case R_LOADG:
            if (d >= VREG_IN_REG) return 0;
            break;
        case R_STOREG:
            if (b >= VREG_IN_REG) return 0;
            break;
        default:
            return 0;
        }
    }
    return 1;
}

/* Try to fuse R_CALL result consumption by the following simple instruction
 * (and possibly the final return producer), keeping the result in r0. */
static int t2_try_fused_call_result(int fid, int pc, int tail_pc, int *skip_out)
{
    int op = ir_op(pc), d, op2, n, f[3], k, uses = 0, d2, target;

    if (v2_mode)
        return 0;
    if (op != R_CALL || pc + 1 >= func_end[fid])
        return 0;
    if (t2_pc_has_branch_target(fid, pc + 1))
        return 0;
    d = ir_b(pc);
    op2 = ir_op(pc + 1);
    if (!t2_into_supported(op2))
        return 0;
    n = ir_used_fields(op2, f);
    for (k = 0; k < n; k++) {
        int vals[4];
        vals[0] = ir_a(pc + 1); vals[1] = ir_b(pc + 1);
        vals[2] = ir_c(pc + 1); vals[3] = ir_d(pc + 1);
        if (vals[f[k]] == d)
            uses++;
    }
    if (uses == 0)
        return 0;
    if (t2_reg_live_at(fid, pc + 2, d))
        return 0;
    d2 = ir_d(pc + 1);
    target = (pc + 1 == tail_pc) ? 0 : t2_dst_reg(d2, 2);
    e_bl(func_label_for(ir_a(pc)));
    if (!t2_emit_into_reg(pc + 1, target, d, 0))
        return 0;
    if (pc + 1 != tail_pc)
        t2_store_dst(d2, target);
    *skip_out = pc + 1;
    return 1;
}

static int t2_rot_active, t2_rot_header, t2_rot_exit;
static int t2_rot_idx, t2_rot_bound;

/* Recognize a canonical `for` loop suitable for bottom-test rotation:
 *   h: JGE idx,bound,exit
 *   ... straight-line/if body ...
 *   exit-2: INC idx
 *   exit-1: JMP h
 * with no outside entry and no other branch to the back-edge/header. */
static int t2_rot_loop_start(int fid, int h, int *exit_out,
                             int *idx_out, int *bound_out)
{
    int exit, idx, bound, j;

    if (ir_op(h) != R_JGE)
        return 0;
    exit = ir_c(h);
    idx = ir_a(h);
    bound = ir_b(h);
    if (exit <= h + 3 || exit >= func_end[fid] || idx == bound)
        return 0;
    if (ir_op(exit - 1) != R_JMP || ir_a(exit - 1) != h)
        return 0;
    if (ir_op(exit - 2) != R_INC ||
        ir_a(exit - 2) != idx || ir_d(exit - 2) != idx)
        return 0;
    for (j = func_start[fid]; j < func_end[fid]; j++) {
        int op = ir_op(j), t = -1;
        int in_body = j >= h + 1 && j < exit - 1;
        if (op == R_JMP) t = ir_a(j);
        else if (op == R_JZ) t = ir_b(j);
        else if (op >= R_JLT && op <= R_JNE_I) t = ir_c(j);
        if (t < 0)
            continue;
        if (in_body && t >= h + 1 && t <= j)
            return 0;                /* rotate the inner loop first */
        if (j == exit - 1 && t == h)
            continue;                /* canonical back-edge */
        if (j < h || j >= exit) {
            if (t >= h && t < exit)
                return 0;            /* outside entry */
        } else {
            if (t == h || t == exit - 1)
                return 0;            /* extra header/back-edge target */
        }
    }
    *exit_out = exit;
    *idx_out = idx;
    *bound_out = bound;
    return 1;
}

static void t2_magic_plan(int fid)
{
    int back, h, exit, idx, bound, j;

    t2_magic_ok = 0;
    t2_magic_header = -1;
    for (back = func_start[fid]; back < func_end[fid]; back++) {
        if (ir_op(back) != R_JMP)
            continue;
        h = ir_a(back);
        if (h < func_start[fid] || h >= back)
            continue;
        if (!t2_rot_loop_start(fid, h, &exit, &idx, &bound))
            continue;
        if (exit - 1 != back)
            continue;
        if (!t2_magic_loop_safe(fid, h, exit))
            continue;
        {
            int iv = -1, bv = -1, bad = 0;
            for (j = h - 1; j >= func_start[fid] && ir_op(j) == R_CONST; j--) {
                int dst = ir_d(j), v = ir_a(j);
                if (dst == idx) {
                    if (v == 0) iv = 1; else bad = 1;
                } else if (dst == bound && bv < 0) {
                    bv = v;
                }
            }
            if (bad || !iv || bv < 2)
                continue;
        }
        {
            uint32_t want_dabs = 0, want_magic = 0;
            int sh, found = 0, badsite = 0;
            for (j = h; j < exit - 1 && !badsite; j++) {
                int op = ir_op(j), cval;
                uint32_t dabs, magic;
                if (op != R_MOD && op != R_DIV)
                    continue;
                if (!t2_const_value(fid, j, ir_b(j), &cval) || cval == 0) {
                    badsite = 1;
                    break;
                }
                dabs = cval < 0 ? (0u - (uint32_t)cval) : (uint32_t)cval;
                if ((dabs & (dabs - 1u)) == 0 ||
                    !t2_operand_nonnegative(fid, j, ir_a(j))) {
                    badsite = 1;
                    break;
                }
                t2_udiv_magic(dabs, &magic, &sh);
                if (!found) {
                    found = 1;
                    want_dabs = dabs;
                    want_magic = magic;
                } else if (dabs != want_dabs) {
                    badsite = 1;
                    break;
                }
            }
            if (!badsite && found) {
                t2_magic_ok = 1;
                t2_magic_value = want_magic;
                t2_magic_div = want_dabs;
                t2_magic_header = h;
                t2_magic_back = back;
                return;
            }
        }
    }
}

static void emit_function(int fid)
{
    int pc, skip_arg = -1, skip_load = -1, skip_call = -1, skip_mod = -1, tail_d = -1;
    uint16_t save = (uint16_t)(func_used_mask(fid) & 0xff);
    int epi = new_label();
    int tail_pc = t2_tail_ret_fuse(fid, &tail_d);
    t2_magic_plan(fid);
    int frame, fast;
    if (tail_pc >= 0 && tail_d >= 0 && tail_d < VREG_IN_REG)
        save &= (uint16_t)~(1u << tail_d);
    frame = t2_frame_for(fid);
    fast = t2_fast_entry(fid);
    {
        int pushed = 1, r;           /* lr is always pushed too */
        for (r = 0; r < 8; r++)
            if (save & (uint16_t)(1u << r))
                pushed++;
        if (pushed & 1)              /* keep SP 8-byte aligned */
            frame += 4;
    }
    func_epi[fid] = epi;
    t2_rot_active = 0;
    if (text_len & 2)
        e16(0xBF00);
    bind_label(func_label_for(fid));
    if (fast >= 0) {
        int slow = new_label(), op = ir_op(fast);
        int cond = op == R_JLT_I ? 11 : op == R_JGE_I ? 10 :
                   op == R_JGT_I ? 12 : op == R_JLE_I ? 13 :
                   op == R_JEQ_I ? 0 : 1;
        t2_cmp_imm(0, ir_b(fast));
        e_bcond(cond, slow);
        e16(0x4770);                    /* bx lr: return r0 directly */
        bind_label(slow);
    }
    emit_prologue(fid, max_argc[fid], frame, save);
    for (pc = func_start[fid]; pc < func_end[fid]; pc++) {
        int l = pc_label_for(pc);
        if (t2_magic_ok && pc == t2_magic_header) {
            t2_li(0, t2_magic_value);
            t2_li(1, t2_magic_div);
        }
        if ((text_len & 2) &&
            (t2_is_loop_header(fid, pc) ||
             (t2_rot_active && pc == t2_rot_header + 1)))
            e16(0xBF00);
        if (label_off_get(l) < 0)
            bind_label(l);
        if (fast >= 0 && pc <= fast + 1)
            continue;
        if (pc == skip_arg || pc == skip_load || pc == skip_call ||
            pc == skip_mod)
            continue;
        if (t2_rot_active && pc == t2_rot_exit - 1) {
            int ra = t2_reg(t2_rot_idx, 0), rb = t2_reg(t2_rot_bound, 1);
            e_cmp(ra, rb);
            e_bcond(11 /* LT */, pc_label_for(t2_rot_header + 1));
            t2_rot_active = 0;
            continue;
        }
        if (!t2_rot_active) {
            int r_exit = 0, r_idx = 0, r_bound = 0;
            if (t2_rot_loop_start(fid, pc, &r_exit, &r_idx, &r_bound)) {
                t2_rot_active = 1;
                t2_rot_header = pc;
                t2_rot_exit = r_exit;
                t2_rot_idx = r_idx;
                t2_rot_bound = r_bound;
            }
        }
        if (tail_pc >= 0 && pc == tail_pc + 1)
            continue;
        if (tail_pc >= 0 && pc == tail_pc) {
            t2_emit_into_reg(pc, 0, -1, -1);
            continue;
        }
        if (t2_try_fused_arg(fid, pc)) {
            skip_arg = pc + 1;
            continue;
        }
        if (t2_try_fused_call_result(fid, pc, tail_pc, &skip_call))
            continue;
        if (t2_try_fused_load(fid, pc, tail_pc)) {
            skip_load = pc + 1;
            continue;
        }
        if (t2_try_fused_mod_add(fid, pc, tail_pc, &skip_mod))
            continue;
        emit_insn(fid, pc);
    }
    emit_epilogue(fid, frame, save);
}

/* ---- runtime helpers ------------------------------------------------ */

static void emit_print_helper(void)
{
    /* r0 = value, r1 = newline flag; writes decimal to fd 1. */
    int pos = new_label(), digit = new_label(), sign = new_label(), nowrap = new_label();
    e_push();
    e_sub_imm(ARM_SP, ARM_SP, 32);
    e_str_imm(ARM_LR, ARM_SP, 24);
    e_str_imm(1, ARM_SP, 28);               /* newline flag */
    e_mov_w(4, 0);                          /* r4 = value (save) */
    e_mov_w(0, 4);
    e_li(6, 0);                             /* negative flag */
    e_cmp_zero(0);
    e_bcond(10 /* GE */, pos);
    e_li(6, 1);
    e_li(1, 0);
    e_sub_reg(0, 1, 0);                     /* -value */
    bind_label(pos);
    /* digits are written backwards from sp+20 */
    e_add_imm(7, ARM_SP, 20);               /* end pointer */
    e_mov_w(8, 7);                          /* cursor */
    e_li(9, 10);
    bind_label(digit);
    e_udiv(1, 0, 9);                        /* q = v / 10 */
    e_mls(2, 1, 9, 0);                      /* rem = v - q*10 */
    e_add_imm(2, 2, '0');
    e_sub_imm(8, 8, 1);
    e_strb_imm(2, 8, 0);
    e_mov_w(0, 1);
    e_cmp_zero(0);
    e_bcond(1 /* NE */, digit);
    e_cmp_zero(6);
    e_bcond(0 /* EQ */, sign);
    e_sub_imm(8, 8, 1);
    e_li(2, '-');
    e_strb_imm(2, 8, 0);
    bind_label(sign);
    e_ldr_imm(2, ARM_SP, 28);
    e_cmp_zero(2);
    e_bcond(0 /* EQ */, nowrap);
    e_li(2, '\n');
    e_strb_imm(2, 7, 0);
    e_add_imm(7, 7, 1);
    bind_label(nowrap);
    /* write(1, cursor, end-cursor) */
    e_sub_reg(3, 7, 8);                     /* len */
    e_mov_w(2, 8);                          /* buf */
    e_li(1, 1);                             /* fd  */
    e_li(0, 1);                             /* SYS_write */
    e_svc0();
    e_ldr_imm(ARM_LR, ARM_SP, 24);
    e_add_imm(ARM_SP, ARM_SP, 32);
    e_pop();
}

static int L_picommon;

/* String helpers.  The calling convention is r0/r1/r2 in, r0 out, and every
 * helper pushes r4-r11 because the caller keeps RIR values there. */
static void emit_string_helpers(void)
{
    int done, loop, ret, aok, bok, aempty, bempty, minok, diff, less, eq;
    int nok, copy, term, ret2, skip, adv, sign, plus, digits, fin, ret0;
    int srcok, srcdone, sd, nok2;

    /* ---- strlen(offset) ---------------------------------------------- */
    if (needs.slen) {
    bind_label(L_slen);
    e_push();
    done = new_label();
    loop = new_label();
    e_la(4, data_arena);
    e_li(5, mem_size);
    e_li(6, 0);
    e_cmp(0, 5);
    e_bcond(2 /* CS: unsigned off >= mem_size */, done);
    e_add_reg(4, 4, 0);
    e_sub_reg(5, 5, 0);
    bind_label(loop);
    e_cmp(6, 5);
    e_bcond(2, done);
    e_ldrb_reg(7, 4, 6);
    e_cmp_zero(7);
    e_bcond(0 /* EQ */, done);
    e_add_imm(6, 6, 1);
    e_b(loop);
    bind_label(done);
    e_mov_w(0, 6);
    e_pop();

    /* ---- strcmp(a, b) ------------------------------------------------ */
    }
    if (needs.scmp) {
    bind_label(L_scmp);
    e_push();
    aempty = new_label();
    aok = new_label();
    bempty = new_label();
    bok = new_label();
    minok = new_label();
    loop = new_label();
    diff = new_label();
    less = new_label();
    eq = new_label();
    ret = new_label();
    e_la(4, data_arena);
    e_li(5, mem_size);
    e_cmp(0, 5);
    e_bcond(2, aempty);
    e_add_reg(6, 4, 0);
    e_sub_reg(7, 5, 0);
    e_b(aok);
    bind_label(aempty);
    e_la(6, rodata_empty);
    e_li(7, 1);
    bind_label(aok);
    e_cmp(1, 5);
    e_bcond(2, bempty);
    e_add_reg(8, 4, 1);
    e_sub_reg(9, 5, 1);
    e_b(bok);
    bind_label(bempty);
    e_la(8, rodata_empty);
    e_li(9, 1);
    bind_label(bok);
    e_mov_w(10, 9);
    e_cmp(7, 9);
    e_bcond(2 /* r7 >= r9 */, minok);
    e_mov_w(10, 7);
    bind_label(minok);
    e_li(11, 0);
    bind_label(loop);
    e_cmp(11, 10);
    e_bcond(2, eq);
    e_ldrb_reg(12, 6, 11);
    e_ldrb_reg(2, 8, 11);
    e_cmp(12, 2);
    e_bcond(1 /* NE */, diff);
    e_cmp_zero(12);
    e_bcond(0, eq);
    e_add_imm(11, 11, 1);
    e_b(loop);
    bind_label(diff);
    e_cmp(12, 2);
    e_bcond(3 /* CC: a < b */, less);
    e_li(0, 1);
    e_b(ret);
    bind_label(less);
    e_li(0, 0xFFFFFFFFu);
    e_b(ret);
    bind_label(eq);
    e_li(0, 0);
    bind_label(ret);
    e_pop();

    /* ---- strlcpy(dst, src, cap) -> strlen(src) -----------------------
     * Arguments live in stack slots so the two helper calls cannot clobber
     * them; only r0-r7 are used inside the copy loop. */
    }
    if (needs.scpy) {
    bind_label(L_scpy);
    e_push();
    e_sub_imm(ARM_SP, ARM_SP, 16);
    nok = new_label();
    copy = new_label();
    term = new_label();
    sd = new_label();
    ret = new_label();
    srcok = new_label();
    nok2 = new_label();
    e_str_imm(0, ARM_SP, 0);       /* dst */
    e_str_imm(1, ARM_SP, 4);       /* src */
    e_str_imm(2, ARM_SP, 8);       /* cap */
    e_ldr_imm(0, ARM_SP, 4);       /* src */
    e_bl(L_slen);
    e_str_imm(0, ARM_SP, 12);      /* srclen */
    e_ldr_imm(0, ARM_SP, 0);
    e_li(1, mem_size);
    e_cmp(0, 1);
    e_bcond(2, ret);               /* dst >= mem_size */
    e_ldr_imm(2, ARM_SP, 8);
    e_cmp_zero(2);
    e_bcond(0, ret);               /* cap == 0 */
    e_sub_imm(3, 2, 1);            /* cap-1 */
    e_ldr_imm(4, ARM_SP, 12);
    e_cmp(3, 4);
    e_bcond(3, nok);               /* cap-1 < srclen */
    e_mov_w(3, 4);                 /* n = srclen */
    bind_label(nok);
    e_la(5, data_arena);
    e_ldr_imm(0, ARM_SP, 0);
    e_add_reg(5, 5, 0);            /* dstptr */
    e_ldr_imm(0, ARM_SP, 4);
    e_li(1, mem_size);
    e_cmp(0, 1);
    e_bcond(3, srcok);             /* src valid */
    e_la(6, rodata_empty);
    e_b(sd);
    bind_label(srcok);
    e_la(6, data_arena);
    e_add_reg(6, 6, 0);
    bind_label(sd);
    e_la(7, data_arena);
    e_li(1, mem_size);
    e_add_reg(7, 7, 1);            /* limit */
    bind_label(term);
    e_cmp_zero(3);
    e_bcond(0, nok2);
    e_cmp(5, 7);
    e_bcond(2, nok2);
    e_ldrb_imm(0, 6, 0);
    e_strb_imm(0, 5, 0);
    e_add_imm(6, 6, 1);
    e_add_imm(5, 5, 1);
    e_sub_imm(3, 3, 1);
    e_b(term);
    bind_label(nok2);
    e_cmp(5, 7);
    e_bcond(2, ret);
    e_li(0, 0);
    e_strb_imm(0, 5, 0);
    bind_label(ret);
    e_ldr_imm(0, ARM_SP, 12);
    e_add_imm(ARM_SP, ARM_SP, 16);
    e_pop();

    /* ---- strlcat(dst, src, cap) -> strlen(dst) + strlen(src) --------- */
    }
    if (needs.scat) {
    bind_label(L_scat);
    e_push();
    e_sub_imm(ARM_SP, ARM_SP, 16);
    nok = new_label();
    term = new_label();
    sd = new_label();
    ret = new_label();
    srcok = new_label();
    nok2 = new_label();
    e_str_imm(0, ARM_SP, 0);       /* dst */
    e_str_imm(1, ARM_SP, 4);       /* src */
    e_str_imm(2, ARM_SP, 8);       /* cap */
    e_bl(L_slen);
    e_str_imm(0, ARM_SP, 12);      /* dlen */
    e_ldr_imm(0, ARM_SP, 4);
    e_bl(L_slen);                  /* r0 = slen */
    e_mov_w(4, 0);                 /* slen */
    e_ldr_imm(5, ARM_SP, 12);      /* dlen */
    e_add_reg(6, 4, 5);            /* total */
    e_ldr_imm(0, ARM_SP, 0);
    e_li(1, mem_size);
    e_cmp(0, 1);
    e_bcond(2, ret);               /* dst >= mem_size */
    e_add_imm(2, 5, 1);            /* dlen+1 */
    e_ldr_imm(3, ARM_SP, 8);
    e_cmp(2, 3);
    e_bcond(2, ret);               /* dlen+1 >= cap */
    e_sub_imm(2, 3, 1);
    e_sub_reg(2, 2, 5);            /* room */
    e_mov_w(7, 2);
    e_cmp(7, 4);
    e_bcond(3, nok);               /* room < slen */
    e_mov_w(7, 4);                 /* n = slen */
    bind_label(nok);
    e_la(3, data_arena);
    e_ldr_imm(0, ARM_SP, 0);
    e_add_reg(3, 3, 0);
    e_add_reg(8, 3, 5);            /* dstptr = arena + dst + dlen */
    e_ldr_imm(0, ARM_SP, 4);
    e_li(1, mem_size);
    e_cmp(0, 1);
    e_bcond(3, srcok);             /* src valid */
    e_la(9, rodata_empty);
    e_b(sd);
    bind_label(srcok);
    e_la(9, data_arena);
    e_add_reg(9, 9, 0);
    bind_label(sd);
    e_la(10, data_arena);
    e_li(1, mem_size);
    e_add_reg(10, 10, 1);          /* limit */
    bind_label(term);
    e_cmp_zero(7);
    e_bcond(0, nok2);
    e_cmp(8, 10);
    e_bcond(2, nok2);
    e_ldrb_imm(0, 9, 0);
    e_strb_imm(0, 8, 0);
    e_add_imm(9, 9, 1);
    e_add_imm(8, 8, 1);
    e_sub_imm(7, 7, 1);
    e_b(term);
    bind_label(nok2);
    e_cmp(8, 10);
    e_bcond(2, ret);
    e_li(0, 0);
    e_strb_imm(0, 8, 0);
    bind_label(ret);
    e_mov_w(0, 6);
    e_add_imm(ARM_SP, ARM_SP, 16);
    e_pop();

    /* ---- atoi(offset) ------------------------------------------------ */
    }
    if (needs.atoi) {
    bind_label(L_atoi);
    e_push();
    skip = new_label();
    adv = new_label();
    sign = new_label();
    plus = new_label();
    digits = new_label();
    fin = new_label();
    ret = new_label();
    ret0 = new_label();
    e_la(4, data_arena);
    e_li(5, mem_size);
    e_cmp(0, 5);
    e_bcond(2, ret0);
    e_add_reg(4, 4, 0);
    e_sub_reg(5, 5, 0);
    e_li(6, 0);                    /* i   */
    e_li(7, 0);                    /* neg */
    e_li(8, 0);                    /* acc */
    bind_label(skip);
    e_cmp(6, 5);
    e_bcond(2, ret0);
    e_ldrb_reg(9, 4, 6);
    e_li(0, 32);
    e_cmp(9, 0);
    e_bcond(0, adv);
    e_li(0, 9);
    e_cmp(9, 0);
    e_bcond(0, adv);
    e_b(sign);
    bind_label(adv);
    e_add_imm(6, 6, 1);
    e_b(skip);
    bind_label(sign);
    e_li(0, '-');
    e_cmp(9, 0);
    e_bcond(1, plus);
    e_li(7, 1);
    e_add_imm(6, 6, 1);
    e_b(digits);
    bind_label(plus);
    e_li(0, '+');
    e_cmp(9, 0);
    e_bcond(1, digits);
    e_add_imm(6, 6, 1);
    bind_label(digits);
    e_cmp(6, 5);
    e_bcond(2, fin);
    e_ldrb_reg(9, 4, 6);
    e_li(0, '0');
    e_cmp(9, 0);
    e_bcond(3 /* CC: < '0' */, fin);
    e_li(0, '9');
    e_cmp(9, 0);
    e_bcond(8 /* HI: > '9' */, fin);
    e_sub_imm(9, 9, '0');
    e_li(0, 10);
    e_mul(8, 8, 0);
    e_add_reg(8, 8, 9);
    e_add_imm(6, 6, 1);
    e_b(digits);
    bind_label(fin);
    e_mov_w(0, 8);
    e_cmp_zero(7);
    e_bcond(0, ret);
    e_li(1, 0);
    e_sub_reg(0, 1, 0);
    bind_label(ret);
    e_pop();
    bind_label(ret0);
    e_li(0, 0);
    e_pop();

    /* ---- print arena string at offset -------------------------------- */
    }
    if (needs.print_str) {
    bind_label(L_par);
    e_push();
    ret = new_label();
    loop = new_label();
    done = new_label();
    e_la(4, data_arena);
    e_li(5, mem_size);
    e_cmp(0, 5);
    e_bcond(2, ret);
    e_add_reg(4, 4, 0);
    e_sub_reg(5, 5, 0);
    e_li(6, 0);
    bind_label(loop);
    e_cmp(6, 5);
    e_bcond(2, done);
    e_ldrb_reg(7, 4, 6);
    e_cmp_zero(7);
    e_bcond(0, done);
    e_add_imm(6, 6, 1);
    e_b(loop);
    bind_label(done);
    e_mov_w(2, 4);
    e_mov_w(3, 6);
    e_li(1, 1);
    e_li(0, 1);
    e_svc0();
    bind_label(ret);
    e_pop();
    }
}


static void emit_native(int op, int id, int a0, int a1, int a2, int dst)
{
    int d = dst;
    switch (id) {
    case NAT_GPIO_COUNT: /* gpio_count */
        e_li(0, 26); e_li(1, 0); e_li(2, 0); e_li(3, 0); e_svc0();
        if (d >= 0) st_vreg(d, 0);
        break;
    case NAT_GPIO_MODE: /* gpio_mode */
        ld_vreg(1, a0); ld_vreg(2, a1);
        e_li(0, 26); e_svc0();
        break;
    case NAT_GPIO_WRITE: /* gpio_write */
        ld_vreg(1, a0); ld_vreg(2, a1);
        e_li(0, 26); e_svc0();
        break;
    case NAT_GPIO_READ: /* gpio_read */
        ld_vreg(1, a0); e_li(2, 0);
        e_li(0, 26); e_svc0();
        if (d >= 0) st_vreg(d, 0);
        break;
    case NAT_ADC_COUNT: /* adc_count */
        e_li(0, 27); e_li(1, 0); e_li(2, 0); e_svc0();
        if (d >= 0) st_vreg(d, 0);
        break;
    case NAT_ADC_READ: /* adc_read */
        ld_vreg(1, a0);
        e_li(0, 27); e_svc0();
        if (d >= 0) st_vreg(d, 0);
        break;
    case NAT_PWM_COUNT: /* pwm_count */
        e_li(0, 40); e_li(1, 0); e_li(2, 0); e_svc0();
        if (d >= 0) st_vreg(d, 0);
        break;
    case NAT_PWM_SET: /* pwm_set: {pin, freq, duty} through data_pwmreq */
        e_la(0, data_pwmreq);
        ld_vreg(1, a0); e_str_imm(1, 0, 0);
        ld_vreg(2, a1); e_str_imm(2, 0, 4);
        ld_vreg(3, a2); e_str_imm(3, 0, 8);
        e_li(1, 1);
        e_li(0, 40);
        e_svc0();
        break;
    case NAT_PWM_OFF: /* pwm_off */
        ld_vreg(2, a0); e_li(1, 2); e_li(3, 0);
        e_li(0, 40); e_svc0();
        break;
    case NAT_SLEEP: /* sleep(ms) */
        ld_vreg(1, a0);
        e_li(0, 8); e_svc0();
        break;
    case NAT_UPTIME: /* uptime */
        e_li(0, 9); e_svc0();
        if (d >= 0) st_vreg(d, 0);
        break;
    case NAT_RUN: /* run(path) -> spawn + wait, return exit code */
        {
            int skip = new_label();
            ld_vreg(1, a0);
            e_la(0, data_arena);
            e_add_reg(1, 0, 1);
            e_li(2, 0);
            e_li(3, 0);
            e_li(0, 3);                /* SYS_EXEC */
            e_svc0();
            e_cmp_zero(0);
            e_bcond(11, skip);         /* pid < 0 */
            e_mov_w(1, 0);
            e_li(0, 12);               /* SYS_WAIT */
            e_svc0();
            bind_label(skip);
            if (d >= 0) st_vreg(d, 0);
        }
        break;
    default:
        die("bad native id");
    }
    (void)op;
}

static void emit_float_helpers(void)
{
    int loop, done, sub, nosub, clamp, posmax, nz, ret;
    int pos, dig, trim, emit, nowrap, d0, d4, dok, nocarry, nosign;
    int fixbody;

    if (needs.fmul) {
    bind_label(L_fmul);
    e_push();
    e_smull(2, 3, 0, 1);
    e_lsr_imm(2, 2, 16);
    e_lsl_imm(3, 3, 16);
    e_orr(0, 2, 3);
    e_pop();

    }
    if (needs.fdiv) {
    bind_label(L_fdiv);
    e_push();
    nz = new_label();
    clamp = new_label();
    posmax = new_label();
    loop = new_label();
    done = new_label();
    sub = new_label();
    nosub = new_label();
    ret = new_label();
    e_cmp_zero(1);
    e_bcond(1, nz);
    e_cmp_zero(0);
    e_bcond(11, clamp);
    e_li(0, 0x7FFFFFFF);
    e_b(ret);
    bind_label(nz);
    e_eor(4, 0, 1);
    e_asr_imm(4, 4, 31);
    e_asr_imm(5, 0, 31);
    e_eor(2, 0, 5);
    e_sub_reg(5, 2, 5);
    e_asr_imm(6, 1, 31);
    e_eor(2, 1, 6);
    e_sub_reg(6, 2, 6);
    e_udiv(7, 5, 6);
    e_mls(8, 7, 6, 5);
    e_li(2, 32767);
    e_cmp(7, 2);
    e_bcond(8, clamp);
    e_li(9, 0);
    e_li(10, 0);
    bind_label(loop);
    e_li(2, 16);
    e_cmp(10, 2);
    e_bcond(2, done);
    e_lsr_imm(11, 8, 31);
    e_lsl_imm(8, 8, 1);
    e_cmp_zero(11);
    e_bcond(1, sub);
    e_cmp(8, 6);
    e_bcond(3, nosub);
    bind_label(sub);
    e_sub_reg(8, 8, 6);
    e_li(2, 15);
    e_sub_reg(2, 2, 10);
    e_li(3, 1);
    e_lsl_reg(3, 3, 2);
    e_orr(9, 9, 3);
    bind_label(nosub);
    e_add_imm(10, 10, 1);
    e_b(loop);
    bind_label(done);
    e_lsl_imm(7, 7, 16);
    e_orr(0, 7, 9);
    e_eor(0, 0, 4);
    e_sub_reg(0, 0, 4);
    e_b(ret);
    bind_label(clamp);
    e_cmp_zero(4);
    e_bcond(0, posmax);
    e_li(0, 0x80000000u);
    e_b(ret);
    bind_label(posmax);
    e_li(0, 0x7FFFFFFF);
    bind_label(ret);
    e_pop();

    /* print Q16.16 with 4 decimals; L_fix adds a newline, L_fixn0 does not */
    }
    if (needs.fix || needs.fixn0) {
    bind_label(L_fix);
    e_li(1, 1);
    e_b(fixbody = new_label());
    bind_label(L_fixn0);
    e_li(1, 0);
    bind_label(fixbody);
    e_push();
    e_sub_imm(ARM_SP, ARM_SP, 32);
    pos = new_label();
    dig = new_label();
    nowrap = new_label();
    trim = new_label();
    emit = new_label();
    e_str_imm(ARM_LR, ARM_SP, 24);
    e_str_imm(1, ARM_SP, 28);
    e_str_imm(0, ARM_SP, 0);
    e_ldr_imm(0, ARM_SP, 0);
    e_cmp_zero(0);
    e_bcond(10, pos);
    e_li(2, '-');
    e_strb_imm(2, ARM_SP, 16);
    e_li(3, 1);
    e_add_imm(2, ARM_SP, 16);
    e_li(1, 1);
    e_li(0, 1);
    e_svc0();
    e_ldr_imm(0, ARM_SP, 0);
    e_li(1, 0);
    e_sub_reg(0, 1, 0);
    e_str_imm(0, ARM_SP, 0);
    bind_label(pos);
    e_ldr_imm(0, ARM_SP, 0);
    e_lsr_imm(0, 0, 16);
    e_bl(L_pin);
    e_li(2, '.');
    e_strb_imm(2, ARM_SP, 16);
    e_add_imm(2, ARM_SP, 16);
    e_li(3, 1);
    e_li(1, 1);
    e_li(0, 1);
    e_svc0();
    e_ldr_imm(0, ARM_SP, 0);
    e_lsl_imm(0, 0, 16);
    e_lsr_imm(0, 0, 16);
    e_li(1, 10000);
    e_mul(0, 0, 1);
    e_li(1, 32768);
    e_add_reg(0, 0, 1);
    e_lsr_imm(0, 0, 16);
    e_str_imm(0, ARM_SP, 8);
    e_ldr_imm(0, ARM_SP, 8);
    e_li(1, 10);
    e_li(4, 3);
    bind_label(dig);
    e_udiv(2, 0, 1);
    e_mls(3, 2, 1, 0);
    e_add_imm(3, 3, '0');
    e_add_imm(5, ARM_SP, 12);
    e_add_reg(5, 5, 4);
    e_strb_imm(3, 5, 0);
    e_mov_w(0, 2);
    e_subs_imm(4, 4, 1);
    e_bcond(10, dig);
    e_li(4, 4);
    bind_label(trim);
    e_li(5, 1);
    e_cmp(4, 5);
    e_bcond(13 /* LE */, emit);
    e_add_imm(6, ARM_SP, 12);
    e_add_reg(6, 6, 4);
    e_sub_imm(6, 6, 1);
    e_ldrb_imm(3, 6, 0);
    e_li(7, '0');
    e_cmp(3, 7);
    e_bcond(1 /* NE */, emit);
    e_sub_imm(4, 4, 1);
    e_b(trim);
    bind_label(emit);
    e_add_imm(2, ARM_SP, 12);
    e_mov_w(3, 4);
    e_li(1, 1);
    e_li(0, 1);
    e_svc0();
    e_ldr_imm(2, ARM_SP, 28);
    e_cmp_zero(2);
    e_bcond(0, nowrap);
    e_li(2, '\n');
    e_strb_imm(2, ARM_SP, 16);
    e_add_imm(2, ARM_SP, 16);
    e_li(3, 1);
    e_li(1, 1);
    e_li(0, 1);
    e_svc0();
    bind_label(nowrap);
    e_ldr_imm(ARM_LR, ARM_SP, 24);
    e_add_imm(ARM_SP, ARM_SP, 32);
    e_pop();

    /* printf("%.Nf") */
    }
    if (needs.fixn) {
    bind_label(L_fixn);
    e_push();
    e_sub_imm(ARM_SP, ARM_SP, 48);
    d0 = new_label();
    d4 = new_label();
    dok = new_label();
    pos = new_label();
    nocarry = new_label();
    nosign = new_label();
    trim = new_label();
    emit = new_label();
    done = new_label();
    dig = new_label();
    e_str_imm(ARM_LR, ARM_SP, 44);
    e_str_imm(0, ARM_SP, 0);
    e_str_imm(1, ARM_SP, 4);
    e_ldr_imm(4, ARM_SP, 4);
    e_cmp_zero(4);
    e_bcond(11, d0);
    e_li(5, 4);
    e_cmp(4, 5);
    e_bcond(8, d4);
    e_b(dok);
    bind_label(d0);
    e_li(4, 0);
    e_b(dok);
    bind_label(d4);
    e_li(4, 4);
    bind_label(dok);
    e_str_imm(4, ARM_SP, 4);
    e_ldr_imm(0, ARM_SP, 0);
    e_li(5, 0);
    e_cmp_zero(0);
    e_bcond(10, pos);
    e_li(5, 1);
    e_li(1, 0);
    e_sub_reg(0, 1, 0);
    e_str_imm(0, ARM_SP, 0);
    bind_label(pos);
    e_str_imm(5, ARM_SP, 28);
    e_ldr_imm(0, ARM_SP, 0);
    e_lsl_imm(0, 0, 16);
    e_lsr_imm(0, 0, 16);
    e_ldr_imm(4, ARM_SP, 4);
    e_la(1, rodata_p10);
    e_lsl_imm(2, 4, 2);
    e_add_reg(1, 1, 2);
    e_ldr_imm(2, 1, 0);
    e_mul(0, 0, 2);
    e_li(3, 32768);
    e_add_reg(0, 0, 3);
    e_lsr_imm(0, 0, 16);
    e_ldr_imm(3, ARM_SP, 0);
    e_lsr_imm(3, 3, 16);
    e_cmp(0, 2);
    e_bcond(3, nocarry);
    e_sub_reg(0, 0, 2);
    e_add_imm(3, 3, 1);
    bind_label(nocarry);
    e_str_imm(3, ARM_SP, 8);
    e_str_imm(0, ARM_SP, 12);
    e_ldr_imm(5, ARM_SP, 28);
    e_cmp_zero(5);
    e_bcond(0, nosign);
    e_li(2, '-');
    e_strb_imm(2, ARM_SP, 24);
    e_add_imm(2, ARM_SP, 24);
    e_li(3, 1);
    e_li(1, 1);
    e_li(0, 1);
    e_svc0();
    bind_label(nosign);
    e_ldr_imm(0, ARM_SP, 8);
    e_bl(L_pin);
    e_ldr_imm(4, ARM_SP, 4);
    e_cmp_zero(4);
    e_bcond(0, done);
    e_li(2, '.');
    e_strb_imm(2, ARM_SP, 24);
    e_add_imm(2, ARM_SP, 24);
    e_li(3, 1);
    e_li(1, 1);
    e_li(0, 1);
    e_svc0();
    e_ldr_imm(0, ARM_SP, 12);
    e_li(1, 10);
    e_ldr_imm(5, ARM_SP, 4);
    bind_label(dig);
    e_udiv(2, 0, 1);
    e_mls(3, 2, 1, 0);
    e_add_imm(3, 3, '0');
    e_add_imm(6, ARM_SP, 16);
    e_add_reg(6, 6, 5);
    e_sub_imm(6, 6, 1);
    e_strb_imm(3, 6, 0);
    e_mov_w(0, 2);
    e_subs_imm(5, 5, 1);
    e_bcond(1, dig);
    e_li(5, 0);                /* keep exactly N digits: no trimming */
    bind_label(emit);
    e_add_imm(2, ARM_SP, 16);
    e_add_reg(2, 2, 5);
    e_ldr_imm(4, ARM_SP, 4);
    e_sub_reg(3, 4, 5);
    e_li(1, 1);
    e_li(0, 1);
    e_svc0();
    bind_label(done);
    e_ldr_imm(ARM_LR, ARM_SP, 44);
    e_add_imm(ARM_SP, ARM_SP, 48);
    e_pop();
    }
}


static void emit_capture_helper(void)
{
    int loop, done, childfail, fail, ret, f0ok, f1ok;
    bind_label(L_capture);
    loop = new_label();
    done = new_label();
    childfail = new_label();
    fail = new_label();
    ret = new_label();
    f0ok = new_label();
    f1ok = new_label();
    e_push();
    e_sub_imm(ARM_SP, ARM_SP, 32);
    e_str_imm(ARM_LR, ARM_SP, 28);
    e_str_imm(0, ARM_SP, 0);                 /* path */
    e_str_imm(1, ARM_SP, 4);                 /* buf  */
    e_str_imm(2, ARM_SP, 8);                 /* cap  */
    e_add_imm(1, ARM_SP, 16);
    e_li(0, 28); e_svc0();                   /* pipe */
    e_cmp_zero(0);
    e_bcond(11, fail);
    /* When the shell has closed fd 1, pipe() can hand out 0/1/2.  Move both
     * ends above 2 first: dup2(end, 1) would otherwise close the other end. */
    e_ldr_imm(2, ARM_SP, 16);
    e_cmp(2, 3);
    e_bcond(10, f0ok);
    e_mov_w(1, 2); e_li(0, 35); e_svc0();    /* dup */
    e_str_imm(0, ARM_SP, 16);
    e_mov_w(1, 2); e_li(0, 5); e_svc0();     /* close old */
    bind_label(f0ok);
    e_ldr_imm(2, ARM_SP, 20);
    e_cmp(2, 3);
    e_bcond(10, f1ok);
    e_mov_w(1, 2); e_li(0, 35); e_svc0();
    e_str_imm(0, ARM_SP, 20);
    e_mov_w(1, 2); e_li(0, 5); e_svc0();
    bind_label(f1ok);
    e_ldr_imm(1, ARM_SP, 20);
    e_li(2, 1);
    e_li(0, 29); e_svc0();                   /* dup2(write end, 1) */
    e_cmp_zero(0);
    e_bcond(11, fail);
    e_ldr_imm(1, ARM_SP, 20);
    e_li(0, 5); e_svc0();                    /* close(write end) */
    e_ldr_imm(1, ARM_SP, 0);
    e_li(2, 0);
    e_li(3, 0);
    e_li(0, 3); e_svc0();                    /* exec */
    e_str_imm(0, ARM_SP, 12);                /* pid */
    e_li(1, 1); e_li(0, 5); e_svc0();        /* close(1): console by default */
    e_ldr_imm(0, ARM_SP, 12);
    e_cmp_zero(0);
    e_bcond(11, childfail);
    e_li(4, 0);
    bind_label(loop);
    e_ldr_imm(5, ARM_SP, 8);
    e_cmp(4, 5);
    e_bcond(10, done);                       /* n >= cap */
    e_ldr_imm(1, ARM_SP, 16);                /* read end */
    e_ldr_imm(2, ARM_SP, 4);
    e_add_reg(2, 2, 4);
    e_ldr_imm(3, ARM_SP, 8);
    e_sub_reg(3, 3, 4);
    e_li(0, 2); e_svc0();                    /* read */
    e_cmp_zero(0);
    e_bcond(0, done);                        /* EOF */
    e_bcond(11, done);                       /* error: keep what we have */
    e_add_reg(4, 4, 0);
    e_b(loop);
    bind_label(done);
    e_ldr_imm(1, ARM_SP, 16);
    e_li(0, 5); e_svc0();
    e_ldr_imm(1, ARM_SP, 12);
    e_li(0, 12); e_svc0();                   /* wait(pid) */
    e_mov_w(0, 4);
    e_b(ret);
    bind_label(childfail);
    e_ldr_imm(1, ARM_SP, 16);
    e_li(0, 5); e_svc0();
    e_li(0, 0xFFFFFFF2u);                    /* -14: exec failed */
    e_b(ret);
    bind_label(fail);
    e_li(0, 0xFFFFFFFFu);
    bind_label(ret);
    e_ldr_imm(ARM_LR, ARM_SP, 28);
    e_add_imm(ARM_SP, ARM_SP, 32);
    e_pop();
}

static void emit_helpers(void)
{
    if (needs.capture)
        emit_capture_helper();
    if (needs.callr) {
        int i;
        bind_label(L_callr);
        t2_la_data(0, data_callr_target);
        e_ldr_imm(1, 0, 0);
        for (i = 0; i < nfunc; i++) {
            e_sub_imm(1, 1, 1);
            e_cmp_zero(1);
            e_bcond(0 /* EQ */, func_label_for(i));
        }
        e_bl(L_bounds);
    }
    if (needs.bounds) {
    bind_label(L_bounds);
    e_la(2, rodata_msg);
    e_li(3, 7);
    e_li(1, 1);
    e_li(0, 1);                 /* SYS_write(1, "bounds\n", 7) */
    e_svc0();
    e_li(1, 1);                 /* status */
    e_li(0, 0);                 /* SYS_exit */
    e_svc0();
    }

    /* L_pin falls into L_picommon, so nothing may be emitted in between.
     * The capture helper is emitted above, outside this block. */
    if (needs.pint || needs.pin) {
    bind_label(L_pi);
    e_li(1, 1);
    e_b(L_picommon);
    bind_label(L_pin);
    e_li(1, 0);
    bind_label(L_picommon);
    emit_print_helper();
    }
    emit_string_helpers();
    emit_float_helpers();
}

static void emit_rodata(void)
{
    static const uint8_t zero = 0;
    static const uint8_t msg[] = "bounds\n";
    bind_label(rodata_msg);
    e_bytes(msg, 7);
    while (text_len & 3)
        e_bytes(&zero, 1);
    bind_label(rodata_empty);
    e_bytes(&zero, 1);
    bind_label(data_strpool);
    if (strsize > 0)
        e_bytes(strpool, strsize);
    e_bytes(&zero, 1);
    while (text_len & 3)
        e_bytes(&zero, 1);
    bind_label(rodata_p10);
    {
        static const int32_t p10[5] = { 1, 10, 100, 1000, 10000 };
        int i;
        for (i = 0; i < 5; i++)
            e32((uint32_t)p10[i]);
    }
}

static void emit_rir_args_copy(void)
{
    int loop = new_label(), done = new_label(), capped = new_label();
    int copy = new_label(), copy_done = new_label();

    /* Entry: r2 = argc, r3 = argv from the initial stack. */
    e_mov_w(10, 3);                   /* argv pointer */
    e_mov_w(5, 2);                    /* count = argc */
    e_li(0, RCC_ARG_MAX);
    e_cmp(5, 0);
    e_bcond(13 /* LE */, capped);
    e_mov_w(5, 0);
    bind_label(capped);
    e_li(4, 0);                       /* i */
    e_la(0, data_arena);
    e_mov_w(6, 0);                    /* arena base */
    e_li(7, arg_table_off);
    e_add_reg(7, 6, 7);               /* table at arena + arg_table_off */
    e_li(8, arg_table_off + RCC_ARG_MAX * 4); /* next string offset */
    e_li(9, arg_area_end);            /* arena cap end */
    bind_label(loop);
    e_cmp(4, 5);
    e_bcond(10 /* GE */, done);
    e_lsl_imm(11, 4, 2);
    e_add_reg(11, 10, 11);
    e_ldr_imm(11, 11, 0);             /* src = argv[i] */
    e_cmp(8, 9);
    e_bcond(10 /* GE */, done);
    e_lsl_imm(0, 4, 2);
    e_add_reg(0, 7, 0);
    e_str_imm(8, 0, 0);               /* table[i] = offset */
    e_add_reg(1, 6, 8);               /* dst ptr */
    bind_label(copy);
    e_ldrb_imm(2, 11, 0);
    e_cmp(8, 9);
    e_bcond(10 /* GE */, copy_done);
    e_strb_imm(2, 1, 0);
    e_add_imm(11, 11, 1);
    e_add_imm(1, 1, 1);
    e_add_imm(8, 8, 1);
    e_cmp_zero(2);
    e_bcond(1 /* NE */, copy);
    bind_label(copy_done);
    e_add_imm(4, 4, 1);
    e_b(loop);
    bind_label(done);
}

void rcc_arch_emit_body(void)
{
    int i, halt;
    text_len = 0;
    halt = new_label();
    /* TinyOS exec enters with [argc][argv..][NULL] on the stack. */
    e_ldr_imm(2, ARM_SP, 0);
    e_add_imm(3, ARM_SP, 4);
    e_la(0, data_rir_argc);
    e_str_imm(2, 0, 0);
    if (needs.argv)
        emit_rir_args_copy();
    e_la(11, data_g);
    if (v2_mode) {
        t2_la_data(0, data_v2_sp);
        e_li(1, v2_stack_base);
        e_str_imm(1, 0, 0);
        t2_la_data(0, data_v2_fb);
        e_str_imm(1, 0, 0);
    }
    e_bl(func_label_for(main_fid));
    e_movs_imm8(0, 0);
    e_svc0();
    bind_label(halt);
    e_b_self();
    for (i = 0; i < nfunc; i++)
        emit_function(func_order[i]);
    emit_helpers();
    emit_rodata();
}

void rcc_arch_init_labels(void)
{
    L_bounds = new_label();
    L_pi = new_label();
    L_pin = new_label();
    L_picommon = new_label();
    L_slen = new_label();
    L_scmp = new_label();
    L_scpy = new_label();
    L_scat = new_label();
    L_atoi = new_label();
    L_par = new_label();
    L_callr = new_label();
    rodata_empty = new_label();
    L_capture = new_label();
    L_fmul = new_label();
    L_fdiv = new_label();
    L_fix = new_label();
    L_fixn0 = new_label();
    L_fixn = new_label();
    rodata_p10 = new_label();
    rodata_msg = new_label();
}

int rcc_arch_data_align(void) { return 32; }  /* MPU region size */
int rcc_arch_machine(void) { return 40; }          /* EM_ARM */
uint32_t rcc_arch_flags(void) { return 0x05000000u; } /* EABI v5 */
int rcc_arch_labels(void) { return label_next; }

#else
typedef int rcc_thumb2_backend_not_selected;
int rcc_arch_labels(void) { return 0; }
#endif
