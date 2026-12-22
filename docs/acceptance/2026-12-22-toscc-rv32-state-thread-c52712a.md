# toscc RV32 第三十二轮：把常量状态直接穿进旋转状态机的回边

- 日期：2026-12-22
- 变更：`goc32/internal/native32/rv32_statethread.go`（新增）、`peephole.go`（管线挂载）
- 代码 commit：`c52712a`（已推）
- 目标：ATK-DNRP2350AM，RP2350A，Hazard3 RV32 ×2 @150 MHz，USB CDC `COM26`（`2e8a:000a`），tick 1 kHz
- 镜像：`-target rv32 -no-rvc`，LZ4TOS 信封，14034 → **14105 B**

## 结论

真板 CoreMark 2000 迭代 **7699 → 7455 ticks（−244，−3.17%）**，四值 CRC
不变（`e9f5 e714 1fd7 8e3a 4983`），`ok=True`。
`core_state_transition` 的数字热循环从 **13 条/字符降到 9 条/字符**。

## 改动

`core_state_transition` 被旋转成"底部预取、回边测试"，每个 case 体都以
立即数把状态写回 `a2`（`li a2, 4`），然后跳回预取块——也就是说，回边上的
状态值是已知常量，却仍要走一遍"非法态测试 + 分派链"把它重新求出来：

```
.L5: beq a2, t2, .L4         # state != CORE_INVALID
.L2: xori a4, s0, 44         # ',' 结束 token
     bnez a4, .L9            # 不是逗号 → 分派
.Ldisp: beq a2, t1, …        # 7 条线性比较
        beq a2, t5, .L13     # state 4 要过 3 条
.L3: lbu s0, 1(a3) … bnez s0, .L5
```

新 pass `rv32ThreadStateEdges` 给每个已知常量状态生成一份预取副本，直接落进
该状态的 case 体，于是每字符省掉 1 条非法态测试和整条分派链：

```
.L3_st4: lbu s0, 1(a3)
         addi a3, a3, 1
         beqz s0, .L4
         xori a4, s0, 44
         bnez a4, .L13        # 不是逗号 → 直接进 state 4 的体
         j .L8                # 是逗号 → 保留原来的处理
.L13:    xori a4, s0, 46 … bgeu t0, a4, .L3_st4
```

**逗号测试不能省**（这一条是本轮踩到的坑）：`,` 在每个状态里都有独立语义
（结束 token、返回），所以第一版把整个前缀都跳过去时 CRC 立刻变了
（`e9f5 f2fc 1fd7 fc62 06ba`）；正确做法是复制上前缀、只把case 选择短路掉。

成立条件（缺一不折叠）：

1. 预取块形如 `lbu R,k(B) / addi B,B,k / bnez R,T`，且其落空目标与 `T`
   块首条 `beq state, c, E` 的 `E` 必须是同一个出口（确认这是状态机回边）。
2. `T` 之后到分派之间是一段直线（≤6 条，无标签、不含 state 写、无调用），
   末条是条件分支且目标块的起始就是分派链（首条 `beq state, …`）。
3. case 标签只能由分派引用一次，且不是靠"落空"进入（否则有未知状态入口）。
4. 从该 case 到预取的所有路径必须收敛到同一个立即数：分派链的 `beq` 给出
   种子常量，路径上 state 只能被 `li` 改写、遇调用即放弃。
5. 同一跳转指令若被两个不同常量到达（共用汇合块），不折叠，留给原路径。
6. case 体必须在写 `R` 之前先读 `R`（它得消费预取到的那个字节）。

挂载点：`rv32FoldRotatedReloads` 之后、`rv32ShrinkFrameSpace` 之前——先让
预取字节落到循环体自己的寄存器，副本才和 case 体读的是同一个寄存器。

## 证据

```
RESULT stt ticks=7455 crc=e9f5,e714,1fd7,8e3a,4983 ok=True
RESULT stt ticks=7456 crc=e9f5,e714,1fd7,8e3a,4983 ok=True
RESULT rotf ticks=7699 crc=e9f5,e714,1fd7,8e3a,4983 ok=True   (上一轮镜像)
```

注意：**推板后第一次 `*2000` 会读到旧值**（本轮实测第一次报 7699、第二次
报 7455/7456，两次 CRC 都对）。上板验收至少跑两遍再取值。

单测（`rv32_statethread_test.go`，3 例全 PASS）：

- `TestThreadStateEdges`：两个 case 都被穿透；副本里必须同时出现
  `beqz s0, .Lexit`、`xori a4, s0, 44`、`bnez a4, .Lc4`、`j .Lcomma`；
  共享预取块与分派链保持原样。
- `TestThreadStateEdgesNeedsStateTest`：把非法态测试换成 `nop` 后不再是状态机
  回边，一个字都不改。
- `TestThreadStateEdgesAmbiguousEdge`：两个 case 经同一个汇合块回边（两种常量）
  → 该边不折叠，`.Lshare` 仍 `j .Lq`。

## T0（本机，Windows，go 工具链）

```
cd goc32 && go build -o ../build/toscc.exe .        PASS
cd goc32/internal/native32 && go test -count=1 .    PASS
go build ./...                                      PASS
go vet ./...                                        PASS
go test -count=1 ./...    FAIL tinyos/internal/build: TestPinnedToolchainSources（既有，OPEN-ITEMS §15）
                            其余包 ok
镜像：build/opt/stt.tos 23060 -> 14105 B
```

## 未运行（NOT RUN）

- T2 QEMU（按用户要求不作判据）
- T1 全目标矩阵、T4 soak、RP2040（`scripts/rp2040/accept.py`）、ARM 真板
- `toscc-behavior` rv32 全表、`toscc-diff`

## 下一轮

热循环现在 9 条/字符：`lbu / addi / beqz(零字节) / xori(',') / bnez / xori('.') /
bnez / addi(-48) / bgeu(数字)`。字符数不会变，但分支可以少：state 4 里
"`c=='.'`" 与 "`isdigit`" 互斥，把数字判定提前就能让数字路径只付
`addi + bgeu`（−2 条/字符），代价是 '.' 路径多付一次。
