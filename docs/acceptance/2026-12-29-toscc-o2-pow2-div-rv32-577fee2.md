# toscc `-O2` 有符号 2 的幂 div/mod 强度削减（QEMU + C3/C6/RP2350 真板，2026-12-29）

```text
commit:            577fee29（-O2 有符号正 2 的幂 div/mod 强度削减 + 单测）
baseline:          4392a786（上一版 -O2 循环常量提升/spill 加权）
change:            toscc：
                   - 新增 foldSignedPow2DivMod：仅 -O2 对 signed OpDiv/OpMod 且
                     除数为正 2 的幂（k=1..30）改写为
                     x/2^k = (x + ((x>>31) >>> (32-k))) >> k，
                     x%2^k = x - (q<<k)，保留向零截断语义（覆盖负数/INT_MIN）。
                   - FullC 与 legacy 标量两条路径均启用；无符号形式原本已折成
                     srl/and；新单测 TestO2SignedPow2DivMod（含负数/INT_MIN 与
                     汇编中不再出现 div/divu/rem/remu）。
                   - 文档 README/TINYOS_INTEGRATION 更新机制、体积与真板数据。
target/config:    toscc 模块；TinyOS targets rv32 / esp32c3-generic /
                  esp32c6-generic / rpi-pico2-rv32；QEMU rv32 (virt, rv32imc,
                  build/kernel-rv32.elf) 与三块真板既有镜像
board/port/image: ESP32-C3 COM4（esp32c3-generic 既有镜像）；
                  ESP32-C6 COM11（esp32c6-generic 既有镜像）；
                  RP2350 Pico 2 Hazard3 RV32 COM10（既有
                  build/tinyos-rpi-pico2-rv32.uf2，未刷写）
toolchain:        go1.27.3 windows/amd64；clang 23.1.4；QEMU 11.1.3；
                  Python 3.14.9
host:              Windows 11 / PowerShell 7
T0:                PASS
                   `go test -count=1 ./...`：compiler ok 18.025s，
                   tinyos ok 10.340s（含 TestO2SignedPow2DivMod）
                   `go vet ./...`：PASS
                   8 程序 size/O2 样例编译（rv32）：全部 PASS
T1:                NOT RUN（未全量重建 21 内核目标）
T2:                NOT RUN（未跑官方 QEMU smoke）
T3:                PASS（三块板：最终 O2 hello/floattest/rvm/csc/rcc 全链；
                   divbench nodiv vs div 真板计时全部通过且结果 x=29 一致）
T4:                NOT RUN
logs:              未保留原始日志；临时程序位于 toscc/.tmp（不入 git）
notes:             重跑：
                   cd toscc; go test -count=1 ./...; go vet ./...
                   go run ./cmd/toscc -tos .. -target esp32c6-generic -O2 \
                     -rvc-fallback -o $env:TEMP/o2.tos ../user/csc/csc.c
                   真板：tos deploy ... -remote /tests/o2g_* 后串口 run
```

## 有符号 2 的幂 div/mod 真板对比

`divbench.c`：16×200,000 次内层循环 `x = (x / 8) + (x % 16) + 12345`，
`nodiv` = O2 关闭本强度削减，`div` = 当前 O2，程序内 `uptime()`：

```text
ESP32-C3 COM4：  nodiv ticks=1422 -> div ticks=309   （约 -78.3%），x&255=29
ESP32-C6 COM11： nodiv ticks=560  -> div ticks=290   （约 -48.2%），x&255=29
RP2350RV COM10： nodiv ticks=1037 -> div ticks=338   （约 -67.4%），x&255=29
```

## 最终 O2 体积（`-target rv32`，默认不开 `-rvc-fallback`）

```text
程序      size raw / payload / span          O2 raw / payload / span
hello     1024  / 699   / 4096               1024  / 692   / 4096
hello_printf 1680 / 1248 / 4096              1680  / 1238  / 4096
ls        3232  / 2561  / 4096               3232  / 2522  / 4096
stk       832   / 520   / 4096               832   / 522   / 4096
floattest 4428  / 3774  / 4096               4428  / 3759  / 4096
rvm       10784 / 8713  / 28672              11040 / 8755  / 28672
csc       39024 / 30696 / 102400             43488 / 32040 / 106496
rcc       32768 / 25927 / 126976             38272 / 27361 / 135168
```

相对上一提交 O2：`csc` payload 32,031→32,040（+9 B）、`rcc` 27,361 不变、
`rvm` 8,743→8,755（+12 B）；小应用和 span 全部不变（`floattest` 保持
4,096 B）。

## 最终 O2 真板功能链（每块板使用对应 target 重新编译）

```text
ESP32-C3 / C6 / RP2350RV 同一镜像脚本结果：
run /tests/o2g_hello        -> hello from ring 3!
run /tests/o2g_floattest    -> 数值正确；fix16/float：
                               C3 20/153 ms，C6 19/146 ms，RP2350 20/144 ms
run /tests/o2g_csc /tests/state.c /tests/o2g_state.rir
                            -> csc: /tests/state.c -> /tests/o2g_state.rir
run /tests/o2g_rvm -s /tests/o2g_state.rir
                            -> turns=8 / sum=10 / readsum=405 / result=0
                               ir=161 reps=1 page_miss=2 chunk_miss=2
run /tests/o2g_rcc /tests/o2g_state.rir /tests/o2g_state.tos
                            -> rcc: 1964 text, 2224 elf, 2262 tos, 211 labels
run /tests/o2g_state.tos    -> turns=8 / sum=10 / readsum=405
```

## 未运行

- T1 全目标内核构建、T2 官方 smoke、T4 soak：`NOT RUN`；本轮未刷写任何板子。
- 真板只验证既有内核镜像上的编译器产物；ARM toscc 未测。
