# toscc RV32 第三十一轮：旋转循环头部的重新加载合并进预取

- 日期：2026-12-22
- 变更：`goc32/internal/native32/rv32_rotpreload.go`（新增）、`peephole.go`（管线挂载）
- 代码 commit：`c559413`（已推）
- 目标：ATK-DNRP2350AM，RP2350A，Hazard3 RV32 ×2 @150 MHz，USB CDC `COM26`（`2e8a:000a`），tick 1 kHz
- 镜像：`-target rv32 -no-rvc`，LZ4TOS 信封，14032 → **14034 B**

## 结论

真板 CoreMark 2000 迭代 **7871 → 7699 ticks（−172，−2.19%）**，四个 CRC
全部不变（`e9f5 e714 1fd7 8e3a 4983`），`ok=True`。整份镜像只命中
**1 处**折叠（`core_state_transition`），但正是最热的每字符路径，所以单价
很高：去掉 1 条 load（13~14 → 12~13 条/字符）连带去掉 load-use 停顿与
地址计算。

## 改动

`for (; *p; p++)` 被 `rv32RotateLoops` 旋转成"尾部预取、回边测试"：

```
.L3: lbu a4, 1(a3)          # 预取下一个字节
     addi a3, a3, 1
     bnez a4, .L5
.L5: beq a2, t2, .L4        # 循环条件 state != CORE_INVALID
.L2: lbu s0, 0(a3)          # <- 同一个字节，再读一次给循环体用
     xori a4, s0, 44
```

预取到的字节正是循环体要的，但 `a4` 一条指令之后就被 `xori` 当暂存占用，
所以发射器把字节重新读进循环体扫描的那个寄存器。新 pass
`rv32FoldRotatedReloads` 让字节从预取起就留在循环体的寄存器里，删掉第二次
读取：

```
.L3: lbu s0, 1(a3)
     addi a3, a3, 1
     bnez s0, .L5
.L5: beq a2, t2, .L4
.L2: xori a4, s0, 44
```

成立条件（缺一不折叠）：

1. 回边目标 `J` 只有一个分支前驱；`J` 之后到重载之间只走单一路径，
   途经的标签都不是别处的跳转目标（否则有旁路入口）。
2. 预取寄存器 `R` 在重载之后第一次出现必须是**纯写**（本例是 `xori a4, ...`
   的目的操作数），否则它还被当字节读，改名会读到旧值。
3. 重载寄存器 `S` 在预取与重载之间不得被提到。
4. 途经的条件分支目标块不得在写 `S` 之前**读** `S`（只写不算，例如
   尾声从栈上恢复 `s0`）。
5. 进入 `J` 的落空块必须真的落空（末条不是 `j/ret`），其中要有同址
   `lbu R, 0(B)`，且该块不提及 `S`；该块的自身出口同样按第 4 条检查。

挂载点：管线**末尾**、`rv32ShrinkFrameSpace` 之前（即最终对齐步骤之前）。
在 `rv32RotateLoops` 之后立刻挂一份则完全不命中——那时文本还是
`beqz + j` 的未定形状态、寄存器别名也未收敛，说明这个形状只在管线末段才
稳定。两份同时挂与只挂末尾的镜像和 ticks 完全一致（14034 B / 7699）。

## 证据

```
RESULT rotf ticks=7699 crc=e9f5,e714,1fd7,8e3a,4983 ok=True
```

同一镜像内 load 条数对比（137 个函数的 dump，逐文件比对）：
`core_state.s` 81 → 80，其余文件不变。

单测（`rv32_rotpreload_test.go`，3 例全 PASS）：

- `TestFoldRotatedReload`：正常折叠——重载消失、入口 load 与预取都改成
  `s0`、回边测试跟着改名、循环体的 `xori a4, s0, 44` 保持不变。
- `TestRotatedReloadBlockedByPreloadRead`：预取寄存器后来仍被读 → 不折叠。
- `TestRotatedReloadBlockedByExtraEntry`：重载块有第三个入口 → 不折叠。

## T0（本机，Windows，go 工具链）

```
go build ./...            PASS
go vet ./...              PASS
go test -count=1 ./...    FAIL tinyos/internal/build: TestPinnedToolchainSources（既有，OPEN-ITEMS §15）
                            其余包 ok（cmd/tostest, internal/menu 等）
cd goc32/internal/native32 && go test -count=1 .   PASS
镜像：build/opt/rotf.tos 22932 -> 14034 B
```

## 未运行（NOT RUN）

- T2 QEMU（按用户要求不作判据）
- T1 全目标矩阵、T4 soak、RP2040（`scripts/rp2040/accept.py`）、ARM 真板
- `toscc-behavior` rv32 全表、`toscc-diff`

## 下一轮

`core_state_transition` 现在每字符 13 条：`beq a2,t2`（非法状态测试）1 条、
分派链 3 条（state 4 时）、状态体 4 条、预取/回边 3 条。剩下的大头只能靠
状态机 unswitching/threading（把分派连同非法状态测试一起消掉，目标 ~7 条/
字符），需要块复制 + 常量状态传播；此外 `xori a4,s0,44 / bnez` 两个字符
比较若能复用循环里已提升的常量寄存器，每字符还能再省 1 条。
