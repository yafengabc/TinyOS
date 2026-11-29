# 用无栈 PT 替换协作线程 co（2026-11-29）

```text
commit:            1ebc97a  threads: replace cooperative co_create with
                            stackless protothreads
change:            新增 user/pt.h（PT_BEGIN/PT_WAIT_UNTIL/PT_YIELD/PT_END）；
                   删除 user/thread.c、thread_switch.S、threadtest.c、
                   TOS_THREADS 构建键和 process_stack_guard 的放行分支，
                   删除 configs/x86-threads.conf；swcost 只保留 getpid/yield；
                   goc32 不再链接 thread.c/thread_switch.S。
target/board:      x86 QEMU（swcost）；C3 COM4（accept + kthreadtest）；
                   QEMU rv32/rv32smp/arm（soak）；toscc 五目标编译
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4；LLD 23.1.4；
                   goc32/toscc（本机 bin）
T0:                PASS（go test ./...、go vet）
T1:                PASS 18/18
T2:                PASS QEMU rv32/rv32smp/arm soak 3/3；x86 swcost smoke
T3:                C3 PASS（accept 42/42、kthreadtest/leave/prodcons）；
                   RP2040 / Pico 2 / ATK `NOT RUN`（见 issue #92）
T4:                `NOT RUN`
logs:              build/t-p16*.log（本地，不入库）
```

## 为什么删 co

`co_create` 的栈来自进程堆，内核和 PMP/MPU 都看不见；唯一的保护是库里的
canary + yield 时的 sp 检查。它既没有 `thread_create` 的内核调度/阻塞/抢占，
也没有 PT 的零栈：

```text
thread_create: 有栈、可阻塞、tick 抢占、SMP
PT:            无栈、纯协作、状态机
co:            有栈、纯协作、栈不可见
```

现在 co 的 API、`TOS_THREADS` 配置、x86-threads 镜像和 `threadtest` 都删除；
`user/lib.h` 直接包含 `pt.h`。

## PT 的语法

```c
struct sensor { struct pt pt; int value; };

static PT_THREAD(sensor_task(struct sensor *s))
{
    PT_BEGIN(&s->pt);
    for (;;) {
        PT_WAIT_UNTIL(&s->pt, adc_ready());
        s->value = adc_read(0);
        PT_YIELD(&s->pt);
    }
    PT_END(&s->pt);
}
```

限制写在 `user/pt.h` 里：局部变量要放 state/static；普通函数里不能等待；
没有线程栈和上下文切换；`read/sleep` 必须非阻塞，否则整个 poll 循环停住。

## 验证

```text
host PT harness:
  two protothreads interleave, finish in 4 rounds, "pt: ok"

toscc:
  goc32 -target rv32/esp32c3/rp2040/rp2350/arm 全部编译 PT 样例通过；
  包括 #include "lib.h"（lib.h 现在包含 pt.h）

T0: go test ./...、go vet PASS
T1: 18/18 target 构建
C3 COM4: accept 42/42；kthreadtest all ok；leave -> killed；
         prodcons 32768 B 全量送达
QEMU: rv32/rv32smp/arm soak 3/3；x86 swcost smoke OK
goc32: go test ./...、go build ./... PASS
```

## 没验证什么

- RP2040/Pico 2/ATK 的板级 T3/T4 未跑；`lib.h` 是共享头，仍需按 issue #92
  的清单重刷确认。
- PT 没有新增板级测试程序（避免改变 `/bin` 计数）；目前由 host harness 和
  toscc 编译样例覆盖语法/语义。
- co 删除后，任何仍调用 `co_*` 的旧程序会在编译/链接时报错，这是有意的
  fail-closed；迁移到 `thread_create` 或 `pt.h`。
