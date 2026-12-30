/* RV32 backend.  Included by rcc.c when building for RV32. */
#if defined(__riscv) || defined(RCC_ARCH_RV32)
/* ---- register mapping and instruction encoders ---------------------- */

enum {
    X_ZERO = 0, X_RA = 1, X_SP = 2, X_GP = 3, X_TP = 4,
    X_T0 = 5, X_T1 = 6, X_T2 = 7,
    X_S0 = 8, X_S1 = 9,
    X_A0 = 10, X_A1, X_A2, X_A3, X_A4, X_A5, X_A6, X_A7,
    X_S2 = 18, X_S3, X_S4, X_S5, X_S6, X_S7, X_S8, X_S9, X_S10, X_S11,
    X_T3 = 28, X_T4, X_T5, X_T6
};

static int rreg(int n)
{
    if (n >= 0 && n <= 1)
        return X_S0 + n;
    if (n >= 2 && n <= 11)
        return X_S2 + (n - 2);
    if (n == 12)
        return X_GP;
    if (n >= 13 && n <= 15)
        return X_T0 + (n - 13);
    die("bad RIR register");
    return 0;
}

static uint32_t enc_r(uint32_t f7, int rd, int rs1, int rs2, uint32_t f3)
{
    return (f7 << 25) | ((uint32_t)rs2 << 20) | ((uint32_t)rs1 << 15) |
           (f3 << 12) | ((uint32_t)rd << 7) | 0x33;
}

static uint32_t enc_i(int32_t imm, int rd, int rs1, uint32_t f3, uint32_t op)
{
    return (((uint32_t)imm & 0xfff) << 20) | ((uint32_t)rs1 << 15) |
           (f3 << 12) | ((uint32_t)rd << 7) | op;
}

static uint32_t enc_s(int32_t imm, int rs2, int rs1, uint32_t f3)
{
    uint32_t u = (uint32_t)imm;
    return ((u >> 5 & 0x7f) << 25) | ((uint32_t)rs2 << 20) |
           ((uint32_t)rs1 << 15) | (f3 << 12) | ((u & 0x1f) << 7) | 0x23;
}

static uint32_t enc_b(int32_t off, int rs1, int rs2, uint32_t f3)
{
    uint32_t u = (uint32_t)off;
    return ((u >> 12 & 1) << 31) | ((u >> 5 & 0x3f) << 25) |
           ((uint32_t)rs2 << 20) | ((uint32_t)rs1 << 15) | (f3 << 12) |
           ((u >> 1 & 0xf) << 8) | ((u >> 11 & 1) << 7) | 0x63;
}

static uint32_t enc_j(int32_t off, int rd)
{
    uint32_t u = (uint32_t)off;
    return ((u >> 20 & 1) << 31) | ((u >> 1 & 0x3ff) << 21) |
           ((u >> 11 & 1) << 20) | ((u >> 12 & 0xff) << 12) |
           ((uint32_t)rd << 7) | 0x6f;
}

static void e_add(int rd, int rs1, int rs2) { e32(enc_r(0, rd, rs1, rs2, 0)); }
static void e_sub(int rd, int rs1, int rs2) { e32(enc_r(0x20, rd, rs1, rs2, 0)); }
static void e_mul(int rd, int rs1, int rs2) { e32(enc_r(1, rd, rs1, rs2, 0)); }
static void e_mulhu(int rd, int rs1, int rs2) { e32(enc_r(1, rd, rs1, rs2, 3)); }
static void e_div(int rd, int rs1, int rs2) { e32(enc_r(1, rd, rs1, rs2, 4)); }
static void e_divu(int rd, int rs1, int rs2) { e32(enc_r(1, rd, rs1, rs2, 5)); }
static void e_rem(int rd, int rs1, int rs2) { e32(enc_r(1, rd, rs1, rs2, 6)); }
static void e_remu(int rd, int rs1, int rs2) { e32(enc_r(1, rd, rs1, rs2, 7)); }
static void e_slt(int rd, int rs1, int rs2) { e32(enc_r(0, rd, rs1, rs2, 2)); }
static void e_sltu(int rd, int rs1, int rs2) { e32(enc_r(0, rd, rs1, rs2, 3)); }
static void e_sltiu(int rd, int rs1, int32_t imm) { e32(enc_i(imm, rd, rs1, 3, 0x13)); }
static void e_sll(int rd, int rs1, int rs2) { e32(enc_r(0, rd, rs1, rs2, 1)); }
static void e_srl(int rd, int rs1, int rs2) { e32(enc_r(0, rd, rs1, rs2, 5)); }
static void e_sra(int rd, int rs1, int rs2) { e32(enc_r(0x20, rd, rs1, rs2, 5)); }
static void e_xor(int rd, int rs1, int rs2) { e32(enc_r(0, rd, rs1, rs2, 4)); }
static void e_or(int rd, int rs1, int rs2) { e32(enc_r(0, rd, rs1, rs2, 6)); }
static void e_and(int rd, int rs1, int rs2) { e32(enc_r(0, rd, rs1, rs2, 7)); }
static void e_addi(int rd, int rs1, int32_t imm) { e32(enc_i(imm, rd, rs1, 0, 0x13)); }
static void e_andi(int rd, int rs1, int32_t imm) { e32(enc_i(imm, rd, rs1, 7, 0x13)); }
static void e_xori(int rd, int rs1, int32_t imm) { e32(enc_i(imm, rd, rs1, 4, 0x13)); }
static void e_slli(int rd, int rs1, int sh) { e32(enc_i(sh & 31, rd, rs1, 1, 0x13)); }
static void e_srli(int rd, int rs1, int sh) { e32(enc_i(sh & 31, rd, rs1, 5, 0x13)); }
static void e_srai(int rd, int rs1, int sh) { e32(enc_i((sh & 31) | 0x400, rd, rs1, 5, 0x13)); }
static void e_lb(int rd, int32_t off, int rs1) { e32(enc_i(off, rd, rs1, 0, 0x03)); }
static void e_lh(int rd, int32_t off, int rs1) { e32(enc_i(off, rd, rs1, 1, 0x03)); }
static void e_lhu(int rd, int32_t off, int rs1) { e32(enc_i(off, rd, rs1, 5, 0x03)); }
static void e_lw(int rd, int32_t off, int rs1) { e32(enc_i(off, rd, rs1, 2, 0x03)); }
static void e_lbu(int rd, int32_t off, int rs1) { e32(enc_i(off, rd, rs1, 4, 0x03)); }
static void e_sw(int rs2, int32_t off, int rs1) { e32(enc_s(off, rs2, rs1, 2)); }
static void e_sh(int rs2, int32_t off, int rs1) { e32(enc_s(off, rs2, rs1, 1)); }
static void e_sb(int rs2, int32_t off, int rs1) { e32(enc_s(off, rs2, rs1, 0)); }
static void e_ecall(void) { e32(0x00000073); }
static void e_nop(void) { e_addi(X_ZERO, X_ZERO, 0); }
static void e_mv(int rd, int rs) { e_addi(rd, rs, 0); }
static void e_bne(int rs1, int rs2, int32_t off) { e32(enc_b(off, rs1, rs2, 1)); }
static void e_beq(int rs1, int rs2, int32_t off) { e32(enc_b(off, rs1, rs2, 0)); }
static void e_blt(int rs1, int rs2, int32_t off) { e32(enc_b(off, rs1, rs2, 4)); }
static void e_bge(int rs1, int rs2, int32_t off) { e32(enc_b(off, rs1, rs2, 5)); }
static void e_bltu(int rs1, int rs2, int32_t off) { e32(enc_b(off, rs1, rs2, 6)); }
static void e_bgeu(int rs1, int rs2, int32_t off) { e32(enc_b(off, rs1, rs2, 7)); }

static void e_li(int rd, int32_t v)
{
    if (v >= -2048 && v <= 2047) {
        e_addi(rd, X_ZERO, v);
        return;
    }
    {
        int32_t hi = (v + 0x800) >> 12;
        int32_t lo = v - (hi << 12);
        e32(((uint32_t)hi & 0xfffff) << 12 | ((uint32_t)rd << 7) | 0x37);
        if (lo)
            e_addi(rd, rd, lo);
    }
}

