# toscc RV32 第四十三轮：非 static 内联写坏内存（已回退）+ 逐 pass 消融表

- **commit**: `55dbe3c`（回退）→ 本文档提交
- **环境**: 真板 ATK-DNRP2350AM（Hazard3 RV32 ×2 @150 MHz，tick 1 kHz），USB CDC COM26
- **镜像**: `build/opt/cj4.tos`，14403 B（= `cj3`，crc32 `ff586006`）

## 一、非 static 内联：板上写坏内存，整体回退

`973385d` 放开"非 static 被调函数也可以在每个调用点复制一份（原函数体保留）"，
目的是让 `calc_func` 进到 `cmp_func`（同一 TU，每个比较两个 call）。默认关闭
（`TOSCC_KEEPINLINE`，0 = 旧行为），预算 80 时 `core_bench_list` 的帧 96 → 128 B。

板上第一次跑 `ki80 20` 就复现，且每次都一样：

```
CoreMark 1.0 - TinyOS (fixed iterations)
2[[[CTTE[ICCMs[[[[E
tos>
```

打印参数表那一段就已经错位，说明**一开始就写坏了内存**，不是时长累积；长跑 2000
被写坏的指针再解引用，串联口 CDC 一起掉线——这解释了前一天两次"板子掉线"。

排除掉的可能：

- **不是文件系统满**：`df` 显示 littlefs 3670016 / 已用 1740800 / 可用 1929216（47%）。
- **不是标号覆盖**：内联后的汇编里 `.LC*`/`.L*` 全部唯一，没有重复定义。
- **不是静态错**：QEMU 里同一构建的 `tu_coremark 50` 输出与基线镜像**逐字相同**
  （含同样的 `[0]crcfinal 0x0158` 与 `Errors detected`，那是 50 迭代的预期值），
  即这条错只在板上暴露。
- **栈区已经打满**：板上 `free` 为 `stack area 16384 (live 8192, peak 16384)`，
  峰值就是上限；任何涨帧深的改动在解决栈之前都不安全。

处理：`git revert 973385d` → `55dbe3c`。静态小函数内联路径未受影响。回退后
`cj4.tos` 与 `cj3.tos` 同一 crc32，真板三次 `5938 / 5938 / 5939`，CRC
`e9f5,e714,1fd7,8e3a,4983` 逐位相同。

## 二、逐 pass 消融（真板，2 次取 min）

基线（全部 pass 开）：`5938 / 5938 / 5939`，镜像 14403 B。

| 关掉的开关 | 镜像 B | ticks | 相对基线 |
|---|---|---|---|
| `TOSCC_NO_ANDICHAIN` | 14431 | 5939 / 5939 | +1（噪声内） |
| `TOSCC_NO_SPILLSLOT` | 14434 | 5941 / 5941 | +3 |
| `TOSCC_NO_CALLARG` | 14438 | 5944 / 6141 | +6 |
| `TOSCC_NO_POOLFWD` | 14443 | 5949 / 5949 | +11 |
| `TOSCC_NO_BOOLCMP` | 14460 | 5958 / 5958 | +20 |
| `TOSCC_NO_DROPSAVE` | 14518 | 5964 / 5964 | +26 |
| `TOSCC_NO_LIVESPILL` | 14466 | 5966 / 5967 | +28 |
| `TOSCC_NO_COALESCE` | 14588 | 6012 / 6013 | +74 |

结论：八个开关**全部是净收益**，没有该删的 pass；收益排序也说明后面该往哪里加
（`COALESCE`/`LIVESPILL` 这类"把栈上值搬回寄存器"的方向量级最大）。`ANDICHAIN`
在噪声内，但它省 28 字节，保留。

## 三、同轮否掉的实验

- **循环头对齐 16 / 8 字节**：6220 / 5998，比不加慢 280 / 60（布局效应，热循环
  位移跨了取指边界）。代码已回退，结论写进 `peephole.go` 注释。
- **`lw`+`mv` 折成 `lw a1,MEM`**：慢 26（见第四十二轮卡片）。

## 四、清理

- 板载 `/bin` 删掉本轮及历史实验镜像（`fw3`/`db1,db5..db7`/`ls0..ls4`/`qT`/`qT42`/
  `ki80`/`ki240`/`la1`/`la2`/`caJ`/`caL`/`cj2`），littlefs 由 54% 降到 47%。
- 本地 `build/opt` 由 635 个文件 / 19.9 MB 收敛到 13 个（`bc9`/`ls3`/`ls4`/`cj3`/
  `cj4`/`qT42` + clang 对照 `.s`）。

## 层级

| 层级 | 结果 |
|---|---|
| T0 | PASS：`native32` + `goc32` 全模块 `go test -count=1` PASS（回退后无新增失败） |
| T1（三架构 release 镜像） | NOT RUN |
| T2（QEMU smoke） | 仅作排查用：`tu_coremark 50` 在 keep-inline 构建与基线逐字相同；不作为判据 |
| T3 | PASS：上表全部为真板 `coremark 2000`，CRC 逐位一致 |
| T4（soak） | NOT RUN |
| RP2040 / ARM 真板 | NOT RUN |
