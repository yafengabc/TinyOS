# toscc RV32 第四十轮：布尔比较折回它自己产生的分支

- **commit**: `0c714c3`
- **环境**: 真板 ATK-DNRP2350AM（Hazard3 RV32 ×2 @150 MHz，tick 1 kHz），USB CDC COM26
- **镜像**: `build/opt/bc9.tos`，14472 B（上一版 14468 B）

## 变更

前段把 `p != NULL` 降级成一个实体化的布尔，再拿它跟 1 比：

```
snez a4, s0
li   a5, 1
bne  a4, a5, .L10
```

`bne v, 1` 恰恰在布尔为假时跳、`beq v, 1` 恰恰在布尔为真时跳，所以三条折回产生
这个布尔的那条分支：`beqz s0, .L10`。`core_list_mergesort` 每推进一个元素付一次，
两个站点。

安全的判据是那两个暂存寄存器在分支落点处必须已死。扫描所以不因标号中断，而是一直
往前走到寄存器被读或被写；一旦读到就放弃折叠。`coremark` 整份只命中这两处。

`core_list_mergesort` 的推进循环：8 条 → 6 条。

## 真板结果

| 镜像 | 内容 | ticks（两遍） |
|---|---|---|
| `li1` | 第三十九轮基线 | 5993 / 5994 |
| **`bc9`** | **取位折叠** | **5972 / 5973** |

CRC `e9f5,e714,1fd7,8e3a,4983` 不变。镜像 14468 → 14472 B（LZ4 压缩不对齐，逐字节变长）。

## 同轮被否决的两项

- **常量分支折叠**（`li r,K` + `beqz r` → `j` 或删除）：语义正确，真板 5971/5972，
  与不做折叠基本中性。
- **`j` 落在紧跟的标号上就删掉**：真板 `load access fault at 0x20023f80`，复现两次；
  有清理和无清理两版最终汇编的差异只是 `add a0,a7,a2` 与 `mv s4,a2; add a0,a7,s4`
  这类等价寄存器选择，根因未定位。**函数与测试一并删除，不进主干。**

## 层级

| 层级 | 结果 |
|---|---|
| T0 | PASS：`goc32` build、`native32` + `goc32` 全模块 `go test -count=1` PASS、root `go build ./...`/`go vet ./...` PASS、root `go test ./...` 仅既有 `TestPinnedToolchainSources`（OPEN-ITEMS §15） |
| T1（三架构 release 镜像） | NOT RUN |
| T2（QEMU smoke） | NOT RUN（本案以真板为唯一判据） |
| T3 | PASS：上表，真板 `coremark 2000`，CRC 逐位相同 |
| T4（soak） | NOT RUN |
| RP2040 / ARM 真板 | NOT RUN |
