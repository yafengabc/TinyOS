# toscc RV32 第四十六轮：流水线末段再折一次 copy

- **commit**: `4613b8b`
- **环境**: 真板 ATK-DNRP2350AM（Hazard3 RV32 ×2 @150 MHz，tick 1 kHz），USB CDC COM26
- **镜像**: `build/opt/cp5.tos`（LZ4 信封 14368 B，裸文本 22876 B）

## 变更

掩码、spill、loop-slot 这几族 pass 在管道后段改写操作数，会重新造出
`mv d, s` 这种纯拷贝，而最后一次 copy 折叠排在它们之前，看不到这些。在 peephole
末尾（扩展消除之后）补一次 `rv32FoldCopies` + `rv32FoldSingleUseCopies`：

```go
if os.Getenv("TOSCC_NO_EXT") == "" {
	out = rv32FoldCopies(rv32DropRedundantExtensions(out))
}
// The branch copies the late passes leave behind (`mv a5, s6` in front of
// `blt s7, a5, ...`) are copies like any other; they just appear after the
// last fold above.
if os.Getenv("TOSCC_NO_MULTICOPY") == "" {
	out = rv32FoldCopies(out)
	out = rv32FoldSingleUseCopies(out)
}
```

## 真板结果

| 镜像 | 内容 | ticks |
|---|---|---|
| `ex4` | 上一轮（第四十五轮） | 5783 / 5783 / 5783 |
| **`cp5`** | **末段 copy 折叠** | **5755 / 5754 / 5753**（另有 5943 一次，慢档） |

取重复档：**5783 → 5754，−29 ticks（−0.50%）**。CRC `e9f5,e714,1fd7,8e3a,4983` 逐位不变。
对 clang -O2（4495）1.287× → **1.282×**。指令 9480 → 9450。

## 层级

| 层级 | 结果 |
|---|---|
| T0 | PASS：`goc32` build、`native32` 全包 `go test -count=1` PASS、`goc32` 全模块 PASS、root `go build ./...` / `go vet ./...` PASS、root `go test ./...` 仅既有 `TestPinnedToolchainSources` |
| T1（三架构 release 镜像） | NOT RUN |
| T2（QEMU） | NOT RUN（不作判据；行为对照见第四十五轮卡片） |
| T3 | PASS：上表，真板 `coremark 2000`，CRC 逐位相同 |
| T4（soak） | NOT RUN |
| RP2040 / ARM 真板 | NOT RUN |

## 附注：同轮试过但没进代码的两件事

1. **`rv32FoldBranchCopies` 放宽相邻性**。它原本要求分支紧跟赋值，而 mergesort 里是
   `mv a5, s6` / `addi s7, s7, 1` / `blt s7, a5`（夹一条自增），静态能再省 12 条。
   第一版实现把"找到分支就 `i = j`"写成了丢掉中间指令，`addi s7, s7, 1` 被删掉，
   环回计数器不再递增 —— 真板上直接死循环，串口只剩回显、`tos>` 不再回来（Ctrl-C 能
   杀掉残留进程，但 shell 进程已死，DTR 复位无效，需要物理复位）。修正版（保留中间
   指令）尚未上板，留到下一轮。
2. **载入宽度下沉**。`calc_func` 里 `lhu a5, 0(a0)` + `slli/srai 16` 与一条 `lh` 等价
   （clang 就是 `lh 0(s1)`），但这里的 `a5` 还被紧随的 `sw a5, 24(sp)` 读着，要先解决
   "载入的值同时被别的读者使用时能否改宽度"的判定，本轮没动。
