# 复查：M33 MSP/内核栈竞态的修复（2026-12-02）

```text
commit:            3e37e08（合并后的 main；修复本体 6ccb223 + f3ca8b4）
change:            复查 arm_frame_priv() 把用户帧的 kern_sp 重基线到当前核栈顶；
                   M33 恢复四字展开；screen_mirror_putc 改 trylock
baseline:          f917be2（我上一条：memmove 降序 + ARM gate）
target/config:     build all 默认镜像（18/18）；C3 默认镜像
board/port/image:  ESP32-C3 CH343 COM4（回归）；ATK M33 证据由板侧提供（400+300 cycles）
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4；QEMU 11.1.3；python 3.14.9
host:              Windows / PowerShell
T0:                PASS — vet 干净；go test 全绿（copies harness 仍覆盖四字块）
T1:                PASS — build all 18/18
T2:                PASS — smoke x86/rv32/rv32smp/arm + soak 3/3
T3:                PARTIAL — C3 accept 42/42 + mbench；ATK M33 `NOT RUN`（板侧已验）
T4:                NOT RUN
```

## 复查要点

1. **根因成立**：`plat_prepare_user_frame()` 把 `frame->kern_sp` 固化成“准备帧的
   那个核”的 `CPU_KSTACK_TOP`，而 `sched_pick()` 可以让另一个核跑它；`arm_resume`
   的 `mov sp, r3` 于是把 MSP 设成邻核栈顶 → 两核在同一 16 KiB 块里互相覆盖 →
   穿到池下 `.bss`（`proc_lock`）→ MSTKERR、`pc=0`。和审计里
   `sp=0x2001bf40` 落在 cpu1 块内却被 cpu0 判越界完全吻合。
2. **修法正确**：`arm_frame_priv()` 是 `arm_resume` 的第一条指令、运行在**恢复核**
   上，且每个 resume 都经过它。只对用户帧（EXC_RETURN bit 2 = Thread/PSP）重基线
   是安全的——`arm_resume` 最后 `mov sp, r3` 之后不再用 MSP，返回 PSP 帧；Handler/
   内核线程帧从 MSP 自身展开，保持不动是对的。
3. **审计零成本**：`TOS_SCHED_AUDIT=0` 时 `process_frame_resume`/`sched_audit_*`
   是宏 no-op，`thread_t` 不增长；`[features] sched_audit` 只由
   `configs/sched-audit.conf` 打开，release 不受影响。
4. **screen trylock**：`screen_mirror_putc()` 在 fault/panic 的 kprintf 路径上可能
   打断本核持锁的 `screen_puts()`，改 `spin_trylock()` 与 `screen_flush()` 的规则
   一致；丢的是次 sink 的一个字符。
5. **四字块恢复**：gate 变成 `#if !defined(TOS_ARM_M0P) && !defined(__i386__)`，
   M33 恢复、M0+ 与 i386 保持单字循环；host 测试（x86_64）仍在四字分支上。

## 命令与结果

```sh
go vet ./...                        # 无输出
go test -count=1 ./...              # 全 PASS
go run ./cmd/tos build all          # all 18 targets built
go run ./cmd/tostest smoke -target x86 ...   # SMOKE TEST OK（rv32/rv32smp/arm 同）
python scripts/soak.py --cycles 3 --targets rv32,rv32smp,arm   # 3/3
python scripts/esp-c3/flash.py --full -p COM4 && python scripts/esp-c3/accept.py -p COM4
```

C3（RV32，四字块保留）：

```text
memcpy:  2048 KiB in 21 ms   97523 KiB/s
memset:  2048 KiB in 11 ms  186181 KiB/s
memmove: 2044 KiB in 24 ms   85166 KiB/s
```

## 没跑的

- **ATK M33 复测**：`NOT RUN`（板不在本机）；板侧已给出 400 + 300 cycles 全过、
  零 panic 零复位（修复前 2–10 轮必崩），证据在
  `docs/acceptance/2026-12-01-sched-audit-m33-fd51864.md` §5–§6.7。
- **T4**：`NOT RUN`。
