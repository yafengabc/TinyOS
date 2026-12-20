# toscc ARM P0-1 第六轮：ARM 纯运算 LICM + Thumb-2 无分支 IT 比较（RP2350 ARM + ESP32-C6，2026-12-21）

```text
commit:            57b8ac7（代码）；本卡随后的文档提交
change:            ARM P0-1 第六轮：
                   - ARM 重新启用 LICM，但只外提纯整数运算/地址/比较等
                     （hoistAllocaLoads=false），不把直接 alloca 的标量 load
                     提到循环外；RV32 保持原有包含 unwritten alloca load 的 LICM
                     策略。新增 ParseModuleForTarget 与 licmFuncOpts/hoistLoop
                     开关及单测。
                   - Thumb-2 `emitICmp` 用 IT 块无分支物化 0/1 比较结果：
                     cmp / movw rD,#0 / it cond / movs rD,#1（高寄存器用 movw）。
                     汇编器新增 IT 指令前缀编码。
                   - 修复 IT 引入时暴露的真板/QEMU 差分缺陷：文本 peephole
                     (armCoalesceHomeCopy 等) 会把条件执行 movs 后的无条件
                     mov 折进 IT 内，导致 extended_ops 的 float_test 哈希错误。
                     改为先发射不透明伪指令 goc32itset（带 out/lhs/rhs/cond），
                     在全部 peephole/pool DSE/fold/unroll/cbz 之后再展开为
                     cmp+movw+it+movs；新增 peephole 回归单测与 EmitARM 展开检查。
baseline:          f78cc3d（第五轮代码 2c05c4f + 文档）；沿用同板、同源码、同
                   -O2 配置的上轮 arm-r5/c6-r5 实测对照，未改 clang 基线。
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
T0:                PASS：root/goc32/native32 各模块 go build/vet/test -count=1；
                   root 仅既有 TestLittlefsImageRoundTrip skip（zig 缺失），
                   未见新增 skip；
                   toscc-compile-all（rv32/arm 各 53/53 顶层 + 11/11 目录）；
                   toscc-diff --arch all（RV32 33 样例/99 对、ARM 33 样例/66 对）PASS；
                   toscc-user（rv32/arm 各 11 文件）、toscc-regress（rv32 8 + arm 3
                   artifact）、toscc-behavior --arch all（rv32/arm RIR+scripting）全 PASS；
                   新增 TestLICMSkipDirectAllocaLoads、TestArmEmitICmpUsesIT、
                   TestArmCondSetPseudoSurvivesPeepholeAndExpands 与 IT 编码单测 PASS。
T1:                PASS：清除 build/user 后 go run ./cmd/tos build all
                   -> all 21 targets built。
T2:                PASS：QEMU smoke rv32/rv32smp/arm 均 SMOKE TEST OK；
                   prot stack expect 两项 PASS（arm MemManage / rv32 store access fault）；
                   rselftest 三目标仍输出 FAIL（既有 clang 构建内核/用户镜像问题，
                   见 docs/OPEN-ITEMS.md §63，与本轮 toscc 无关，不计 PASS）。
T3:                PASS：RP2350 ARM COM10 上传本轮 9 个 -O2 .tos，coremark valid=true
                   且 CRC d340；bench/mbench/floattest/benchk/smp/smpbench/swcost/
                   piperace 全部校验通过。ESP32-C6 COM11 同样 9 个 .tos 全部校验
                   通过，且 scripts/esp-c6/accept.py -p COM11 --no-reset 复跑 48/48 PASS。
                   RP2040 Thumb-1、RP2350 RV32 真板 NOT RUN。
T4:                NOT RUN（未跑 10/30 分钟 soak；本轮未改内核/调度/文件系统）。
logs:              原始日志未提交：build/tmp-size/new-hw/{arm-r6,c6-r6}/
                   {results.json,run.log}、build/tmp-size/go-test-*-r6.log；
                   build/tmp-size/toscc_{compile-all,diff,user,regress,behavior}-r6.log；
                   build/tmp-size/build-all-r6.log、build/tmp-size/smoke-*-r6.log；
                   build/tmp-size/toscc_sizes.json、build/tmp-size/gen-sizes-r6.log；
                   build/tmp-size/c6-accept-r6.log。
```

## 关键实测（同板、同源码、同 -O2）

### ARM：RP2350 Pico 2 单核 `rpi-pico2`（COM10）

本轮 `arm-r6`（`57b8ac7`）与上轮 `arm-r5`（`2c05c4f`）同板同配置沿用对照；clang `-O2` 为第三/四轮同板同源实测基线（本轮未改 clang）。

