# toscc RV32 优化批次：clang 对拍 + 寄存器/IR/循环/尾递归（2026-12-18）

```text
commits:           296348a  RV32 pointerizer require affine index induction
                   5453541  RV32 use all twelve callee-saved registers
                   7a6ae62  RV32 hoist liveness over enclosing loops
                   f2c2fbc  IR constant folding and algebraic simplification
                   e43a10c  IR block-local value numbering and load CSE
                   3a0dace  RV32 share quotient for constant div/rem pairs
                   ba0b1e2  keep RV32 callee-saved-register test runtime-dependent
                   2c47d4f  RV32 hoist loop-invariant la and repeated expressions
                   d9657b2  IR tail recursion modulo associative op
                   11cedeb  RV32 keep call results in a0 across pure instructions
baseline:           057581a（代码同 462bbc6）
target/config:      toscc host，-target esp32c3（RV32IMC）；TinyOS 内核镜像不变
board/port/image:   ESP32-C3-MINI-1 双口板 COM4 CH343 UART0（115200）；
                    现有镜像（含 xfer）上部署/运行 .tos
toolchain:          go 1.27.x / toscc（纯 Go）；clang 对拍用
                    tos deploy -target esp32c3-generic（-opt -O2 与默认 -Oz）
host:               Windows 11 / PowerShell
T0:                 PASS
                    - goc32: go test ./... -count=1 PASS
                    - goc32/internal/native32: go test ./... -count=1 PASS
                    - TinyOS: go build ./... PASS；go vet ./... PASS；
                      go run ./cmd/tos build -target rv32 PASS
                    - toscc 样例：go run . ../user/hello.c -o
                      ../build/toscc-hello.tos PASS（1809 -> 1234 LZ4TOS）
                    - TinyOS go test ./... -count=1 仅既有
                      TestPinnedToolchainSources FAIL（兄弟仓 tinyos-script
                      源码漂移，与本次改动无关）；无新增失败
T1/T2:              NOT RUN（仅 goc32 编译器改动，内核镜像字节不变）
T3:                 PASS（C3 COM4：3 轮 benchmark + clang 对拍 + 差分校验）
T4:                 NOT RUN
NOT RUN 硬件:       RP2350（Pico 2 ARM/RV32 SMP）、RP2040、ESP32-P4、ATK 均未接
logs:               build/testlogs/toscc-final-*.log、
                    build/testlogs/toscc-fair-*-c3.log、
                    build/testlogs/toscc-diff-*.log
                    （原始日志本地，不入库）
```

## 优化内容

- **RV32 pointerizer 正确性（`296348a`）**：指针化前验证 index 是仿射归纳变量（入口
  常量初值、每轮 +1 且唯一写、body/header/latch 不改写），并按 `sym+init*size`
  初始化指针；修复指针追逐 `p = chase[p]` 与 `i != 0` 起始循环的误优化。
- **RV32 使用全部 12 个 callee-saved 寄存器（`5453541`）**：`s0-s11` 参与
  `planRegVars`/`forwardDirectLoads`（阈值 4 次访问），减少热循环局部变量的栈存取。
- **RV32 常量提升活跃性修复（`7a6ae62`）**：`rv32PickTRegs` 改为汇编 CFG 的
  t0-t6 活跃性分析，修复嵌套循环中内层常量覆盖外层活寄存器的问题。
- **IR 常量折叠与代数化简（`f2c2fbc`）**：32 位常量算术/比较/标量 cast 折叠，
  `x+0`/`x*1`/`x*0`/`x^x`/`x&x`/全 1 mask/移位 0/等价 icmp/select 化简；
  除零、`INT_MIN/-1`、移位按 RISC-V 结果处理，i64 保持不动。
- **IR 块内 CSE/load 去重（`e43a10c`）**：同一 block 重复纯运算（交换律规范化）
  及无中间 store 的非逃逸 direct alloca 重复 load 消除；不做 store→load 转发，
  保留后端 reg-var 直接寄存器路径。
- **RV32 常量 div/rem 共享商（`3a0dace`）**：同 block 同被除数/除数的 `x/c` 与
  `x%c` 配对，`%` 复用已算商 `x - q*c`（必要时把纯 quotient 指令前移），
  乘常量走移位/加减强度削减；C3 `div` 850→676 ms。
- **RV32 `la`/循环不变表达式外提（`2c47d4f`）**：`la qX,sym` 与
  重复的循环不变条件计算外提到空闲 t 寄存器；使循环 latch 变成简单比较分支，
  触发已有分组展开。
