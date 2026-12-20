# toscc ARM P0-1 第五轮：循环清理后指针化/展开与 CFG 死存储消除（RP2350 ARM + ESP32-C6，2026-12-21）
```text
commit:            2c05c4f（代码）；本卡随后的文档提交
change:            ARM P0-1 第五轮：
                   块内池死存储消除改为按汇编 CFG（标签/条件/无条件分支/call/返回）
                   计算活跃性，允许复用槽位在不同块间被后续值与 load 复用时仍删除
                   先前死 store；异常 sp 寻址/字节半字/标注存储保守 pin 块或跳过；
                   在最终清理与池 DSE/折叠后重跑指针化与循环展开，暴露并优化
                   inlining 留下的字节拷贝循环与数组读写循环；
                   armPointerizeLoops 的写循环匹配不再要求乘法临时寄存器为 r0，
                   改为重写体固定用 r0 累加并按三寄存器 stmia/ldmia 分组。
baseline:          8a10780（第 4 轮代码 1e5c663 + 文档）；同场用本轮编出的
                   arm-r5 与已上传 arm-r4 对照，并复测 r4/r5 mbench、piperace。
target/config:     QEMU rv32/rv32smp/arm（差分、行为、回归、smoke）；
                   真板 ARM：RP2350 Pico 2 单核 rpi-pico2（Cortex-M33 @150 MHz）；
                   真板 RV32：ESP32-C6 esp32c6-generic（160 MHz 单核）。
board/port/image:  RP2350 Pico 2 ARM：COM10 USB CDC；未刷写，镜像保持
                   build/tinyos-rpi-pico2.uf2（只 tos deploy 上传 .tos）。
                   ESP32-C6：COM11 CH343 UART0；未刷写，镜像保持
                   build/tinyos-esp32c6-generic.bin（只 tos deploy 上传 .tos）。
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4 / lld 23.1.4；
                   QEMU 11.1.3；python 3.14.9；esptool 5.6.0
host:              Windows 11 / PowerShell
T0:                PASS：root/goc32/native32 各模块 go build/vet/test（-count=1）；
                   root 仅既有 TestLittlefsImageRoundTrip skip（zig 缺失），未见新增；
                   toscc-compile-all（rv32/arm 各 53/53 顶层 + 11/11 目录）；
                   toscc-diff --arch all（RV32 33 样例/99 对、ARM 33/66 对）PASS；
                   toscc-user（rv32/arm 各 11 文件）、toscc-regress（rv32 8 + arm 3
                   artifact）、toscc-behavior --arch all（rv32/arm RIR+scripting）全部 PASS；
                   新增 pointerize separate-scratch 与 pool DSE loop-reuse 单测 PASS。
T1:                PASS：清理 build/user 后 go run ./cmd/tos build all
                   -> all 21 targets built。
T2:                PASS：QEMU smoke rv32/rv32smp/arm 均 SMOKE TEST OK；
                   prot stack expect 两项 PASS（arm MemManage / rv32 store access fault）。
                   rselftest 三目标仍输出 FAIL（既有 clang 构建内核/用户镜像问题，
                   见 docs/OPEN-ITEMS.md §63，与本轮 toscc 无关，不计 PASS）。
T3:                PASS：RP2350 ARM COM10 上传本轮 9 个 -O2 .tos，coremark CRC d340、
                   bench/mbench/floattest/benchk/smp/smpbench/swcost/piperace 全部校验通过；
                   ESP32-C6 COM11 同样 9 个 .tos 全部校验通过，且
                   scripts/esp-c6/accept.py -p COM11 --no-reset 复跑 48/48 PASS。
                   RP2040 Thumb-1、RP2350 RV32 真板 NOT RUN。
T4:                NOT RUN（未跑 10/30 分钟 soak；本轮未改内核/调度/文件系统）。
logs:              原始日志未提交：build/tmp-size/new-hw/{arm-r5,c6-r5}/
                   {results.json,run.log}、build/tmp-size/go-test-*.log、
                   build/tmp-size/toscc_{compile-all,diff,user,regress,behavior}-r5.log、
                   build/tmp-size/build-all-r5.log、build/tmp-size/smoke-*-r5.log、
                   build/tmp-size/toscc_sizes.json、build/tmp-size/gen-sizes-r5.log、
                   build/tmp-size/c6-accept-r5.log。
```

## 关键实测（同板、同源码、同 -O2）

### ARM：RP2350 Pico 2 单核 `rpi-pico2`（COM10）

同场用本轮 `arm-r5`（`2c05c4f`）与上轮 `arm-r4`（`1e5c663`）对照；`benchk`/`bench` 的 clang 基线沿用第 3/4 轮同板同源实测（未改 clang）。

