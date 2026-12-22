# toscc RV32 第二十五轮：已满足的掩码直接折叠，宽度分析跨合并成立

- 日期：2026-12-22
- 变更提交：`d98e4c1`（`toscc/rv32: fold masks the value already satisfies, with a function-wide width join`）
- 环境：Windows 本机 + ATK-DNRP2350AM（RV32 Hazard3 ×2 @150 MHz，tick 1 kHz），USB CDC COM26
- 结论：T0 PASS；真板 T3 PASS，CoreMark 2000 迭代 **8385 → 8136 ticks**（−2.97%），CRC 全对；相对 clang -O2 4476 由 1.873× 降到 **1.818×**

## 动机

上一轮之后 `crcu8` 内层每一步仍以 `and s0, a4, t0`（`t0 = 65535`）收尾。`s0` 在整个函数里只可能是 16 位：入口是 `slli/srli` 16 位零扩展，之后每次写都是 `and` 1 / 0x4002 / 0x32767 或 `srli 1`。但 peephole 的宽度状态在**每个标签处清空**，到环头 `.Lcrcu8_L2` 时 `s0` 宽度已未知，三处掩码留了下来。

## 改动

### 1. `rv32FoldSatisfiedAndis`（`rv32_fold2.go`）

在流水线**晚期**（`rv32RematSpillLoads` 之后，此时栈重载已经被重新物化）重建一份宽度状态，线性扫描一遍：

- `andi d, x, M`：`width[x] ≤ bitlen(M)` 时改成 `mv d, x`，交给其后的 `rv32FoldCopies` / `rv32FoldBranchCopies` 吸收；`width[x]` 未知时**保留**原指令。
- `and d, x, r`：`r` 是常量寄存器（见下）时与 `andi` 同待遇；若折叠后 `d == x` 则整条删除。
- `xor / or / and` 的宽度传播：两个操作数都已知则取宽者（`and` 取窄者），一个已知则 `and` 取该侧。
- 状态里 `width 0 = 未知`，条件必须是 `w > 0 && bitlen(M) >= w`——最初漏了 `w > 0`，把 `andi s1, a2, 255` 当"已知宽度 0"删掉，语义错误，被既有单测抓住。

### 2. `rv32ConstantRegs`（`rv32_ext.go`，第 24 轮引入）参与本 pass

序言里 `li t0, K` 且全函数只写一次 → 视作全函数常量，`clear()` 时重新灌回。这样掩码在寄存器里（`and s0, a4, t0`）和掩码在立即数里（`andi`）等价。

### 3. `rv32RegWidths`：跨标签的"所有定义都窄则处处窄"

函数级 join，定点迭代 6 轮，格是四点：

| 值 | 含义 |
|---|---|
| 0 | 尚未确定（操作数还没算出来），本轮忽略 |
| 1..31 | 已知上界 |
| 32 | 一个整字，即"未知" |

- 每个寄存器的定义集合里，取**最宽**的那个（合并点会看到全部定义）；尚未确定的定义不再毒化整个 join，但真正宽的定义仍然一票否决。
- `slli d,s,16` + `srli d,d,16` 相邻且同寄存器 → 识别为一条 `zext16` 定义。
- `lw d, off(sp)` 若是**序言里保存过的寄存器**（序言扫描到第二个标签为止，第一个标签是函数名）→ 那是 epilogue 的恢复，不是定义，必须排除。这是本轮最后卡住的一处：`lw s0,20(sp)` 把 `s0` 判成 32，导致 `srai a4,s0,1` 无法降成 `srli`。

### 4. 接线（`peephole.go`）

```
rv32RematSpillLoads → rv32FoldSatisfiedAndis → rv32FoldSubsumedMasks
→ rv32FoldBranchCopies → rv32FoldCopies → rv32DropJumps(rv32InvertBranchesLoose)
```

开关 `TOSCC_NO_MASK2=1` 关闭本 pass。

