# toscc RV32 第五十五轮：把"稀有分支臂"沉到函数尾（−8 ticks）

- **commit**: `89a64a0`
- **环境**: 真板 ATK-DNRP2350AM（Hazard3 RV32 ×2 @150 MHz，tick 1 kHz），USB CDC COM26
- **镜像**: `build/opt/t55.tos`（LZ4 信封 14368 B，裸文本 22796 B）／基线 `build/opt/t54.tos`（14322 B）
- **构建**: `.\build\toscc.exe -target rv32 -no-rvc -tos . -o build\opt\t55.tos user\coremark`

## 变更

第五十四轮之后，归并循环里"把结点接到输出链上"这一步仍然每个元素付一次 taken 跳转：
稀有的"输出链还空着"臂被摆在 store 与 join 之间。

```
.L23: beqz s5, .L36      # 输出链仍空（每个归并段的第一颗结点，稀有）
.L34: sw   s4, 0(s5)
      j    .L35          # 每个元素都要跳过下面这条
.L36: mv   s9, s4
.L35: mv   s5, s4        # join
```

新增 `rv32SinkColdArms`（`rv32_sink.go`，门禁 `TOSCC_NO_SINK`）：

```
.L23: beqz s5, .Lcold    # 落空直落 store，不再跳
.L34: sw   s4, 0(s5)
.L35: mv   s5, s4        # join
      ...                # 函数剩余代码
.Lcold: mv  s9, s4
        j   .L35
```

判定条件（全部满足才动）：分支目标只有一个前驱（`preds==1`）、目标臂到 join 之间是
直线代码且 ≤6 条、分支与目标之间的臂是直线代码且 ≤4 条并以 `j <join>` 收尾、
函数最后一条真实指令是 `ret` 或 `j`（保证函数尾的落空位置不可达）。只搬分支臂，
不改条件码。

整份 coremark 命中 **49 处**（`_sink` 标号 98 个），指令数 9410 不变（每个搬走的臂
少一条 `j`、函数尾多一条 `j`），镜像 14322 → 14368 B。

## 真板结果

| 镜像 | 内容 | ticks |
|---|---|---|
| `t54` | 第五十四轮 | 5719 / 5718 / 5719 |
| `t55c` | 本轮 | **5711 / 5711 / 5712** |

交替 A/B（`t54`,`t55c` ×2 轮 + 首跑）。CRC `e9f5,e714,1fd7,8e3a,4983` 六次逐位相同。
**−8 ticks（−0.14%）**，对 clang -O2（4495）1.274× → 1.272×。

## 行为对照（T2，QEMU 仅作正确性，不作性能判据）

`scripts\toscc-behavior.py --arch rv32` 跑两遍：开本 pass 与 `TOSCC_NO_SINK=1`
的失败集合**完全相同**——只有既有的 `rir`、`scripting` 两个 `access fault`（OPEN-ITEMS §75），
失败行号一致（1 与 186）。其余用例全 PASS。

## 第一版（否决）与一次板上挂死

最初实现的是"反转条件 + 把冷臂提到分支前"，热路径 taken 数**没变**（变成
`bnez s5, arm` 跳到原本落空的臂上）；同时把跳过下标写成 `i = tat - 1`（应为 `jat - 1`），
导致被搬的块被重复发射，整份镜像多出 61 条指令。这一版刷上去后
`t55b` 直接跑飞：`runline.py` 返回 `ok=False`，随后 COM26 打开报
`OSError(22, 信号灯超时时间已到)` / `PermissionError(13, 连到系统上的设备没有发挥作用)`，
约 20 秒后板子自行恢复（`tos> ` 回显）。改成"沉到函数尾"后 CRC 与基线一致。

## 层级

| 层级 | 结果 |
|---|---|
| T0 | PASS：`native32` 独立模块 `go test -count=1 .` PASS（新增 3 例：正常下沉、双前驱不动、函数尾无终止符不动）；`goc32` 各包 PASS；root `go build ./...` / `go vet ./...` PASS |
| T1（三架构 release 镜像） | NOT RUN |
| T2（QEMU） | PASS（仅正确性）：与 `TOSCC_NO_SINK=1` 的失败集合逐行相同 |
| T3 | PASS：上表，真板 `coremark 2000` 交替 A/B，CRC 逐位相同 |
| T4（soak） | NOT RUN |
| RP2040 / ARM 真板 | NOT RUN |

## 结论

连续两轮证明：在这个 coremark 上，"热循环里少一条 taken 分支"确实能换到 tick
（−10、−8），与指令数无关。归并循环里现在还剩 `.L35` 的
`bge zero, s1, .L16` + `j .L24`（s1≤0 才退出，热路径是"先 taken 到 .L16 再落回 .L14"）
和 `.L16`/`.L19` 两条退出检查；它们挡在**块顺序**上，不是能靠沉臂解决的形状。
下一轮试基本块重排：把"两边都非空 → 取右串"的主路径排成直落。
