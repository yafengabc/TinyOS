# toscc 第八轮：非十进制整数字面量按 C 规则落入 unsigned int，消除 CoreMark 64 位退化（RP2350 ARM + ESP32-C6，2026-12-21）

```text
commit:            a9dd076（代码）；本卡随后的文档提交
change:            前端字面量类型修正（P0-1/P1 共享 front end）：
                   - C11 6.4.4.1：无后缀的十六进制/八进制/二进制常量若值不在
                     int 范围但在 unsigned int 范围（0x80000000..0xffffffff），
                     其类型应为 unsigned int（32 位），不是 64 位 long。
                     原 lexer/front-end/IR 类型推导把 0x80000000..0xffffffff
                     一律当作宽 8 有符号 long，使 CoreMark 的
                     `bit_extract(x,from,to)` 宏 `0xffffffff << to` 变成 i64
                     移位/掩码/乘法并调用 __aeabi_lmul，inner loop 大量 spill。
                   - 在 lexer 的 hex/binary/octal 三个分支按上述 C 规则将
                     Unsig 置真（已有 u/L 后缀规则不变），同步 NumLit 注释；
                     IR/前端类型与 _Generic 规则一致。
                   - 新增 `TestNonDecimalLiteralFitsUnsignedInt`：验证
                     `_Generic(0xffffffff/0x80000000, unsigned int)` 与掩码
                     表达式不再产生 i64 IR。
baseline:          `3c76ef2`（第七轮代码 `492143e` + 文档）；沿用同板、同源码、
                   同 -O2 配置的 arm-r7/c6-r7 实测对照，未改 clang 基线。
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
                   artifact）、toscc-behavior --arch all（rv32/arm RIR+scripting）全 PASS
                   （本机 RV32 QEMU TCG 很慢，tu_floattest 约 451 s，临时运行副本把
                   commandwait/timeout 调大；仓库测试脚本未修改）；
                   新增字面量 unsigned int 类型/无 i64 IR 单测 PASS。
T1:                PASS：清除 build/user 后 go run ./cmd/tos build all
                   -> all 21 targets built。
T2:                PASS：QEMU smoke rv32/rv32smp/arm 均 SMOKE TEST OK；
                   prot stack expect 两项 PASS（arm MemManage / rv32 store access fault）；
                   rselftest 三目标仍输出 FAIL（既有 clang 构建内核/用户镜像问题，
                   见 docs/OPEN-ITEMS.md §63，与本轮 toscc 无关，不计 PASS）。
T3:                PASS：RP2350 ARM COM10 上传本轮 9 个 -O2 .tos，coremark 1000
                   6091–6092 ticks / 166 it/s / CRC d340（6.1 s < 10 s，CoreMark
                   不打印 validated）；另跑 coremark 2000：12183 ticks / 166 it/s /
                   `Correct operation validated` / CRC 0x4983。其余 8 程序校验通过。
                   ESP32-C6 COM11 同样 9 个 .tos 全部校验通过，coremark 6974–6975
                   ticks / 166 it/s / CRC d340；scripts/esp-c6/accept.py 48/48 PASS。
                   RP2040 Thumb-1、RP2350 RV32 真板 NOT RUN。
T4:                NOT RUN（未跑 10/30 分钟 soak；本轮未改内核/调度/文件系统）。
logs:              原始日志未提交：build/tmp-size/new-hw/{arm-r8,c6-r8}/
                   {results.json,run.log}、build/tmp-size/go-test-*-r8.log；
                   build/tmp-size/toscc_{compile-all,diff,user,regress,behavior}-r8.log；
                   build/tmp-size/build-all-r8.log、build/tmp-size/smoke-*-r8.log；
                   build/tmp-size/toscc_sizes.json、build/tmp-size/gen-sizes-r8.log；
                   build/tmp-size/c6-accept-r8.log。
```

## 关键实测（同板、同源码、同 -O2）

### ARM：RP2350 Pico 2 单核 `rpi-pico2`（COM10）

本轮 `arm-r8`（`a9dd076`）与上轮 `arm-r7`（`492143e`）同板同配置对照；clang `-O2` 为第三/四轮同板同源实测基线（本轮未改 clang）。

| 指标 | clang -O2 | toscc 本轮 a9dd076 | toscc 上轮 492143e | 本轮 / clang |
|---|---:|---:|---:|---:|
| CoreMark 1000 | 2005 ticks / 500 it/s | **6091–6092 ticks / 166 it/s** | 15798 / 66 | **3.04× 慢** |
| bench a1 / b / a2 | 31 / 7 / 31 ticks | **29 / 7 / 29–30** | 30 / 8 / 29 | **0.94 / 1.00 / 0.94–0.97×** |
| mbench memcpy/memset/memmove | 21 / 11 / 21 ms | **23–24 / 16 / 27–28** | 23 / 16–17 / 28 | **1.10–1.14 / 1.45 / 1.29–1.33×** |
| floattest fix16 / float | 19 / 112 ms | 35 / 371 | 34 / 371 | 1.84 / 3.31× |
| benchk fib/loop/array/div | 13 / 9 / 9 / 33 ms | 13 / 10 / 9 / 9–10 | 13 / 9 / 8–9 / 10 | 1.0 / 1.1 / 1.0 / 0.27–0.30× |
| smp -w 0 50 (blocks) | 823 | 874–884（中位 878） | 876–893（中位 884） | 1.07× |
| smpbench single (ms) | 29 | 29 | 30 | ~1.0× |
| piperace 64 KiB (ms / 结果) | 77（早期同场基线） | 91 / ok | 90 / ok | 同场持平* |
| swcost getpid / yield (ns) | 5.2k / 43.0k | 5.39–5.56k / 43.29–43.38k | 5.51–5.55k / 43.25–43.33k | ~1.0× |

