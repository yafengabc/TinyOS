# toscc RV32 第五十二轮：跨标号重载折成拷贝（中性），两例"删指令反而更慢"被否决

- **commit**: `4e28d0f`
- **环境**: 真板 ATK-DNRP2350AM（Hazard3 RV32 ×2 @150 MHz，tick 1 kHz），USB CDC COM26
- **镜像**: `build/opt/r52g.tos`（LZ4 信封 14323 B，裸文本 22796 B）／基线 `build/opt/sw9.tos`（14326 B）

## 变更

`core_bench_list` 走一个结点、测它的链接字段，然后在落空一侧把同一个字再读一遍：

```
	lw   a4, 0(s2)
	beqz a4, .L6
.L10:
	lw   s0, 0(s2)      <- 同一个字再读一次
```

`.L10` 没有任何分支指向它（`rv32LabelPreds` 统计为 0，只从上面那条 `beqz` 落空进入），
地址与寄存器都没被改动，所以第二次读就是拷贝。新增
`rv32FoldReloadAfterBranch`（`rv32_reload.go`，门禁 `TOSCC_NO_RELOAD`），挂在本轮之前的
末段（`rv32FoldHalfwordSwap` 之后）。整份 coremark 命中 2 处，其中 1 处目标寄存器与来源
相同（`lw` 直接删掉），另一处换成 `mv`：9411 → 9410 条。

## 真板结果

| 镜像 | 内容 | ticks（各两次） |
|---|---|---|
| `sw9` | 第五十一轮基线 | 5731 / 5730 |
| `r52g` | 本轮的跨标号重载 = 拷贝 | **5730 / 5730** |

CRC `e9f5,e714,1fd7,8e3a,4983` 逐位相同。**中性**（0 tick），少一次访存，保留。

## 同轮被否决的两版（都实测）

| 变体 | 内容 | 指令 | 真板 ticks |
|---|---|---|---|
| `m56` | `li T,65535` + `and d,s,T` 在宽度已知时折掉（zbits 补 `ori`/小 `andi` 传播 + 末段再跑一次 zbits） | 9408 | 5757 / 5946 / 5947 |
| `r52t` | 与 `sh`/`sb` 同宽的掩码（`sh` 自己就会截断）删掉 | — | 5757 / 5757 |
| `r52` | 上面两版合起来 | 9408 | 5757 / 5757 / 5945 |

`sw9` 同一时段是 5730/5730/5731，所以这三版都是**真·变慢**（−27 与 −216 tick），
尽管指令更少。第一版还暴露了一个管道事实：`rv32DropRedundantByteMasks` 在管道**前段**
运行，而它要找的 `li 65535` 是后段的 `rv32ForwardPoolLoads`（`lw r,K(sp)` → 常量）和
扩展折叠造出来的，所以前段一次都命中不了——这正是 `TOSCC_NO_ZBITS=1` 与默认构建逐字节
相同的原因。补上"末段再跑一次"后确实折叠了 2 处，然后真板变慢，故整体回退。

这是"指令更少反而更慢"的第三、第四例（§77 是第一例）。`.L12` 块去掉掩码后由
`lh a4,0(s8); li a5; addi a4,a4,1; and a4,a4,a5; sh a4,0(s8)` 变成
`lh a4,0(s8); addi a4,a4,1; sh a4,0(s8)`，即 load → 依赖 ALU → store 之间少了一条独立
指令，落回 Hazard3 的装入-使用惩罚档。

## 层级

| 层级 | 结果 |
|---|---|
| T0 | PASS：`native32` 模块 `go test -count=1 ./...` PASS（新增 3 例重载折叠），`goc32` 的 `abi`/`internal/as`/`internal/ld`/`cmd/rcc` PASS，root `go build ./...` / `go vet ./...` PASS，root `go test ./...` 仅既有 `TestPinnedToolchainSources` |
| T1（三架构 release 镜像） | NOT RUN |
| T2（QEMU） | NOT RUN（不作判据） |
| T3 | PASS：上表，真板 `coremark 2000` 各两次交替，CRC 逐位相同 |
| T4（soak） | NOT RUN |
| RP2040 / ARM 真板 | NOT RUN |

## 结论

1.275× 的差距里，peephole 这一层已经摸到底：过去四轮分别是 −6、−3（中性）、0、0 条指令，
而真板 tick 的抖动（同一镜像双模态 5730/5946）与"少一条指令反而慢 27"的量级相同。
下一轮转结构面：`core_init_state` 的 switch 目前是 8 路线性 `li K; beq` 链（每 case 2 条、
平均 4.5 次比较），clang 用 `.Lswitch.table`；这个函数每次迭代要按字节跑 2000 次分支，
是查表能真正换到 tick 的地方。