| 指标 | clang -O2 | toscc 本轮 57b8ac7 | toscc 上轮 2c05c4f | 本轮 / clang |
|---|---:|---:|---:|---:|
| CoreMark 1000 | 2005 ticks / 500 it/s | **15846–15847 ticks / 66 it/s** | 17030 / 58 | **7.90× 慢** |
| bench a1 / b / a2 | 31 / 7 / 31 ticks | **29 / 7 / 29–30** | 29–30 / 8 / 29–30 | **0.94 / 1.00 / 0.94–0.97×** |
| mbench memcpy/memset/memmove | 21 / 11 / 21 ms | 39 / 18 / 43 | 39 / 18 / 42–43 | 1.86 / 1.64 / 2.05× |
| floattest fix16 / float | 19 / 112 ms | **34–35 / 371** | 37 / 377 | 1.82 / 3.31× |
| benchk fib/loop/array/div | 13 / 9 / 9 / 33 ms | **13 / 9–10 / 9 / 9–10** | 13 / 9–10 / 8–9 / 10 | **1.0 / 1.0–1.11 / 1.0 / 0.27–0.30×** |
| smp -w 0 50 (blocks) | 823 | 874–882（中位 878） | 875–889（中位 880） | 1.07× |
| smpbench single (ms) | 29 | 29–30 | 29–30 | ~1.0× |
| piperace 64 KiB (ms / 结果) | 77（早期同场基线） | 91 / ok | 91–92 / ok | 同场 R5/R6 持平* |
| swcost getpid / yield (ns) | 5.2k / 43.0k | 5.41–5.52k / 43.39–43.48k | 5.4–5.6k / 43.3k | ~1.0× |

\* mbench 与 piperace 热循环指令未变，仍受库/link 布局漂移影响；本轮 mbench 与上轮保持 39/18/43，piperace 91 ms 持平。候选中曾单独尝试函数 `.balign 4`/`.balign 8`：al4 对 memcpy/CoreMark 与 r5 无差异，al8 只增大 `.tos`，未采用。

- CoreMark 17030 -> **15847 ticks（−6.9%）**，rate 58 -> 66；主要来自 ARM 纯运算 LICM，IT 比较贡献小部分（单 IT 试验约 16946）。
- floattest fix16 37 -> 34–35 ms、float 377 -> 371 ms；benchk loop/div/array 保持或略优；bench b-word 8 -> 7 ticks。
- 报告中所有数值取多次运行稳定区间；C6 上传的 ARM `.tos` 体积：coremark 13539、floattest 6391、mbench 5934、piperace 3568、swcost 1818、smp 3520、smpbench 3064、bench 2696、benchk 2068 B。

### RV32：ESP32-C6 `esp32c6-generic`（COM11，`-O2`，页内填充保持 RVC）

本轮未改 RV32 代码生成与共享 IR 行为（RV32 仍启用原 LICM 全部策略）；仍重编译 9 个 `.tos` 上传复测并跑 accept.py 确认无回归。CoreMark 1000 次迭代不足 10 s，不打印 `Correct operation validated`（与上轮相同），CRC 为 `d340`。

| 指标 | clang -O2 | toscc 本轮 57b8ac7 | toscc 上轮 2c05c4f | 本轮 / clang |
|---|---:|---:|---:|---:|
| CoreMark 1000 | 2163 ticks / 500 it/s | 7935 / 142 / CRC d340* | 7934–7935 / 142 / d340 | 3.67× 慢 |
| bench a1 / b / a2 | 44 / 8.7 / 44 ticks | 82–84 / 23–24 / 82–84 | 83–84 / 24 / 83 | 1.9 / 2.7 / 1.9× |
| mbench memcpy/memset/memmove | 25 / 12 / 26 ms | 34–35 / 17–18 / 34–35 | 35 / 18 / 34 | 1.4 / 1.5 / 1.3× |
| floattest fix16 / float | 14 / 108 ms | 46 / 333 | 45–46 / 332 | 3.3 / 3.1× |
| benchk fib/loop/array/div | 13 / 14 / 14 / 19 ms | 13 / 12 / 16–17 / 13 | 13–14 / 11–12 / 16–17 / 13–14 | 1.0 / 0.8 / 1.1–1.2 / 0.7× |
| smp -w 0 50 (blocks) | 667 | 718–722 | 718–723 | 1.08× |
| smpbench single (ms) | 45 | 45–46 | 45 | ~1.0× |
| piperace 64 KiB (ms / 结果) | 79–80 | 103 / ok | 103 / ok | 1.29×（布局漂移） |
| swcost getpid / yield (ns) | 4.94k / 26.9k | 5.00–5.00k / 27.01–27.14k | 5.0–5.1k / 27.0–27.2k | ~1.0× |

