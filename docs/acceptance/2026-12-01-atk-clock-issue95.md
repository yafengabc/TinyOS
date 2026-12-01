# ATK 上板时钟复测（issue #95）：tick vs 硬件计数器

```text
commit:            062ac2d + 本地一行修复（compare 重新装载，见「修复」）
baseline:          f0850cb（e6d2782 之前）、062ac2d（e6d2782 之后）
change:            e6d2782 让 plat_uptime_ms() 读 mtime，并把 tick 的 compare
                   改成累积 deadline；本轮验证它在 ATK 上的实际表现
target/config:     build all 默认镜像（18/18，config = target defaults）
board/port/image:  ATK-DNRP2350AM；CDC COM26（2E8A:000A）+ UART0 COM14（CH343 1A86:55D3）
toolchain:         go 1.27.1 windows/amd64；clang 23.1.4；python 3.13.12
host:              Windows / Git Bash
T0:                PARTIAL — go vet 干净；go test 1 个既有失败（pinned 源漂移，
                   基线上同样失败），其余 PASS
T1:                PASS — build all 18/18
T2:                PASS — smoke rv32/rv32smp/arm 均 SMOKE TEST OK；soak 3 周期 3/3
T3:                PASS — 两镜像 clock/uptime/mbench/identity 全量，12 组数据见下
T4:                PASS — RV32 SMP 10 分钟 / 67 cycles，#93 判据 0 次
```

## 1. 结论先行

| 问题 | 答案 |
|---|---|
| `uptime()` 在高负载下是否丢时？ | **e6d2782 已修好**：uptime 改读 mtime，主机秒表对照 5.501 s vs 板报 5.496 s，误差 <0.1% |
| RV32 的 `memcpy` 真是 5 ms 吗？ | **不是**。真实 **23–24 ms**，比 M33 的 13–14 ms **慢约 1.7×**；报表里的 5 ms / 409 MB/s 是 tick 丢时造成的假象 |
| e6d2782 有没有副作用？ | **有，而且是严重回归**：RV32 的 tick 变成 **62.2 kHz**（应为 1 kHz），`sleep(1000)` 只睡 35 ms |
| 根因 | `mtimecmp` 是**两个 hart 共享的一个寄存器**，e6d2782 把 `mtime_set_cmp()` 移进 `if` 里，只有"推进 deadline"的那个 hart 才重写 compare；另一个 hart 从 handler 返回时 MTIP 仍置位，立即重入，以 handler 自身速度（约 16 µs）空转 |
| 修复 | 让**每个进中断的 hart** 都重写 compare（值是同一个，幂等）。实测 tick 回到 982 Hz，`sleep 1000` → 1016 ms |

## 2. 三棵树对照（CDC，RV32 SMP，同板同脚本）

| 树 | `clock idle`（tick / hardware） | `clock load`（tick / hardware） | 实测 tick 频率 |
|---|---|---|---|
| `f0850cb`（e6d2782 前） | 1000 ms / **1019–1020 ms** | 6–25 ms / 23–43 ms | ≈1 kHz |
| `062ac2d`（e6d2782 后） | **32–39 ms** / 31–39 ms | 23–33 ms / 23–32 ms | **62 206 Hz** |
| `062ac2d` + 一行修复 | **1016–1017 ms** / 1016–1017 ms | 23–24 ms / 23–24 ms | **982 Hz** |

- `f0850cb`：tick 名义正确（1000 ms），但**每 1000 tick 漂 19–20 ms**（handler 里"now + interval"
  把入口延迟算进周期）；`load` 时 tick 只走 6 ms 而硬件走了 23 ms，丢时 74%。
- `062ac2d`：uptime 改读 mtime 后两列同源、必然相等，但 **tick 被风暴打到 62 kHz**，
  `sleep(1000)` 实际只睡 35 ms（主机秒表：命令后 0.23–0.32 s 就打出 idle 行，
  扣掉 shell/exec 约 40 ms 剩余不到 0.3 s）。
- 修复后：两列一致且**绝对值正确**（1016 ms 对应主机 1.21 s 中含命令与输出开销）。

`062ac2d` 上的直接证据（临时 diag，已还原）：

