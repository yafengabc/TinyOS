# toscc 第十三轮：RV32 常量外提扩展 + `mv` 折叠进双地址指令（QEMU 指令计数，2026-12-21）

```text
commit:            1b527f0（t 寄存器常量与 sp 基址外提）
                   d61d45e（`mv d, s` 折叠进下一条双地址指令，含本轮全部效果）
change:            RV32 后端（goc32/internal/native32）：
                   - rv32_hoist.go：rv32SplitHoistAtom 除 `li qX, imm` / `la qX, sym`
                     外，新增识别 `li tX, imm` 与 `addi X, sp, imm`（X 为 scratch 或
                     t 寄存器）。这两类外提等于把寄存器从循环内的生产者手里拿走，所以
                     新增 rv32HoistTSafe 先做证明：循环每个基本块里该寄存器的**首次**
                     提及必须就是这条物化，否则该寄存器在本循环内保持原样（收集与改写
                     两处都按这张表把关）。
                   - peephole.go：新增 rv32MoveIntoNext，把 `mv d, s` 折进紧随其后、
                     写 d 且把 d 当源读**恰好一次**的双地址指令：
                     `mv a4, s0 / slti a4, a4, 3` -> `slti a4, s0, 3`。分支、跳转、
                     调用、store 一律不折。寄存器拼写按 sameReg/canonReg 处理
                     （q0/a4、q1/a5，该 pass 在改名前后各跑一次）。
baseline:          `64434a7`（第十二轮 rv32 2.577x / arm 2.500x）
target/config:     QEMU rv32（virt, rv32imc）/ arm（mps2-an385）指令计数；
                   T1 全目标构建；T2 smoke rv32/arm；toscc 全脚本。
board/port/image:  无真板（COM10/COM11 未连接），T3/T4 `NOT RUN`。
toolchain:         go 1.27.3 windows/amd64；clang 23.1.8；QEMU 11.1.3；
                   python 3.14.9
host:              Windows 11 / PowerShell 7.6.4
T0:                PASS（goc32 全模块 go build/vet/test -count=1；root 仅既有
                   `TestPinnedToolchainSources` 漂移 FAIL，见 OPEN-ITEMS §15）；
                   toscc-compile-all rv32/arm 各 54/54 + 11/11 目录；
                   toscc-behavior rv32 全 PASS；toscc-user rv32+arm 全 PASS；
                   toscc-regress 全 PASS；toscc-diff rv32 抽样 6 例 PASS
                   （abi/loops_opt/control/pointers/structs/varargs，18 pair）；
                   **全量 diff `NOT RUN`**：本机 TCG 下 `tos deploy` 单例 300 s
                   超时（既有环境限制，见第九轮卡片）。
T1:                PASS：`go run ./cmd/tos build all` -> all 21 targets built。
T2:                PASS：QEMU smoke rv32/arm 均 `SMOKE TEST OK`。
T3:                NOT RUN（无真板）。
T4:                NOT RUN（无真板）。
logs:              build/opt/{cm_v5.s,cm_v6.s,cm_v7.s,insn_mix.py,mvbefore.py,
                   cm_pair.py}；本机工具，不入库。
```

## CoreMark（QEMU icount，400 迭代，同一 boot，四组 CRC 与 clang 逐位相同）

| 版本 | toscc | clang | 比值 |
|---|---|---|---|
| `64434a7` 基线 | 269 ms | 104 ms | 2.577× |
| `1b527f0` 常量/sp 基址外提 | 267 ms | 104 ms | 2.567× |
| `d61d45e` + `mv` 折叠 | **251 ms** | 104 ms | **2.413×** |

100 迭代读数为 67 ms → 63 ms（clang 26 ms），CRC `list=0xe714 /
matrix=0x1fd7 / state=0x8e3a` 均与 clang 一致。

## 静态指令数（内联后的 CoreMark 镜像，rv32，clang 520）

| 项 | `64434a7` | `d61d45e` | clang |
|---|---|---|---|
| 总指令 | 1079 | **1056** | 520 |
| `mv` | 209 | 190 | 37 |
| 可折 `mv`+双地址对 | 19 | 0 | — |
| `addi` | 158 | 156 | 70 |

矩阵内层循环（每元素）：`mv a0, s0 / mul a5, a0, t0 / add a4, t1, a5 /
addi a0, a4, 24 / …`，其中 `t1 = sp+24`、`t0 = 68` 已由循环前提出，循环内不再
重新物化；循环尾 `mv a4, s0 / addi a4, a4, 1` 合并为 `addi a4, s0, 1`。

## 复跑命令

```powershell
cd D:\projects\TinyOS\goc32; go build -o ..\build\toscc.exe .
C:\Program Files\Python314\python.exe D:\projects\TinyOS\build\opt\cm_pair.py --arch rv32 --iters 400
C:\Program Files\Python314\python.exe D:\projects\TinyOS\scripts\toscc-compile-all.py --arch all --keep-log
go run ./cmd/tos build all
go run ./cmd/tostest smoke -target rv32 -commands "ps, ls /bin | wc, cat /proc/execfmt, piperace, prot stack, deep 3"
```
