/* Host harness for user/pt.h: two protothreads must interleave and finish
 * without a stack.  The Go test compiles this with the real header. */
#include <stdio.h>
#include "pt.h"

static int trace[16];
static int ntrace;

struct task {
    struct pt pt;
    int id;
    int step;
    int done;
};

static PT_THREAD(run(struct task *t))
{
    PT_BEGIN(&t->pt);
    for (t->step = 0; t->step < 3; t->step++) {
        trace[ntrace++] = t->id * 10 + t->step;
        PT_YIELD(&t->pt);
    }
    t->done = 1;
    PT_END(&t->pt);
}

int main(void)
{
    struct task a = { .id = 1 };
    struct task b = { .id = 2 };
    int rounds = 0;

    PT_INIT(&a.pt);
    PT_INIT(&b.pt);
    while ((!a.done || !b.done) && rounds++ < 8) {
        run(&a);
        run(&b);
    }

    if (!a.done || !b.done) {
        printf("pt: tasks did not finish\n");
        return 1;
    }
    if (ntrace != 6) {
        printf("pt: %d trace entries, want 6\n", ntrace);
        return 1;
    }
    for (int i = 0; i < 3; i++) {
        if (trace[2 * i] != 10 + i || trace[2 * i + 1] != 20 + i) {
            printf("pt: bad order at %d: %d %d\n", i,
                   trace[2 * i], trace[2 * i + 1]);
            return 1;
        }
    }
    printf("pt: ok (%d rounds)\n", rounds);
    return 0;
}
