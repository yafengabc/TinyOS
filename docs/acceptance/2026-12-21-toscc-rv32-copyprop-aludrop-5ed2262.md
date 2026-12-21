# toscc 第十四轮：RV32 块内单次使用 copy 传播 + 冗余 ALU 消除（真板测量，2026-12-21）

```text
commit:            5ed2262（本轮全部效果，已推送）
change:            RV32 后端（goc32/internal/native32/peephole.go）两个新 pass，
                   都挂在 peepholeRV32FuncOpt 流水线里：
                   - rv32FoldSingleUseCopies（在 rv32FoldCopies 之后）：`mv d, s`
                     后 d 在**本基本块内**被读恰好一次、其后被重写、期间 s 未被写，
                     就删掉 mv 并把那一处读的源换成 s。块边界是硬约束：标签可能从
                     别处跳进来，d 在那边是活的。第一版扫到函数末尾 -> CoreMark
                     首迭代 `load access fault at 0x801015b4, address 0xc4554220`；
                     现在遇到任何标签、call/tail/jal/jalr/ret/分支、s 被写立即 abort。
                     配套 rv32SubRegRead：该指令若同时写 old，只替换第一个逗号之后的源位。
                   - rv32DropRedundantAlu（跑两次：FoldSingleUseCopies 后 +
                     HoistLoopInvariants 后）：按块维护值号表 map[reg]canonExpr，
                     同目的寄存器 + 同表达式 + 期间无操作数被写则删除。表必须被
                     **每一次寄存器写**作废（含 lw/mv）——只失效"纯 ALU"分支里的表项
                     是第二个误编译的成因。表达式自引用（`addi w, w, 1`）永不算冗余。
                     跑两次是因为循环外提会删掉一次地址重载，正好留下两条相邻的相同计算。
baseline:          `64434a7`（第十二轮，真板 12215 ticks / 2.494x）
target/config:     真板 ATK-DNRP2350AM，Hazard3 RV32 ×2 @150 MHz，tick Hz 1000，
                   `atk-dnr2350am-rv32-smp` 镜像，经**原生 USB CDC 控制台 COM26**
                   （2e8a:000a；本轮 CH343 的 COM14 未使用）；
                   另 QEMU rv32（virt, rv32imc）指令计数；T1 全目标；T2 smoke rv32/arm
board/port/image:  COM26（USB CDC），镜像 `build/tinyos-atk-dnr2350am-rv32-smp.uf2`
                   （板上跑的是 15:0x 构建，`/bin/cm_tu`、`/bin/cm_base` 由 tosput
                   经 xfer 行协议推入，未重烧 flash）
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4（板上 `/bin/coremark` 的
                   构建者）；QEMU 11.1.3；python 3.14.9；pyserial 3.5
host:              Windows 11 / PowerShell 7.6.4
T0:                PASS（goc32 全模块 go build/vet/test -count=1；toscc-compile-all
                   rv32/arm 各 54/54 + 11/11 目录；toscc-behavior rv32 全 PASS；
                   toscc-user rv32+arm 全 PASS；toscc-regress 全 PASS；
                   toscc-diff rv32 抽样 6 例 18 pair PASS；root 仅既有
                   `TestPinnedToolchainSources` 漂移 FAIL，见 OPEN-ITEMS §15；
                   全量 diff `NOT RUN`：本机 TCG 下单例 300 s 超时）
T1:                PASS：`go run ./cmd/tos build all` -> all 21 targets built
T2:                PASS：QEMU smoke rv32/arm 均 `SMOKE TEST OK`
T3:                PASS：RV32 与 ARM(M33) 两个镜像都上板跑过 CoreMark 2000 迭代，crcfinal 0x4983 与 clang 逐位相同；ARM 侧基线与本轮 ticks 相同（无回归）
T4:                NOT RUN（soak 未跑）
logs:              build/opt/{board_measure.py,board_cm.log,board_rep.log,
                   board_base.log,tu_coremark_board.tos,tu_base.tos}；本机工具与产物，
                   不入库
```