- C6 本轮 9 个 `.tos`：coremark 13332、bench 2362、mbench 5559、floattest 6177、smpbench 3164、piperace 3646、swcost 1872、smp 3608、benchk 2022 B（Go map 遍历顺序与链接布局有几十字节浮动，与上轮差异不改变代码生成）。
- `scripts/esp-c6/accept.py -p COM11 --no-reset`：**48/48 PASS**。

### 64 程序体积对比（`-O2`，`build/tmp-size/toscc_sizes.json` 本轮覆盖）

| 汇总 | toscc 上轮 O2 | toscc 本轮 O2 | clang O2 | 本轮 toscc 相对 clang |
|---|---:|---:|---:|---:|
| RV32 `.tos`（64 程序合计） | 331,787 | **331,905**（+0.04%，布局噪声） | 301,323 | +10.15% |
| RV32 raw ELF 合计 | 516,232 | **516,232**（0.00%） | 410,672 | +25.70% |
| ARM `.tos` 合计 | 346,316 | **344,752**（−0.45%） | 357,366 | **−3.53%** |
| ARM raw ELF 合计 | 543,660 | **535,980**（−1.41%） | 470,560 | +13.90% |

- `-Oz`：RV32 本轮 `.tos` 331,547 / raw 513,704；ARM `.tos` 344,729 / raw 535,964（ARM 当前 O2/Oz 展开策略相同，几十字节差异来自 map/布局噪声）。
- ARM `.tos` 继续小于 clang O2（−3.5%）；raw ELF 差距从 +15.5% 收窄到 +13.9%（−7.5 KiB），来自无分支 IT 比较减少跳转/标签与 LICM 减少循环内重复地址运算。

## 本轮改动

- `goc32/internal/native32/ir.go`、`ir_licm.go`、`goc32/main.go`
  - 新增 `ParseModuleForTarget(src, arch, licm)`：按目标选择 LICM 策略；ARM 启用 LICM 但 `hoistAllocaLoads=false`，只外提纯 ALU/比较/转换/GEP 等不变量，不把直接 alloca load 提升为跨块 SSA 值（避免此前后端槽重载回退）。
  - `licmFuncOpts` / `hoistLoop` 增加 `hoistAllocaLoads` 参数，保留 `licmFunc`/`licmModule` 旧默认行为；`main.go` 两个编译入口改为 `ParseModuleForTarget(..., t.Arch, true)`。
  - 新增 `TestLICMSkipDirectAllocaLoads`：验证 ARM 策略下直接 alloca load 留在循环内、纯不变量 mul 仍被外提。
- `goc32/internal/native32/arm.go`、`peepholethumb.go`
  - Thumb-2 `emitICmp` 在 wide 目标改为发射 `goc32itset <out> <lhs> <rhs> <cond>` 不透明伪指令，`emitFunc` 在全部 peephole/pool DSE/fold/unroll/cbz 之后调用 `armExpandCondSet` 展开为 `cmp / movw rD,#0 / it cond / movs rD,#1`（高寄存器用 `movw rD,#1`）。
  - 修复过程中发现：直接发射 IT 文本时，`armCoalesceHomeCopy`/`armFoldMoves` 会把条件 `movs` 后的 `mov` 折成条件写，导致 `tests/toscc_diff/extended_ops.c` 的 float_test 输出错误；伪指令延后展开彻底隔离文本 peephole。
  - 新增 `TestArmCondSetPseudoSurvivesPeepholeAndExpands` 与扩展 `TestArmEmitICmpUsesIT`（检查无伪指令残留）。
- `goc32/internal/as/thumb.go`、`as_test.go`
  - 汇编器新增 Thumb-2 IT 指令前缀（`it`/`itt`/`ite`... 最多 4 条）编码；单测固定 `it eq`/`ite ne`/`itt ne`/`ittt ne` 编码与 clang 一致。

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
# T3：用 build/tmp-size/toscc.exe 编译 9 个 .tos 后通过 tos deploy 上传 COM10/COM11
# 本卡数值由 build/tmp-size/{upload_new_hw.py,measure_new_hw.py} 采集
```

## 没跑

- T4 10/30 分钟 soak（scheduler/kernel/内存在本轮未改）。
- RP2040 Thumb-1 真板、RP2350 RV32 真板、ATK-DNRP2350AM、C3 真板均为 `NOT RUN`；本轮未刷新任何板子镜像。
- 函数对齐变体（`.balign 4`/`.balign 8`）仅做临时构建实测，未采用、未提交。
- 软件浮点专项未单独重测；本轮只改 ARM 代码生成/LICM 策略，RV32 行为回归覆盖。