\* CoreMark 1000 迭代从 15798 降到 **6091–6092 ticks（−61.4%，rate 66→166）**：`matrix_mul_matrix_bitextract` 由 179 行降到 97 行（帧 192→72 B），内层 `__aeabi_lmul`/64-bit 移位掩码与大量 spill 消失；`.tos` 13500→13368 B。因为 6.1 s 不足 CoreMark 10 s 要求，1000 迭代只报 CRC d340 不打印 validated；另跑 `coremark 2000` 得 12183 ticks / 166 it/s / `Correct operation validated` / CRC 0x4983。mbench/piperace 的 ±1 ms 为库布局漂移，均与上轮持平或相同代码路径。

### RV32：ESP32-C6 `esp32c6-generic`（COM11，`-O2`，页内填充保持 RVC）

本轮修改位于共享 front end，RV32 同样重编译全部 9 个基准并跑 accept.py。CoreMark 1000 次迭代耗时 <10 s，不打印 `Correct operation validated`，CRC 为 `d340`。

| 指标 | clang -O2 | toscc 本轮 a9dd076 | toscc 上轮 492143e | 本轮 / clang |
|---|---:|---:|---:|---:|
| CoreMark 1000 | 2163 ticks / 500 it/s | **6974–6975 / 166 / CRC d340** | 7935 / 142 / d340 | **3.22× 慢** |
| bench a1 / b / a2 | 44 / 8.7 / 44 ticks | 82–84 / 24 / 83 | 82–84 / 24 / 83 | 1.9 / 2.8 / 1.9× |
| mbench memcpy/memset/memmove | 25 / 12 / 26 ms | 34–35 / 17–18 / 34 | 34–35 / 17–18 / 34 | 1.4 / 1.4–1.5 / 1.3× |
| floattest fix16 / float | 14 / 108 ms | 45–46 / 333 | 46 / 333 | 3.3 / 3.1× |
| benchk fib/loop/array/div | 13 / 14 / 14 / 19 ms | 13 / 12 / 16–17 / 13–14 | 12–13 / 11–12 / 16–17 / 13–14 | 1.0 / 0.8 / 1.1–1.2 / 0.7× |
| smp -w 0 50 (blocks) | 667 | 717–721 | 719–723 | 1.08× |
| smpbench single (ms) | 45 | 45–46 | 45 | ~1.0× |
| piperace 64 KiB (ms / 结果) | 79–80 | 113 / ok | 98 / ok | 1.42×（布局漂移） |
| swcost getpid / yield (ns) | 4.94k / 26.9k | 5.00–5.01k / 27.00–27.13k | 5.00–5.13k / 27.01–27.13k | ~1.0× |

- C6 CoreMark 7935 → **6974–6975 ticks（−12.1%，rate 142→166）**；`.tos` 13350→13165 B。C6 本轮 9 个 `.tos`：coremark 13165、bench 2362、mbench 5563、floattest 6188、smpbench 3187、piperace 3647、swcost 1903、smp 3603、benchk 2030 B。
- `scripts/esp-c6/accept.py -p COM11 --no-reset`：**48/48 PASS**。

### 64 程序体积对比（`-O2`，`build/tmp-size/toscc_sizes.json` 本轮覆盖）

| 汇总 | toscc 上轮 O2 | toscc 本轮 O2 | clang O2 | 本轮 toscc 相对 clang |
|---|---:|---:|---:|---:|
| RV32 `.tos`（64 程序合计） | 331,781 | **331,595**（−0.06%） | 301,323 | +10.05% |
| RV32 raw ELF 合计 | 516,232 | **515,944**（−0.06%） | 410,672 | +25.63% |
| ARM `.tos` 合计 | 343,837 | **343,670**（−0.05%） | 357,366 | **−3.83%** |
| ARM raw ELF 合计 | 534,028 | **533,900**（−0.02%） | 470,560 | +13.46% |

- `-Oz`：RV32 本轮 `.tos` 331,393 / raw 513,384；ARM `.tos` 343,661 / raw 533,900。
- 体积变化集中于 CoreMark/bitextract：64 程序口径 CoreMark raw ARM 20304→20176 B（−128）、RV32 21604→21316 B（−288）；全量合计 `.tos`/raw 均小幅下降（map 布局有几十字节浮动）。

## 本轮改动

- `goc32/internal/frontend/lexer.go`、`ast.go`
  - hex / binary / octal 三个整数字面量分支：无后缀时若值 `> 0x7fffffff && <= 0xffffffff`，按 C11 6.4.4.1 将 `IsUnsig/Unsig` 置真（unsigned int 32 位），已有 `u`/`L` 后缀路径不变。
  - 注释明确 Unsig 包含后缀与“仅适合 unsigned int 的非十进制值”两种来源。
- `goc32/internal/ir/features_test.go`
  - 新增 `TestNonDecimalLiteralFitsUnsignedInt`：`_Generic(0xffffffff/0x80000000, unsigned int)` 成功，且 `x & ~(0xffffffff << 4)` 翻译后不再含 `i64` 操作。
- 生成结果验证：ARM/RV32 `core_matrix.s` 的 `matrix_mul_matrix_bitextract` 从 179 行降到 97 行，摆脱 `__aeabi_lmul` 与 64 位栈溢出；CoreMark/C6 `.tos` 同步缩小。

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
- 软件浮点专项未单独重测；本轮改动位于共享 C 前端，ARM/RV32 真板与 QEMU 差分/行为回归均已覆盖。