static int pc_label_for(int pc)
{
    int l;
    if (pc < 0 || pc >= PC_MAX)
        die("pc out of range");
    if (pc_label[pc] != PC_LABEL_NONE) {
        int lbl = PC_LABEL_GET(pc);
        if ((emit_pass == 2 || rcc_repass) && !LABEL_BIT(label_seen, lbl)) {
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

static void e_la(int rd, int label)
{
    if (emit_pass == 1) {
        text_len += 8;
        return;
    }
    {
        int32_t d = label_off_get(label) - text_len;
        int32_t hi = (d + 0x800) >> 12;
        int32_t lo = d - (hi << 12);
        e32(((uint32_t)hi & 0xfffff) << 12 | ((uint32_t)rd << 7) | 0x17);
        e_addi(rd, rd, lo);
    }
}

/* Addresses in the RW data segment live at fixed offsets from data_g, which
 * is permanently held in tp.  Use one addi when the offset fits the 12-bit
 * immediate instead of materialising the address with auipc+addi. */
static void e_la_data(int rd, int label)
{
    int g_bytes, argbuf_off, rel = 0;

    if (label == data_arena) {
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
        e_la(rd, label);
        return;
    }
    if (rel >= -2048 && rel <= 2047)
        e_addi(rd, X_TP, rel);
    else
        e_la(rd, label);
}

static void e_call(int label)
{
    if (emit_pass == 1) {
        text_len += 4;
        return;
    }
    LABEL_SET(label_used, label);
    /* TEXT_MAX is 128 KiB on the board and <=1 MiB on the host, so the
     * ±1 MiB JAL range covers the whole image; no auipc/jalr pair is
     * needed for an internal call. */
    e32(enc_j(label_off_get(label) - text_len, X_RA));
}

static void e_j(int label)
{
    if (emit_pass == 1) {
        text_len += 4;
        return;
    }
    LABEL_SET(label_used, label);
    e32(enc_j(label_off_get(label) - text_len, X_ZERO));
}

static void e_branch_to(int f3, int rs1, int rs2, int label)
{
    if (emit_pass == 1) {
        text_len += 4;
        return;
    }
    LABEL_SET(label_used, label);
    e32(enc_b(label_off_get(label) - text_len, rs1, rs2, (uint32_t)f3));
}

/* Branch when the condition is true, using an inverted near branch over a
 * JAL, so only the ±1 MiB JAL range matters. */
static void cond_jump(int inv_f3, int rs1, int rs2, int target)
{
    int skip = new_label();
    if (PC_LABEL_IS_SHORT(emit_pc)) {
        e_branch_to(inv_f3 ^ 1, rs1, rs2, target);
        return;
    }
    e_branch_to(inv_f3, rs1, rs2, skip);
    e_j(target);
    bind_label(skip);
}

static void cond_jump_zero(int rs, int target)
{
    int skip = new_label();
    if (PC_LABEL_IS_SHORT(emit_pc)) {
        e_branch_to(0, rs, X_ZERO, target);
        return;
    }
    e_branch_to(1, rs, X_ZERO, skip);     /* bne rs, zero, skip */
    e_j(target);
    bind_label(skip);
}

/* ---- emission -------------------------------------------------------- */

static int L_bounds, L_pi, L_pin, L_picommon, L_par, L_capture;
static int L_scmp, L_slen, L_scpy, L_scat, L_atoi, L_callr;
static int L_fmul, L_fdiv, L_fix, L_fixn0, L_fixn;
static int rodata_msg, rodata_p10, rodata_empty;
static int data_bss_size;

static int func_label_for(int fid)
{
    int l;
    if (func_label[fid] >= 0) {
        if ((emit_pass == 2 || rcc_repass) &&
            !LABEL_BIT(label_seen, func_label[fid])) {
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

static label_ref_t func_epi[FUNC_MAX];

/* RV32 frame size and packed callee-save layout.  Without spill slots the
 * frame only needs the link register and the registers actually saved, packed
 * from offset 0.  Spill slots still start at the fixed LOCAL_BASE 56. */
static int rv32_frame_for(int fid, uint16_t save, int calls)
{
    int i, n = calls ? 1 : 0;

    if (func_has_spills(fid))
        return frame_for(fid);
    for (i = 0; i <= 12; i++)
        if (save & (uint16_t)(1u << i))
            n++;
    if (!n)
        return 0;
    return (n * 4 + 15) & ~15;
}

/* Detect the common C guard `if (arg0 <op> imm) return arg0;` at the entry
 * of a register-argument function.  The fast path can return a0 before the
 * prologue saves any callee-saved registers or allocates a frame. */
static int rv32_fast_entry(int fid)
{
    int pc0, pc, op, b;

    if (fid == main_fid || !rcc_reg_args || max_argc[fid] < 1 ||
        max_argc[fid] > 8)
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
    (void)b;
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

static void emit_prologue(int fid, int frame, int argc, uint16_t save,
                          int calls)
{
    int i, off = 0;
    if (frame)
        e_addi(X_SP, X_SP, -frame);
    if (calls) {
        e_sw(X_RA, 0, X_SP);
        off = 4;
    }
    for (i = 0; i <= 12; i++)
        if (save & (uint16_t)(1u << i)) {
            e_sw(rreg(i), off, X_SP);
            off += 4;
        }
    if (fid == main_fid && rcc_main_argc) {
        e_la_data(X_T3, data_rir_argc);
        e_lw(rreg(0), 0, X_T3);
    }
    if (argc > 0) {
        int n = argc > 13 ? 13 : argc;
        if (rcc_reg_args && n <= 8) {
            for (i = 0; i < n; i++)
                e_mv(rreg(i), X_A0 + i);
        } else {
            e_la_data(X_T3, data_argbuf);
            for (i = 0; i < n; i++)
                e_lw(rreg(i), 4 * i, X_T3);
        }
    }
}

static void emit_epilogue_body(int frame, uint16_t save, int calls)
{
    int i, off = 0;
    if (calls) {
        e_lw(X_RA, 0, X_SP);
        off = 4;
    }
    for (i = 0; i <= 12; i++)
        if (save & (uint16_t)(1u << i)) {
            e_lw(rreg(i), off, X_SP);
            off += 4;
        }
    if (frame)
        e_addi(X_SP, X_SP, frame);
    e32(enc_i(0, X_ZERO, X_RA, 0, 0x67));      /* ret */
}

static int rv32_epi_frame, rv32_epi_calls, rv32_inline_epi;
static uint16_t rv32_epi_save;

static void emit_epilogue(int fid, int frame, uint16_t save, int calls)
{
    bind_label(func_epi[fid]);
    emit_epilogue_body(frame, save, calls);
}

static void emit_native(int op, int id, int a0, int a1, int a2, int dst)
{
    int d = (op == R_NATIVER) ? dst : -1;
    int r0 = a0 < 0 ? X_ZERO : rreg(a0);
    int r1 = a1 < 0 ? X_ZERO : rreg(a1);
    int r2 = a2 < 0 ? X_ZERO : rreg(a2);
    switch (id) {
    case NAT_GPIO_COUNT: /* gpio_count */
        e_li(X_A0, 0); e_li(X_A1, 0); e_li(X_A2, 0); e_li(X_A7, 26); e_ecall();
        if (d >= 0) e_mv(rreg(d), X_A0);
        break;
    case NAT_GPIO_MODE: /* gpio_mode */
        e_li(X_A0, 1); e_mv(X_A1, r0); e_mv(X_A2, r1); e_li(X_A7, 26); e_ecall();
        break;
    case NAT_GPIO_WRITE: /* gpio_write */
        e_li(X_A0, 2); e_mv(X_A1, r0); e_mv(X_A2, r1); e_li(X_A7, 26); e_ecall();
        break;
    case NAT_GPIO_READ: /* gpio_read */
        e_li(X_A0, 3); e_mv(X_A1, r0); e_li(X_A2, 0); e_li(X_A7, 26); e_ecall();
        if (d >= 0) e_mv(rreg(d), X_A0);
        break;
    case NAT_ADC_COUNT: /* adc_count */
        e_li(X_A0, 0); e_li(X_A1, 0); e_li(X_A7, 27); e_ecall();
        if (d >= 0) e_mv(rreg(d), X_A0);
        break;
    case NAT_ADC_READ: /* adc_read */
        e_li(X_A0, 1); e_mv(X_A1, r0); e_li(X_A7, 27); e_ecall();
        if (d >= 0) e_mv(rreg(d), X_A0);
        break;
    case NAT_PWM_COUNT: /* pwm_count */
        e_li(X_A0, 0); e_li(X_A1, 0); e_li(X_A7, 40); e_ecall();
        if (d >= 0) e_mv(rreg(d), X_A0);
        break;
    case NAT_PWM_SET: /* pwm_set */
        e_la_data(X_T3, data_pwmreq);
        e_sw(r0, 0, X_T3);
        e_sw(r1, 4, X_T3);
        e_sw(r2, 8, X_T3);
        e_li(X_A0, 1); e_la_data(X_A1, data_pwmreq); e_li(X_A2, 0); e_li(X_A7, 40); e_ecall();
        break;
    case NAT_PWM_OFF: /* pwm_off */
        e_li(X_A0, 2); e_mv(X_A1, r0); e_li(X_A2, 0); e_li(X_A7, 40); e_ecall();
        break;
    case NAT_SLEEP: /* sleep */
        e_mv(X_A0, r0); e_li(X_A7, 8); e_ecall();
        break;
    case NAT_UPTIME: /* uptime */
        e_li(X_A7, 9); e_ecall();
        if (d >= 0) e_mv(rreg(d), X_A0);
        break;
    case NAT_RUN: /* run(path) -> spawn + wait, return exit code */
        e_la_data(X_A0, data_arena);
        e_add(X_A0, X_A0, r0);
        e_li(X_A1, 0);
        e_li(X_A2, 0);
        e_li(X_A7, 3);                 /* SYS_EXEC */
        e_ecall();
        {
            int skip = new_label();
            e_branch_to(4, X_A0, X_ZERO, skip);   /* pid < 0 */
            e_li(X_A7, 12);                       /* SYS_WAIT */
            e_ecall();
            bind_label(skip);
        }
        if (d >= 0) e_mv(rreg(d), X_A0);
        break;
    default:
        die("bad native id");
    }
}


/* Native calls that take three arguments plus a result read them from the
 * shared argument buffer (ARG), like normal calls do. */
static void e_arg_val(int rd, int idx)
{
    e_la_data(X_T3, data_argbuf);
    e_lw(rd, idx * 4, X_T3);
}

static void e_arg_ptr(int rd, int idx)
{
    e_la_data(X_T3, data_argbuf);
    e_lw(rd, idx * 4, X_T3);
    e_la_data(X_T4, data_arena);
    e_add(rd, X_T4, rd);
}

static void emit_native_argbuf(int id, int dst)
{
    switch (id) {
    case NAT_OPEN: /* open(path) */
        e_arg_ptr(X_A0, 0);
        e_li(X_A7, 4);
        e_ecall();
        break;
    case NAT_CREATE: /* create(path) */
        e_arg_ptr(X_A0, 0);
        e_li(X_A7, 11);
        e_ecall();
        break;
    case NAT_READ: /* read(fd, buf, len) */
        e_arg_val(X_A0, 0);
        e_arg_ptr(X_A1, 1);
        e_arg_val(X_A2, 2);
        e_li(X_A7, 2);
        e_ecall();
        break;
    case NAT_WRITE: /* write(fd, buf, len) */
        e_arg_val(X_A0, 0);
        e_arg_ptr(X_A1, 1);
        e_arg_val(X_A2, 2);
        e_li(X_A7, 1);
        e_ecall();
        break;
    case NAT_CLOSE: /* close(fd) */
        e_arg_val(X_A0, 0);
        e_li(X_A7, 5);
        e_ecall();
        break;
    case NAT_UNLINK: /* unlink(path) */
        e_arg_ptr(X_A0, 0);
        e_li(X_A7, 31);
        e_ecall();
        break;
    case NAT_CAPTURE: /* capture(path, buf, cap) */
        e_arg_ptr(X_A0, 0);
        e_arg_ptr(X_A1, 1);
        e_arg_val(X_A2, 2);
        e_call(L_capture);
        break;
    case NAT_READDIR: /* readdir(index, buf, len) */
        e_arg_val(X_A0, 0);
        e_arg_ptr(X_A1, 1);
        e_arg_val(X_A2, 2);
        e_li(X_A7, 6);
        e_ecall();
        break;
    case NAT_ISDIR: { /* isdir(path) */
        int no = new_label(), yes = new_label(), done = new_label();
        e_arg_ptr(X_A0, 0);
        e_la_data(X_A1, data_statbuf);
        e_li(X_A7, 18);                 /* SYS_STAT */
        e_ecall();
        e_branch_to(4, X_A0, X_ZERO, no);
        e_la_data(X_T3, data_statbuf);
        e_lbu(X_A0, 4, X_T3);
        e_li(X_T3, 1);
        e_branch_to(0, X_A0, X_T3, yes);
        e_li(X_A0, 0);
        e_j(done);
        bind_label(no);
        e_li(X_A0, -1);
        e_j(done);
        bind_label(yes);
        e_li(X_A0, 1);
        bind_label(done);
        break;
    }
    case NAT_YIELD: /* yield() */
        e_li(X_A7, 13);
        e_ecall();
        e_li(X_A0, 0);
        break;
    case NAT_READY: /* ready(fd): one non-blocking poll */
        e_arg_val(X_T0, 0);
        e_addi(X_SP, X_SP, -8);
        e_sw(X_T0, 0, X_SP);          /* fd */
        e_li(X_T0, 1);
        e_sw(X_T0, 4, X_SP);          /* events=POLLIN, revents=0 */
        e_mv(X_A0, X_SP);
        e_li(X_A1, 1);
        e_li(X_A7, 37);               /* SYS_POLL */
        e_ecall();
        e_lbu(X_A0, 6, X_SP);         /* revents low byte */
        e_addi(X_SP, X_SP, 8);
        break;
    case NAT_ARGC: /* argc() */
        e_la_data(X_A0, data_rir_argc);
        e_lw(X_A0, 0, X_A0);
        break;
    case NAT_ARGV: { /* argv(i): offset in the arena table copied at startup */
        int bad = new_label(), done = new_label();
        e_arg_val(X_T0, 0);
        e_branch_to(4, X_T0, X_ZERO, bad); /* blt idx, 0, bad */
        e_la_data(X_T1, data_rir_argc);
        e_lw(X_T1, 0, X_T1);
        e_branch_to(5, X_T0, X_T1, bad);   /* bge idx, argc, bad */
        e_li(X_T1, RCC_ARG_MAX);
        e_branch_to(5, X_T0, X_T1, bad);   /* bge idx, table max, bad */
        e_la_data(X_T2, data_arena);
        e_li(X_T3, arg_table_off);
        e_add(X_T2, X_T2, X_T3);
        e_slli(X_T4, X_T0, 2);
        e_add(X_T2, X_T2, X_T4);
        e_lw(X_A0, 0, X_T2);
        e_j(done);
        bind_label(bad);
        e_li(X_A0, -1);
        bind_label(done);
        break;
    }
    default:
        die("bad argbuf native");
    }
    if (dst >= 0)
        e_mv(rreg(dst), X_A0);
}

static int pc_has_branch_target(int fid, int pc)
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

/* Find a compile-time non-zero constant divisor: either the immediately
 * preceding R_CONST in this basic block, or a constant hoisted into the
 * preheader of an enclosing canonical loop. */
static int rv32_loop_const_value(int fid, int pc, int reg, int *val_out)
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

static int rv32_const_value(int fid, int pc, int reg, int *val_out)
{
    if (pc > func_start[fid]) {
        int prev = pc - 1;
        if (ir_op(prev) == R_CONST && ir_d(prev) == reg &&
            !pc_has_branch_target(fid, pc)) {
            *val_out = ir_a(prev);
            return 1;
        }
    }
    return rv32_loop_const_value(fid, pc, reg, val_out);
}

/* True when pc lies under a backward branch back-edge, i.e. in a loop
 * body.  Constant-divisor strength reduction expands to several instructions
 * per site, which pays off in hot loops but would bloat straight-line code
 * such as % 97 chains in bigir/hugeir. */
static int rv32_in_loop(int fid, int pc)
{
    int j;
    for (j = pc + 1; j < func_end[fid]; j++) {
        int op = ir_op(j), target = -1;
        if (op == R_JMP) target = ir_a(j);
        else if (op == R_JZ) target = ir_b(j);
        else if (op >= R_JLT && op <= R_JNE_I) target = ir_c(j);
        if (target > func_start[fid] && target <= pc)
            return 1;
    }
    return 0;
}

/* A plain `for (i = 0; i < len; i = i + 1)` loop proves every array access
 * indexed by i is in range.  Recognize the canonical rotated-free IR csc
 * emits after loop-bound hoisting and skip the redundant per-access bounds
 * check for matching LOADA/STOREA instructions. */
static int rv32_index_bounded(int fid, int pc, int idx, int lim)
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

static int rv32_ptr_active, rv32_ptr_idx, rv32_ptr_exit;
static int rv32_ptr_header, rv32_ptr_bound;
static int rv32_magic_reg, rv32_magic_header, rv32_magic_back;
static int rv32_magic_active;
static uint32_t rv32_magic_value;

/* unsigned magic M = ceil(2^(32+s) / d) with s = floor(log2 d), computed
 * with 32-bit shifts/subtracts only so the board rcc pulls no 64-bit
 * libgcc helpers.  d must be a non-power-of-two in [3, 0x7fffffff]. */
static void rv32_udiv_magic(uint32_t d, uint32_t *magic, int *shift)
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

/* True when reg is a canonical zero-based `for` induction variable at pc:
 * initialized to 0 before the loop, incremented by 1 at the back edge, never
 * rewritten in the body, and only entered through its preheader. */
static int rv32_operand_nonnegative(int fid, int pc, int reg)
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

/* Signed DIV/MOD by a compile-time non-zero constant: take abs(n), use an
 * unsigned reciprocal multiply/remainder, then apply the result sign.  When
 * nonneg is true the operand is in [0, INT_MAX], so the ceil reciprocal is
 * exact without the quotient correction branch and the abs/sign wrapper is
 * omitted.  dreg holds dval when the caller has it in a live register. */
static void rv32_emit_divmod_const(int is_mod, int rd, int rn, int dval,
                                   int nonneg, int dreg)
{
    uint32_t dabs = dval < 0 ? (0u - (uint32_t)dval) : (uint32_t)dval;
    int negd = dval < 0;

    if (dabs == 1) {
        if (is_mod)
            e_li(rd, 0);
        else if (negd)
            e_sub(rd, X_ZERO, rn);
        else
            e_mv(rd, rn);
        return;
    }
    if ((dabs & (dabs - 1)) == 0) {
        int k = 0;
        while ((dabs >> k) != 1u)
            k++;
        if (nonneg) {
            if (is_mod) {
                e_srli(X_T6, rn, k);
                e_slli(X_T6, X_T6, k);
                e_sub(rd, rn, X_T6);
            } else {
                e_srli(X_T6, rn, k);
                if (negd)
                    e_sub(rd, X_ZERO, X_T6);
                else
                    e_mv(rd, X_T6);
            }
            return;
        }
        e_srai(X_T3, rn, 31);
        e_xor(X_T5, rn, X_T3);
        e_sub(X_T5, X_T5, X_T3);        /* absn */
        if (is_mod) {
            e_srli(X_T6, X_T5, k);
            e_slli(X_T6, X_T6, k);
            e_sub(X_T5, X_T5, X_T6);    /* rem */
            e_srai(X_T3, rn, 31);
            e_xor(X_T5, X_T5, X_T3);
            e_sub(rd, X_T5, X_T3);
        } else {
            e_srli(X_T6, X_T5, k);
            e_srai(X_T3, rn, 31);
            if (negd)
                e_xori(X_T3, X_T3, -1);
            e_xor(X_T6, X_T6, X_T3);
            e_sub(rd, X_T6, X_T3);
        }
        return;
    }
    {
        uint32_t magic;
        int sh, ok = new_label();
        rv32_udiv_magic(dabs, &magic, &sh);
        if (rv32_magic_active && magic == rv32_magic_value) {
            e_mulhu(X_T6, rn, rreg(rv32_magic_reg));
            if (sh)
                e_srli(X_T6, X_T6, sh);
            if (dreg >= 0 && !negd) {
                e_mul(X_T3, X_T6, dreg);
            } else {
                e_li(X_A0, (int32_t)dabs);
                e_mul(X_T3, X_T6, X_A0);
            }
            if (is_mod)
                e_sub(rd, rn, X_T3);
            else if (negd)
                e_sub(rd, X_ZERO, X_T6);
            else
                e_mv(rd, X_T6);
            return;
        }
        if (nonneg) {
            e_li(X_T6, (int32_t)magic);
            e_mulhu(X_T6, rn, X_T6);
            if (sh)
                e_srli(X_T6, X_T6, sh);
            if (dreg >= 0 && !negd) {
                e_mul(X_T3, X_T6, dreg);
            } else {
                e_li(X_A0, (int32_t)dabs);
                e_mul(X_T3, X_T6, X_A0);
            }
            if (is_mod)
                e_sub(rd, rn, X_T3);
            else if (negd)
                e_sub(rd, X_ZERO, X_T6);
            else
                e_mv(rd, X_T6);
            return;
        }
        e_srai(X_T3, rn, 31);
        e_xor(X_T5, rn, X_T3);
        e_sub(X_T5, X_T5, X_T3);        /* absn */
        if (rv32_magic_active && magic == rv32_magic_value) {
            e_mulhu(X_T6, X_T5, rreg(rv32_magic_reg));
        } else {
            e_li(X_T6, (int32_t)magic);
            e_mulhu(X_T6, X_T5, X_T6);
        }
        if (sh)
            e_srli(X_T6, X_T6, sh);     /* q approximate */
        e_li(X_A0, (int32_t)dabs);
        e_mul(X_T3, X_T6, X_A0);
        e_sub(X_T5, X_T5, X_T3);        /* rem approximate */
        e_branch_to(5, X_T5, X_ZERO, ok); /* bge rem, 0, ok */
        e_addi(X_T6, X_T6, -1);
        e_add(X_T5, X_T5, X_A0);
        bind_label(ok);
        if (is_mod) {
            e_srai(X_T3, rn, 31);
            e_xor(X_T5, X_T5, X_T3);
            e_sub(rd, X_T5, X_T3);
        } else {
            e_srai(X_T3, rn, 31);
            if (negd)
                e_xori(X_T3, X_T3, -1);
            e_xor(X_T6, X_T6, X_T3);
            e_sub(rd, X_T6, X_T3);
        }
    }
}

static int rv32_mul_const(int rd, int rs, int c);

static int rv32_ptr_preserves_t4(int op)
{
    switch (op) {
    case R_NOP: case R_CONST: case R_MOV:
    case R_ADD: case R_SUB: case R_MUL: case R_DIV: case R_MOD:
    case R_LT: case R_GT: case R_EQ: case R_NE: case R_LE: case R_GE:
    case R_AND: case R_OR: case R_XOR: case R_NOT:
    case R_SHL: case R_SHRU: case R_SHR: case R_LSRI:
    case R_LTU: case R_LEU: case R_GTU: case R_GEU:
    case R_DIVU: case R_MODU: case R_PUTC:
    case R_JZ: case R_JMP:
    case R_JLT: case R_JGE: case R_JGT: case R_JLE: case R_JEQ: case R_JNE:
    case R_JLT_I: case R_JGE_I: case R_JGT_I: case R_JLE_I:
    case R_JEQ_I: case R_JNE_I:
    case R_LOADG: case R_STOREG:
    case R_LOADA: case R_STOREA: case R_STOREA_I:
    case R_LOADL: case R_STOREL:
    case R_INC: case R_DEC: case R_ADDI: case R_SUBI: case R_MULI:
    case R_SHLI: case R_SHRI:
        return 1;
    default:
        return 0;
    }
}

/* True when RIR register reg may be read on some path starting at pc
 * before it is overwritten.  The bounded queue keeps this cheap on the board
 * and conservatively treats paths needing more than 128 visits as live. */
static int rv32_reg_live_at(int fid, int pc, int reg)
{
    uint16_t queue[128];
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
                    if (tail >= 128)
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
                    if (tail >= 128)
                        return 1;
                    queue[tail++] = (uint16_t)t;
                }
            }
        }
    }
    return 0;
}

/* Canonical zero-based `for` loop whose index matches at least one array
 * access: maintain tp + i*4 in scratch t4 across iterations, so matching
 * LOADA/STOREA instructions use a direct lw/sw offset from t4.  When the
 * loop is otherwise branch-free, its bound is a positive compile-time
 * constant, the index is dead after the loop, and it is not used for
 * anything except the canonical condition/array index/increment, also
 * replace the index condition with a pointer-end comparison and keep the
 * end pointer in the now-unused index register. */
static int rv32_ptr_loop_start(int fid, int h, int *exit_out, int *idx_out,
                               int *bound_val_out)
{
    int op = ir_op(h), exit, idx, bound, bound_val = 0;
    int used = 0, j, pre = h, strict = 1;
    int found_init = 0, found_bound = 0;
    if (op != R_JGE)
        return 0;
    exit = ir_c(h);
    idx = ir_a(h);
    if (exit <= h + 2 || exit >= func_end[fid])
        return 0;
    if (ir_op(exit - 1) != R_JMP || ir_a(exit - 1) != h)
        return 0;
    if (ir_op(exit - 2) != R_INC ||
        ir_a(exit - 2) != idx || ir_d(exit - 2) != idx)
        return 0;
    bound = ir_b(h);
    if (idx == bound)
        return 0;
    for (j = h - 1; j >= func_start[fid] && ir_op(j) == R_CONST; j--) {
        int v = ir_a(j), dst = ir_d(j);
        if (dst == idx) {
            if (v == 0)
                found_init = 1;
            else
                return 0;
        } else if (dst == bound) {
            if (found_bound)
                return 0;
            found_bound = 1;
            bound_val = v;
        }
        pre = j;
    }
    if (!found_init || !found_bound)
        return 0;
    if (bound_val <= 0 || bound_val > 0x1fffffff)
        strict = 0;
    /* No outside branch may skip initialization or pointer setup. */
    for (j = func_start[fid]; j < func_end[fid]; j++) {
        int o = ir_op(j), target = -1;
        if (o == R_JMP) target = ir_a(j);
        else if (o == R_JZ) target = ir_b(j);
        else if (o >= R_JLT && o <= R_JNE_I) target = ir_c(j);
        if (target > pre && target < h)
            return 0;
        if ((j < h || j > exit - 1) && target >= h && target <= exit - 1)
            return 0;
    }
    for (j = h; j < exit - 1; j++) {
        int o = ir_op(j), df, vals[4], f[3], n, k;
        if (!rv32_ptr_preserves_t4(o))
            return 0;
        vals[0] = ir_a(j); vals[1] = ir_b(j);
        vals[2] = ir_c(j); vals[3] = ir_d(j);
        df = ir_dest_field(o);
        if (df >= 0 && vals[df] == idx &&
            !(o == R_INC && ir_a(j) == idx && ir_d(j) == idx))
            return 0;
        if ((o == R_LOADA || o == R_STOREA || o == R_STOREA_I) &&
            ir_b(j) == idx)
            used = 1;
        if (!strict)
            continue;
        if (j > h && j < exit - 2) {
            if (o == R_JMP || o == R_JZ ||
                (o >= R_JLT && o <= R_JNE_I)) {
                strict = 0;
                continue;
            }
        }
        n = ir_used_fields(o, f);
        for (k = 0; k < n; k++) {
            if (vals[f[k]] != idx)
                continue;
            if (j == h && o == R_JGE && f[k] == 0)
                continue;
            if (o == R_INC && ir_a(j) == idx && ir_d(j) == idx &&
                (f[k] == 0 || f[k] == 3))
                continue;
            if ((o == R_LOADA || o == R_STOREA || o == R_STOREA_I) &&
                f[k] == 1) {
                int lim = (o == R_LOADA) ? vals[2] : vals[3];
                if (lim != bound_val)
                    strict = 0;
                continue;
            }
            strict = 0;
        }
    }
    if (!used)
        return 0;
    if (strict && rv32_reg_live_at(fid, exit, idx))
        strict = 0;
    *exit_out = exit;
    *idx_out = idx;
    *bound_val_out = strict ? bound_val : 0;
    return 1;
}

static void rv32_v2_save_state(void)
{
    e_addi(X_SP, X_SP, -16);
    e_la(X_T3, data_v2_sp);
    e_lw(X_T5, 0, X_T3);
    e_sw(X_T5, 0, X_SP);
    e_la(X_T3, data_v2_fb);
    e_lw(X_T5, 0, X_T3);
    e_sw(X_T5, 4, X_SP);
}

static void rv32_v2_restore_state(void)
{
    e_la(X_T3, data_v2_sp);
    e_lw(X_T5, 0, X_SP);
    e_sw(X_T5, 0, X_T3);
    e_la(X_T3, data_v2_fb);
    e_lw(X_T5, 4, X_SP);
    e_sw(X_T5, 0, X_T3);
    e_addi(X_SP, X_SP, 16);
}

static void rv32_v2_addr(int a, int b)
{
    e_la(X_T3, data_arena);
    e_add(X_T3, X_T3, rreg(a));
    if (b) {
        if (b >= -2048 && b <= 2047) {
            e_addi(X_T3, X_T3, b);
        } else {
            e_li(X_T5, b);
            e_add(X_T3, X_T3, X_T5);
        }
    }
}

static void emit_insn(int fid, int pc)
{
    int op = ir_op(pc);
    emit_pc = pc;
    int a = ir_a(pc), b = ir_b(pc), c = ir_c(pc), d = ir_d(pc);
    int rd, rs1, rs2;
    switch (op) {
    case R_CONST: e_li(rreg(d), a); break;
    case R_MOV: e_mv(rreg(d), rreg(a)); break;
    case R_ADD: e_add(rreg(d), rreg(a), rreg(b)); break;
    case R_SUB: e_sub(rreg(d), rreg(a), rreg(b)); break;
    case R_MUL: e_mul(rreg(d), rreg(a), rreg(b)); break;
    case R_DIV: {
        int cval;
        if (rv32_const_value(fid, pc, b, &cval)) {
            if (cval == 0)
                e_li(rreg(d), 0);
            else if (rv32_in_loop(fid, pc))
                rv32_emit_divmod_const(0, rreg(d), rreg(a), cval,
                                       rv32_operand_nonnegative(fid, pc, a),
                                       rreg(b));
            else
                e_div(rreg(d), rreg(a), rreg(b));
            break;
        }
        /* RV32's div raises no exception: x/0 gives -1, which disagrees with
         * rvm and the ARM backend.  Guard zero the same way R_MOD does.
         * INT_MIN / -1 already yields INT_MIN on RV32 hardware. */
        {
            int nz = new_label(), end = new_label();
            e_branch_to(1, rreg(b), X_ZERO, nz);
            e_li(rreg(d), 0);
            e_j(end);
            bind_label(nz);
            e_div(rreg(d), rreg(a), rreg(b));
            bind_label(end);
        }
        break;
    }
    case R_MOD: {
        int cval;
        if (rv32_const_value(fid, pc, b, &cval)) {
            if (cval == 0)
                e_li(rreg(d), 0);
            else if (rv32_in_loop(fid, pc))
                rv32_emit_divmod_const(1, rreg(d), rreg(a), cval,
                                       rv32_operand_nonnegative(fid, pc, a),
                                       rreg(b));
            else
                e_rem(rreg(d), rreg(a), rreg(b));
            break;
        }
        {
            int nz = new_label(), end = new_label();
            e_branch_to(1, rreg(b), X_ZERO, nz);
            e_li(rreg(d), 0);
            e_j(end);
            bind_label(nz);
            e_rem(rreg(d), rreg(a), rreg(b));
            bind_label(end);
        }
        break;
    }
    case R_LT: e_slt(rreg(d), rreg(a), rreg(b)); break;
    case R_GT: e_slt(rreg(d), rreg(b), rreg(a)); break;
    case R_EQ:
        e_xor(rreg(d), rreg(a), rreg(b));
        e_sltiu(rreg(d), rreg(d), 1);
        break;
    case R_NE:
        e_xor(rreg(d), rreg(a), rreg(b));
        e_sltu(rreg(d), X_ZERO, rreg(d));
        break;
    case R_LE:
        e_slt(rreg(d), rreg(b), rreg(a));
        e_xori(rreg(d), rreg(d), 1);
        break;
    case R_GE:
        e_slt(rreg(d), rreg(a), rreg(b));
        e_xori(rreg(d), rreg(d), 1);
        break;
    case R_AND: e_and(rreg(d), rreg(a), rreg(b)); break;
    case R_OR: e_or(rreg(d), rreg(a), rreg(b)); break;
    case R_XOR: e_xor(rreg(d), rreg(a), rreg(b)); break;
    case R_NOT: e_xori(rreg(d), rreg(a), -1); break;
    case R_SHL: e_sll(rreg(d), rreg(a), rreg(b)); break;
    case R_SHRU: e_srl(rreg(d), rreg(a), rreg(b)); break;
    case R_SHR: e_sra(rreg(d), rreg(a), rreg(b)); break;
    case R_LSRI: e_srli(rreg(d), rreg(a), b & 31); break;
    case R_LTU: e_sltu(rreg(d), rreg(a), rreg(b)); break;
    case R_GTU: e_sltu(rreg(d), rreg(b), rreg(a)); break;
    case R_LEU:
        e_sltu(rreg(d), rreg(b), rreg(a));
        e_xori(rreg(d), rreg(d), 1);
        break;
    case R_GEU:
        e_sltu(rreg(d), rreg(a), rreg(b));
        e_xori(rreg(d), rreg(d), 1);
        break;
    case R_DIVU:
    case R_MODU: {
        int nz = new_label(), end = new_label();
        e_branch_to(1, rreg(b), X_ZERO, nz);   /* bne b, zero, nz */
        e_li(rreg(d), 0);
        e_j(end);
        bind_label(nz);
        if (op == R_DIVU)
            e_divu(rreg(d), rreg(a), rreg(b));
        else
            e_remu(rreg(d), rreg(a), rreg(b));
        bind_label(end);
        break;
    }
    case R_PUTC: {
        e_addi(X_SP, X_SP, -16);
        e_sb(rreg(a), 0, X_SP);
        e_li(X_A0, 1);
        e_mv(X_A1, X_SP);
        e_li(X_A2, 1);
        e_li(X_A7, 1);
        e_ecall();
        e_addi(X_SP, X_SP, 16);
        break;
    }
    case R_LD8: case R_LD8U: case R_LD16: case R_LD16U: case R_LD32: {
        rv32_v2_addr(a, b);
        switch (op) {
        case R_LD8:  e_lb(rreg(d), 0, X_T3); break;
        case R_LD8U: e_lbu(rreg(d), 0, X_T3); break;
        case R_LD16: e_lh(rreg(d), 0, X_T3); break;
        case R_LD16U: e_lhu(rreg(d), 0, X_T3); break;
        default:     e_lw(rreg(d), 0, X_T3); break;
        }
        break;
    }
    case R_ST8: case R_ST16: case R_ST32: {
        rv32_v2_addr(a, b);
        switch (op) {
        case R_ST8:  e_sb(rreg(c), 0, X_T3); break;
        case R_ST16: e_sh(rreg(c), 0, X_T3); break;
        default:     e_sw(rreg(c), 0, X_T3); break;
        }
        break;
    }
    case R_ENTER: {
        e_la(X_T3, data_v2_sp);
        e_lw(X_T5, 0, X_T3);
        e_la(X_T6, data_v2_fb);
        e_sw(X_T5, 0, X_T6);
        if (a) {
            if (a >= -2048 && a <= 2047) {
                e_addi(X_T5, X_T5, a);
            } else {
                e_li(X_T6, a);
                e_add(X_T5, X_T5, X_T6);
            }
            e_sw(X_T5, 0, X_T3);
        }
        break;
    }
    case R_LOCAL: {
        e_la(X_T3, data_v2_fb);
        e_lw(X_T5, 0, X_T3);
        if (a) {
            if (a >= -2048 && a <= 2047) {
                e_addi(X_T5, X_T5, a);
            } else {
                e_li(X_T6, a);
                e_add(X_T5, X_T5, X_T6);
            }
        }
        e_mv(rreg(d), X_T5);
        break;
    }
    case R_MEMCPY: {
        if (c <= 0) break;
        int loop = new_label();
        e_la(X_T3, data_arena);
        e_add(X_T3, X_T3, rreg(a));
        e_la(X_T5, data_arena);
        e_add(X_T5, X_T5, rreg(b));
        e_li(X_T6, c);
        bind_label(loop);
        e_lbu(X_A0, 0, X_T5);
        e_sb(X_A0, 0, X_T3);
        e_addi(X_T3, X_T3, 1);
        e_addi(X_T5, X_T5, 1);
        e_addi(X_T6, X_T6, -1);
        e_branch_to(1, X_T6, X_ZERO, loop);
        break;
    }
    case R_MEMSET0:
    case R_MEMSET: {
        int len = (op == R_MEMSET0) ? b : c;
        if (len <= 0) break;
        int loop = new_label();
        e_la(X_T3, data_arena);
        e_add(X_T3, X_T3, rreg(a));
        e_li(X_T6, len);
        if (op == R_MEMSET) e_mv(X_A0, rreg(b));
        else e_li(X_A0, 0);
        bind_label(loop);
        e_sb(X_A0, 0, X_T3);
        e_addi(X_T3, X_T3, 1);
        e_addi(X_T6, X_T6, -1);
        e_branch_to(1, X_T6, X_ZERO, loop);
        break;
    }
    case R_JZ: cond_jump_zero(rreg(a), pc_label_for(b)); break;
    case R_JMP: e_j(pc_label_for(a)); break;
    case R_RET:
        e_mv(X_A0, rreg(a));
        if (pc + 1 < func_end[fid]) {
            if (rv32_inline_epi)
                emit_epilogue_body(rv32_epi_frame, rv32_epi_save,
                                   rv32_epi_calls);
            else
                e_j(func_epi[fid]);
        }
        break;
    case R_HALT:
        e_li(X_A0, 0);
        e_li(X_A7, 0);
        e_ecall();
        break;
    case R_LOADG: {
        int off = a * 4;
        if (off >= -2048 && off <= 2047) {
            e_lw(rreg(d), off, X_TP);
        } else {
            e_li(X_T3, off);
            e_add(X_T3, X_TP, X_T3);
            e_lw(rreg(d), 0, X_T3);
        }
        break;
    }
    case R_STOREG: {
        int off = a * 4;
        if (off >= -2048 && off <= 2047) {
            e_sw(rreg(b), off, X_TP);
        } else {
            e_li(X_T3, off);
            e_add(X_T3, X_TP, X_T3);
            e_sw(rreg(b), 0, X_T3);
        }
        break;
    }
    case R_LOADA:
    case R_STOREA:
    case R_STOREA_I: {
        int lim = (op == R_LOADA) ? c : d;
        int off = a * 4;
        if (!rv32_index_bounded(fid, pc, b, lim)) {
            int ok = new_label();
            e_li(X_T3, lim);
            e_branch_to(6, rreg(b), X_T3, ok);  /* bltu idx, len, ok */
            e_call(L_bounds);
            bind_label(ok);
        }
        {
            int base;
            if (rv32_ptr_active && b == rv32_ptr_idx) {
                int poff = a * 4;
                if (poff >= -2048 && poff <= 2047) {
                    base = X_T4;
                    off = poff;
                } else {
                    e_li(X_T3, poff);
                    e_add(X_T3, X_T4, X_T3);
                    base = X_T3;
                    off = 0;
                }
            } else {
                e_slli(X_T3, rreg(b), 2);
                e_add(X_T3, X_TP, X_T3);
                if (off < -2048 || off > 2047) {
                    e_li(X_T5, off);
                    e_add(X_T3, X_T3, X_T5);
                    off = 0;
                }
                base = X_T3;
            }
            if (op == R_LOADA) {
                e_lw(rreg(d), off, base);
            } else if (op == R_STOREA) {
                e_sw(rreg(c), off, base);
            } else if (c == 0) {
                e_sw(X_ZERO, off, base);
            } else {
                e_li(X_T6, c);
                e_sw(X_T6, off, base);
            }
        }
        break;
    }
    case R_PRINT:
        e_mv(X_A0, rreg(a));
        e_call(L_pi);
        break;
    case R_PRINTV:
        e_mv(X_A0, rreg(a));
        e_call(L_pin);
        break;
    case R_PRINTS: {
        int n = 0;
        int off = a;
        if (off >= 0 && off < strsize) {
            while (off + n < strsize && strpool[off + n])
                n++;
        }
        e_la(X_A1, data_strpool);
        if (off) {
            e_li(X_T3, off);
            e_add(X_A1, X_A1, X_T3);
        }
        e_li(X_A2, n);
        e_li(X_A0, 1);
        e_li(X_A7, 1);
        e_ecall();
        break;
    }
    case R_PRINTN:
        e_la(X_A1, data_strpool);
        if (a) {
            e_li(X_T3, a);
            e_add(X_A1, X_A1, X_T3);
        }
        e_li(X_A2, b);
        e_li(X_A0, 1);
        e_li(X_A7, 1);
        e_ecall();
        break;
    case R_PRINTSTR:
        e_mv(X_A0, rreg(a));
        e_call(L_par);
        break;
    case R_ARG:
        if (arg_group_uses_regs(pc, 8)) {
            e_mv(X_A0 + a, rreg(b));
        } else {
            e_la_data(X_T3, data_argbuf);
            e_sw(rreg(b), a * 4, X_T3);
        }
        break;
    case R_CALL:
        if (v2_mode) rv32_v2_save_state();
        e_call(func_label_for(a));
        if (v2_mode) rv32_v2_restore_state();
        e_mv(rreg(b), X_A0);
        break;
    case R_CALLR:
        e_la(X_T3, data_callr_target);
        e_sw(rreg(a), 0, X_T3);
        if (v2_mode) rv32_v2_save_state();
        e_call(L_callr);
        if (v2_mode) rv32_v2_restore_state();
        if (b >= 0) e_mv(rreg(b), X_A0);
        break;
    case R_LOADL:
        e_lw(rreg(d), 56 + 4 * a, X_SP);
        break;
    case R_STOREL:
        e_sw(rreg(a), 56 + 4 * b, X_SP);
        break;
    case R_INC: e_addi(rreg(d), rreg(a), 1); break;
    case R_DEC: e_addi(rreg(d), rreg(a), -1); break;
    case R_ADDI:
        if (b == 0) {
            e_mv(rreg(d), rreg(a));
        } else if (b >= -2048 && b <= 2047) {
            e_addi(rreg(d), rreg(a), b);
        } else {
            e_li(X_T3, b);
            e_add(rreg(d), rreg(a), X_T3);
        }
        break;
    case R_SUBI:
        if (b == 0) {
            e_mv(rreg(d), rreg(a));
        } else if (b >= -2047 && b <= 2048) {
            e_addi(rreg(d), rreg(a), -b);
        } else {
            e_li(X_T3, b);
            e_sub(rreg(d), rreg(a), X_T3);
        }
        break;
    case R_MULI:
        if (rv32_mul_const(rreg(d), rreg(a), b))
            break;
        e_li(X_T3, b);
        e_mul(rreg(d), rreg(a), X_T3);
        break;
    case R_JLT: cond_jump(5, rreg(a), rreg(b), pc_label_for(c)); break;
    case R_JGE:
        if (rv32_ptr_active && rv32_ptr_bound && pc == rv32_ptr_header)
            cond_jump(4, X_T4, rreg(rv32_ptr_idx), pc_label_for(c));
        else
            cond_jump(4, rreg(a), rreg(b), pc_label_for(c));
        break;
    case R_JGT: cond_jump(5, rreg(b), rreg(a), pc_label_for(c)); break;
    case R_JLE: cond_jump(4, rreg(b), rreg(a), pc_label_for(c)); break;
    case R_JEQ: cond_jump(1, rreg(a), rreg(b), pc_label_for(c)); break;
    case R_JNE: cond_jump(0, rreg(a), rreg(b), pc_label_for(c)); break;
    case R_JLT_I:
        if (b == 0)
            cond_jump(5, rreg(a), X_ZERO, pc_label_for(c));
        else {
            e_li(X_T3, b);
            cond_jump(5, rreg(a), X_T3, pc_label_for(c));
        }
        break;
    case R_JGE_I:
        if (b == 0)
            cond_jump(4, rreg(a), X_ZERO, pc_label_for(c));
        else {
            e_li(X_T3, b);
            cond_jump(4, rreg(a), X_T3, pc_label_for(c));
        }
        break;
    case R_JGT_I:
        if (b == 0)
            cond_jump(5, X_ZERO, rreg(a), pc_label_for(c));
        else {
            e_li(X_T3, b);
            cond_jump(5, X_T3, rreg(a), pc_label_for(c));
        }
        break;
    case R_JLE_I:
        if (b == 0)
            cond_jump(4, X_ZERO, rreg(a), pc_label_for(c));
        else {
            e_li(X_T3, b);
            cond_jump(4, X_T3, rreg(a), pc_label_for(c));
        }
        break;
    case R_JEQ_I:
        if (b == 0)
            cond_jump(1, rreg(a), X_ZERO, pc_label_for(c));
        else {
            e_li(X_T3, b);
            cond_jump(1, rreg(a), X_T3, pc_label_for(c));
        }
        break;
    case R_JNE_I:
        if (b == 0)
            cond_jump(0, rreg(a), X_ZERO, pc_label_for(c));
        else {
            e_li(X_T3, b);
            cond_jump(0, rreg(a), X_T3, pc_label_for(c));
        }
        break;
    case R_NOP: e_nop(); break;
    case R_LOADD: {
        int off = b * 4;
        e_slli(X_T3, rreg(a), 2);
        e_add(X_T3, X_TP, X_T3);
        if (off >= -2048 && off <= 2047) {
            e_lw(rreg(d), off, X_T3);
        } else {
            e_li(X_T4, off);
            e_add(X_T3, X_T3, X_T4);
            e_lw(rreg(d), 0, X_T3);
        }
        break;
    }
    case R_STORED: {
        int off = b * 4;
        e_slli(X_T3, rreg(a), 2);
        e_add(X_T3, X_TP, X_T3);
        if (off >= -2048 && off <= 2047) {
            e_sw(rreg(c), off, X_T3);
        } else {
            e_li(X_T4, off);
            e_add(X_T3, X_T3, X_T4);
            e_sw(rreg(c), 0, X_T3);
        }
        break;
    }
    case R_SHLI: e_slli(rreg(d), rreg(a), b); break;
    case R_SHRI: e_srai(rreg(d), rreg(a), b); break;
    case R_BOUNDS: {
        int ok = new_label();
        e_li(X_T3, b);
        e_branch_to(6, rreg(a), X_T3, ok);
        e_call(L_bounds);
        bind_label(ok);
        break;
    }
    case R_LOADB:
    case R_STOREB: {
        int fail = new_label(), ok = new_label();
        e_branch_to(4, rreg(b), X_ZERO, fail);   /* blt idx, zero, fail */
        e_li(X_T4, a);
        e_add(X_T4, X_T4, rreg(b));
        e_li(X_T3, mem_size);
        e_branch_to(6, X_T4, X_T3, ok);          /* bltu base+idx, mem_size, ok */
        bind_label(fail);
        e_call(L_bounds);
        bind_label(ok);
        e_la_data(X_T3, data_arena);
        e_add(X_T4, X_T3, X_T4);
        if (op == R_LOADB)
            e_lbu(rreg(d), 0, X_T4);
        else
            e_sb(rreg(c), 0, X_T4);
        break;
    }
    case R_STRLEN:
        e_mv(X_A0, rreg(a));
        e_call(L_slen);
        e_mv(rreg(d), X_A0);
        break;
    case R_STRCMP:
        e_mv(X_A0, rreg(a));
        e_mv(X_A1, rreg(b));
        e_call(L_scmp);
        e_mv(rreg(d), X_A0);
        break;
    case R_STRCPY:
        e_mv(X_A0, rreg(a));
        e_mv(X_A1, rreg(b));
        e_mv(X_A2, rreg(c));
        e_call(L_scpy);
        e_mv(rreg(d), X_A0);
        break;
    case R_STRCAT:
        e_mv(X_A0, rreg(a));
        e_mv(X_A1, rreg(b));
        e_mv(X_A2, rreg(c));
        e_call(L_scat);
        e_mv(rreg(d), X_A0);
        break;
    case R_ATOI:
        e_mv(X_A0, rreg(a));
        e_call(L_atoi);
        e_mv(rreg(d), X_A0);
        break;
    case R_FMUL:
        e_mv(X_A0, rreg(a));
        e_mv(X_A1, rreg(b));
        e_call(L_fmul);
        e_mv(rreg(d), X_A0);
        break;
    case R_FDIV:
        e_mv(X_A0, rreg(a));
        e_mv(X_A1, rreg(b));
        e_call(L_fdiv);
        e_mv(rreg(d), X_A0);
        break;
    case R_PRINTFIX:
        e_mv(X_A0, rreg(a));
        e_call(L_fix);
        break;
    case R_PRINTFIXV:
        e_mv(X_A0, rreg(a));
        e_call(L_fixn0);
        break;
    case R_PRINTFIXN:
        e_mv(X_A0, rreg(a));
        e_li(X_A1, b);
        e_call(L_fixn);
        break;
    case R_NATIVEC:
        emit_native_argbuf(a, b);
        break;
    case R_NATIVE:
    case R_NATIVER:
        emit_native(op, a, b, c, op == R_NATIVE ? d : -1,
                    op == R_NATIVER ? d : -1);
        break;
    default:
        die("unknown opcode");
    }
    (void)rs1;
    (void)rs2;
    (void)rd;
}

static int rv32_fused_op_ok(int op)
{
    switch (op) {
    case R_CONST: case R_MOV:
    case R_ADD: case R_SUB: case R_MUL:
    case R_LT: case R_GT: case R_EQ: case R_NE: case R_LE: case R_GE:
    case R_INC: case R_DEC: case R_ADDI: case R_SUBI: case R_MULI:
    case R_SHLI: case R_SHRI: case R_LOADG: case R_LOADL:
        return 1;
    default:
        return 0;
    }
}

static int rv32_mul_const(int rd, int rs, int c)
{
    unsigned u = (unsigned)c;
    if (c == 0) { e_li(rd, 0); return 1; }
    if (c == 1) { e_mv(rd, rs); return 1; }
    if (c == -1) { e_sub(rd, X_ZERO, rs); return 1; }
    if (u != 0 && (u & (u - 1)) == 0) {
        int sh = 0;
        while ((1u << sh) < u)
            sh++;
        e_slli(rd, rs, sh);
        return 1;
    }
    return 0;
}

static int rv32_fused_reg(int v, int sub_v, int sub_reg)
{
    return v == sub_v ? sub_reg : rreg(v);
}

/* Compute a single-argument call producer directly into its argument
 * register when the temp is immediately consumed by ARG and overwritten by
 * CALL (the allocator reuses the temp slot for the result).  Only simple
 * register-destination ops are folded; anything control-flow/helper-like
 * stays on the normal path. */
static int rv32_fused_arg_insn(int pc, int argreg, int sub_v, int sub_reg)
{
    int op = ir_op(pc);
    int a = ir_a(pc), b = ir_b(pc), d = ir_d(pc);

    switch (op) {
    case R_CONST: e_li(argreg, a); break;
    case R_MOV: e_mv(argreg, rv32_fused_reg(a, sub_v, sub_reg)); break;
    case R_ADD:
        e_add(argreg, rv32_fused_reg(a, sub_v, sub_reg),
              rv32_fused_reg(b, sub_v, sub_reg));
        break;
    case R_SUB:
        e_sub(argreg, rv32_fused_reg(a, sub_v, sub_reg),
              rv32_fused_reg(b, sub_v, sub_reg));
        break;
    case R_MUL:
        e_mul(argreg, rv32_fused_reg(a, sub_v, sub_reg),
              rv32_fused_reg(b, sub_v, sub_reg));
        break;
    case R_LT:
        e_slt(argreg, rv32_fused_reg(a, sub_v, sub_reg),
              rv32_fused_reg(b, sub_v, sub_reg));
        break;
    case R_GT:
        e_slt(argreg, rv32_fused_reg(b, sub_v, sub_reg),
              rv32_fused_reg(a, sub_v, sub_reg));
        break;
    case R_EQ:
        e_xor(argreg, rv32_fused_reg(a, sub_v, sub_reg),
              rv32_fused_reg(b, sub_v, sub_reg));
        e_sltiu(argreg, argreg, 1);
        break;
    case R_NE:
        e_xor(argreg, rv32_fused_reg(a, sub_v, sub_reg),
              rv32_fused_reg(b, sub_v, sub_reg));
        e_sltu(argreg, X_ZERO, argreg);
        break;
    case R_LE:
        e_slt(argreg, rv32_fused_reg(b, sub_v, sub_reg),
              rv32_fused_reg(a, sub_v, sub_reg));
        e_xori(argreg, argreg, 1);
        break;
    case R_GE:
        e_slt(argreg, rv32_fused_reg(a, sub_v, sub_reg),
              rv32_fused_reg(b, sub_v, sub_reg));
        e_xori(argreg, argreg, 1);
        break;
    case R_INC: e_addi(argreg, rv32_fused_reg(a, sub_v, sub_reg), 1); break;
    case R_DEC: e_addi(argreg, rv32_fused_reg(a, sub_v, sub_reg), -1); break;
    case R_ADDI:
        if (b == 0) {
            e_mv(argreg, rv32_fused_reg(a, sub_v, sub_reg));
        } else if (b >= -2048 && b <= 2047) {
            e_addi(argreg, rv32_fused_reg(a, sub_v, sub_reg), b);
        } else {
            e_li(X_T3, b);
            e_add(argreg, rv32_fused_reg(a, sub_v, sub_reg), X_T3);
        }
        break;
    case R_SUBI:
        if (b == 0) {
            e_mv(argreg, rv32_fused_reg(a, sub_v, sub_reg));
        } else if (b >= -2047 && b <= 2048) {
            e_addi(argreg, rv32_fused_reg(a, sub_v, sub_reg), -b);
        } else {
            e_li(X_T3, b);
            e_sub(argreg, rv32_fused_reg(a, sub_v, sub_reg), X_T3);
        }
        break;
    case R_MULI:
        if (rv32_mul_const(argreg, rv32_fused_reg(a, sub_v, sub_reg), b))
            break;
        e_li(X_T3, b);
        e_mul(argreg, rv32_fused_reg(a, sub_v, sub_reg), X_T3);
        break;
    case R_SHLI: e_slli(argreg, rv32_fused_reg(a, sub_v, sub_reg), b); break;
    case R_SHRI: e_srai(argreg, rv32_fused_reg(a, sub_v, sub_reg), b); break;
    case R_LOADG: {
        int off = a * 4;
        if (off >= -2048 && off <= 2047) {
            e_lw(argreg, off, X_TP);
        } else {
            e_li(X_T3, off);
            e_add(X_T3, X_TP, X_T3);
            e_lw(argreg, 0, X_T3);
        }
        break;
    }
    case R_LOADL:
        e_lw(argreg, 56 + 4 * a, X_SP);
        break;
    default:
        return 0;
    }
    (void)d;
    return 1;
}

static int rv32_cond_branch(int op)
{
    return op == R_JZ || (op >= R_JLT && op <= R_JNE_I);
}

/* True when no control-flow path after start_pc can read vreg d before it is
 * overwritten or the function returns.  Conservative around branches (stops
 * at the first split), which covers the straight-line call/setup sequences
 * produced by csc. */
static int rv32_vreg_dead_after(int fid, int start_pc, int d)
{
    int pc;
    for (pc = start_pc; pc < func_end[fid]; pc++) {
        int op = ir_op(pc), vals[4], f[3], n, i, df;
        vals[0] = ir_a(pc); vals[1] = ir_b(pc);
        vals[2] = ir_c(pc); vals[3] = ir_d(pc);
        n = ir_used_fields(op, f);
        for (i = 0; i < n; i++)
            if (vals[f[i]] == d)
                return 0;
        df = ir_dest_field(op);
        if (df >= 0 && vals[df] == d)
            return 1;
        if (op == R_JMP || rv32_cond_branch(op))
            return 0;
        if (op == R_RET || op == R_HALT)
            return 1;
    }
    return 1;
}

static int rv32_arg_fuse_ok(int fid, int pc, int *arg_out)
{
    int op = ir_op(pc), df, vals[4], d, arg;

    if (!rv32_fused_op_ok(op))
        return 0;
    if (pc + 2 >= func_end[fid])
        return 0;
    if (ir_op(pc + 1) != R_ARG || ir_op(pc + 2) != R_CALL)
        return 0;
    if (ir_c(pc + 2) != 1 || !arg_group_uses_regs(pc + 1, 8))
        return 0;
    if (pc_has_branch_target(fid, pc + 1))
        return 0;
    df = ir_dest_field(op);
    if (df < 0)
        return 0;
    vals[0] = ir_a(pc); vals[1] = ir_b(pc);
    vals[2] = ir_c(pc); vals[3] = ir_d(pc);
    d = vals[df];
    if (d != ir_b(pc + 1))
        return 0;
    if (!rv32_vreg_dead_after(fid, pc + 2, d))
        return 0;
    arg = ir_a(pc + 1);
    if (arg < 0 || arg >= 8)
        return 0;
    *arg_out = arg;
    return 1;
}

static int rv32_try_fused_arg(int fid, int pc)
{
    int arg;
    if (!rv32_arg_fuse_ok(fid, pc, &arg))
        return 0;
    return rv32_fused_arg_insn(pc, X_A0 + arg, -1, -1);
}

/* True when a final return producer is the only place vreg d appears in the
 * function (apart from the fused producer/return pair), so its callee-saved
 * register does not need saving when the producer writes a0 instead. */
static int rv32_vreg_untouched_outside(int fid, int skip1, int skip2, int d)
{
    int pc;
    for (pc = func_start[fid]; pc < func_end[fid]; pc++) {
        int op, vals[4], f[3], n, i, df;
        if (pc == skip1 || pc == skip2)
            continue;
        op = ir_op(pc);
        vals[0] = ir_a(pc); vals[1] = ir_b(pc);
        vals[2] = ir_c(pc); vals[3] = ir_d(pc);
        n = ir_used_fields(op, f);
        for (i = 0; i < n; i++)
            if (vals[f[i]] == d)
                return 0;
        df = ir_dest_field(op);
        if (df >= 0 && vals[df] == d)
            return 0;
    }
    return 1;
}

/* True when every mention of vreg d is in an elided/fused position, so no
 * machine register ever needs to hold or preserve d. */
static int rv32_vreg_unmaterialized(int fid, int d, int tail_pc,
                                    int tail_sub_v, int call_fuse_pc)
{
    int pc;
    for (pc = func_start[fid]; pc < func_end[fid]; pc++) {
        int op, vals[4], f[3], n, i, df, arg;

        if (tail_pc >= 0 && pc == tail_pc + 1)
            continue;                   /* final RET skipped */
        if (call_fuse_pc >= 0 && pc == call_fuse_pc) {
            if (ir_b(pc) != d)
                return 0;
            continue;                   /* CALL result stays in a0 */
        }
        if (tail_pc >= 0 && pc == tail_pc && d == tail_sub_v)
            continue;                   /* source reads a0; dest goes to a0 */
        if (rv32_arg_fuse_ok(fid, pc, &arg)) {
            op = ir_op(pc);
            vals[0] = ir_a(pc); vals[1] = ir_b(pc);
            vals[2] = ir_c(pc); vals[3] = ir_d(pc);
            n = ir_used_fields(op, f);
            for (i = 0; i < n; i++)
                if (vals[f[i]] == d)
                    return 0;           /* source still read from register */
            continue;                   /* destination written to arg reg */
        }
        if (pc > func_start[fid] &&
            ir_op(pc) == R_ARG &&
            rv32_arg_fuse_ok(fid, pc - 1, &arg))
            continue;                   /* ARG skipped with fused producer */
        op = ir_op(pc);
        vals[0] = ir_a(pc); vals[1] = ir_b(pc);
        vals[2] = ir_c(pc); vals[3] = ir_d(pc);
        n = ir_used_fields(op, f);
        for (i = 0; i < n; i++)
            if (vals[f[i]] == d)
                return 0;
        df = ir_dest_field(op);
        if (df >= 0 && vals[df] == d)
            return 0;
    }
    return 1;
}

static int rv32_tail_ret_fuse(int fid, int *fuse_pc, int *fuse_reg)
{
    int last, prev, op, df, vals[4], d, a;

    if (func_end[fid] - func_start[fid] < 2)
        return 0;
    last = func_end[fid] - 1;
    prev = last - 1;
    if (ir_op(last) != R_RET || pc_has_branch_target(fid, last))
        return 0;
    op = ir_op(prev);
    if (!rv32_fused_op_ok(op))
        return 0;
    df = ir_dest_field(op);
    if (df < 0)
        return 0;
    vals[0] = ir_a(prev); vals[1] = ir_b(prev);
    vals[2] = ir_c(prev); vals[3] = ir_d(prev);
    d = vals[df];
    a = ir_a(last);
    if (d != a)
        return 0;
    *fuse_pc = prev;
    *fuse_reg = d;
    return 1;
}

/* Pick one free callee-saved RIR register and a canonical inner loop whose
 * constant non-power-of-two DIV/MOD needs a two-instruction 32-bit magic
 * constant.  Loading that magic in the loop preheader avoids rematerialising
 * it every iteration.  The loop must have a constant bound >= 4 (so the
 * hoist pays for the added save/restore even in a short call) and may not
 * rewrite that bound. */
static void rv32_magic_plan(int fid)
{
    uint16_t used = (uint16_t)(func_used_mask(fid) & 0x1fff);
    int reg = -1, r, back, h, j, k;

    rv32_magic_reg = -1;
    rv32_magic_active = 0;
    for (r = 11; r >= 0; r--)
        if (!(used & (uint16_t)(1u << r))) {
            reg = r;
            break;
        }
    if (reg < 0)
        return;
    for (back = func_start[fid]; back < func_end[fid]; back++) {
        int idx, bound, bound_val = -1, found_idx = 0, found_bound = 0;
        int bad = 0;
        if (ir_op(back) != R_JMP)
            continue;
        h = ir_a(back);
        if (h <= func_start[fid] || h >= back || ir_op(h) != R_JGE)
            continue;
        idx = ir_a(h);
        bound = ir_b(h);
        if (idx == bound)
            continue;
        for (j = h - 1; j >= func_start[fid] && ir_op(j) == R_CONST; j--) {
            int v = ir_a(j), dst = ir_d(j);
            if (dst == idx) {
                if (v == 0)
                    found_idx = 1;
                else
                    bad = 1;
            } else if (dst == bound && !found_bound) {
                found_bound = 1;
                bound_val = v;
            }
        }
        if (bad || !found_idx || !found_bound || bound_val < 4)
            continue;
        for (j = h; j <= back; j++) {
            int df = ir_dest_field(ir_op(j)), vals[4];
            if (df < 0)
                continue;
            vals[0] = ir_a(j); vals[1] = ir_b(j);
            vals[2] = ir_c(j); vals[3] = ir_d(j);
            if (vals[df] == bound) {
                bad = 1;
                break;
            }
        }
        if (bad)
            continue;
        for (k = h; k <= back; k++) {
            int op = ir_op(k), cval, dabs;
            uint32_t magic;
            int sh;
            if (op != R_DIV && op != R_MOD)
                continue;
            if (!rv32_const_value(fid, k, ir_b(k), &cval) || cval == 0)
                continue;
            dabs = cval < 0 ? -cval : cval;
            if ((dabs & (dabs - 1)) == 0)
                continue;
            rv32_udiv_magic((uint32_t)dabs, &magic, &sh);
            if ((int32_t)magic >= -2048 && (int32_t)magic <= 2047)
                continue;
            rv32_magic_reg = reg;
            rv32_magic_value = magic;
            rv32_magic_header = h;
            rv32_magic_back = back;
            return;
        }
    }
}

static void emit_function(int fid)
{
    uint16_t save = (uint16_t)(func_used_mask(fid) & 0x1fffu);
    int calls = func_clobbers_lr(fid);
    int tail_pc = -1, tail_d = -1;
    int call_fuse_pc = -1, tail_sub_v = -1;
    int frame;
    int pc, skip_arg = -1;
    int epi, nret = 0, fast_entry;

    rv32_magic_plan(fid);
    fast_entry = rv32_fast_entry(fid);

    if (rv32_tail_ret_fuse(fid, &tail_pc, &tail_d) &&
        tail_d >= 0 && tail_d < 16 &&
        tail_d >= max_argc[fid] &&
        !(fid == main_fid && rcc_main_argc && tail_d == 0) &&
        rv32_vreg_untouched_outside(fid, tail_pc, tail_pc + 1, tail_d))
        save &= (uint16_t)~(1u << tail_d);
    if (!v2_mode && tail_pc >= func_start[fid] + 1 &&
        !pc_has_branch_target(fid, tail_pc)) {
        int prev = tail_pc - 1;
        if (ir_op(prev) == R_CALL) {
            int cd = ir_b(prev), op = ir_op(tail_pc);
            int vals[4], f[3], n, i;
            vals[0] = ir_a(tail_pc); vals[1] = ir_b(tail_pc);
            vals[2] = ir_c(tail_pc); vals[3] = ir_d(tail_pc);
            n = ir_used_fields(op, f);
            for (i = 0; i < n; i++) {
                if (vals[f[i]] == cd) {
                    call_fuse_pc = prev;
                    tail_sub_v = cd;
                    break;
                }
            }
        }
    }
    if (call_fuse_pc >= 0 && tail_sub_v >= 0 && tail_sub_v < 16 &&
        tail_sub_v >= max_argc[fid] &&
        !(fid == main_fid && rcc_main_argc && tail_sub_v == 0) &&
        rv32_vreg_unmaterialized(fid, tail_sub_v, tail_pc,
                                 tail_sub_v, call_fuse_pc))
        save &= (uint16_t)~(1u << tail_sub_v);
    if (rv32_magic_reg >= 0)
        save |= (uint16_t)(1u << rv32_magic_reg);
    frame = (save || calls || func_has_spills(fid)) ?
            rv32_frame_for(fid, save, calls) : 0;
    for (pc = func_start[fid]; pc < func_end[fid]; pc++)
        if (ir_op(pc) == R_RET)
            nret++;
    rv32_epi_frame = frame;
    rv32_epi_save = save;
    rv32_epi_calls = calls;
    rv32_inline_epi = (nret == 2);
    epi = new_label();
    func_epi[fid] = epi;
    bind_label(func_label_for(fid));
    if (fast_entry >= 0) {
        int slow = new_label(), op = ir_op(fast_entry);
        int b = ir_b(fast_entry), rs1, rs2, f3;
        int rb = b ? X_T3 : X_ZERO;
        if (b)
            e_li(X_T3, b);
        switch (op) {
        case R_JLT_I: f3 = 4; rs1 = X_A0; rs2 = rb; break;
        case R_JGE_I: f3 = 5; rs1 = X_A0; rs2 = rb; break;
        case R_JGT_I: f3 = 4; rs1 = rb; rs2 = X_A0; break;
        case R_JLE_I: f3 = 5; rs1 = rb; rs2 = X_A0; break;
        case R_JEQ_I: f3 = 0; rs1 = X_A0; rs2 = rb; break;
        default:      f3 = 1; rs1 = X_A0; rs2 = rb; break;
        }
        e_branch_to(f3, rs1, rs2, slow);
        e32(enc_i(0, X_ZERO, X_RA, 0, 0x67)); /* ret a0 */
        bind_label(slow);
    }
    emit_prologue(fid, frame, max_argc[fid], save, calls);
    rv32_ptr_active = 0;
    rv32_ptr_bound = 0;
    rv32_magic_active = 0;
    for (pc = func_start[fid]; pc < func_end[fid]; pc++) {
        int ptr_exit = 0, ptr_idx = 0, ptr_bound = 0;
        int l;
        if (rv32_magic_reg >= 0 && pc == rv32_magic_header) {
            e_li(rreg(rv32_magic_reg), (int32_t)rv32_magic_value);
            rv32_magic_active = 1;
        }
        if (!rv32_ptr_active &&
            rv32_ptr_loop_start(fid, pc, &ptr_exit, &ptr_idx, &ptr_bound)) {
            int off = ptr_bound * 4;
            e_mv(X_T4, X_TP);
            rv32_ptr_active = 1;
            rv32_ptr_idx = ptr_idx;
            rv32_ptr_exit = ptr_exit;
            rv32_ptr_header = pc;
            rv32_ptr_bound = ptr_bound;
            if (ptr_bound) {
                if (off <= 2047) {
                    e_addi(rreg(ptr_idx), X_TP, off);
                } else {
                    e_li(X_T3, off);
                    e_add(rreg(ptr_idx), X_TP, X_T3);
                }
            }
        }
        l = pc_label_for(pc);
        if (rcc_repass || label_off_get(l) < 0)
            bind_label(l);
        if (fast_entry >= 0 && pc <= fast_entry + 1)
            continue;
        if (pc == skip_arg)
            continue;
        if (tail_pc >= 0 && pc == tail_pc + 1)
            continue;
        if (call_fuse_pc >= 0 && pc == call_fuse_pc) {
            e_call(func_label_for(ir_a(pc)));
            continue;
        }
        if (tail_pc >= 0 && pc == tail_pc) {
            rv32_fused_arg_insn(pc, X_A0, tail_sub_v,
                                tail_sub_v >= 0 ? X_A0 : -1);
            continue;
        }
        if (rv32_try_fused_arg(fid, pc)) {
            skip_arg = pc + 1;
            continue;
        }
        if (rv32_ptr_active && ir_op(pc) == R_INC &&
            ir_a(pc) == rv32_ptr_idx && ir_d(pc) == rv32_ptr_idx) {
            if (rv32_ptr_bound) {
                e_addi(X_T4, X_T4, 4); /* pointer-end loop: index is dead */
                continue;
            }
        }
        emit_insn(fid, pc);
        if (rv32_ptr_active && ir_op(pc) == R_INC &&
            ir_a(pc) == rv32_ptr_idx && ir_d(pc) == rv32_ptr_idx)
            e_addi(X_T4, X_T4, 4);
        if (rv32_ptr_active && pc == rv32_ptr_exit - 1)
            rv32_ptr_active = 0;
        if (rv32_magic_active && rv32_magic_reg >= 0 &&
            pc == rv32_magic_back)
            rv32_magic_active = 0;
    }
    rv32_ptr_active = 0;
    rv32_ptr_bound = 0;
    rv32_magic_active = 0;
    emit_epilogue(fid, frame, save, calls);
}

/* ---- runtime helpers ------------------------------------------------ */

static void emit_string_helpers(void)
{
    int ret, loop;
    if (needs.slen) {
    bind_label(L_slen);
    ret = new_label();
    loop = new_label();
    e_li(X_T0, 0);
    e_branch_to(4, X_A0, X_ZERO, ret);
    e_la_data(X_T1, data_arena);
    e_add(X_T1, X_T1, X_A0);
    e_li(X_T2, mem_size);
    e_sub(X_T2, X_T2, X_A0);
    bind_label(loop);
    e_branch_to(5, X_T0, X_T2, ret);
    e_lbu(X_T3, 0, X_T1);
    e_branch_to(0, X_T3, X_ZERO, ret);
    e_addi(X_T1, X_T1, 1);
    e_addi(X_T0, X_T0, 1);
    e_j(loop);
    bind_label(ret);
    e_mv(X_A0, X_T0);
    e32(enc_i(0, X_ZERO, X_RA, 0, 0x67));
    }

    if (needs.scmp) {
    bind_label(L_scmp);
    {
        int aempty = new_label(), aok = new_label();
        int bempty = new_label(), bok = new_label();
        int minl = new_label(), mind = new_label();
        int l = new_label(), eq = new_label(), diff = new_label(), less = new_label();
        e_li(X_T3, mem_size);
        e_la_data(X_T1, data_arena);
        e_branch_to(4, X_A0, X_ZERO, aempty);
        e_branch_to(5, X_A0, X_T3, aempty);
        e_add(X_T1, X_T1, X_A0);
        e_sub(X_T4, X_T3, X_A0);
        e_j(aok);
        bind_label(aempty);
        e_la(X_T1, rodata_empty);
        e_li(X_T4, 1);
        bind_label(aok);
        e_la_data(X_T2, data_arena);
        e_branch_to(4, X_A1, X_ZERO, bempty);
        e_branch_to(5, X_A1, X_T3, bempty);
        e_add(X_T2, X_T2, X_A1);
        e_sub(X_T5, X_T3, X_A1);
        e_j(bok);
        bind_label(bempty);
        e_la(X_T2, rodata_empty);
        e_li(X_T5, 1);
        bind_label(bok);
        e_branch_to(4, X_T4, X_T5, minl);
        e_mv(X_T3, X_T5);
        e_j(mind);
        bind_label(minl);
        e_mv(X_T3, X_T4);
        bind_label(mind);
        e_li(X_T0, 0);
        bind_label(l);
        e_branch_to(5, X_T0, X_T3, eq);
        e_lbu(X_T4, 0, X_T1);
        e_lbu(X_T5, 0, X_T2);
        e_branch_to(1, X_T4, X_T5, diff);
        e_branch_to(0, X_T4, X_ZERO, eq);
        e_addi(X_T1, X_T1, 1);
        e_addi(X_T2, X_T2, 1);
        e_addi(X_T0, X_T0, 1);
        e_j(l);
        bind_label(diff);
        e_branch_to(6, X_T4, X_T5, less);
        e_li(X_A0, 1);
        e32(enc_i(0, X_ZERO, X_RA, 0, 0x67));
        bind_label(less);
        e_li(X_A0, -1);
        e32(enc_i(0, X_ZERO, X_RA, 0, 0x67));
        bind_label(eq);
        e_li(X_A0, 0);
        e32(enc_i(0, X_ZERO, X_RA, 0, 0x67));
    }
    }

    if (needs.scpy) {
    bind_label(L_scpy);
    {
        int r = new_label(), z = new_label(), src = new_label();
        int l = new_label(), term = new_label(), nn = new_label();
        e_addi(X_SP, X_SP, -32);
        e_sw(X_RA, 28, X_SP);
        e_sw(X_A0, 0, X_SP);
        e_sw(X_A1, 4, X_SP);
        e_sw(X_A2, 8, X_SP);
        e_mv(X_A0, X_A1);
        e_call(L_slen);
        e_mv(X_A3, X_A0);
        e_lw(X_A0, 0, X_SP);
        e_lw(X_A1, 4, X_SP);
        e_lw(X_A2, 8, X_SP);
        e_branch_to(4, X_A0, X_ZERO, r);
        e_li(X_T0, mem_size);
        e_branch_to(5, X_A0, X_T0, r);
        e_branch_to(5, X_ZERO, X_A2, r);
        e_addi(X_T4, X_A2, -1);
        e_branch_to(4, X_T4, X_A3, nn);
        e_mv(X_T4, X_A3);
        bind_label(nn);
        e_la_data(X_T1, data_arena);
        e_branch_to(4, X_A1, X_ZERO, z);
        e_add(X_T1, X_T1, X_A1);
        e_j(src);
        bind_label(z);
        e_li(X_T4, 0);
        bind_label(src);
        e_la_data(X_T2, data_arena);
        e_add(X_T2, X_T2, X_A0);
        e_la_data(X_T6, data_arena);
        e_li(X_T5, mem_size);
        e_add(X_T6, X_T6, X_T5);
        e_li(X_T0, 0);
        bind_label(l);
        e_branch_to(5, X_T0, X_T4, term);
        e_branch_to(7, X_T2, X_T6, r);
        e_lbu(X_T5, 0, X_T1);
        e_sb(X_T5, 0, X_T2);
        e_addi(X_T1, X_T1, 1);
        e_addi(X_T2, X_T2, 1);
        e_addi(X_T0, X_T0, 1);
        e_j(l);
        bind_label(term);
        e_branch_to(7, X_T2, X_T6, r);
        e_sb(X_ZERO, 0, X_T2);
        bind_label(r);
        e_mv(X_A0, X_A3);
        e_lw(X_RA, 28, X_SP);
        e_addi(X_SP, X_SP, 32);
        e32(enc_i(0, X_ZERO, X_RA, 0, 0x67));
    }
    }

    if (needs.scat) {
    bind_label(L_scat);
    {
        int r = new_label(), z = new_label(), src = new_label();
        int l = new_label(), term = new_label(), nn = new_label();
        e_addi(X_SP, X_SP, -48);
        e_sw(X_RA, 44, X_SP);
        e_sw(X_A0, 0, X_SP);
        e_sw(X_A1, 4, X_SP);
        e_sw(X_A2, 8, X_SP);
        e_call(L_slen);
        e_mv(X_A3, X_A0);
        e_lw(X_A1, 4, X_SP);
        e_mv(X_A0, X_A1);
        e_call(L_slen);
        e_mv(X_A4, X_A0);
        e_lw(X_A0, 0, X_SP);
        e_lw(X_A1, 4, X_SP);
        e_lw(X_A2, 8, X_SP);
        e_add(X_A5, X_A3, X_A4);
        e_branch_to(4, X_A0, X_ZERO, r);
        e_li(X_T0, mem_size);
        e_branch_to(5, X_A0, X_T0, r);
        e_addi(X_T4, X_A3, 1);
        e_branch_to(5, X_T4, X_A2, r);
        e_addi(X_T4, X_A2, -1);
        e_sub(X_T4, X_T4, X_A3);
        e_branch_to(4, X_T4, X_A4, nn);
        e_mv(X_T4, X_A4);
        bind_label(nn);
        e_la_data(X_T1, data_arena);
        e_branch_to(4, X_A1, X_ZERO, z);
        e_add(X_T1, X_T1, X_A1);
        e_j(src);
        bind_label(z);
        e_li(X_T4, 0);
        bind_label(src);
        e_la_data(X_T2, data_arena);
        e_add(X_T2, X_T2, X_A0);
        e_add(X_T2, X_T2, X_A3);
        e_la_data(X_T6, data_arena);
        e_li(X_T5, mem_size);
        e_add(X_T6, X_T6, X_T5);
        e_li(X_T0, 0);
        bind_label(l);
        e_branch_to(5, X_T0, X_T4, term);
        e_branch_to(7, X_T2, X_T6, r);
        e_lbu(X_T5, 0, X_T1);
        e_sb(X_T5, 0, X_T2);
        e_addi(X_T1, X_T1, 1);
        e_addi(X_T2, X_T2, 1);
        e_addi(X_T0, X_T0, 1);
        e_j(l);
        bind_label(term);
        e_branch_to(7, X_T2, X_T6, r);
        e_sb(X_ZERO, 0, X_T2);
        bind_label(r);
        e_mv(X_A0, X_A5);
        e_lw(X_RA, 44, X_SP);
        e_addi(X_SP, X_SP, 48);
        e32(enc_i(0, X_ZERO, X_RA, 0, 0x67));
    }
    }

    if (needs.atoi) {
    bind_label(L_atoi);
    {
        int zero = new_label(), skip = new_label(), s1 = new_label(), sign = new_label();
        int plus = new_label(), digits = new_label(), l = new_label();
        int fin = new_label(), r = new_label();
        e_branch_to(4, X_A0, X_ZERO, zero);
        e_la_data(X_T1, data_arena);
        e_add(X_T1, X_T1, X_A0);
        e_li(X_T2, mem_size);
        e_sub(X_T2, X_T2, X_A0);
        e_li(X_T0, 0);
        e_li(X_T6, 0);
        bind_label(skip);
        e_branch_to(5, X_T0, X_T2, zero);
        e_lbu(X_T3, 0, X_T1);
        e_li(X_T4, 32);
        e_branch_to(0, X_T3, X_T4, s1);
        e_li(X_T4, 9);
        e_branch_to(1, X_T3, X_T4, sign);
        bind_label(s1);
        e_addi(X_T1, X_T1, 1);
        e_addi(X_T0, X_T0, 1);
        e_j(skip);
        bind_label(sign);
        e_li(X_T4, 45);
        e_branch_to(1, X_T3, X_T4, plus);
        e_li(X_T6, 1);
        e_addi(X_T1, X_T1, 1);
        e_addi(X_T0, X_T0, 1);
        e_j(digits);
        bind_label(plus);
        e_li(X_T4, 43);
        e_branch_to(1, X_T3, X_T4, digits);
        e_addi(X_T1, X_T1, 1);
        e_addi(X_T0, X_T0, 1);
        bind_label(digits);
        e_li(X_T5, 0);
        bind_label(l);
        e_branch_to(5, X_T0, X_T2, fin);
        e_lbu(X_T3, 0, X_T1);
        e_li(X_T4, 48);
        e_branch_to(4, X_T3, X_T4, fin);
        e_li(X_T4, 57);
        e_branch_to(4, X_T4, X_T3, fin);
        e_addi(X_T3, X_T3, -48);
        e_li(X_T4, 10);
        e_mul(X_T5, X_T5, X_T4);
        e_add(X_T5, X_T5, X_T3);
        e_addi(X_T1, X_T1, 1);
        e_addi(X_T0, X_T0, 1);
        e_j(l);
        bind_label(fin);
        e_mv(X_A0, X_T5);
        e_branch_to(0, X_T6, X_ZERO, r);
        e_sub(X_A0, X_ZERO, X_A0);
        bind_label(r);
        e32(enc_i(0, X_ZERO, X_RA, 0, 0x67));
        bind_label(zero);
        e_li(X_A0, 0);
        e32(enc_i(0, X_ZERO, X_RA, 0, 0x67));
    }
    }
}

static void emit_float_helpers(void)
{
    if (needs.fmul) {
    bind_label(L_fmul);
    e_xor(X_T0, X_A0, X_A1);
    e_srai(X_T0, X_T0, 31);
    e_srai(X_T1, X_A0, 31);
    e_xor(X_T2, X_A0, X_T1);
    e_sub(X_T2, X_T2, X_T1);
    e_srai(X_T1, X_A1, 31);
    e_xor(X_T3, X_A1, X_T1);
    e_sub(X_T3, X_T3, X_T1);
    e_slli(X_T4, X_T2, 16); e_srli(X_T4, X_T4, 16);
    e_srli(X_T5, X_T2, 16);
    e_slli(X_T6, X_T3, 16); e_srli(X_T6, X_T6, 16);
    e_srli(X_A2, X_T3, 16);
    e_mul(X_A3, X_T4, X_T6);
    e_mul(X_A4, X_T4, X_A2);
    e_mul(X_A5, X_T5, X_T6);
    e_mul(X_A6, X_T5, X_A2);
    e_srli(X_A7, X_A3, 16);
    e_slli(X_T4, X_A4, 16); e_srli(X_T4, X_T4, 16); e_add(X_A7, X_A7, X_T4);
    e_slli(X_T4, X_A5, 16); e_srli(X_T4, X_T4, 16); e_add(X_A7, X_A7, X_T4);
    e_srli(X_T5, X_A4, 16); e_add(X_A6, X_A6, X_T5);
    e_srli(X_T5, X_A5, 16); e_add(X_A6, X_A6, X_T5);
    e_srli(X_T5, X_A7, 16); e_add(X_A6, X_A6, X_T5);
    e_slli(X_A6, X_A6, 16);
    e_slli(X_A7, X_A7, 16); e_srli(X_A7, X_A7, 16);
    e_or(X_A0, X_A6, X_A7);
    e_xor(X_A0, X_A0, X_T0);
    e_sub(X_A0, X_A0, X_T0);
    e32(enc_i(0, X_ZERO, X_RA, 0, 0x67));
    }

    if (needs.fdiv) {
    bind_label(L_fdiv);
    {
        int nz = new_label(), negmax = new_label(), clamp = new_label();
        int loop = new_label(), done = new_label(), sub = new_label(), nosub = new_label();
        int posmax = new_label();
        e_branch_to(1, X_A1, X_ZERO, nz);
        e_branch_to(4, X_A0, X_ZERO, negmax);
        e_li(X_A0, 2147483647);
        e32(enc_i(0, X_ZERO, X_RA, 0, 0x67));
        bind_label(negmax);
        e_li(X_A0, -2147483647 - 1);
        e32(enc_i(0, X_ZERO, X_RA, 0, 0x67));
        bind_label(nz);
        e_xor(X_T0, X_A0, X_A1);
        e_srai(X_T0, X_T0, 31);
        e_srai(X_T1, X_A0, 31);
        e_xor(X_T2, X_A0, X_T1);
        e_sub(X_T2, X_T2, X_T1);
        e_srai(X_T1, X_A1, 31);
        e_xor(X_T3, X_A1, X_T1);
        e_sub(X_T3, X_T3, X_T1);
        e_divu(X_T4, X_T2, X_T3);
        e_remu(X_T5, X_T2, X_T3);
        e_li(X_T6, 32767);
        e_branch_to(4, X_T6, X_T4, clamp);
        e_li(X_A2, 0);
        e_li(X_A3, 0);
        bind_label(loop);
        e_li(X_A4, 16);
        e_branch_to(5, X_A3, X_A4, done);
        e_srli(X_A5, X_T5, 31);
        e_slli(X_T5, X_T5, 1);
        e_branch_to(1, X_A5, X_ZERO, sub);
        e_branch_to(6, X_T5, X_T3, nosub);
        bind_label(sub);
        e_sub(X_T5, X_T5, X_T3);
        e_li(X_A4, 15);
        e_sub(X_A4, X_A4, X_A3);
        e_li(X_A5, 1);
        e_sll(X_A5, X_A5, X_A4);
        e_or(X_A2, X_A2, X_A5);
        bind_label(nosub);
        e_addi(X_A3, X_A3, 1);
        e_j(loop);
        bind_label(done);
        e_slli(X_T4, X_T4, 16);
        e_or(X_A0, X_T4, X_A2);
        e_xor(X_A0, X_A0, X_T0);
        e_sub(X_A0, X_A0, X_T0);
        e32(enc_i(0, X_ZERO, X_RA, 0, 0x67));
        bind_label(clamp);
        e_branch_to(0, X_T0, X_ZERO, posmax);
        e_li(X_A0, -2147483647 - 1);
        e32(enc_i(0, X_ZERO, X_RA, 0, 0x67));
        bind_label(posmax);
        e_li(X_A0, 2147483647);
        e32(enc_i(0, X_ZERO, X_RA, 0, 0x67));
    }
    }

    if (needs.fix || needs.fixn0) {
    bind_label(L_fix);
    e_li(X_A1, 1);
    {
        int body = new_label();
        e_j(body);
        bind_label(L_fixn0);
        e_li(X_A1, 0);
        bind_label(body);
    }
    {
        int pos = new_label(), dig = new_label(), trim = new_label();
        int emit = new_label(), done = new_label();
        e_addi(X_SP, X_SP, -32);
        e_sw(X_RA, 28, X_SP);
        e_sw(X_A1, 4, X_SP);
        e_sw(X_A0, 0, X_SP);
        e_lw(X_T0, 0, X_SP);
        e_branch_to(5, X_T0, X_ZERO, pos);
        e_li(X_T0, 45);
        e_sb(X_T0, 16, X_SP);
        e_li(X_A0, 1); e_addi(X_A1, X_SP, 16); e_li(X_A2, 1); e_li(X_A7, 1); e_ecall();
        e_lw(X_T0, 0, X_SP);
        e_sub(X_T0, X_ZERO, X_T0);
        e_sw(X_T0, 0, X_SP);
        bind_label(pos);
        e_lw(X_T0, 0, X_SP);
        e_srli(X_A0, X_T0, 16);
        e_call(L_pin);
        e_li(X_T0, 46);
        e_sb(X_T0, 16, X_SP);
        e_li(X_A0, 1); e_addi(X_A1, X_SP, 16); e_li(X_A2, 1); e_li(X_A7, 1); e_ecall();
        e_lw(X_T0, 0, X_SP);
        e_slli(X_T0, X_T0, 16); e_srli(X_T0, X_T0, 16);
        e_li(X_T1, 10000);
        e_mul(X_T0, X_T0, X_T1);
        e_li(X_T1, 32768);
        e_add(X_T0, X_T0, X_T1);
        e_srli(X_T0, X_T0, 16);
        e_sw(X_T0, 8, X_SP);
        e_li(X_T1, 10);
        e_li(X_T3, 3);
        bind_label(dig);
        e_remu(X_T4, X_T0, X_T1);
        e_addi(X_T4, X_T4, 48);
        e_addi(X_T5, X_SP, 12);
        e_add(X_T5, X_T5, X_T3);
        e_sb(X_T4, 0, X_T5);
        e_divu(X_T0, X_T0, X_T1);
        e_addi(X_T3, X_T3, -1);
        e_branch_to(5, X_T3, X_ZERO, dig);
        e_li(X_T3, 4);
        bind_label(trim);
        e_li(X_T4, 1);
        e_branch_to(5, X_T4, X_T3, emit);
        e_addi(X_T5, X_SP, 12);
        e_add(X_T5, X_T5, X_T3);
        e_addi(X_T5, X_T5, -1);
        e_lbu(X_T4, 0, X_T5);
        e_li(X_T6, 48);
        e_branch_to(1, X_T4, X_T6, emit);
        e_addi(X_T3, X_T3, -1);
        e_j(trim);
        bind_label(emit);
        e_addi(X_A1, X_SP, 12);
        e_mv(X_A2, X_T3);
        e_li(X_A0, 1); e_li(X_A7, 1); e_ecall();
        e_lw(X_T4, 4, X_SP);
        e_branch_to(0, X_T4, X_ZERO, done);
        e_li(X_T0, 10);
        e_sb(X_T0, 16, X_SP);
        e_li(X_A0, 1); e_addi(X_A1, X_SP, 16); e_li(X_A2, 1); e_li(X_A7, 1); e_ecall();
        bind_label(done);
        e_lw(X_RA, 28, X_SP);
        e_addi(X_SP, X_SP, 32);
        e32(enc_i(0, X_ZERO, X_RA, 0, 0x67));
    }
    }

    if (needs.fixn) {
    bind_label(L_fixn);
    {
        int d0 = new_label(), d4 = new_label(), dok = new_label();
        int pos = new_label(), nocarry = new_label(), nosign = new_label();
        int done = new_label(), digits = new_label();
        e_addi(X_SP, X_SP, -48);
        e_sw(X_RA, 44, X_SP);
        e_sw(X_A0, 0, X_SP);
        e_sw(X_A1, 4, X_SP);
        e_branch_to(4, X_A1, X_ZERO, d0);
        e_li(X_T0, 4);
        e_branch_to(4, X_T0, X_A1, d4);
        e_j(dok);
        bind_label(d0);
        e_li(X_A1, 0);
        e_sw(X_A1, 4, X_SP);
        e_j(dok);
        bind_label(d4);
        e_li(X_A1, 4);
        e_sw(X_A1, 4, X_SP);
        bind_label(dok);
        e_lw(X_T0, 0, X_SP);
        e_li(X_T5, 0);
        e_branch_to(5, X_T0, X_ZERO, pos);
        e_li(X_T5, 1);
        e_sub(X_T0, X_ZERO, X_T0);
        e_sw(X_T0, 0, X_SP);
        bind_label(pos);
        e_sw(X_T5, 28, X_SP);
        e_lw(X_T0, 0, X_SP);
        e_slli(X_T0, X_T0, 16); e_srli(X_T0, X_T0, 16);
        e_lw(X_A1, 4, X_SP);
        e_la(X_T1, rodata_p10);
        e_slli(X_T2, X_A1, 2);
        e_add(X_T1, X_T1, X_T2);
        e_lw(X_T2, 0, X_T1);
        e_mul(X_T0, X_T0, X_T2);
        e_li(X_T3, 32768);
        e_add(X_T0, X_T0, X_T3);
        e_srli(X_T0, X_T0, 16);
        e_lw(X_T4, 0, X_SP);
        e_srli(X_T4, X_T4, 16);
        e_branch_to(4, X_T0, X_T2, nocarry);
        e_sub(X_T0, X_T0, X_T2);
        e_addi(X_T4, X_T4, 1);
        bind_label(nocarry);
        e_sw(X_T4, 8, X_SP);
        e_sw(X_T0, 12, X_SP);
        e_lw(X_T5, 28, X_SP);
        e_branch_to(0, X_T5, X_ZERO, nosign);
        e_li(X_T0, 45);
        e_sb(X_T0, 24, X_SP);
        e_li(X_A0, 1); e_addi(X_A1, X_SP, 24); e_li(X_A2, 1); e_li(X_A7, 1); e_ecall();
        bind_label(nosign);
        e_lw(X_A0, 8, X_SP);
        e_call(L_pin);
        e_lw(X_T3, 4, X_SP);
        e_branch_to(0, X_T3, X_ZERO, done);
        e_li(X_T0, 46);
        e_sb(X_T0, 24, X_SP);
        e_li(X_A0, 1); e_addi(X_A1, X_SP, 24); e_li(X_A2, 1); e_li(X_A7, 1); e_ecall();
        e_lw(X_T3, 4, X_SP);
        e_addi(X_T3, X_T3, -1);
        e_lw(X_T0, 12, X_SP);
        e_li(X_T1, 10);
        bind_label(digits);
        e_remu(X_T2, X_T0, X_T1);
        e_addi(X_T2, X_T2, 48);
        e_addi(X_T4, X_SP, 16);
        e_add(X_T4, X_T4, X_T3);
        e_sb(X_T2, 0, X_T4);
        e_divu(X_T0, X_T0, X_T1);
        e_addi(X_T3, X_T3, -1);
        e_branch_to(5, X_T3, X_ZERO, digits);
        e_lw(X_A2, 4, X_SP);
        e_addi(X_A1, X_SP, 16);
        e_li(X_A0, 1); e_li(X_A7, 1); e_ecall();
        bind_label(done);
        e_lw(X_RA, 44, X_SP);
        e_addi(X_SP, X_SP, 48);
        e32(enc_i(0, X_ZERO, X_RA, 0, 0x67));
    }
    }
}


/* capture(path, buf, cap): run a program with its stdout on a pipe and read
 * up to cap bytes back.  fd 1 is moved for the spawn (the child inherits it)
 * and restored immediately afterwards. */
static void emit_capture_helper(void)
{
    int loop, done, childfail, fail, ret;
    bind_label(L_capture);
    loop = new_label();
    done = new_label();
    childfail = new_label();
    fail = new_label();
    ret = new_label();
    e_addi(X_SP, X_SP, -32);
    e_sw(X_RA, 28, X_SP);
    e_sw(X_A0, 0, X_SP);                 /* path */
    e_sw(X_A1, 4, X_SP);                 /* buf  */
    e_sw(X_A2, 8, X_SP);                 /* cap  */
    e_addi(X_A0, X_SP, 16);              /* &fds */
    e_li(X_A7, 28); e_ecall();           /* pipe */
    e_branch_to(4, X_A0, X_ZERO, fail);
    e_li(X_A0, 1); e_li(X_A7, 35); e_ecall();          /* dup(1) */
    e_sw(X_A0, 12, X_SP);
    e_lw(X_A0, 20, X_SP); e_li(X_A1, 1); e_li(X_A7, 29); e_ecall();
    e_lw(X_A0, 20, X_SP); e_li(X_A7, 5); e_ecall();    /* close(write end) */
    e_lw(X_A0, 0, X_SP); e_li(X_A1, 0); e_li(X_A2, 0); e_li(X_A7, 3); e_ecall();
    e_sw(X_A0, 24, X_SP);                /* pid */
    e_lw(X_A0, 12, X_SP); e_li(X_A1, 1); e_li(X_A7, 29); e_ecall();
    e_lw(X_A0, 12, X_SP); e_li(X_A7, 5); e_ecall();    /* restore fd 1 */
    e_lw(X_A0, 24, X_SP);
    e_branch_to(4, X_A0, X_ZERO, childfail);
    e_li(X_T0, 0);
    bind_label(loop);
    e_lw(X_T1, 8, X_SP);
    e_branch_to(5, X_T0, X_T1, done);    /* n >= cap */
    e_lw(X_A0, 16, X_SP);
    e_lw(X_A1, 4, X_SP); e_add(X_A1, X_A1, X_T0);
    e_lw(X_A2, 8, X_SP); e_sub(X_A2, X_A2, X_T0);
    e_li(X_A7, 2); e_ecall();            /* read */
    e_branch_to(5, X_ZERO, X_A0, done);  /* r <= 0 */
    e_add(X_T0, X_T0, X_A0);
    e_j(loop);
    bind_label(done);
    e_lw(X_A0, 16, X_SP); e_li(X_A7, 5); e_ecall();
    e_lw(X_A0, 24, X_SP); e_li(X_A7, 12); e_ecall();
    e_mv(X_A0, X_T0);
    e_j(ret);
    bind_label(childfail);
    e_lw(X_A0, 16, X_SP); e_li(X_A7, 5); e_ecall();
    e_lw(X_A0, 24, X_SP);
    e_j(ret);
    bind_label(fail);
    e_li(X_A0, -1);
    bind_label(ret);
    e_lw(X_RA, 28, X_SP);
    e_addi(X_SP, X_SP, 32);
    e32(enc_i(0, X_ZERO, X_RA, 0, 0x67));
}

static void emit_int_print_helpers(void)
{
    if (needs.pint) {
        bind_label(L_pi);
        e_li(X_A1, 1);
        e_j(L_picommon);
    }
    if (needs.pin) {
        bind_label(L_pin);
        e_li(X_A1, 0);
    }
    bind_label(L_picommon);
    {
        int pos = new_label(), digit = new_label(), sign = new_label();
        int nowrap = new_label();
        e_addi(X_SP, X_SP, -32);
        e_sw(X_RA, 28, X_SP);
        e_sw(X_A1, 24, X_SP);
        e_mv(X_T0, X_A0);
        e_addi(X_T1, X_SP, 20);
        e_li(X_T2, 0);
        e_branch_to(5, X_T0, X_ZERO, pos);      /* bge t0, zero, pos */
        e_li(X_T2, 1);
        e_sub(X_T0, X_ZERO, X_T0);
        bind_label(pos);
        e_li(X_T3, 10);
        e_mv(X_T4, X_T1);
        bind_label(digit);
        e_remu(X_T5, X_T0, X_T3);
        e_addi(X_T5, X_T5, 48);
        e_addi(X_T4, X_T4, -1);
        e_sb(X_T5, 0, X_T4);
        e_divu(X_T0, X_T0, X_T3);
        e_branch_to(1, X_T0, X_ZERO, digit);    /* bne t0, zero, digit */
        e_branch_to(0, X_T2, X_ZERO, sign);     /* beq t2, zero, sign */
        e_addi(X_T4, X_T4, -1);
        e_li(X_T5, 45);
        e_sb(X_T5, 0, X_T4);
        bind_label(sign);
        e_lw(X_T6, 24, X_SP);
        e_branch_to(0, X_T6, X_ZERO, nowrap);   /* beq t6, zero, nowrap */
        e_li(X_T5, 10);
        e_sb(X_T5, 0, X_T1);
        e_addi(X_T1, X_T1, 1);
        bind_label(nowrap);
        e_sub(X_A2, X_T1, X_T4);
        e_mv(X_A1, X_T4);
        e_li(X_A0, 1);
        e_li(X_A7, 1);
        e_ecall();
        e_lw(X_RA, 28, X_SP);
        e_addi(X_SP, X_SP, 32);
        e32(enc_i(0, X_ZERO, X_RA, 0, 0x67));
    }
}

static void emit_helpers(void)
{
    if (needs.capture)
        emit_capture_helper();
    if (needs.bounds) {
        bind_label(L_bounds);
        e_la(X_A1, rodata_msg);
        e_li(X_A2, 7);
        e_li(X_A0, 1);
        e_li(X_A7, 1);
        e_ecall();
        e_li(X_A0, 1);
        e_li(X_A7, 0);
        e_ecall();
    }

    if (needs.callr) {
        int i;
        bind_label(L_callr);
        e_la(X_T3, data_callr_target);
        e_lw(X_T5, 0, X_T3);
        for (i = 0; i < nfunc; i++) {
            int next = new_label();
            e_addi(X_T5, X_T5, -1);
            e_branch_to(1, X_T5, X_ZERO, next);  /* bne target, zero, next */
            e_j(func_label_for(i));
            bind_label(next);
        }
        e_call(L_bounds);
    }
    if (needs.pint || needs.pin)
        emit_int_print_helpers();
    if (needs.print_str) {
        bind_label(L_par);
        {
            int ret = new_label(), loop = new_label(), done = new_label();
            e_branch_to(4, X_A0, X_ZERO, ret);      /* blt a0, zero, ret */
            e_addi(X_SP, X_SP, -16);
            e_sw(X_RA, 12, X_SP);
            e_la_data(X_T1, data_arena);
            e_add(X_T1, X_T1, X_A0);
            e_li(X_T2, mem_size);
            e_sub(X_T2, X_T2, X_A0);
            e_mv(X_T3, X_T1);
            e_li(X_T4, 0);
            bind_label(loop);
            e_branch_to(5, X_T4, X_T2, done);       /* bge t4, t2, done */
            e_lbu(X_T5, 0, X_T1);
            e_branch_to(0, X_T5, X_ZERO, done);     /* beq t5, zero, done */
            e_addi(X_T1, X_T1, 1);
            e_addi(X_T4, X_T4, 1);
            e_j(loop);
            bind_label(done);
            e_mv(X_A1, X_T3);
            e_mv(X_A2, X_T4);
            e_li(X_A0, 1);
            e_li(X_A7, 1);
            e_ecall();
            e_lw(X_RA, 12, X_SP);
            e_addi(X_SP, X_SP, 16);
            bind_label(ret);
            e32(enc_i(0, X_ZERO, X_RA, 0, 0x67));
        }
    }
    emit_string_helpers();
    emit_float_helpers();
}

/* ---- layout, ELF and LZ4TOS ----------------------------------------- */

static void emit_rodata(void)
{
    static const uint8_t msg[] = "bounds\n";
    static const uint8_t zero = 0;
    static const int32_t p10[5] = { 1, 10, 100, 1000, 10000 };
    int i;

    while (text_len & 3)
        e_bytes(&zero, 1);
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
    for (i = 0; i < 5; i++)
        e32((uint32_t)p10[i]);
}

static void emit_rir_args_copy(void)
{
    int loop = new_label(), done = new_label();
    int copy = new_label(), copy_done = new_label(), more = new_label();
    int capped = new_label();

    /* On entry A0=argc, A1=argv from the initial stack.  Reserve an argv
     * table at arena[arg_table_off..] and copy each argument string after it so
     * the script sees ordinary arena string offsets. */
    e_mv(X_A2, X_A1);                 /* argv */
    e_mv(X_T0, X_A0);                 /* argc, capped to table size */
    e_li(X_T1, RCC_ARG_MAX);
    e_branch_to(6, X_T0, X_T1, capped); /* bltu argc, max, capped */
    e_mv(X_T0, X_T1);
    bind_label(capped);
    e_mv(X_T1, X_T0);                 /* T1 = capped argc */
    e_li(X_T0, 0);                    /* T0 = i */
    e_la_data(X_T2, data_arena);
    e_li(X_T3, arg_table_off);
    e_add(X_T3, X_T2, X_T3);          /* T3 = arena + table offset */
    e_li(X_T4, arg_table_off + RCC_ARG_MAX * 4); /* T4 = next string offset */
    e_li(X_T5, arg_area_end);         /* T5 = arena cap end */
    bind_label(loop);
    e_branch_to(5, X_T0, X_T1, done); /* bge i, count, done */
    e_slli(X_T6, X_T0, 2);
    e_add(X_T6, X_A2, X_T6);
    e_lw(X_A3, 0, X_T6);              /* src = argv[i] */
    e_branch_to(5, X_T4, X_T5, done); /* bge dst, cap, done */
    e_slli(X_T6, X_T0, 2);
    e_add(X_T6, X_T3, X_T6);
    e_sw(X_T4, 0, X_T6);              /* table[i] = dst offset */
    e_add(X_T6, X_T2, X_T4);          /* dst ptr */
    bind_label(copy);
    e_lbu(X_A4, 0, X_A3);
    e_branch_to(5, X_T4, X_T5, copy_done);
    e_sb(X_A4, 0, X_T6);
    e_addi(X_A3, X_A3, 1);
    e_addi(X_T6, X_T6, 1);
    e_addi(X_T4, X_T4, 1);
    e_branch_to(1, X_A4, X_ZERO, more); /* if byte != 0, continue */
    e_j(copy_done);
    bind_label(more);
    e_j(copy);
    bind_label(copy_done);
    e_addi(X_T0, X_T0, 1);
    e_j(loop);
    bind_label(done);
}

static void rcc_arch_relax_branches(void)
{
    int pc;
    for (pc = 0; pc < nir; pc++) {
        int op = ir_op(pc);
        int target;
        if (op == R_JZ)
            target = ir_b(pc);
        else if (op >= R_JLT && op <= R_JNE_I)
            target = ir_c(pc);
        else
            continue;
        if (target < 0 || target >= nir)
            continue;
        if (pc_label[pc] == PC_LABEL_NONE ||
            pc_label[target] == PC_LABEL_NONE)
            continue;
        {
            int sl = PC_LABEL_GET(pc);
            int tl = PC_LABEL_GET(target);
            int off;
            if (label_off_get(sl) < 0 || label_off_get(tl) < 0)
                continue;
            off = label_off_get(tl) - label_off_get(sl);
            if (off >= -4096 && off <= 4094)
                pc_label[pc] = (label_ref_t)((unsigned)pc_label[pc] |
                                             PC_LABEL_SHORT_BIT);
        }
    }
}

void rcc_arch_emit_body(void)
{
    int i, halt;
    text_len = 0;
    halt = new_label();
    e_la(X_TP, data_g);
    /* TinyOS exec enters with [argc][argv..][NULL] on the stack. */
    e_lw(X_A0, 0, X_SP);
    e_addi(X_A1, X_SP, 4);
    e_la_data(X_T3, data_rir_argc);
    e_sw(X_A0, 0, X_T3);
    if (needs.argv)
        emit_rir_args_copy();
    if (v2_mode) {
        e_la(X_T3, data_v2_sp);
        e_li(X_T5, v2_stack_base);
        e_sw(X_T5, 0, X_T3);
        e_la(X_T3, data_v2_fb);
        e_sw(X_T5, 0, X_T3);
    }
    e_call(func_label_for(main_fid));
    e_li(X_A7, 0);
    e_ecall();
    bind_label(halt);
    e_j(halt);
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
    L_par = new_label();
    L_scmp = new_label();
    L_slen = new_label();
    L_scpy = new_label();
    L_scat = new_label();
    L_atoi = new_label();
    L_callr = new_label();
    L_fmul = new_label();
    L_fdiv = new_label();
    L_fix = new_label();
    L_fixn0 = new_label();
    L_fixn = new_label();
    rodata_msg = new_label();
    rodata_p10 = new_label();
    rodata_empty = new_label();
    L_capture = new_label();
}

int rcc_arch_data_align(void) { return 16; }
int rcc_arch_machine(void) { return 243; }   /* EM_RISCV */
uint32_t rcc_arch_flags(void) { return 0; }
int rcc_arch_labels(void) { return label_next; }

#else
typedef int rcc_rv32_backend_not_selected;
int rcc_arch_labels(void) { return 0; }
#endif
