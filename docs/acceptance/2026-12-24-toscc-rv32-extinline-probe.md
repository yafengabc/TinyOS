# toscc RV32 第 71 轮：`copy_info` 不被内联的原因是链接标记，不是尺寸；外部符号复制默认关闭

- commit:        `(本条 push)`
- change:        `inline.go`——`externalCopyOK` 探针（默认关闭）、`TOSCC_DBG_INLINE` /
  `TOSCC_DBG_INLINE_CALLER` 诊断打印、`inline_test.go` 四例外部符号内联单测
- build config:  toscc 自身 `go build`；被测镜像 `toscc -target rv32 -no-rvc -tos`
- host toolchain: Windows 11 / PowerShell 7.6.4 / Go（仓库 pin）、Python 3.14（串口脚本）
- target/board:  ATK-DNRP2350AM，Hazard3 RV32 SMP ×2 @150 MHz，tick 1 kHz，
  USB CDC `2e8a:000a` = COM26
- T0:            PASS（`go build ./...`、`go vet ./...`、`go test -count=1 ./...`；
  仅既有 `TestPinnedToolchainSources`；`goc32` 各包 + `native32` 全模块 PASS）
- T2:            PASS（`scripts/toscc-behavior.py --arch rv32`，失败集合与基线逐行相同）
- T3:            PASS（真板 CoreMark 2000 迭代，交替 A/B；`t92` 崩溃为预期内的负结果）
- T1/T4/RP2040/ARM 真板:  `NOT RUN`

## 结论

**默认路径零变化**：关闭探针时输出镜像与第 70 轮的 `t90` 逐字节相同
（`t95`、`t94`、`t90` 三个 SHA-256 相等，9431 条），因此本轮的 T3 数字沿用 `t90` 的
5573 / 5573 / 5572。

| 镜像 | 内容 | 真板 ticks（交替） | CRC |
|---|---|---|---|
| `t90`（默认，第 70 轮） | 叶子返回内联 | 5573 / 5756 / 5574 | `e9f5,e714,1fd7,8e3a,4983` |
| `t93`（`TOSCC_EXTINLINE_ONLY=copy_info`） | 额外复制 `copy_info` 进 `core_list_insert_new` | 5573 / 5574 / 5574（中性） | 同上 |
| `t92`（`TOSCC_EXTINLINE_ONLY=*`） | 三个外部复制点全开 | 崩溃：横幅后不再出数，串口无限 `0xEF` | — |

`t93` 的静态效果（正确但无收益）：`core_list_insert_new` 64 B 帧 → 48 B、不再保存 `ra`、
`call copy_info` 消失、整函数 47 + 6 → 39 条动态指令。

复跑：

```
TOSCC_EXTINLINE_ONLY=copy_info .\build\toscc.exe -target rv32 -no-rvc -tos . -o build\opt\t93.tos user\coremark
TOSCC_EXTINLINE_ONLY='*'       .\build\toscc.exe -target rv32 -no-rvc -tos . -o build\opt\t92.tos user\coremark
tosput COM26 build\opt\t93.tos /bin/t93
runline.py "t93 2000" 70      # RESULT t93 ticks=5573 crc=... ok=True
```

诊断入口：

```
TOSCC_DBG_INLINE=copy_info             # 打印该 callee 的判定输入与拒绝原因
TOSCC_DBG_INLINE_CALLER=core_list_insert_new   # 内联后打印调用者的 IR
```

## 为什么记这条

1. `private=false` 这条判定以前只能靠读代码猜；现在有打印，一个后端问题从"猜半天"
   变成"一行输出"。
2. 一致性证据：一条**确实**减少动态指令、缩小帧、去掉 `ra` 的改动，真板零收益。
   这是"指令数不是判据"的第 N 例，也是下一次不该在这条路上继续投时间的依据。
3. 崩溃可复现（`TOSCC_EXTINLINE_ONLY='*'`），范围已缩小到 `crcu16 → crc16` 与
   `strnlen → ee_vsprintf` 两个复制点，且 `crc16` 的复制体里出现了可疑的池槽
   `sw a0, 0(sp) # goc32pool`——下一轮从这里查。

推理过程见 [`../OPEN-ITEMS.md`](../OPEN-ITEMS.md) §94。
