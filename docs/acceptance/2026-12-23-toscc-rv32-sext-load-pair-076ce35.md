# toscc RV32 第六十轮：把"零扩展取半字 + 写回槽 + 符号扩展"折成一条 `lh`（−5 ticks）

- **commit**: `076ce35`
- **环境**: 真板 ATK-DNRP2350AM（Hazard3 RV32 ×2 @150 MHz，tick 1 kHz），USB CDC COM26
- **镜像**: `build/opt/t63.tos`（LZ4 信封 14372 B）／基线 `build/opt/t60.tos`（14359 B）
- **构建**: `.\build\toscc.exe -target rv32 -no-rvc -tos . -o build\opt\t63.tos user\coremark`

## 变更

上一轮收拾完位测试与半字存储的掩码后，`calc_func` 开头的四行仍是：

```
	lhu a5, 0(a0)      # 零扩展取 16 位
	sw  a5, 24(sp)     # 存进 short 局部变量的 32 位槽
	slli s3, a5, 16
	srai s3, s3, 16    # 再符号扩展出 C 的 int 值
```

`lh` 一条就把两件事做完。IR 层本来有 `foldSextLoadsRV32`，但它要求"load 只有一个读者"，
而这里 load 有两个读者（写回槽 + 符号扩展），于是永远折叠不了。

新增 `rv32FoldSextLoadPair`（`rv32_u16fix.go`，门禁 `TOSCC_NO_SEXTSTORE`）在汇编层直接认
这四行连续形状，改成

```
	lh  s3, 0(a0)
	sw  s3, 24(sp)
```

为什么写回槽的值从"零扩展"变成"符号扩展"仍然等价：局部变量是 `short`，槽的高 16 位本来就
是垃圾，每次读它都会先截断（`lh`/`slli+srli`/`sh`），而对符号扩展后的字截断正好等于对零扩展
后的字截断。前置门禁两条：`lhu`/`lbu` 的地址形式必须原样可用、并且原目的寄存器在这四行之后
到下一次定义之间**没有任何读**（`rv32DeadUntilRedef`）。

`calc_func` 85 → **83** 条，整份 coremark 9407 → **9405** 条，裸文本 22748 → 22732 B。

## 真板结果

| 镜像 | 内容 | ticks |
|---|---|---|
| `t60` | 第五十九轮基线 | 5695 / 5695 / 5694 |
| `t63` | 本轮 | **5690 / 5690 / 5690** |

交替 A/B 三轮，CRC `e9f5,e714,1fd7,8e3a,4983` 每对逐位相同。**−5 ticks（−0.09%）**，
对 clang -O2（4495）1.268× → **1.266×**（七轮累计：5700 → 5690）。

## 行为对照（T2，QEMU 仅作正确性，不作性能判据）

`scripts\toscc-behavior.py --arch rv32`：失败集合与基线**相同**，只有既有的 `rir`、
`scripting` 两个 `access fault`（OPEN-ITEMS §75）。日志 `%TEMP%\beh_t63b.log`。

## 层级

| 层级 | 结果 |
|---|---|
| T0 | PASS：`native32` 独立模块 `go vet .` + `go test -count=1 .`；`goc32` 各包 `go build ./...` / `go vet ./...` / `go test -count=1 ./...` |
| T1（三架构 release 镜像） | NOT RUN |
| T2（QEMU） | PASS（仅正确性）：失败集合与基线逐行相同 |
| T3 | PASS：上表，真板 `coremark 2000` 交替 A/B 三轮，CRC 逐位相同 |
| T4（soak） | NOT RUN |
| RP2040 / ARM 真板 | NOT RUN |

## 结论

`short` 局部变量的"C 提升"在这套前端里是"零扩展取 + 显式符号扩展"，`lh` 天然合并这两步；
剩下的同类机会只有"调用返回 u16 后的 `slli+srli`"（`calc_func` 里两处，跨文件调用，
要靠"整镜像都用 toscc 编译"这个前提才敢删，本轮不动）。
