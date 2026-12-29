# toscc `-O2` 循环加权 spill + 无调用热循环常量提升（QEMU 单测 + C3/C6/RP2350 真板，2026-12-29）

```text
commit:            04f9f010（循环加权 spill、热循环常量提升、O2 IR dump）
baseline:          45e01e7c（上一版 -O2 共享基址）
change:            toscc：
                   - 寄存器分配新增自然循环嵌套权重的 spill cost（块权重
                     1/8/64/512，use 再 ×4）；-O2 开启 SpillUseWeight=4 与
                     SpillLoopWeight，热循环值优先保留在寄存器。
                   - 常量提升按自然循环权重计算：-O2 仅对无调用循环内的
                     大常量（li 物化 ≥4 字节，如循环比较边界、乘法/LCG
                     常数）在入口/循环前物化一次；带调用的循环不提升，避免
                     callee-saved 保存/帧膨胀。
                   - `CompileSpeed` 支持 `-target ir -O2` 查看 O2 SSA；
                     新单测 TestO2HoistsLoopConstants。
                   - 文档：README / docs/TINYOS_INTEGRATION 更新 O2 机制与数据。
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
                   `go test -count=1 ./...`：compiler ok 17.584s，
                   tinyos ok 10.514s（含 TestO2HoistsLoopConstants、
                   TestTinyOSSharedStaticBaseO2、
                   TestTinyOSRVCPageFixupKeepsRVCWithRelaxation）
                   `go vet ./...`：PASS
                   8 程序样例编译（size/O2 × rv32）：全部 PASS
T1:                NOT RUN（未全量重建 21 内核目标）
T2:                NOT RUN（未跑官方 QEMU smoke；QEMU 上跑通合成循环基准）
T3:                PASS（三块板上传最终 O2 的 hello/floattest/rvm/csc/rcc
                   以及 lb_nohot/lb_hot 循环基准并运行；O2 全链正确）
T4:                NOT RUN
logs:              未保留原始日志；临时程序位于 toscc/.tmp（不入 git）
notes:             重跑：
                   cd toscc; go test -count=1 ./...; go vet ./...
                   go run ./cmd/toscc -tos .. -target esp32c6-generic -O2 \
                     -rvc-fallback -o $env:TEMP/o2.tos ../user/csc/csc.c
                   真板：tos deploy ... -port COMx -remote /tests/o2f_*,
                   再串口运行 run /tests/o2f_*
```

## 体积（`-target rv32`，默认不开 `-rvc-fallback`）

```text
程序      size raw / payload / span          O2 raw / payload / span
hello     1024  / 699   / 4096               1024  / 692   / 4096
hello_printf 1680 / 1248 / 4096              1680  / 1238  / 4096
ls        3232  / 2561  / 4096               3232  / 2522  / 4096
stk       832   / 520   / 4096               832   / 522   / 4096
floattest 4428  / 3774  / 4096               4428  / 3759  / 4096
rvm       10784 / 8713  / 28672              10912 / 8743  / 28672
csc       39024 / 30696 / 102400             43488 / 32031 / 106496
rcc       32768 / 25927 / 126976             38272 / 27361 / 135168
```

`floattest` span 保持 4,096 B；O2 的 `csc` payload 32,031 B、`rcc` 27,361 B
（相比上一版 `-O2`：`csc` 32,035→32,031、`rcc` 27,497→27,361；
`rvm` payload 8,741→8,743）。

## 真板热循环加速（`lb_nohot` = O2 关闭常量提升，`lb_hot` = 当前 O2）

`loopbench.c`：16 × 200,000 次内层循环（`s += (i^7)+k`，内层边界 200000），
程序内 `uptime()` 测量，同一块板/同一镜像 `tos deploy` 上传后串口运行：

```text
ESP32-C3 COM4：  nohot ticks=207 -> hot ticks=144   （约 -30.4%）
ESP32-C6 COM11： nohot ticks=186 -> hot ticks=124   （约 -33.3%）
RP2350RV COM10： nohot ticks=226 -> hot ticks=158   （约 -30.1%）
```

同板同镜像最终 O2 功能链（`/tests/o2f_*`）：

```text
run /tests/o2f_hello              -> hello from ring 3!
run /tests/o2f_floattest          -> 数值正确；
   fix16/float：C3 19/152 ms，C6 19/145 ms，RP2350 20/144 ms
run /tests/o2f_floattest_size     -> fix16/float：C3 20/153，C6 19/145，
                                     RP2350 20/144 ms（O2 基本持平或略快）
run /tests/o2f_csc /tests/state.c /tests/o2f_state.rir
run /tests/o2f_rvm -s /tests/o2f_state.rir
   -> turns=8 / sum=10 / readsum=405 / result=0 ir=161
run /tests/o2f_rcc /tests/o2f_state.rir /tests/o2f_state.tos
   -> rcc: 1964 text, 2224 elf, 2262 tos, 211 labels
run /tests/o2f_state.tos
   -> turns=8 / sum=10 / readsum=405
```

QEMU 合成循环（icount）也确认同样方向：O2 无提升对照 vs 当前 O2，紧求和
循环 26 → 19 ticks，LCG 乘法循环 29 → 16 ticks。

## 未运行

- T1 全目标内核构建、T2 官方 smoke、T4 soak：`NOT RUN`；本轮未刷写任何板子。
- 真板仅验证编译器生成的 `.tos` 与既有内核镜像；ARM toscc 未测。
