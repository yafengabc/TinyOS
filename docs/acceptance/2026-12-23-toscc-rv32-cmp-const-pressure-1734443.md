# toscc RV32 第五十轮：`xori`+`beqz` 折叠被寄存器压力挡住（未命中，已回退）

- **commit**: `1734443`（代码仍为第四十八轮，本轮只有实验记录）
- **环境**: 真板 ATK-DNRP2350AM（Hazard3 RV32 ×2 @150 MHz，tick 1 kHz），USB CDC COM26
- **镜像**: `build/opt/cc1.tos`、`build/opt/cc2.tos`（两版实验，均 14340 B、9417 条，与 `da5.tos` 逐字节相同，故未刷机）／`build/opt/da5c.tos`（回退后复核，SHA-256 `4E52A232…A5F03`）

## 变更（未进代码）

分项基准里 `core_bench_state` 455 ms 对 clang 347 ms（慢 31%），差距最大。它的按字节扫描
循环每字节 7 条，clang 只要 6 条：

```
toscc                                    clang -O2
.L9:                                     .L9:
	lbu  a4, 0(a7)                           lbu  a5, 0(a7)
	xori t4, a4, 44                          beq  a5, a4, .L12   ; a4 = 44 在循环外
	beqz t4, .L12                            ...
	xor  a4, a4, s7
	sb   a4, 0(a7)
	add  a7, a7, s5
	bltu a7, s6, .L9
```

`peephole.go` 末尾新挂 `rv32CmpConstLoops`（门禁 `TOSCC_NO_CMPCONST`）：在循环前最近的标号处
物化 `li T, K`，把 `xori D,X,K` + `beqz D,L` 换成 `beq X,T,L`。正确性条件：`D` 在跳转后的
直落路径上已死（复用 `rv32LiIsDead`）、`T` 在 `[hPos, backIdx]` 全区间不被写（复用
`rv32PickTRegs`）、循环内无 `call/jal/jalr/tail/ecall`。

两版实现都一次也没命中：

1. 第一版复用 `rv32FindLICMLoops`。该循环是"顶部判出口"形状
   （`.L8: bgeu s4,s6,.L10; lw a7,84(sp); .L9: …`），头块最后一条是 `lw` 而不是条件分支，
   LICM 的循环识别直接排除它。
2. 第二版换成自己的查找（任意回边 + 最近前置标号）。循环找到了，但
   **`rv32PickTRegs` 返回空**：`t0`–`t4` 在区间内已有使用，`t5`/`t6` 在入口处仍活跃
   （`rv32HoistTLiveness` 的 `live[hPos]` 命中）。整个 `core_bench_state` 没有一个可跨循环
   停留的 caller-saved 寄存器。

## 真板结果

无。两版产出的镜像与第四十八轮 `da5.tos` 逐字节相同（9417 条、14340 B LZ4），没有任何
指令被改写，因此不刷机、不产生新的 ticks 数据；板上 `da5` 的 5754 仍是当前基线。

## 层级

| 层级 | 结果 |
|---|---|
| T0 | PASS：`goc32` 全模块 `go test -count=1` PASS，root `go build ./...` / `go vet ./...` PASS，root `go test ./...` 仅既有 `TestPinnedToolchainSources`（OPEN-ITEMS §15） |
| T1（三架构 release 镜像） | NOT RUN |
| T2（QEMU） | NOT RUN（不作判据） |
| T3 | NOT RUN（无代码改动，镜像与基线逐字节相同） |
| T4（soak） | NOT RUN |
| RP2040 / ARM 真板 | NOT RUN |

## 结论

第 49、50 两轮分别从"计数器表示"和"比较常量物化"两个方向逼近 `core_bench_state`，都被
同一个原因挡住：**寄存器不够**。这不是指令选择的差距，是寄存器分配的差距——本后端在这个
函数里把 10 个 s 寄存器加若干 t 寄存器全数占满，`lw s5,108(sp)` / `lw a7,84(sp)` 来回绕栈
是同一个成因。下一步应从分配器（循环内常量重新物化、按区间缩减 s 寄存器）入手。详见
[`docs/OPEN-ITEMS.md`](../OPEN-ITEMS.md) §78。
