package compiler

// softFloatHelperSource is an integer-only binary32 soft-float runtime. It
// uses no floating-point syntax itself, so rv32c can compile it once whenever
// a program uses float/double and call into it from both backends. Values are
// passed and returned as their IEEE-754 binary32 bit patterns in unsigned int.
const softFloatHelperSource = `
int __rvc_sf_is_nan(unsigned int u)
{
    return (u & 0x7F800000u) == 0x7F800000u && (u & 0x007FFFFFu) != 0;
}

int __rvc_sf_is_inf(unsigned int u)
{
    return (u & 0x7FFFFFFFu) == 0x7F800000u;
}

int __rvc_sf_is_zero(unsigned int u)
{
    return (u & 0x7FFFFFFFu) == 0;
}

unsigned int __rvc_sf_zero(int neg)
{
    return neg ? 0x80000000u : 0u;
}

unsigned int __rvc_sf_inf(int neg)
{
    return (neg ? 0x80000000u : 0u) | 0x7F800000u;
}

unsigned int __rvc_sf_shr_sticky(unsigned int v, int n)
{
    unsigned int lost;

    if (n <= 0)
        return v;
    if (n >= 32)
        return v ? 1u : 0u;
    lost = v & ((1u << n) - 1u);
    v = v >> n;
    if (lost)
        v = v | 1u;
    return v;
}

unsigned int __rvc_sf_unpack(unsigned int u, int *ep)
{
    int e;
    unsigned int m;
    int sh;

    e = (int)((u >> 23) & 0xFF);
    m = u & 0x007FFFFFu;
    if (e == 0) {
        *ep = 0;
        if (m == 0)
            return 0;
        sh = 0;
        while (!(m & 0x00800000u)) {
            m = m << 1;
            sh++;
        }
        *ep = 1 - sh;
        return m << 3;
    }
    *ep = e;
    return (m | 0x00800000u) << 3;
}

unsigned int __rvc_sf_finish(unsigned int v, int e, int neg)
{
    unsigned int guard, round, sticky, frac;
    int k;
    unsigned int w, rem, half;
    unsigned int lsb;

    if (v == 0)
        return __rvc_sf_zero(neg);
    while (v & 0xF8000000u) {
        lsb = v & 1u;
        v = v >> 1;
        e++;
        if (lsb)
            v = v | 1u;
    }
    while (!(v & 0x04000000u)) {
        v = v << 1;
        e--;
    }
    guard = v & 4u;
    round = v & 2u;
    sticky = v & 1u;
    frac = v >> 3;
    if (e >= 0xFF)
        return __rvc_sf_inf(neg);
    if (e <= 0) {
        k = 1 - e + 3;
        if (k >= 32)
            return __rvc_sf_zero(neg);
        w = v >> k;
        rem = v & ((1u << k) - 1u);
        half = 1u << (k - 1);
        if (rem > half || (rem == half && (w & 1u)))
            w++;
        return (neg ? 0x80000000u : 0u) | w;
    }
    if (guard && (round || sticky || (frac & 1u))) {
        frac++;
        if (frac == 0x01000000u) {
            frac = frac >> 1;
            e++;
        }
    }
    if (e >= 0xFF)
        return __rvc_sf_inf(neg);
    return (neg ? 0x80000000u : 0u) | ((unsigned int)e << 23) | (frac & 0x007FFFFFu);
}

unsigned int __rvc_sf_addsub(unsigned int ua, unsigned int ub, int sub)
{
    unsigned int va, vb, sum;
    int ea, eb, e, na, nb, neg;

    if (__rvc_sf_is_nan(ua) || __rvc_sf_is_nan(ub))
        return 0x7FC00000u;
    if (sub)
        ub = ub ^ 0x80000000u;
    na = (int)(ua >> 31);
    nb = (int)(ub >> 31);
    if (__rvc_sf_is_inf(ua) || __rvc_sf_is_inf(ub)) {
        if (__rvc_sf_is_inf(ua) && __rvc_sf_is_inf(ub)) {
            if (na != nb)
                return 0x7FC00000u;
            return __rvc_sf_inf(na);
        }
        neg = __rvc_sf_is_inf(ua) ? na : nb;
        return __rvc_sf_inf(neg);
    }
    if (__rvc_sf_is_zero(ua) && __rvc_sf_is_zero(ub))
        return __rvc_sf_zero(sub && na == nb);
    if (__rvc_sf_is_zero(ua))
        return ub;
    if (__rvc_sf_is_zero(ub))
        return ua;
    va = __rvc_sf_unpack(ua, &ea);
    vb = __rvc_sf_unpack(ub, &eb);
    if (ea > eb) {
        e = ea;
        vb = __rvc_sf_shr_sticky(vb, ea - eb);
    } else if (eb > ea) {
        e = eb;
        va = __rvc_sf_shr_sticky(va, eb - ea);
    } else {
        e = ea;
    }
    if (na != nb) {
        if (va == vb)
            return 0u;
        if (va > vb) {
            sum = va - vb;
            neg = na;
        } else {
            sum = vb - va;
            neg = nb;
        }
    } else {
        sum = va + vb;
        neg = na;
    }
    return __rvc_sf_finish(sum, e, neg);
}

unsigned int __rvc_sf_add(unsigned int a, unsigned int b)
{
    return __rvc_sf_addsub(a, b, 0);
}

unsigned int __rvc_sf_sub(unsigned int a, unsigned int b)
{
    return __rvc_sf_addsub(a, b, 1);
}

unsigned int __rvc_sf_neg(unsigned int a)
{
    return a ^ 0x80000000u;
}

unsigned int __rvc_sf_mul(unsigned int ua, unsigned int ub)
{
    unsigned int ma, mb, hi, lo, v, lost;
    int ea, eb, e, s, neg, top;
    unsigned int a0, a1, b0, b1, p0, p1, p2, p3, mid;

    if (__rvc_sf_is_nan(ua) || __rvc_sf_is_nan(ub))
        return 0x7FC00000u;
    neg = (int)((ua ^ ub) >> 31);
    if (__rvc_sf_is_inf(ua) || __rvc_sf_is_inf(ub)) {
        if (__rvc_sf_is_zero(ua) || __rvc_sf_is_zero(ub))
            return 0x7FC00000u;
        return __rvc_sf_inf(neg);
    }
    if (__rvc_sf_is_zero(ua) || __rvc_sf_is_zero(ub))
        return __rvc_sf_zero(neg);
    ma = __rvc_sf_unpack(ua, &ea) >> 3;
    mb = __rvc_sf_unpack(ub, &eb) >> 3;
    a0 = ma & 0xFFFFu;
    a1 = ma >> 16;
    b0 = mb & 0xFFFFu;
    b1 = mb >> 16;
    p0 = a0 * b0;
    p1 = a0 * b1;
    p2 = a1 * b0;
    p3 = a1 * b1;
    mid = (p0 >> 16) + (p1 & 0xFFFFu) + (p2 & 0xFFFFu);
    lo = (mid << 16) | (p0 & 0xFFFFu);
    hi = p3 + (p1 >> 16) + (p2 >> 16) + (mid >> 16);
    top = hi ? 47 : 46;
    s = top - 26;
    v = (lo >> s) | (hi << (32 - s));
    lost = lo & ((1u << s) - 1u);
    if (lost)
        v = v | 1u;
    e = ea + eb - 147 + s;
    return __rvc_sf_finish(v, e, neg);
}

unsigned int __rvc_sf_div(unsigned int ua, unsigned int ub)
{
    unsigned int ma, mb, q, r, v, tmp;
    int ea, eb, e, t, neg, msb, i;

    if (__rvc_sf_is_nan(ua) || __rvc_sf_is_nan(ub))
        return 0x7FC00000u;
    neg = (int)((ua ^ ub) >> 31);
    if (__rvc_sf_is_inf(ua)) {
        if (__rvc_sf_is_inf(ub))
            return 0x7FC00000u;
        return __rvc_sf_inf(neg);
    }
    if (__rvc_sf_is_inf(ub))
        return __rvc_sf_zero(neg);
    if (__rvc_sf_is_zero(ub)) {
        if (__rvc_sf_is_zero(ua))
            return 0x7FC00000u;
        return __rvc_sf_inf(neg);
    }
    if (__rvc_sf_is_zero(ua))
        return __rvc_sf_zero(neg);
    ma = __rvc_sf_unpack(ua, &ea) >> 3;
    mb = __rvc_sf_unpack(ub, &eb) >> 3;
    q = 0;
    r = ma;
    if (r >= mb) {
        r = r - mb;
        q = 1u << 30;
    }
    for (i = 29; i >= 0; i--) {
        r = r << 1;
        if (r >= mb) {
            r = r - mb;
            q = q | (1u << i);
        }
    }
    msb = 0;
    tmp = q;
    tmp = tmp >> 1;
    while (tmp) {
        msb++;
        tmp = tmp >> 1;
    }
    t = msb - 26;
    v = q >> t;
    if ((q & ((1u << t) - 1u)) || r)
        v = v | 1u;
    e = ea - eb + 123 + t;
    return __rvc_sf_finish(v, e, neg);
}

int __rvc_sf_cmp(unsigned int ua, unsigned int ub)
{
    int sa, sb, c;

    if ((ua << 1) == 0 && (ub << 1) == 0)
        return 0;
    sa = (int)(ua >> 31);
    sb = (int)(ub >> 31);
    if (sa != sb)
        return sa ? -1 : 1;
    if (ua == ub)
        return 0;
    c = ua < ub ? -1 : 1;
    return sa ? -c : c;
}

int __rvc_sf_eq(unsigned int a, unsigned int b)
{
    if (__rvc_sf_is_nan(a) || __rvc_sf_is_nan(b))
        return 0;
    return __rvc_sf_cmp(a, b) == 0;
}

int __rvc_sf_ne(unsigned int a, unsigned int b)
{
    if (__rvc_sf_is_nan(a) || __rvc_sf_is_nan(b))
        return 1;
    return __rvc_sf_cmp(a, b) != 0;
}

int __rvc_sf_lt(unsigned int a, unsigned int b)
{
    if (__rvc_sf_is_nan(a) || __rvc_sf_is_nan(b))
        return 0;
    return __rvc_sf_cmp(a, b) < 0;
}

int __rvc_sf_le(unsigned int a, unsigned int b)
{
    if (__rvc_sf_is_nan(a) || __rvc_sf_is_nan(b))
        return 0;
    return __rvc_sf_cmp(a, b) <= 0;
}

int __rvc_sf_gt(unsigned int a, unsigned int b)
{
    if (__rvc_sf_is_nan(a) || __rvc_sf_is_nan(b))
        return 0;
    return __rvc_sf_cmp(a, b) > 0;
}

int __rvc_sf_ge(unsigned int a, unsigned int b)
{
    if (__rvc_sf_is_nan(a) || __rvc_sf_is_nan(b))
        return 0;
    return __rvc_sf_cmp(a, b) >= 0;
}

int __rvc_sf_truthy(unsigned int a)
{
    return (a & 0x7FFFFFFFu) != 0;
}

int __rvc_sf_to_i(unsigned int u)
{
    int e, sh;
    unsigned int m, mag;

    e = (int)((u >> 23) & 0xFF);
    if (e == 0xFF)
        return (int)(u >> 31) ? (int)0x80000000 : (int)0x7FFFFFFF;
    if (e == 0 || e < 127)
        return 0;
    sh = e - 150;
    m = (u & 0x007FFFFFu) | 0x00800000u;
    if (sh >= 8)
        return (int)(u >> 31) ? (int)0x80000000 : (int)0x7FFFFFFF;
    mag = sh >= 0 ? (m << sh) : (m >> (-sh));
    if (u & 0x80000000u) {
        if (mag >= 0x80000000u)
            return (int)0x80000000;
        return -(int)mag;
    }
    if (mag > 0x7FFFFFFFu)
        return (int)0x7FFFFFFF;
    return (int)mag;
}

unsigned int __rvc_sf_to_u(unsigned int u)
{
    int e, sh;
    unsigned int m, mag;

    e = (int)((u >> 23) & 0xFF);
    if (e == 0xFF)
        return 0xFFFFFFFFu;
    if (u & 0x80000000u)
        return 0u;
    if (e == 0 || e < 127)
        return 0u;
    sh = e - 150;
    m = (u & 0x007FFFFFu) | 0x00800000u;
    if (sh >= 9)
        return 0xFFFFFFFFu;
    mag = sh >= 0 ? (m << sh) : (m >> (-sh));
    return mag;
}

unsigned int __rvc_sf_from_mag(unsigned int m, int neg)
{
    if (m == 0)
        return __rvc_sf_zero(neg);
    return __rvc_sf_finish(m, 153, neg);
}

unsigned int __rvc_sf_from_i(int a)
{
    unsigned int m;

    if (a < 0) {
        if (a == (int)0x80000000)
            m = 0x80000000u;
        else
            m = (unsigned int)(-a);
        return __rvc_sf_from_mag(m, 1);
    }
    return __rvc_sf_from_mag((unsigned int)a, 0);
}

unsigned int __rvc_sf_from_u(unsigned int a)
{
    return __rvc_sf_from_mag(a, 0);
}
`
