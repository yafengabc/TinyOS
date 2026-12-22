# toscc RV32 第三十五轮：展开循环的余量守卫压到两条

- **commit**: `1f34325`
- **环境**: 真板 ATK-DNRP2350AM（Hazard3 RV32 ×2 @150 MHz，tick 1 kHz），USB CDC COM26
- **镜像**: `build/opt/ug1.tos`，14118 B（上一版 14125 B）

## 变更

`rv32UnrollLoops` 的组守卫原来是

```
sub  q0, bound, i
slti q0, q0, 4
bnez q0, tail
```

三条。`bound - i < factor` 与 `bound < i + factor` 是同一个比较（两者都在
`i+factor` 不溢出的范围内），后者两条：

```
addi q0, i, 4
blt  bound, q0, tail
```

命中处：`matrix_mul_matrix` 内层（4 元素一组）、`core_list_init` 的插入循环等。
matrix 内环每组 21 → 20 条。

## 真板结果

| 指标 | 上一版 `kt1` | 本轮 `ug1` | 变化 |
|---|---|---|---|
| CoreMark 2000 迭代 ticks | 7372 | **7352** | −20（−0.27%） |
| CRC | e9f5,e714,1fd7,8e3a,4983 | 同左 | 无变化 |

## 层级

- T0 **PASS**：`goc32` build；`native32` 全包 `go test -count=1` PASS
  （`TestRV32UnrollDirectHeader` 的守卫断言同步改为新形状——这是**有意**的输出
  变化，不是为了让测试变绿：语义等价、指令更少，测试只是跟着实现走）。
- T3 真板 **PASS**：上表。
- T1 / T2 / T4 / RP2040 行 / `toscc-behavior` rv32 全表 / `toscc-diff` /
  ARM 真板：**NOT RUN**。

## 复现

```
cd goc32 && go build -o ..\build\toscc.exe .
cd .. && .\build\toscc.exe -target rv32 -no-rvc -tos . -o build\opt\ug1.tos user\coremark
tools\tosput\tosput.exe COM26 build\opt\ug1.tos /bin/ug1
python %TEMP%\runline.py "ug1 2000" 60      # 跑两遍，取第二遍
```
