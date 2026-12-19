#include "lib.h"

/* Pointer arithmetic, array/pointer equivalence, multi-level pointers,
 * multidimensional array addressing, pointer comparison and struct pointers. */

struct Rec {
    int id;
    int vals[4];
};

static int fold(int h, unsigned int v)
{
    return (int)((unsigned int)h * 131u + v);
}

static void swap_ints(int *a, int *b)
{
    int t = *a;
    *a = *b;
    *b = t;
}

static int sum_row(const int *p, int n)
{
    int s = 0;

    while (n-- > 0)
        s += *p++;
    return s;
}

static void reverse(int *p, int n)
{
    int *q = p + n - 1;

    while (p < q) {
        swap_ints(p, q);
        p++;
        q--;
    }
}

static int matrix_trace(int (*m)[4], int rows)
{
    int i, s = 0;

    for (i = 0; i < rows; i++)
        s += m[i][i] + m[i][rows - 1 - i];
    return s;
}

static int rec_sum(struct Rec *r)
{
    struct Rec *p = r;
    int s = 0;

    while (p->id != 0) {
        s += p->id * 9 + p->vals[0] + p->vals[3];
        p++;
    }
    return s;
}

int main(void)
{
    int a[12];
    int *p, *q;
    int **pp;
    int *pa;
    int m[4][4];
    int (*rowp)[4];
    struct Rec recs[3];
    char text[] = "pointer";
    const char *cs = text;
    int h = 0;
    int i;
    int v;

    for (i = 0; i < 12; i++)
        a[i] = i * i - 5 * i + 3;

    p = &a[0];
    q = &a[11];
    h = fold(h, (unsigned int)(q - p));
    h = fold(h, (unsigned int)(p - q));
    h = fold(h, (unsigned int)*p);
    h = fold(h, (unsigned int)*(p + 5));
    h = fold(h, (unsigned int)*(q - 3));
    h = fold(h, (unsigned int)(p < q));
    h = fold(h, (unsigned int)(q > p));
    h = fold(h, (unsigned int)(p == &a[0]));
    h = fold(h, (unsigned int)(q != &a[3]));

    reverse(a, 12);
    h = fold(h, (unsigned int)sum_row(a, 12));
    for (i = 0; i < 12; i++)
        h = fold(h, (unsigned int)a[i]);
    swap_ints(&a[2], &a[9]);
    h = fold(h, (unsigned int)a[2]);
    h = fold(h, (unsigned int)a[9]);
    printf("ptr arith %d\n", h);

    v = 42;
    p = &v;
    pp = &p;
    **pp += 8;
    h = fold(h, (unsigned int)v);
    *pp = &a[4];
    **pp = **pp * 3 + 1;
    h = fold(h, (unsigned int)a[4]);
    pa = a;
    h = fold(h, (unsigned int)pa[3]);
    h = fold(h, (unsigned int)*(pa + 6));
    pa += 2;
    h = fold(h, (unsigned int)pa[-1]);
    h = fold(h, (unsigned int)pa[2]);
    printf("ptr levels %d\n", h);

    h = 0;
    for (i = 0; i < 4; i++) {
        int j;
        for (j = 0; j < 4; j++)
            m[i][j] = i * 10 + j * 3 - i * j;
    }
    rowp = m;
    h = fold(h, (unsigned int)matrix_trace(m, 4));
    h = fold(h, (unsigned int)rowp[2][3]);
    h = fold(h, (unsigned int)(*(rowp + 1))[1]);
    h = fold(h, (unsigned int)(*(*(rowp + 3) + 2)));
    for (i = 0; i < 4; i++) {
        int *rp = &m[i][0];
        h = fold(h, (unsigned int)sum_row(rp, 4));
    }
    printf("ptr matrix %d\n", h);

    h = 0;
    for (i = 0; i < 3; i++) {
        recs[i].id = (i == 2) ? 0 : i + 1;
        recs[i].vals[0] = i * 3;
        recs[i].vals[1] = i * 5;
        recs[i].vals[2] = i * 7;
        recs[i].vals[3] = i * 11 - 4;
    }
    h = fold(h, (unsigned int)rec_sum(recs));
    recs[1].vals[1] = recs[0].vals[3] + recs[2].vals[0];
    h = fold(h, (unsigned int)recs[1].vals[1]);
    {
        int *ip = &recs[1].vals[0];
        ip[2] += ip[1];
        h = fold(h, (unsigned int)recs[1].vals[2]);
    }
    printf("ptr struct %d\n", h);

    h = 0;
    for (i = 0; text[i]; i++)
        h = fold(h, (unsigned int)(unsigned char)cs[i]);
    h = fold(h, (unsigned int)(cs - text));
    p = (int *)0;
    h = fold(h, (unsigned int)(p == 0));
    h = fold(h, (unsigned int)(p != (int *)text));
    printf("ptr strings %d\n", h);

    return 0;
}