| 指标 | clang -O2 | toscc 本轮 2c05c4f | toscc 上轮 1e5c663（同场） | 本轮 / clang |
|---|---:|---:|---:|---:|
| CoreMark 1000 | 2005 ticks / 500 it/s | **17030 ticks / 58 it/s** | 17152 / 58 | 8.49× 慢 |
| bench a1 / b / a2 | 31 / 7 / 31 ticks | **29–30 / 8 / 29–30** | 65 / 18 / 65 | **0.94–0.97 / 1.14 / 0.94–0.97×** |
| mbench memcpy/memset/memmove | 21 / 11 / 21 ms | 39 / 18 / 42–43 | 36–37 / 18 / 42–43* | 1.86 / 1.64 / 2.05× |
| floattest fix16 / float | 19 / 112 ms | 37 / 377 | 38–39 / 376 | 1.95 / 3.37× |
| benchk fib/loop/array/div | 13 / 9 / 9 / 33 ms | **13 / 9–10 / 8–9 / 10** | 13 / 15 / 32 / 15 | **1.0 / 1.06–1.11 / 0.94–1.0 / 0.30×** |
| smp -w 0 50 (blocks) | 823 | 875–889（中位 880） | 878–884（中位 881） | 1.07× |
| smpbench single (ms) | 29 | 29–30 | 29–30 | ~1.0× |
| piperace 64 KiB (ms / 结果) | 77（早期同场基线） | 91–92 / ok | 91–92 / ok | 同场 R4/R5 持平* |
| swcost getpid / yield (ns) | 5.2k / 43.0k | 5.4–5.6k / 43.3k | 5.5k / 43.3k | ~1.0× |

\* mbench 的 memcpy 热路径 16 字节循环指令完全未变，但本轮 lib 其他函数因死存储消除改变布局，`memcpy` 入口对齐变化使 memcpy 36–37→39 ms（同场交替复测一致）；memset/memmove 持平。piperace 受板状态/布局漂移影响，同场 r4/r5 交替均 91–92 ms，按同场对照记持平；早期 clang 77 为历史同场基线。
\* bench a1/a2 29–30 ticks 已低于 clang 31；benchk array 8–9 vs clang 9、div 10 vs clang 33（magic 常量取模），loop 与 clang 9 基本持平；CoreMark 17030 vs 上轮 17152（−0.7%，来自 lib/循环清理）。

### RV32：ESP32-C6 `esp32c6-generic`（COM11，`-O2`，页内填充保留 RVC）

本轮未改 RV32 代码生成；仍重编译 9 个 `.tos` 上传复测并跑 accept.py 确认无回归。CoreMark 1000 迭代不足 10 s，不打印 `Correct operation validated`（与上轮相同），CRC 仍 d340。

| 指标 | clang -O2 | toscc 本轮 2c05c4f | toscc 上轮 1e5c663 | 本轮 / clang |
|---|---:|---:|---:|---:|
| CoreMark 1000 | 2163 ticks / 500 it/s | 7935 / 142 / CRC d340 | 7934–7935 / 142 / d340 | 3.67× 慢 |
| bench a1 / b / a2 | 44 / 8.7 / 44 ticks | 83–84 / 24 / 83 | 83–84 / 24 / 83 | 1.9 / 2.7 / 1.9× |
| mbench memcpy/memset/memmove | 25 / 12 / 26 ms | 35 / 18 / 34 | 35 / 18 / 34 | 1.4 / 1.5 / 1.3× |
| floattest fix16 / float | 14 / 108 ms | 45–46 / 332 | 46 / 332–333 | 3.3 / 3.1× |
| benchk fib/loop/array/div | 13 / 14 / 14 / 19 ms | 13–14 / 11–12 / 16–17 / 13–14 | 13 / 11–12 / 16 / 13–14 | 1.0 / 0.8 / 1.1 / 0.7× |
| smp -w 0 50 (blocks) | 667 | 718–723 | 711–716 | 1.07× |
| smpbench single (ms) | 45 | 45 | 45 | 1.00× |
| piperace 64 KiB (ms / 结果) | 79–80 | 103 / ok | 98 / ok | 1.29×（布局漂移） |
| swcost getpid / yield (ns) | 4.94k / 26.9k | 5.0–5.1k / 27.0–27.2k | 5.0–5.2k / 27.0–27.2k | ~1.0× |

- C6 本轮 9 个 `.tos`：coremark 13358、bench 2362、mbench 5533、floattest 6185、smpbench 3194、piperace 3668、swcost 1890、smp 3648、benchk 2022 B（Go map 遍历顺序与链接布局有几十字节浮动）。
- `scripts/esp-c6/accept.py -p COM11 --no-reset`：**48/48 PASS**。

### 64 程序体积对比（`-O2`，`build/tmp-size/toscc_sizes.json` 本轮覆盖）

