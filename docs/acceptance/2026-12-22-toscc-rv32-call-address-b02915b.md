# toscc RV32 第四十二轮：调用地址不再绕暂存寄存器

- **commit**: `b02915b`
- **环境**: 真板 ATK-DNRP2350AM（Hazard3 RV32 ×2 @150 MHz，tick 1 kHz），USB CDC COM26
- **镜像**: `build/opt/cj2.tos`，14431 B（上一版 14438 B）

## 变更

`core_list_mergesort` 的比较点把被调函数地址先拷进 `t2` 再 `jalr`，而 `t2` 此后
没有任何读者：

```
lw   a0, 4(s2)
lw   a5, 4(s0)
mv   a1, a5
mv   a2, s11
mv   t2, s10        ; 唯一用途就是下一条 jalr
jalr ra, t2, 0
blt  zero, a0, .L33
```

`rv32CallThroughSource`（`rv32_callarg.go`，门禁 `TOSCC_NO_CALLARG`）把这一对折成
`jalr ra, s10, 0`。判据：`mv` 的目的必须是 volatile 寄存器、源必须是寄存器且不是
它自己；折完向后扫描目的寄存器的第一次读，读之前必须已经有写（`rv32ReadsAhead`），
否则不折。整份 coremark 只有这一处命中，正是每个比较都要走的热路径。

## 真板结果

| 镜像 | 内容 | ticks |
|---|---|---|
| `ls4` | 上一轮基线 | 5944 / 5945 |
| **`cj2`（= `caJ`）** | **调用地址直用** | **5938 / 5939** |

CRC `e9f5,e714,1fd7,8e3a,4983` 不变。镜像 14438 → 14431 B。比较块 8 条，其中
`mv` 让位给直接寻址（`jalr` 仍是 1 条，省的是那条 `mv`）。

## 同形状的另一半：指令更少反而更慢（重要）

同一个比较点还有 `lw a5,4(s0)` + `mv a1,a5`，按同样理由折成 `lw a1,4(s0)`
也完全等价、少一条指令。单独测这一半（`caL`）：

| 镜像 | 内容 | ticks |
|---|---|---|
| `caL` | 只折 load+copy | 5970 / 5970 / 5970（偶发 6166 / 6167） |
| `ca1` | 两半都折 | 6160 / 6161 / 6161 |

比基线慢 26 ticks，两半一起折慢 216 ticks，CRC 都对。根因是布局：比较块缩短后
mergesort 的循环体跨进了另一条取指边界（与第 38、39 轮 `li 65535`+`and` 慢 40、
`srai`+`andi 1`→`andi 1<<k` 慢 25 同一类现象）。因此 **load+copy 这一半没有实现**，
决定和数字写进 `rv32_callarg.go` 的文件头注释，避免后来者再试一遍。

本轮同时暴露：同一镜像真板 tick 有双模态（`caL` 5970 与 6166 交替，CRC 一致），
判据取重复出现的那一档，单次结果不作数。

## 层级

| 层级 | 结果 |
|---|---|
| T0 | PASS：`goc32` build、`native32` + `goc32` 全模块 `go test -count=1` PASS（新增 3 例）、root `go build ./...`/`go vet ./...` PASS、root `go test ./...` 仅既有 `TestPinnedToolchainSources` |
| T1（三架构 release 镜像） | NOT RUN |
| T2（QEMU smoke） | NOT RUN（QEMU RV32 不作判据） |
| T3 | PASS：上表，真板 `coremark 2000`，CRC 逐位相同 |
| T4（soak） | NOT RUN |
| RP2040 / ARM 真板 | NOT RUN |
