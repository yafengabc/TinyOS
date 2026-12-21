# toscc RV32 第二十四轮：前导 `li` 常量视为全函数常量，`and` 掩码状态贯通

- 日期：2026-12-22
- 变更提交：`6060a05`（`toscc rv32: treat prologue li constants as function-wide, mask state through and`）
- 环境：Windows 本机 + ATK-DNRP2350AM（RV32 Hazard3 ×2 @150 MHz，tick 1 kHz），USB CDC COM26
- 结论：T0 PASS；真板 T3 PASS，CoreMark 2000 迭代 **8747 → 8385 ticks**（−4.14%），CRC 全对；相对 clang -O2 4476 由 1.954× 降到 **1.873×**

## 动机

上一轮把 `crcu8` 的存/取对和两条掩码合成一条后，环内还剩三处 `and s0, a4, t0` 紧跟 `slli s0, s0, 16` / `srli s0, s0, 16` 的扩展对。`t0` 是 `li t0, 65535`，`and` 之后高 16 位必然为 0，这对移位纯属浪费——每个位迭代三处，共 6 条指令。

`rv32DropRedundantExtensions` 早就有这个能力，但它的状态在**每个标签处清空**，而 `li t0, 65535` 被提到 `.Lcrcu8_entry` 之后、循环标签 `.Lcrcu8_L1` 之前，进入循环体时 `t0` 的常量性已经丢了。

## 改动（`goc32/internal/native32/rv32_ext.go`）

1. 新增 `rv32ConstantRegs`：扫描整个函数，把「唯一一次写入是 `li r,K`（K≥0）」且该 `li` 位于**第一个分支目标标签之前**（即序言、必然支配全部代码）的寄存器记为全函数常量；`clearAll` 重置状态时把这些常量重新灌回，而不是清成空。
2. `and d, x, r` 分支扩展：`r` 是全函数常量掩码时，无论 `x` 原状态如何，`d` 都被记为「已知高位为 0、宽度 = 掩码宽度」。原先只有 `and d, d, r`（dest==src）且已知覆盖时才处理，现在 `and s0, a4, t0` 这种三寄存器形式也能建立状态。`d == x` 且原本就满足掩码时仍直接删指令。

`rv32JumpTargets` 辅助函数列出分支/跳转目标，只用于判断"序言"边界。已存在的 `rv32BranchTargets` 是别的签名，故另起名。

## 效果（真板 ATK-DNRP2350AM RV32-SMP，CoreMark 2000 迭代，同 boot 交错）

| 版本 | 内容 | ticks | CRC |
|---|---|---|---|
| `pn` | 上一轮 `34d7eec` | 8747 / 8748 / 8747 | 全对 |
| `po` | 本轮 `6060a05` | 8385 / 8385 / 8385 | 全对 |

相对 clang -O2（`cmkr`，同板 4476）：**1.954× → 1.873×**。三次重复完全一致。

`crcu8` 77 → 69 行，内层三处扩展对消失：

```asm
.Lcrcu8_L5:
        xor a4, s0, t2
        and s0, a4, t0        # 之后不再有 slli/srli
        li s3, 1
        j .Lcrcu8_L6
```

入口处 `slli s0, a1, 16` / `srli s0, s0, 16` 保留——`a1` 是调用方传进来的实参，宽度未知，这对是正确的。

目标文件：coremark rv32 14291 → 14248，csc rv32 49747 → 49733，sh rv32 16479 不变；ARM 两个样例不变（`rv32_ext.go` 只在 RV32 流水线里）。

## 单测

`goc32/internal/native32/rv32_ext_test.go` 新增 2 例：掩码常量提到循环外时扩展对被删除；掩码寄存器被二次写时扩展对保留。`native32` 全量 PASS。

## 下一处最大差距（本轮查明的结构性事实）

把 clang 的 `crcu8` 打出来对比，它不是"更好的指令选择"，而是**换掉了算法**：

```asm
crcu8:                        # clang -O2, 11 条指令，无循环
        xor     a0, a0, a1
        zext.b  a0, a0
        slli    a0, a0, 1
        lui     a2, %hi(.L.crctable)
        addi    a2, a2, %lo(.L.crctable)
        add     a0, a2, a0
        lhu     a0, 0(a0)
        srli    a1, a1, 8
        xor     a0, a1, a0
        ret
.L.crctable:                  # 512 字节 = 256 × u16，生成在 .rodata
        .size   .L.crctable, 512
```

而 `user/coremark/core_util.c` 第 165 行起的 `crcu8` 是逐位的 `for (i=0;i<8;i++)`，源码里没有表。也就是说 LLVM 把逐位循环识别成了 CRC-16 惯用法，直接合成 256 项查表版本。我们的 `crcu8` 是 69 条指令、每位一个分支的环，P0（`core_bench_list`）和 P1（`core_bench_state`）的差距主要来自这里，而不是寄存器分配。

要做同等甚至更好的结果，需要在 IR 上识别该惯用法并生成常数表（512 B `.rodata`），属于算法级变换，不是 peephole。这是下一轮的主线。

## 复现命令

```powershell
cd D:\projects\TinyOS\goc32; go build -o ..\build\toscc.exe .
cd D:\projects\TinyOS; build\toscc.exe -target rv32 -no-rvc -tos . -o build\opt\r24a.tos user\coremark
tools\tosput\tosput.exe COM26 build\opt\r24a.tos /bin/po
python %TEMP%\runline.py "po 2000" 200     # RESULT po ticks=8385 crc=e9f5,e714,1fd7,8e3a,4983 ok=True
```

## T0 / 回归

- root `go build ./...` rc=0、`go vet ./...` rc=0、`go test -count=1 ./...` 仅既有 `--- FAIL: TestPinnedToolchainSources`（OPEN-ITEMS §15）。
- `goc32` 全部包 `go test -count=1 ./...` PASS。
- 样例编译：csc rv32 49733 / arm 52890、sh rv32 16479、coremark arm 13255，均 PASS。

## NOT RUN

T2 QEMU（用户明确不作判据）、T1 全 21 目标、T4 soak、RP2040 行、`toscc-behavior` rv32 全表、`tests/toscc_diff`、ARM 真板回归。
