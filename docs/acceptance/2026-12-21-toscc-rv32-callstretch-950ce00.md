# toscc 第十二轮：RV32 调用块内 caller-saved 分配 + 池槽 DSE 接线修复（QEMU 指令计数，2026-12-21）

```text
commit:            5353fc7（调用块内 caller-saved 分配）；
                   950ce00（池槽 DSE 接线修复，含本轮全部效果）
change:            RV32 后端（goc32/internal/native32）：
                   - planBlockAllocCallSafe：含调用的块不再整块跳过。值若整个
                     生存期落在一次调用的**某一侧**（不与任何 call 相交），
                     分配 caller-saved a2/a3/a6/a7；a0/a1 留给调用返回值与
                     a0 alias；被调用读取的值按实参处理（实参按 a0..a7 升序
                     写，寄存器可能先被覆盖），仍走 callee-saved 或槽。
                   - 两个钉住"调用块不分配"旧策略的单测随策略同批更新，理由
                     写在提交说明里。
                   - peepholeRV32FuncOpt：rv32DropPoolStores 之前收到的是 `out`
                     （与 `res` 共用底层数组、长度未截断，读到的是陈旧尾巴），
                     而且它的返回值紧接着被"从 `res` 重新折叠"覆盖掉——该 pass
                     一直是死代码。改为 `rv32DropPoolStores(res)` 并把结果继续
                     向下传递。
baseline:          `3af48df`（第十一轮 rv32 2.923x / 修接线前 2.885x）
target/config:     QEMU rv32（virt, rv32imc）/ arm（mps2-an385）指令计数；
                   T1 全目标构建；T2 smoke rv32/arm；toscc 全脚本。
board/port/image:  无真板（COM10/COM11 未连接），T3/T4 `NOT RUN`。
toolchain:         go 1.27.3 windows/amd64；clang 23.1.8；QEMU 11.1.3；
                   python 3.14.9
host:              Windows 11 / PowerShell 7.6.4
T0:                PASS（goc32 全模块 go build/vet/test -count=1；root 仅既有
                   `TestPinnedToolchainSources` 漂移 FAIL，见 OPEN-ITEMS §15）；
                   toscc-compile-all rv32/arm 各 53/53 + 11/11 目录；
                   toscc-behavior rv32 全 PASS；toscc-user rv32+arm 全 PASS；
                   toscc-regress 全 PASS（rv32 8 + arm 3 artifact）；
                   toscc-diff rv32 抽样 6 例 PASS（abi/loops_opt/control/pointers/
                   structs/varargs），**全量 rv32 diff `NOT RUN`**：本机 TCG 下一个
                   `tos deploy` 步骤超 300 s 的单例超时（既有环境限制，见第九轮卡片）。
T1:                PASS：`go run ./cmd/tos build all` -> all 21 targets built。
T2:                PASS：QEMU smoke rv32/arm 均 `SMOKE TEST OK`。
T3:                NOT RUN（无真板）。
T4:                NOT RUN（无真板）。
logs:              build/opt/{cm_rv32_v4.s,insn_mix.py,slotmix.py,loop_size.py,
                   ngrams.py}；本机工具，不入库。
```

## 关键数据（CoreMark 100 迭代，QEMU -icount，1 指令 = 1 ns）

| 版本 | rv32 toscc | rv32 比值 | arm toscc | arm 比值 | CRC |
|---|---|---|---|---|---|
| `3af48df` 基线 | 78 ms | 3.000× | 60 ms | 2.500× | 四组全等 |
| 第十一轮 `ed5280e` | 76 ms | 2.923× | 60 ms | 2.500× | 四组全等 |
| 调用块分配 `5353fc7` | 75 ms | 2.885× | 60 ms | 2.500× | 四组全等 |
| + DSE 接线修复 `950ce00` | **67 ms** | **2.577×** | 60 ms | 2.500× | 四组全等 |

静态指令数（内联后的完整 CoreMark 镜像，同一份 IR）

| | 基线 `3af48df` | `5353fc7` | `950ce00` | clang -O2 |
|---|---|---|---|---|
| 总指令 | 1579 | 1392 | **1079** | 520 |
| 槽 store | 470 | 276 | **41** | 36 |
| 槽 load | 95 | 39 | 45 | 44 |
| `mv` | 161 | 236 | 209 | 37 |

槽流量已降到 clang 水平；剩余差距集中在 `mv`（209 vs 37）、`addi`、`li`、`alui`，
即"每个 SSA 值经 q0 中转"的栈机形态，靠块内分配无法再压。

## 复跑

```powershell
cd D:\projects\TinyOS\goc32; go build -o ..\build\toscc.exe .
cd D:\projects\TinyOS; python build\opt\cm_pair.py --arch rv32 --iters 100
cd D:\projects\TinyOS; python scripts\toscc-behavior.py --arch rv32 --keep-log
cd D:\projects\TinyOS; python scripts\toscc-user.py --arch all --keep-log
cd D:\projects\TinyOS; python scripts\toscc-regress.py
```
