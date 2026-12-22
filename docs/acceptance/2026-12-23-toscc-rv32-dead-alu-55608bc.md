# toscc RV32 第四十八轮：死纯指令消除 + 构建可复现

（第四十七轮"放宽 `rv32FoldBranchCopies` 相邻性"两版都在真板上死循环，已整体回退、
无卡片，成因见第四十六轮卡片附注。）

- **commit**: `55608bc`
- **环境**: 真板 ATK-DNRP2350AM（Hazard3 RV32 ×2 @150 MHz，tick 1 kHz），USB CDC COM26
- **镜像**: `build/opt/da5.tos`（LZ4 信封 14340 B，裸文本 22812 B）

## 变更

`rv32DropDeadAlu`：删掉结果没人读的纯 ALU 指令（`addi/andi/ori/xori/slli/srli/srai/
add/sub/and/or/xor/slt*/mul*/div*/rem*/lui/mv/neg/not/seqz/snez`），复用
`rv32LiIsDead` 的活性搜索（向前扫到下一次写同一寄存器；碰到本 pass 不建模的指令、
任何标号、`ret` 就停）。门禁 `TOSCC_NO_DEADALU`，挂在 peephole 末尾（末段 copy 折叠之后）。

同时把 `rv32PromoteLeafSaved` 的寄存器分配从 map 遍历改成排序，修掉同源码两次构建
得到不同寄存器名的问题（`cp5.tos` 14368 B vs `base47.tos` 14366 B 的成因）。

## 真板结果

| 镜像 | 内容 | ticks |
|---|---|---|
| `base47` | 上一轮（第四十六轮） | 5754 / 5753 / 5754 |
| **`da5`** | **死纯指令消除 + 排序** | **5755 / 5754 / 5755** |

取重复档：**中性**（差 1 tick 属双模态抖动）。CRC `e9f5,e714,1fd7,8e3a,4983` 逐位不变。
指令 9450 → 9417（−33，全是冷路径）；镜像 14368 → 14340 B LZ4，裸文本 22876 → 22812。
两次构建 `da5.tos` 的 SHA-256 相同：`D0C3A0AB4671962E2C7579D0BAC1E7B5109A7CEDD616D6DB298C7BAE42332FD0`。

## 层级

| 层级 | 结果 |
|---|---|
| T0 | PASS：`native32` 全包 `go test -count=1`（新增 6 例）PASS、`goc32` 全模块 PASS、root `go build ./...` / `go vet ./...` PASS、root `go test ./...` 仅既有 `TestPinnedToolchainSources` |
| T1（三架构 release 镜像） | NOT RUN |
| T2（QEMU） | NOT RUN 作判据；仅作正确性对照：`toscc-behavior --arch rv32` 与上一轮同样只剩既有的 `rir`、`scripting` 两条 `access fault`（[§75](../OPEN-ITEMS.md)），smoke PASS |
| T3 | PASS：上表，真板 `coremark 2000` ×3，CRC 逐位相同 |
| T4（soak） | NOT RUN |
| RP2040 / ARM 真板 | NOT RUN |

## 附注：上板前拦下的两个坑

1. 第一版把 `li` 的"遇到 `ret` 就算死"直接套到 ALU 上，函数尾声的 `addi sp, sp, 80`
   被删，每个函数返回时 sp 都会偏移整个帧。**没有上板**——对比汇编时看到 calc_func /
   cmp_complex / core_bench_list / core_list_init 的尾声 `addi sp` 全消失才发现。
   现在 sp/ra 排除在候选之外，`ret` 分支也补了 `ra`。
2. 第一版的"候选不得读自己的目的寄存器"过严，把 `addi a4, a4, 4` + `lh a4, 0(a0)`
   这类真死代码也放过了；正确判据只是"更新后的值没人读"。

细节见 [`docs/OPEN-ITEMS.md`](../OPEN-ITEMS.md) §76。
