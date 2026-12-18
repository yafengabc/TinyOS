# toscc P1 后续：跨调用块寄存器分配、IR DSE、多调用点小函数内联（2026-12-18）

```text
commits:           e40d7ab  native32: RV32 block allocation across calls in free callee-saved regs
                   c7dca03  native32: IR dead-store elimination for direct allocas
                   b914051  native32: IR multi-call-site small-helper inlining
baseline:          7199c3c（上一轮 follow-up 验收卡）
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
logs:              build/testlogs/toscc-p1-*.log、toscc-fair-p1final-c3.log
                   （原始日志本地，不入库）
```

## 优化内容

- **RV32 跨调用块内寄存器分配（`e40d7ab`）**：
  `planBlockAllocCallSafe` 在带 `call` 的 basic block 中，利用函数未占用的
  callee-saved 寄存器（如 `s10/s11`）存放**活跃区间跨过 call** 的块内值，
  这些寄存器由 prologue/epilogue 只保存/恢复一次；不跨 call 的值仍走原路径，
  无 call 的块仍使用 caller-saved 寄存器、不增加 prologue 成本。
- **IR 死存储消除（`c7dca03`）**：
  新增 `dseModule`：同一 basic block 内对同一 non-escaping direct alloca 的
  多次 store，若中间没有 load，则删除较早的 store；call 和其他指针 store
  不会触碰 direct alloca。随后 DCE 删除死 store 的计算。
- **多调用点小函数内联（`b914051`）**：
  `InlineSmall` 允许 private `static` 小函数在最多 4 个调用点内联，条件为
  `size*count <= limit`（与单调用点共用预算）；单调用点路径不变；内联后再执行
  DSE + DCE。

## C3 COM4 实测（3 轮，校验和一致）

| 内核 | baseline `7199c3c` | 当前 | 校验和 |
|---|---:|---:|---|
| fib(24) | 17 ms | **16-17 ms** | 46368 |
| loop（5M） | 107 ms | **106-107 ms** | 1258973344 |
| array（256×20000） | 257-258 ms | **257-258 ms** | -373047296 |
| div（3M×4） | 656-657 ms | **657 ms** | 1188010927 |
| chase（4M） | 216 ms | **215-216 ms** | 2045989504 |
| switch（2M） | 230-231 ms | **230-231 ms** | 21933652 |

本批主要面向通用代码质量（P1-1 部分/P1-3 剩余项），fair benchmark 无回归；
与上一批 clang `-O2` 参考相比仍保持 loop/array/div/chase/switch 快、fib 慢约
2 ms。

差分：
- `diff_const.c`：`-985298610 / 2069347489 / -390901964`，`diff ok`
- `diff_misc.c`：`7313 2368 -1043735301 124819 -1573866608 14165`，`misc ok`
- 均与 clang `-O2` 一致。

## 体积（`bench_fair.c`）

- raw ELF 4221 B，LZ4TOS payload 2286 B，`.tos` 文件 2314 B（本批无变化）。
- `diff_const.c` 4537 → 2888 LZ4TOS；`diff_misc.c` 3833 → 2545 LZ4TOS
  （与上一批一致；这两个程序的规模主要由调用/内联结果决定）。

## 未做 / 已知阻塞

- 完整 P1-1 跨块/跨函数全局寄存器分配、P1-2 通用 IR mem2reg/SSA、P1-3 跨块
  GVN/IR LICM 尚未实现；本批只补了跨 call 块内分配和 DSE/多调用点内联。
- P0-3 Thumb-1 优化与验收需要 RP2040/RP2350 真机基线，当前硬件未接，`NOT RUN`。
- RVC 压缩指令/体积优化、完整分支布局与跳转表暂未做；clang 体积仍显著更小。
- C3 `/tests` 本轮测试文件已清理。
