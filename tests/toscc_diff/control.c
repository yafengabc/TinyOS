#include "lib.h"

/* Control flow: nested loops, break/continue, do/while, goto, switch
 * fallthrough, short-circuit side effects, comma and nested conditionals. */

static int side_count;

static int bump(int v)
{
    side_count += v;
    return v;
}

static int fold(int h, int v)
{
    return (int)((unsigned int)h * 131u + (unsigned int)v);
}

static int loop_nest(int n)
{
    int i, j, s = 0;

    for (i = 0; i < n; i++) {
        if (i == 4)
            continue;
        for (j = 0; j < n; j++) {
            if (j > i + 2)
                break;
            if ((i + j) % 5 == 0)
                continue;
            s += i * 13 + j * 7 + 1;
        }
        if (s > 1000000)
            break;
    }
    return s;
}

static int goto_exit(int n)
{
    int i, j, s = 0;

    for (i = 0; i < n; i++) {
        for (j = 0; j < n; j++) {
            s += i * j;
            if (i == 17 && j == 9)
                goto found;
        }
    }
found:
    return s + i * 1000 + j;
}

static int switch_chain(int x)
{
    int r = 0;

    switch (x & 15) {
    case 0:
        r += 1;
        /* fall through */
    case 1:
        r += 2;
        break;
    case 2:
    case 3:
        r += 10;
        /* fall through */
    case 4:
        r += 20;
        break;
    case 5:
        r = 55;
        goto out;
    case 6:
        r = -6;
        break;
    case 7:
        r = 7;
        break;
    case 8:
        r = 8;
        break;
    default:
        r = 100 + (x & 15);
        break;
    }
out:
    return r;
}

static int state_machine(int n)
{
    int state = 0;
    int acc = 0;
    int i = 0;

    while (i < n) {
        switch (state) {
        case 0:
            acc += i * 3;
            state = (i & 1) ? 1 : 2;
            break;
        case 1:
            acc ^= i * 7;
            state = (i % 3 == 0) ? 2 : 0;
            break;
        default:
            acc -= i;
            state = 0;
            break;
        }
        i++;
    }
    return acc;
}

static int shortcircuit(void)
{
    int r = 0;

    side_count = 0;
    if (0 && bump(3))
        r += 1;
    if (1 || bump(5))
        r += 2;
    if (1 && bump(7))
        r += 4;
    if (0 || bump(11))
        r += 8;
    r += (side_count == 18) ? 16 : 32;
    r += (0 ? bump(100) : bump(13));
    r += (1 ? bump(17) : bump(200));
    return r;
}

int main(void)
{
    int h = 0;
    int i;
    int a, b, c;

    h = fold(h, loop_nest(40));
    h = fold(h, loop_nest(7));
    h = fold(h, goto_exit(50));
    h = fold(h, goto_exit(3));
    printf("control loops %d\n", h);

    h = 0;
    for (i = -20; i < 40; i++)
        h = fold(h, switch_chain(i));
    h = fold(h, state_machine(100));
    h = fold(h, state_machine(37));
    printf("control switch %d\n", h);

    h = 0;
    a = 0;
    b = 10;
    do {
        a += b;
        b -= 3;
    } while (b > -10);
    h = fold(h, a);
    h = fold(h, b);

    c = 0;
    i = 1;
    while (i <= 100) {
        c += i;
        i++;
    }
    h = fold(h, c);

    for (i = 0;; i++) {
        if (i * i > 500)
            break;
    }
    h = fold(h, i);

    /* Comma operator: left evaluated, right is the result. */
    a = 1;
    b = 2;
    c = (a += 3, b += 4, a + b);
    h = fold(h, c);
    h = fold(h, a);
    h = fold(h, b);

    /* Nested ternary. */
    for (i = -5; i <= 5; i++) {
        int t = i < -2 ? -1 : (i > 2 ? 2 : (i == 0 ? 100 : 0));
        h = fold(h, t);
    }
    printf("control misc %d\n", h);

    h = 0;
    h = fold(h, shortcircuit());
    h = fold(h, side_count);
    /* Side effects in a condition must run exactly when evaluated. */
    side_count = 5;
    i = 0;
    while (i < 4 && side_count++ < 10)
        i++;
    h = fold(h, i);
    h = fold(h, side_count);
    printf("control side %d\n", h);

    return 0;
}