## CoreMark 真板（2000 迭代，同一镜像同一端口，`Total ticks` @1 kHz）

| 版本 | ticks | iter/s | 相对 clang |
|---|---|---|---|
| clang -O2（`/bin/coremark`，跑两次） | 4899 / 4895 | 408 | 1.000× |
| toscc `64434a7` 基线 | 12215 | 163 | **2.494×** |
| toscc `5ed2262`（本轮） | 11566 / 11571 | 172 | **2.362×** |

两次重复的抖动 ≤0.1%，比值 12215/4897 -> 11569/4897 = **2.494× -> 2.362×**，即
本轮实际提速 **5.3%**。四组 CRC（`list=0xe714 / matrix=0x1fd7 / state=0x8e3a /
final=0x4983`）在 clang、基线、本轮三者上完全一致，`Correct operation validated`。

同一天 QEMU icount 的读数是 2.577× -> 2.423×（−6.0%），方向与真板一致，但绝对值
比真板高约 0.06——QEMU 的 TCG 指令计数没有建模真板的 cache/取指行为，只能看趋势。

## ARM（M33）侧回归核查：无回归

同一块板刷 `tinyos-atk-dnr2350am-smp.uf2`（Cortex-M33 ×2 @150 MHz，tick Hz 1000，
同样是 USB CDC COM26），2000 迭代：

| 版本 | ticks | iter/s | 相对 clang |
|---|---|---|---|
| clang -O2（`/bin/coremark`，跑两次） | 4087 / 4085 | 489 | 1.000× |
| toscc `64434a7` 基线 | 10902 | 183 | 2.668× |
| toscc `5ed2262`（本轮） | 10902 | 183 | **2.668×** |

两者 ticks 完全相同，`crcfinal 0x4983`、`Correct operation validated`。代码层面更强
的证据：`user/coremark/*.c` **7 个 TU** 用两个编译器各出一份 ARM 汇编，**逐字节相同**
（`Compare-Object` 无差异）。本轮两个 pass 只挂在 RV32 流水线里，ARM 后端没有入口。

ARM 的真板比值是 2.668×，而 QEMU 一直报 2.500×——和 RV32 一样，QEMU 的指令计数
高估了 toscc 的相对表现（这次低估了差距，方向相反）。

## 静态指令数

内联合成镜像（整个 CoreMark 进 main，rv32）：1056 -> **996**（clang 520）；
`mv` 190 -> 168。

真实 per-TU 产物（`toscc -S user/coremark/core_matrix.c`）的内层循环仍是
**9 条/元素**（`add idx` / `slli ×2` / `add ×2` / `lh` / `mul` / `sw` / `addi i`），
clang 约 6 条。本轮两个 pass 动不到它：那 9 条里没有可折的 mv，也没有重复表达式，
缺的是**归纳变量强度削弱**（指针增量）。`rv32TryPointerizeFunc` 目前只认
`la base, sym` + `slli` + `add` 的全局符号形状，匹配不上"基址是参数、一个循环里
两路数组、8× 展开"的形态——这是下一轮的靶子。

## 复跑命令

```powershell
cd D:\projects\TinyOS\goc32; go build -o ..\build\toscc.exe .
build\toscc.exe -target rv32 -tos . -o build\opt\tu_coremark_board.tos user\coremark
C:\Program Files\Python314\python.exe build\opt\board_measure.py COM26 `
  --put build\opt\tu_coremark_board.tos /bin/cm_tu "coremark 2000" "cm_tu 2000"
go run ./cmd/tos build all
go run ./cmd/tostest smoke -target rv32 -commands "ps, ls /bin | wc, cat /proc/execfmt, piperace, prot stack, deep 3"
```

基线复现：`git worktree add build\wt-base 64434a7`，在 `build/wt-base/goc32` 里
`go build`，再用它编 `user/coremark` 得 `tu_base.tos`，同样 tosput 进 `/bin/cm_base`。

