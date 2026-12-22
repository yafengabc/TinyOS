# toscc RV32 第四十五轮：扩展消除的宽度比较方向修正

- **commit**: `de57026`
- **环境**: 真板 ATK-DNRP2350AM（Hazard3 RV32 ×2 @150 MHz，tick 1 kHz），USB CDC COM26
- **镜像**: `build/opt/ex4.tos`（LZ4 信封 14387 B，裸文本 22892 B）

## 变更

`rv32DropRedundantExtensions` 的状态是「这个寄存器需要多少个低位」，所以一对
`slli d,s,16` / `srli|srai d,d,16` 在**源不比目标宽**时就是冗余的。`extImplies` 里写成了
`k.width >= target.width`，方向反了，于是只有宽度正好相等的情形会命中——`andi d,d,65535`
后接 16 位零扩展恰好是这一种，历轮因此没暴露。

改正后三种组合各自成立：

| 源 | 目标 | 冗余条件 |
|---|---|---|
| zero | zero | `k.width <= target.width` |
| zero | sign | `k.width < target.width` |
| sign | sign | `k.width <= target.width` |

首版把 `sign -> sign` 写成恒真，被新增的性质测试当场抓住（两位值 `1` 满足 `sext2`，
`sext1(1)` 是 `0xffffffff`）。`TestExtImpliesIsSound` 枚举全部 (kind, width) 组合，对每种
组合取样值做数值校验。

另一处配套改动：目标寄存器与源不同时，原来无法删（删了目标就没有定义），现在退化成一条
`mv`，交给 copy 折叠推进到读者；原先的 `slli d,s,16; srli d,d,16` 要两条。另外在
peephole 末尾补了第三次 pass 调用——掩码与 spill 相关的 pass 在管道后段才造出新的移位对。

`core_list_find` 的 `andi s1, a4, 15` 之后那段以前是：

```
	andi s1, a4, 15
	slli a4, s1, 16
	srli a4, a4, 16
```

现在是 `andi s1, a4, 15` + `mv a4, s1`，再由折叠并进下一个读者。

## 真板结果

镜像交替运行（同一模式下相邻两次，抵消板子的档位漂移）：

| 镜像 | 内容 | ticks |
|---|---|---|
| `lr2` | 上一轮（第四十四轮） | 6030 / 5839 / 5838 |
| **`ex4`** | **宽度比较修正** | **5783 / 5783 / 5783** |

取重复档：**5839 → 5783，−56 ticks，−0.96%**。CRC `e9f5,e714,1fd7,8e3a,4983` 逐位不变，
三次全部 5783（这一版没有出现 6030 那档）。对 clang -O2（4495）由 1.30× 降到 **1.287×**。

静态数字（整份 coremark 汇编）：指令 9500 → 9480，`slli …, 16` 66 → 63。

分项（真板 `qT46`，与第四十四轮的 `qT` 同源）：

| 分项 | 第四十四轮 | 本轮 | clang |
|---|---|---|---|
| list | 5841 ms | **5783 ms** | 4669 |
| state | 454 ms | 455 ms | 347 |
| matrix | 485 ms | **474 ms** | 395 |
| stateinit | 121 ms | 120 ms | 87 |
| listinit | 145 ms | 143 ms | 87 |

## 层级

| 层级 | 结果 |
|---|---|
| T0 | PASS：`goc32` build、`native32` 全包 `go test -count=1` PASS（新增性质测试 1 例 + 修 1 例断言）、`goc32` 全模块 PASS、root `go build ./...` / `go vet ./...` PASS、root `go test ./...` 仅既有 `TestPinnedToolchainSources` |
| T1（三架构 release 镜像） | NOT RUN |
| T2（QEMU） | 不作为性能判据；正确性对照 `scripts/toscc-behavior.py --arch rv32` 跑了两遍（本轮代码 / `TOSCC_NO_EXT=1`），两遍都是 `rir` 与 `scripting` 两个既有 `access fault` 用例失败，见 OPEN-ITEMS §75；CoreMark 的 crclist/crcmatrix/crcstate 与参考一致 |
| T3 | PASS：上表，真板 `coremark 2000`，CRC 逐位相同 |
| T4（soak） | NOT RUN |
| RP2040 / ARM 真板 | NOT RUN |

## 附注

真板 tick 的双模态在这一版上没有出现（8 次连跑全部 5783/5784），上一轮 `lr2` 仍是
5839 与 6030 两档交替，所以判据依旧取重复出现的那一档。OPEN-ITEMS §74 记录了这次
比较方向错误的成因与性质测试。
