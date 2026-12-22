# toscc RV32 第三十四轮：测试不覆盖被测字节，省掉扫描循环里的重载

- **commit**: `be1dc52`
- **环境**: 真板 ATK-DNRP2350AM（Hazard3 RV32 ×2 @150 MHz，tick 1 kHz），USB CDC COM26
- **镜像**: `build/opt/kt1.tos`，14125 B（上一版 14124 B）

## 变更

`rv32KeepTestValue`（`goc32/internal/native32/rv32_keeptest.go`，开关
`TOSCC_NO_KEEPTEST`），挂在 `rv32PromoteRangeTests` 之后。

发射器把 `if (*p != c)` 编成"就地异或 + 测零"，被测字节自身被破坏，于是分支
后面的那一支只能把字节重新读一遍：

```
lbu  a4, 0(a7)                 lbu  a4, 0(a7)
xori a4, a4, 44                xori a2, a4, 44
beqz a4, .L12             ==>  beqz a2, .L12
lbu  a4, 0(a7)                 xor  a4, a4, s7
xor  a4, a4, s7                sb   a4, 0(a7)
sb   a4, 0(a7)
```

把比较结果写进一个**整个函数都不使用**的暂存寄存器（`rv32SparePoolRegs`），
字节留在原地，重载就可以删掉：扫描循环每字符少一条指令。只匹配这个精确形状
——本块从该地址读过、分支前没有写过该寄存器也没有任何 store、分支落空的那一
支刚好同址重载同一寄存器——所以 MMIO 的重复读永远不会被合并（对照
OPEN-ITEMS §67 撤回的那次 load-CSE）。

整份 coremark 命中 2 处，正好是 `core_bench_state` 里两条 seed 扫描循环
（`.Lcore_bench_state_L9`、`_L17`），每字符 8 → 7 条。

## 真板结果

| 指标 | 上一版 `rg3` | 本轮 `kt1` | 变化 |
|---|---|---|---|
| CoreMark 2000 迭代 ticks（交替 4 次） | 7375 / 7374 | 7371 / 7372 | −3 ~ −4 |
| CRC | e9f5,e714,1fd7,8e3a,4983 | 同左 | 无变化 |

收益很小（约 0.05%），与两条扫描循环在整轮 coremark 里的占比相符；写在这里是
因为它把"测试不要覆盖被测值"这条规则做成了 pass，后续同类形状（脚本解释器、
协议扫描）会持续受益，而且指令数是实打实少了一条。

## 层级

- T0 **PASS**：`goc32` build；`native32` 全包 `go test -count=1` PASS（新增
  `TestKeepTestValue`、`TestKeepTestValueNeedsCleanBlock`）；根仓
  `go build ./...`、`go vet ./...` PASS，`go test ./...` 仅既有
  `TestPinnedToolchainSources`（OPEN-ITEMS §15）。
- T3 真板 **PASS**：上表。
- T1 / T2 / T4 / RP2040 行 / `toscc-behavior` rv32 全表 / `toscc-diff` /
  ARM 真板：**NOT RUN**。

## 复现

```
cd goc32 && go build -o ..\build\toscc.exe .
cd .. && .\build\toscc.exe -target rv32 -no-rvc -tos . -o build\opt\kt1.tos user\coremark
tools\tosput\tosput.exe COM26 build\opt\kt1.tos /bin/kt1
python %TEMP%\runline.py "kt1 2000" 60      # 跑两遍，取第二遍
```
