# toscc RV32 第四十四轮：叶子函数的保存寄存器改投到 caller-saved

- **commit**: `a1f8eac`
- **环境**: 真板 ATK-DNRP2350AM（Hazard3 RV32 ×2 @150 MHz，tick 1 kHz），USB CDC COM26
- **镜像**: `build/opt/lr2.tos`（LZ4 信封 14432 B，裸文本 22940 B）

## 变更

小函数的差距几乎全在序言/尾声上。`core_list_find` 是纯叶子函数（函数体内没有
`call/jal/jalr/tail`），但它用到的循环变量住在 callee-saved 的 `s0/s1` 里，于是每次
调用白付 6 条 —— 而 clang 从头到尾就留在 `a0/a1` 里：

```
core_list_find:                 core_list_find:
  addi sp, sp, -32                mv  a3, a0
  sw   s0, 16(sp)                 mv  a6, a1
  sw   s1, 20(sp)               .Lcore_list_find_entry:
  mv   s0, a0                     lh  a4, 2(a6)
  mv   s1, a1                     ...
  ...                             lw  a3, 0(a3)
  lw   s0, 16(sp)                 bnez a3, .Lcore_list_find_entry
  lw   s1, 20(sp)                 ret
  addi sp, sp, 32
  ret
```

`rv32PromoteLeafSaved`（`rv32_leafreg.go`，门禁 `TOSCC_NO_LEAFREG`）做了三件事：

1. 函数体内没有 `call/jal/jalr/tail` 才动手（有调用就可能被被调者踩掉新寄存器）。
2. 把这个函数用到的每个 `sX` 改名到 body 里**完全没出现**的 caller-saved 寄存器
   （顺序 `a2,a3,a4,a5,a6,a7,t0..t6`；`a0/a1/ra/sp/zero` 保留作返回值和栈指针），
   同时删掉配对的 `sw sX,K(sp)` / `lw sX,K(sp)`。
3. 改名后若函数体里再无任何 `(sp)` 访存，连 `addi sp, sp, -N` 与配对的
   `addi sp, sp, N` 一起删——这一条要求 `addi sp` 本身也参与判定：它写成
   `addi sp, sp, -32`，**字符串里并没有 `(sp)`**，首版只靠 `strings.Contains("(sp)")`
   找帧，结果只删掉了尾声、留下了 `addi sp, sp, -32`（镜像 14409 B）。修正后
   `core_list_find` 的帧完全消失。

保存/恢复必须**成对**才算命中：只删保存会让被调者踩掉上层的值，因此收集时要求
每个 `sw sX,K(sp)` 都有同槽同寄存器的 `lw sX,K(sp)`，否则整函数放弃。

## 真板结果

| 镜像 | 内容 | ticks |
|---|---|---|
| `cj4` | 上一轮基线（HEAD `58ced3a`） | 5938 / 5938 / 5939 |
| **`lr2`** | **叶子寄存器提升** | **5839 / 5839 / 5839 / 5839 / 6031** |

五次里四次 5839、一次 6031（双模态的慢档，与基线的 6134 同源）。取重复档：
**5938 → 5839，−99 ticks，−1.67%**。CRC `e9f5,e714,1fd7,8e3a,4983` 逐位不变。
对 clang -O2（4495）由 1.32× 降到 **1.30×**。

静态数字（整份 coremark 的汇编，`-keep`）：

| 指标 | 基线 `58ced3a` | 本轮 | 差 |
|---|---|---|---|
| 栈帧 `addi sp, sp, -N` | 174 | 158 | −16 |
| `sw sX, …` 保存 | 432 | 364 | −68 |
| 指令总数 | 9650 | 9500 | −150（−1.55%） |

按文件看帧数：`core_list_join.s` 11→6、`core_matrix.s` 9→8、`core_state.s` 3→2。

## 层级

| 层级 | 结果 |
|---|---|
| T0 | PASS：`goc32` build、`native32` 全包 `go test -count=1` PASS（新增 3 例：帧删除+改名、有调用不动、帧里还有其它槽只删保存）、`goc32` 全模块 PASS、root `go build ./...` / `go vet ./...` PASS、root `go test ./...` 仅既有 `TestPinnedToolchainSources`（OPEN-ITEMS §15） |
| T1（三架构 release 镜像） | NOT RUN |
| T2（QEMU smoke） | NOT RUN（QEMU RV32 不作判据） |
| T3 | PASS：上表，真板 `coremark 2000`，CRC 逐位相同 |
| T4（soak） | NOT RUN |
| RP2040 / ARM 真板 | NOT RUN |

## 附注

`calc_func`、`cmp_complex`、`cmp_idx`、`core_bench_list` 这些仍有帧的函数不属于叶子
（它们调用 `calc_func`/`core_list_find`），本轮不覆盖。它们的保存是必需的，但
`cmp_complex` 仍然为 `calc_func` 的两个参数各做一次 `sw`/`lw`（`sw a0,20(sp)` 之类），
这一层要靠入参直接留在 `a0`/`a1` 里解决，留给下一轮。