```text
ticks      : 227825 -> 365751      (Δ 137926)
interval   : 150001
next_cmp   : 669364833 -> 1030745548   (Δ 361M ≈ 2410 × interval)
uptime     : 5.472 -> 9.971 s      (Δ 4.499 s)
=> 137926 ticks / 4.499 s = 30658 Hz（另一段采样 279865 / 4.499 = 62206 Hz）
```

**compare 每推进一次，`g_ticks` 就涨约 57 次**——中断在 deadline 未到期时反复触发，
`g_ticks++` 照常执行，所以 tick 快了几十倍，而 deadline 的推进节奏是对的。

## 3. 十二组数据（修复后）

`bench_atk.py` / `95_probe_all.py`，每组 3 次；`wall` 是宿主秒表（含命令与输出）。

### 3.1 RV32 SMP（`atk-dnr2350am-rv32-smp`，UF2 sha256 `9268d390…d91718`）

CDC COM26（DTR 断言）：

```text
[1] wall=1.21s  clock idle: sleep 1000 -> tick 1016 ms, hardware 1016 ms
                clock load: 2 MiB copy -> tick 23 ms, hardware 23 ms
[2] wall=1.21s  clock idle: sleep 1000 -> tick 1016 ms, hardware 1016 ms
                clock load: 2 MiB copy -> tick 23 ms, hardware 24 ms
[3] wall=1.21s  clock idle: sleep 1000 -> tick 1017 ms, hardware 1017 ms
                clock load: 2 MiB copy -> tick 24 ms, hardware 24 ms
```

UART0 COM14（CH343）：

```text
[1] wall=1.64s  clock idle: sleep 1000 -> tick 1017 ms, hardware 1017 ms
                clock load: 2 MiB copy -> tick 23 ms, hardware 23 ms
[2] wall=1.63s  clock idle: sleep 1000 -> tick 1017 ms, hardware 1017 ms
                clock load: 2 MiB copy -> tick 24 ms, hardware 24 ms
[3] wall=1.63s  clock idle: sleep 1000 -> tick 1017 ms, hardware 1017 ms
                clock load: 2 MiB copy -> tick 23 ms, hardware 23 ms
```

### 3.2 M33 SMP（`atk-dnr2350am-smp`，UF2 sha256 `e42a743f…6bde183`）

CDC COM26：

```text
[1] wall=1.21s  clock idle: sleep 1000 -> tick 1018 ms, hardware 1018 ms
                clock load: 2 MiB copy -> tick 13 ms, hardware 13 ms
[2] wall=1.21s  clock idle: sleep 1000 -> tick 1018 ms, hardware 1018 ms
                clock load: 2 MiB copy -> tick 13 ms, hardware 13 ms
[3] wall=1.21s  clock idle: sleep 1000 -> tick 1018 ms, hardware 1018 ms
                clock load: 2 MiB copy -> tick 13 ms, hardware 13 ms
```

UART0 COM14：

```text
[1] wall=1.55s  clock idle: sleep 1000 -> tick 1019 ms, hardware 1018 ms
                clock load: 2 MiB copy -> tick 14 ms, hardware 14 ms
[2] wall=1.55s  clock idle: sleep 1000 -> tick 1018 ms, hardware 1018 ms
                clock load: 2 MiB copy -> tick 14 ms, hardware 14 ms
[3] wall=1.55s  clock idle: sleep 1000 -> tick 1018 ms, hardware 1017 ms
                clock load: 2 MiB copy -> tick 14 ms, hardware 14 ms
```

**12 组的两列全部一致**（最大差 1 ms），M33 侧 `load` 13–14 ms 比 RV32 的 23–24 ms 快
约 1.7×——与"RV32 是单字循环、M33 是 4 字展开"的代码生成差异吻合。
`lcdconsole` 全程 `on`，对 clock 无影响。

### 3.3 身份与内存

```text
RV32: Hazard3 (RP2350) rv32imac, cpu MHz 150.001 ×2, tick Hz 1000, memprot on
      kernel 111168 B / heap 32768 / stack 16 KiB (live 8192, peak 16384)
M33:  Cortex-M33 (RP2350) thumbv8m.main, cpu MHz 150.001 ×2, tick Hz 1000, memprot on
      kernel 139168 B / heap 61440 / stack 16 KiB (live 8192, peak 16384)
```