- RV32：`.tos` 331787 B（上轮 331867，−0.02%）、raw ELF 516232 B（不变）；相对 clang 301323 / 410672 B 为 **+10.1% / +25.7%**。
- ARM：`.tos` 346316 B（上轮 346760，−0.13%）、raw ELF 543660 B（上轮 539216，**+0.82%**）；相对 clang 357366 / 470560 B 为 **−3.1% / +15.5%**。`.tos` 仍比 clang 小；raw ELF 因 16x 字节拷贝展开与 32x 指针/三寄存器循环展开增加约 4.4 KiB 未压缩指令，LZ4TOS 压缩后合计反而略降。
- `-Oz`：RV32 `.tos` 331633 / raw 513688 B；ARM `.tos` 346316 / raw 543660 B（ARM 当前 O2/Oz 展开策略相同）。

## 本轮改动

- `goc32/internal/native32/arm_pool_dse.go`
  - `armPoolDSE` 从“每段直线代码 + 全函数任一 load 即视为 liveOut 的保守模型”改为按汇编 CFG 的块级活跃性分析：识别标签、条件/无条件分支、cbz/cbnz、bx/pop-ret、call 落空；按后继块迭代 liveIn 到不动点，再删除无后续读取且会覆盖同一池槽的死字存储。
  - 仅有 `str/ldr rN, [sp, #off]` 池内访问参与优化；字节/半字/多字/索引 sp 访问或 r4 重算帧地址时保守 pin 块或跳过函数；带 `@ goc32keep` 等注解的 store 永不删除；不触碰池外槽（alloca/出参/保存寄存器）。
  - 这消除了 inlined `copy_bytes` 计数循环中“adds r0,r5,#1; str r0,[sp,#4]; mov r5,r0”的死 store；随后的 fold 将增量和 copy 折叠成 `adds r5,r5,#1`，暴露可展开的 2 指令循环体（最终 16x 展开）。
- `goc32/internal/native32/arm_ptrloop.go`
  - 写循环匹配支持乘法临时寄存器与最终写值寄存器分离（例如 `adds r3, r5, r5, lsl #1; adds r0, r3, r7; str r0, [r11, r5, lsl #2]`），不要求临时寄存器一定为 r0；同时排除 base/offset/index 与 r0/低 scratch 冲突。
  - 重写后的写循环统一用 r0 作为累加值，三寄存器分组 `stmia r2!, {r0, r1, r3}` 不再取决于原临时寄存器；数组写循环与读循环都能转为指针 + `stmia/ldmia` 分组展开。
- `goc32/internal/native32/peepholethumb.go` 与 `arm.go`
  - 最终清理（slot forward/fold reload/fold moves）之后再次运行 `armPointerizeLoops` 与 `armUnrollLoops`，捕获清理才露出形状的数组/计数循环；`armPoolDSE` + 后续 fold 之后再运行 pointerize/unroll/jump/cbz，捕获死存储消除才露出的拷贝循环。
  - 新顺序使 bench 字节拷贝循环从每字节 7 指令（含冗余 store）降为 16x 分组展开；benchk 的 `array` 读写循环改为指针化三寄存器 stmia/ldmia 分组，`loop`/`div` 计数循环被展开。
- 测试：`arm_ptrloop_test.go` 新增 separate-scratch 写循环用例；`arm_pool_dse_test.go` 新增 loop store 被后续复用槽位覆盖的死存储消除用例；既有 CFG 分支/合成标签/call 跨 spill 用例继续通过。

## 复现命令

```powershell
go build ./...; go vet ./...; go test ./... -count=1
cd goc32; go build ./...; go vet ./...; go test ./... -count=1
cd internal/native32; go build ./...; go vet ./...; go test ./... -count=1
cd C:\Users\SONG\Documents\Projects\TinyOS
python scripts/toscc-compile-all.py
python scripts/toscc-diff.py --arch all
python scripts/toscc-user.py
python scripts/toscc-regress.py
python scripts/toscc-behavior.py --arch all
# T1
Remove-Item -Recurse -Force build\user -ErrorAction SilentlyContinue
go run ./cmd/tos build all
# T2（smoke + expect 命令见 docs/TESTING.md §4.1）
# T3：用 build/tmp-size/toscc.exe 编译 9 个 .tos 后通过 tos deploy 上传 COM10/COM11，
# 本卡数值由 build/tmp-size/{upload_new_hw.py,measure_new_hw.py} 采集。
```

## 没跑的

- T4 10/30 分钟 soak（scheduler/kernel/内存在本轮未改）。
- RP2040 Thumb-1 真板、RP2350 RV32 真板、ATK-DNRP2350AM、C3 真板均为 `NOT RUN`；本轮未刷新任何板子镜像。
- 软件浮点专项未单独重测；本轮只改 ARM 代码生成后端，RV32 行为回归覆盖。