## 效果（真板 ATK-DNRP2350AM RV32-SMP，CoreMark 2000 迭代，同 boot 交错）

| 版本 | 内容 | ticks | CRC |
|---|---|---|---|
| `po` | 上一轮 `6060a05` | 8385 | 全对 |
| `pq` | 本轮中间态（先补 `andi` → `srai`→`srli`） | 8305 / 8306 | 全对 |
| `pr` / `pp` | 本轮 `d98e4c1` | 8136 / 8136 | 全对 |

不同 boot 绝对值会整体漂移约 3%，以上 `pq` → `pr` 是同 boot 交错所得。相对 clang -O2（`cmkr`，同板 4476）：**1.873× → 1.818×**。

`crcu8` 68 → 64 行，环内现在是：

```asm
.Lcrcu8_L2:
        andi a4, s1, 1
        andi a0, s0, 1
        srli a2, s1, 1
        xor s4, a4, a0
        mv s1, a2
        bne s4, t1, .Lcrcu8_L7
.Lcrcu8_L5:
        xor s0, s0, t2        # 原 and s0, a4, t0 已折掉
        li s3, 1
        j .Lcrcu8_L6
.Lcrcu8_L7:
        li s3, 0
.Lcrcu8_L6:
        srli s0, s0, 1        # 原 srai + and；s0 是 16 位所以无符号
        beqz s3, .Lcrcu8_L10
```

目标文件：coremark rv32 14248 → 14223，csc rv32 49784、sh rv32 16471（本轮 `-no-rvc` 重编，与上轮记法口径差 51 B，属同一编译目录的既有差异）；ARM 两样例不变（`rv32_ext.go` / `rv32_fold2.go` 只在 RV32 流水线里）。

## 单测

`rv32_fold2_test.go` 新增 5 例：已满足的 `andi` 变成拷贝；宽度未知时保留掩码；函数级宽度让环内 `and` 折掉；epilogue 的 `lw` 恢复不算定义（`s0` 仍为 16）；普通 `lw` 仍然把宽度判成未知。`native32` 全量 15 例 PASS。

## 下一步

环内还剩每位 4 条纯记账指令：

```asm
        li s3, 1              # bool 物化
        j .Lcrcu8_L6
.Lcrcu8_L7:
        li s3, 0
.Lcrcu8_L6:
        beqz s3, .Lcrcu8_L10
```

把菱形 `if/else` 的两个常量赋值 + 立即判零折叠成直接条件跳转（尾块复制或 if-conversion），每位可省 3 条；同时这也是让 `rv32UnrollLoops` 能展开这个 8 次循环的前置条件（它目前要求环体无内部分支）。clang 在 `crcu8` 上做的是 CRC 惯用法识别 + 256 项查表（算法级变换），是 P0/P1 剩余差距的主因，另行开工。

## 复现命令

```powershell
cd D:\projects\TinyOS\goc32; go build -o ..\build\toscc.exe .
cd D:\projects\TinyOS; build\toscc.exe -target rv32 -no-rvc -tos . -o build\opt\r25q.tos user\coremark
tools\tosput\tosput.exe COM26 build\opt\r25q.tos /bin/pp
python %TEMP%\runline.py "pp 2000" 200     # RESULT pp ticks=8136 crc=e9f5,e714,1fd7,8e3a,4983 ok=True
```

## T0 / 回归

- root `go build ./...` rc=0、`go vet ./...` rc=0、`go test -count=1 ./...` 仅既有 `--- FAIL: TestPinnedToolchainSources`（OPEN-ITEMS §15）。
- `goc32/internal/native32` `go test -count=1 .` PASS（15 例）。
- 样例编译：csc rv32 49784 / arm 52890、sh rv32 16471、coremark arm 13255，均 PASS。

## NOT RUN

T2 QEMU（用户明确不作判据）、T1 全 21 目标、T4 soak、RP2040 行、`toscc-behavior` rv32 全表、`tests/toscc_diff`、ARM 真板回归。
