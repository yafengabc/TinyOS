# toscc RV32 后续优化：循环不变量/展开偏移调度/守卫折叠/同段 call JAL（2026-12-18）

```text
commits:           aab3e27  native32: RV32 hoist invariant loop bounds in place
                   d0e63b6  native32: RV32 unroll pointer offsets with load-use scheduling
                   c05e8d2  native32: RV32 fold immediate-bound unroll group guard
                   29a6bb5  as: encode same-section RV32 calls as a single JAL
baseline:          e559a90（含上一批 clang 对拍验收卡）
target/config:     toscc host，-target esp32c3（RV32IMC）；TinyOS 内核镜像不变
board/port/image:  ESP32-C3-MINI-1 双口板 COM4 CH343 UART0（115200）；
                   现有镜像（含 xfer）上部署/运行 .tos
toolchain:         go 1.27.x / toscc（纯 Go；内部 as/ld）
host:              Windows 11 / PowerShell
T0:                PASS
                   - goc32/internal/native32: go test ./... -count=1 PASS
                   - goc32: go test ./... -count=1 PASS（含 internal/as、internal/ld）
                   - TinyOS: go build ./... PASS；go vet ./... PASS；
                     go run ./cmd/tos build -target rv32 PASS
                   - toscc 样例：go run . ../user/hello.c -o
                     ../build/toscc-hello.tos PASS（1809 -> 1234 LZ4TOS）
                   - TinyOS go test ./... -count=1 仅既有
                     TestPinnedToolchainSources FAIL（兄弟仓 tinyos-script
                     源码漂移，与本次改动无关）；无新增失败
T1/T2/T4:          NOT RUN（仅 goc32 编译器改动，内核镜像字节不变）
T3:                PASS（C3 COM4：fair 3 轮 + diff_const/diff_misc）
NOT RUN 硬件:      RP2350（Pico 2 ARM/RV32 SMP）、RP2040、ESP32-P4、ATK 均未接
logs:              build/testlogs/toscc-followup-*.log、
                   build/testlogs/toscc-fair-*.log
                   （原始日志本地，不入库）
```

## 优化内容

- **就地外提循环不变上界（`aab3e27`）**：
  `rv32HoistLoopInvariants` 允许目标寄存器在循环体内被写后读，并在所有 t 寄存器
  都被占用时，把不变表达式就地更新到其 t 源寄存器（要求旧值在循环出口已死）。
  `div`/`switch`/`array` 外层的循环上界 `add` 移到循环前，header/latch 改为直接
  寄存器比较。
- **展开偏移折叠 + load-use 调度（`d0e63b6`）**：
  分组展开识别体尾的 `addi ptr, ptr, K`，各副本使用固定偏移 `0..(factor-1)*K`、
  组尾只做一次指针增量；同时增加 `rv32ScheduleLoadUse`，把与 load 消费无依赖的
  纯 ALU 指令改名到函数内未使用的 caller-saved 寄存器并前移到 load 与消费者之间，
  填补 load-use 延迟（单独偏移折叠在 C3 上因暴露 load-use stall 曾退化 291→295 ms，
  组合调度后恢复并提速）。
- **常量上界展开守卫折叠（`c05e8d2`）**：
  `idx + (factor-1) < bound` 折叠为 `idx < bound-(factor-1)`，在调整后立即数
  适配 12-bit 时把守卫从 3 条指令降为 2 条。
- **同 section call 直接 JAL（`29a6bb5`）**：
  汇编器对已在当前 section 定义的目标（主要是自递归 call）发射单条
  `jal ra, offset`，跨 section/外部/前向调用仍保留两字 `auipc+jalr` 与 RVCall
  重定位，保证两遍汇编大小一致。

## C3 COM4 实测（3 轮，校验和全部一致）

沿用上一轮临时 `bench_fair.c`（clang-resistant；不入库）：

| 内核 | toscc 基线 `e559a90` | toscc 本批 | 校验和 |
|---|---:|---:|---|
| fib(24) | 17-18 ms | **17 ms** | 46368 |
| loop（5M） | 106-107 ms | **107 ms** | 1258973344 |
| array（256×20000） | 291 ms | **257-258 ms** | -373047296 |
| div（3M×4） | 676 ms | **656-657 ms** | 1188010927 |
| chase（4M） | 215-216 ms | **216 ms** | 2045989504 |
| switch（2M） | 243-244 ms | **230-231 ms** | 21933652 |

- 相对上一批 clang 参考：clang `-O2` 为 fib 15、loop 290、array 396-397、
  div 734-735、chase 232、switch 248 ms；本批 toscc 在 loop/array/div/chase/
  switch 均快于 clang `-O2`，fib 17 ms（仍比 clang 慢 2 ms）。
- 差分：`diff_const.c` 输出 `-985298610 / 2069347489 / -390901964`、`diff ok`；
  `diff_misc.c` 输出 `7313 2368 -1043735301 124819 -1573866608 14165`、
  `misc ok`，与 clang `-O2` 完全一致。

## 体积（`bench_fair.c`）

| 版本 | raw ELF | LZ4TOS payload | .tos 文件 |
|---|---:|---:|---:|
| 上一批 `e559a90` | 4285 B | 2247 B | 2275 B |
| 本批 `29a6bb5` | 4221 B | 2286 B | 2314 B |

- raw ELF -64 B（同段 call JAL、守卫折叠、偏移折叠）；LZ4TOS payload
  +39 B（展开偏移序列的 LZ4 压缩率略低于重复增量模式）。
- 对比 clang `-O2` 仍明显更大（raw 1926 B / .tos 1556 B）；体积优化
  （RVC、按体积预算调整展开）仍是后续候选。

## 未做 / 说明

- 本轮未改动：全局跨块寄存器分配（P1-1）、完整 mem2reg（P1-2）、IR 通用
  GVN/LICM/DSE/多调用点内联（P1-3）、Thumb-1（P0-3，缺 RP2040/RP2350 硬件）、
  RVC 压缩指令。
- C3 `/tests` 下本轮测试文件已清理；其他板卡未接，`NOT RUN`。
