# toscc RV32 第三十八轮：不再让溢出值绕栈池一圈

- **commit**: `c427778`
- **环境**: 真板 ATK-DNRP2350AM（Hazard3 RV32 ×2 @150 MHz，tick 1 kHz），USB CDC COM26
- **镜像**: `build/opt/fw3.tos`，14470 B（上一版 14504 B）

## 变更

三处 spill pool（`# goc32pool`）的折叠，都在 RV32 peephole 尾部：

1. **`rv32ForwardLoadIntoDest`**：`lw R, MEM` / `sw R, N(sp)` / … / `lw R2, N(sp)`
   改成 `lw R2, MEM`，值根本不落栈。coremark mergesort 的比较点正是这个形状：
   第一个操作数先溢出，寄存器被第二个操作数复用，再把溢出值读进另一个寄存器。
2. **`rv32ForwardPoolLoads`**：存进去的寄存器还活着时，重载退化成 `mv`。
   两个折叠都要求该槽在外层基本块内**没有别的引用**，删掉 store 不会饿死后续读。
3. **`rv32UseZeroReg`**：`li r, 0` 紧跟一个读 r 的比较，直接拿 `zero` 比。

mergesort 比较点 10 条 → 7 条；`calc_func` 里那个"算 → 溢出 → 再算一遍 → 重载覆盖"
也一并去掉（`rv32DropPoolDuplicates`）。

## 真板结果

| 指标 | 上一版 `bs2` | 本轮 `fw3` | 变化 |
|---|---|---|---|
| CoreMark 2000 迭代 ticks | 6103 | **5997** | −106（−1.7%） |
| CRC | e9f5,e714,1fd7,8e3a,4983 | 同左 | 无变化 |
| 镜像 | 14504 B | 14470 B | −34 B |

两次运行均 5997。与 clang -O2（4495）1.36× → **1.33×**。

## 被否决的一项（重要）

同一轮里还写了 `li 65535` + `and` 在 `sh` 前的折叠（store 自己就截断 16 位），
**指令数严格变少但真板变慢**：单独开它 6144，只开本轮其余折叠 6101，基线 6103，
可复现。原因是每删一对（8 字节）后面的代码整体前移，热循环体跨过取指边界。
结论写进 commit：**在这个核上，指令数不是判据，真板 ticks 才是。** 该折叠已删除，
不留开关。

## 层级

- T0 **PASS**：`native32` 全包 `go test -count=1` PASS（新增 6 例：`ForwardLoadIntoDest`
  及其"目标寄存器被写则不改"、`ForwardPoolLoadSameReg`、`ForwardLoadIntoDestSkipsTheSpill`、
  `UseZeroReg` 五种分支形状、`UseZeroRegLeavesOthers`；另 `DropPoolDuplicates` 两例）；
  `goc32` 全模块 `go test` PASS；根仓 `go build ./...` / `go vet ./...` PASS。
- T3 真板 **PASS**：上表。
- T1 / T2 / T4 / RP2040 行 / `toscc-behavior` rv32 全表 / `toscc-diff` /
  ARM 真板：**NOT RUN**。

## 复现

```
cd goc32 && go build -o ..\build\toscc.exe .
cd .. && .\build\toscc.exe -target rv32 -no-rvc -tos . -o build\opt\fw3.tos user\coremark
tools\tosput\tosput.exe COM26 build\opt\fw3.tos /bin/fw3
python %TEMP%\runline.py "fw3 2000" 100      # 跑两遍，取第二遍
```

三个折叠各有开关：`TOSCC_NO_POOLFWD`、`TOSCC_NO_POOLDUP`、`TOSCC_NO_ZEROREG`。