- **IR 尾递归模结合运算（`d9657b2`）**：对纯自递归
  `ret op(f(a), f(b))`（op=add/mul/and/or/xor，参数全部 spill 到入口 direct
  alloca，无逃逸 alloca/其他 call/phi）引入累积器循环，base return 与累积器
  合并；`fib` 递归调用数减半。
- **RV32 call 结果 a0 直传（`11cedeb`）**：结果在同一 block 后续使用且中间无
  call 时保持 a0，去掉 `mv a5,a0` 等。

## clang 对拍（C3 COM4，3 轮，校验和全部一致）

同一临时 benchmark `bench_fair.c`（不入库）：为防 clang 把循环闭式折叠，
循环上界带 `extra = argc - 1`（板上 argc=1、extra=0），loop 内核改为顺序依赖
`s = s * 3 + i`，并增加 pointer chase / switch 两个内核。

| 内核 | toscc 基线 `057581a` | toscc 本批 | clang `-O2` | clang `-Oz` | 校验和 |
|---|---:|---:|---:|---:|---|
| fib(24) | 29 ms | **17-18 ms** | 15 ms | 14 ms | 46368 |
| loop（5M `s=s*3+i`） | 225-226 ms | **106-107 ms** | 290 ms | 258 ms | 1258973344 |
| array（256×20000） | 291-293 ms | **291 ms** | 396-397 ms | 429 ms | -373047296 |
| div（3M×4 除/模） | 1102 ms | **676 ms** | 734-735 ms | 2048 ms | 1188010927 |
| chase（4M 指针追逐） | 489 ms | **215-216 ms** | 232 ms | 258 ms | 2045989504 |
| switch（2M 8 路 switch） | 243 ms | **243-244 ms** | 248 ms | 306 ms | 21933652 |

- toscc 在 loop/array/div/chase/switch 上优于 clang `-O2`；fib 从 29→17-18 ms，
  仍比 clang `-O2` 15 ms 慢约 2-3 ms（clang 的递归循环更紧凑）。
- 中间节点（C3 3 轮）：`5453541` 后 div 1102→850 ms、chase 489→386 ms；
  `3a0dace` 后 div 850→676 ms；`2c47d4f` 后 loop 225→107 ms、chase 386→216 ms。

## 差分正确性（C3 COM4）

- `diff_const.c`（sval/uval 边界值 ±21 常量 signed/unsigned div/rem、INT_MIN、
  负常量、所有 mul 常量形状）：toscc 当前与基线/`clang -O2` 输出一致：
  `-985298610 / 2069347489 / -390901964`，`diff ok`。
- `diff_misc.c`（嵌套循环/continue、struct 复制/字段运算、字符串/char、11 路
  switch fallthrough、LCG 位运算、非结合递归 `recsub`、结合递归 `recsum`、
  10 个局部变量）：toscc 与 `clang -O2` 输出一致：
  `7313 2368 -1043735301 124819 -1573866608 14165`，`misc ok`。
- 修复过程中发现并补充单测的回归：嵌套循环常量外提覆盖外层活 t 寄存器
  （`7a6ae62`）、指针追逐被错误 pointerize（`296348a`）。

## 体积（`bench_fair.c`）

| 编译器 | raw ELF | LZ4TOS payload | .tos 文件 |
|---|---:|---:|---:|
| toscc 基线 `057581a` | 3789 B | 2196 B | 2224 B |
| toscc 本批 | 4285 B | 2247 B | 2275 B |
| clang `-O2` | 1926 B | — | 1556 B |
| clang `-Oz` | 1734 B | — | 1375 B |

- 本批 raw ELF +496 B（主要来自 loop/chase 触发 16× 分组展开），
  LZ4TOS 信封仅 +51 B（重复展开模式压缩率高）。
- 仍显著大于 clang 产物；后续若需压体积可评估按 body 大小的展开阈值/体积预算
  （roadmap P2），但不能牺牲当前速度回归。

## 未做 / 说明

- 本轮未做：P0-3 Thumb-1 真机基线/优化、P1-1 全局线性扫描寄存器分配、
  P1-2 完整 mem2reg/SSA、P1-3 的 LICM 通用 IR 版本/多调用点内联、P2 分支布局。
- 未接硬件 RP2350/RP2040/P4/ATK 全部 `NOT RUN`；C3 测试文件已从板子清理。
