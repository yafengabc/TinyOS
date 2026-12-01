# RP2350 RV32：uptime 改读硬件计数器 + tick 不再漂（2026-12-01）

```text
commit:            e6d2782
change:            board/rp2350rv-generic：plat_uptime_ms() 改读 mtime；
                   tick 的 compare 改成累积 deadline（上锁，两核只推进一次）
baseline:          f0850cb（mbench clock 可用）
target/config:     atk-dnr2350am-rv32-smp（构建都过；真机待板主复测）
board/port/image:  ESP32-C3 CH343 COM4（回归）；ATK RV32 SMP `NOT RUN`
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4；QEMU 11.1.3；python 3.14.9
host:              Windows / PowerShell
T0:                PASS — go vet 干净；go test -count=1 ./... 全绿（1 个 zig skip）
T1:                PASS — build all 18/18
T2:                PASS — smoke rv32/rv32smp/arm + soak 3/3
T3:                PARTIAL — C3 accept 42/42（不受影响）；ATK RV32 `NOT RUN`
T4:                NOT RUN
```

## 证据（板主在 ATK RV32 SMP 上跑 `mbench clock`）

```text
clock idle: sleep 1000 -> tick 1000 ms, hardware 1020 ms
clock load: 2 MiB copy -> tick 25 ms, hardware 43 ms
```

- 空闲就慢 2%：`mtime_set_cmp(mtime_read() + g_interval)` 在 ISR 里、从“现在”
  重排，handler 入口开销直接变成额外周期。
- 满载慢 42%：tick 丢时（只有 cpu 0 累加），`uptime()` = tick → 少报。
- 所以 RV32 的 `memcpy` 真实是 **43 ms**，比 M33 的 13 ms 慢，和生成的代码一致
  （RV32 单字循环 6 条/字，M33 4 字展开 3.5 条/字）。报表里“RV32 快
  2.6–4.7×”是时钟假象。

## 改动

1. `plat_uptime_ms()` → `plat_now_ns()/1e6`，和 C3（SYSTIMER）、QEMU（mtime）、
   ARM（1 MHz TIMER，#80）一致。
2. `g_next_cmp` 累积 deadline（`+= g_interval`），用 `plat_spin_acquire`
   保证两个 hart 只推进一次；落后整整一拍时跳 `now + g_interval`，不补发突发。

## 命令与结果

```sh
go vet ./...                       # 无输出
go test ./... -count=1             # 全 PASS，1 SKIP（zig not found）
go run ./cmd/tos build all         # all 18 targets built
go run ./cmd/tostest smoke ...     # rv32 / rv32smp / arm：SMOKE TEST OK
python scripts/soak.py --cycles 3 --targets rv32,rv32smp,arm   # 3/3
python scripts/esp-c3/flash.py --full -p COM4 && python scripts/esp-c3/accept.py -p COM4  # 42/42
```

## 复测（板主）

```text
tosstudio -cli COM26 run "mbench clock"     # atk-dnr2350am-rv32-smp
```

期望：`sleep 1000` 的 hardware 一列 ≈1000（tick 不再漂）；`2 MiB copy` 两列
都 ≈43 ms（uptime 现在就是硬件时间）。若 `sleep 1000` 的 hardware 仍明显
>1000，说明 tick handler 本身超过了一拍——那是另一个问题（`sleep` 会变长），
不在本次改动里。

## 没跑的

- **ATK RV32 真机**：`NOT RUN`（板不在本机），复测命令见上。
- **Pico 2 RV32**：`NOT RUN`，同一份 board 文件，构建通过。
- **T4**：`NOT RUN`。