## 4. 时钟正确后的基准重测（RV32 SMP，5 次中位）

| workload | 时钟错误时（`0c32ffe`，作废） | **时钟正确（本轮）** | M33 对照 |
|---|---|---|---|
| `piperace 1 256` | 103 ms / 2485 | **118 ms / 2169** | 165 ms / 1551 |
| `mbench pipe` 1 MiB | 19 ms / 53894 | **38 ms / 26947** | 89 ms / 11505 |
| memcpy 2 MiB | 5 ms / 409600 | **24 ms / 85333** | 13–14 ms / 146–157k |
| memset 2 MiB | 4 ms / 512000 | **15 ms / 136533** | 9 ms / 227555 |
| memmove 2044 KiB | 5 ms / 408800 | **24 ms / 85166** | 12 ms / 170333 |
| `fsbench` 512 KiB | 56 ms / 9142 | **87 ms / 5885** | 97 ms / 5278 |

修正后的真实关系：

- **RV32 的 pipe 更快**（38 vs 89 ms，2.3×）——pipe 拷贝走内核，RV32 的 ISA/编译更占优；
- **RV32 的 memcpy/memset/memmove 更慢**（慢 1.7–2×）——用户态字宽拷贝在 RV32 上退化成
  单字循环，M33 有 4 字展开；
- `fsbench` 两者接近（87 vs 97 ms）。

所以 `PERF-REPORT-2026-12-01.md` §4 的"RV32 全面快 2.6–4.7×"以及 §5.2 的整张
RV32 `-O2` 表**都建立在丢时的 tick 上，需要按本表重算/重测**。

## 5. 修复

```c
/* board/rp2350rv-generic/platform.c，plat_timer_tick() */
    plat_spin_acquire(&g_cmp_lock);
    if ((int64_t)(now - g_next_cmp) >= 0) {
        g_next_cmp += g_interval;
        if ((int64_t)(now - g_next_cmp) >= 0)
            g_next_cmp = now + g_interval;
    }
    mtime_set_cmp(g_next_cmp);      /* ← 从 if 里移出来：每个 hart 都重写 */
    plat_spin_release(&g_cmp_lock);
```

理由：`SIO_MTIMECMP/MTIMECMPH` 是**一个共享寄存器**（`rp2350rv_memmap.h` 里只有一个
`0x1b8/0x1bc`），两个 hart 的 MTIP 都由它驱动。e6d2782 的原意是"只让一个 hart 推进
deadline"，但把"重写 compare"也一起放进了条件里：没推进的 hart 返回时 MTIP 依旧是 1，
于是立刻重新进入 handler，而 handler 里 `g_ticks++` 照做——tick 计数就这样被放大到 62 倍。
把 `mtime_set_cmp()` 移出条件即可，值相同、幂等，推进仍然只有一次。

验证：tick 982 Hz（`ticks` 增量 4128 / 4.202 s）、`sleep 1000` → 1016 ms、12 组两列一致。

## 6. T2 / T4（修复后补跑）

```text
T2  smoke rv32 / rv32smp / arm        SMOKE TEST OK
T2  soak --cycles 3 --targets ...     rv32 / rv32smp / arm 3/3 PASS
T4  atk-dnr2350am-rv32-smp 10 min     PASS  67 cycles / 10 commands
    killintos> g 0 次；piperace: otos> k 0 次；piperace: ok 67
    uptime 610.553 s，与 608.3 s 的 soak 窗口吻合（tick 已回到 1 kHz）
```

`build/95-t4-rv32-smp.log`（本地）。67 cycles 与此前 tick 正常时期的 67 一致，
说明这次修复没有改变调度吞吐，只是把被放大的 tick 计数纠正回来。

## 7. 没跑的

- **RV32 `-O2` 的系统级复测**：已按正确时钟重跑一遍（见 §4 与报表 §5.2），
  但只跑了基准与 CoreMark/smpbench，没有跑 T3/T4。
- **Pico 2 RV32**：同一份 board 文件，构建通过，`NOT RUN`（板不在本机）。
- **T0 的 pinned 失败**：`user/` 下三个脚本引擎源与兄弟仓库 `tinyos-script` 漂移，
  在 `062ac2d` 上同样失败，属既有问题，与本改动无关。
