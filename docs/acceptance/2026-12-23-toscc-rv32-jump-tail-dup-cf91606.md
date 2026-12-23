# toscc RV32 第五十六轮：把被跳转的"短测试前缀"抄到跳转点（−11 ticks）

- **commit**: `cf91606`
- **环境**: 真板 ATK-DNRP2350AM（Hazard3 RV32 ×2 @150 MHz，tick 1 kHz），USB CDC COM26
- **镜像**: `build/opt/t56.tos`（LZ4 信封 14371 B）／基线 `build/opt/t55.tos`（14368 B）
- **构建**: `.\build\toscc.exe -target rv32 -no-rvc -tos . -o build\opt\t56.tos user\coremark`

## 变更

第五十五轮把稀有臂沉走后，归并循环尾部露出真正的形状——热路径每次都跳到
"下一个测试"，而那个测试只有两条分支：

```
.L35: mv   s5, s4
      bge  zero, s1, .L16    # s1<=0 才退出
      j    .L24              # 热路径，taken
.L24: beqz s3, .L28
.L25: bnez s0, .L30
.L28: ...
```

`.L24` 在物理上位于 `.L35` **之前**（1234 行 vs 1268 行），是向后跳，无法靠"重排"一趟解决。
新增 `rv32DupJumpTail`（`rv32_jdup.go`，门禁 `TOSCC_NO_JDUP`）：把 `j <U>` 目标块开头的
**≤2 条条件分支**（块首直线、无写入）原样抄到跳转点，其后补 `j <F>`（`F` = 原块里
这串分支的落空后继标号）：

```
.L35: mv   s5, s4
      bge  zero, s1, .L16    # 落空
      beqz s3, .L28          # 落空（抄来的）
      bnez s0, .L30          # taken（抄来的）→ 比较器
      j    .L28              # 稀有：s0==0
.L28: ...
```

语义等价：走到这条 `j` 的控制流原本会执行 `c1..ck` 再落到 `F`，现在原地执行 `c1..ck` 再 `j F`。
只抄分支、不搬块、不删标号，因此没有第五十五轮那种"搬块重复发射"的风险。
前置条件全是硬门禁：`j` 目标块的首串指令必须全是条件分支（1~2 条）、其后第一行必须是标号
（稀有路径要有地方落）、否则不动。

整份 coremark 命中 **2 处**（`core_list_mergesort` 归并尾部 1 处，另有 1 处），
指令数 9410 → 9416（+6），镜像 14368 → 14371 B。

## 真板结果

| 镜像 | 内容 | ticks |
|---|---|---|
| `t55c` | 第五十五轮 | 5711 / 5712 |
| `t56` | 本轮 | **5700 / 5700**（首跑 5700） |

交替 A/B 两轮，CRC `e9f5,e714,1fd7,8e3a,4983` 五次逐位相同。
**−11 ticks（−0.19%）**，对 clang -O2（4495）1.272× → 1.268×。

## 行为对照（T2，QEMU 仅作正确性，不作性能判据）

`scripts\toscc-behavior.py --arch rv32` 跑两遍（默认 vs `TOSCC_NO_JDUP=1`）：失败集合
**完全相同**，只有既有的 `rir`、`scripting` 两个 `access fault`（OPEN-ITEMS §75）。
日志 `%TEMP%\beh_jdup.log` / `%TEMP%\beh_nojdup.log`。

## 层级

| 层级 | 结果 |
|---|---|
| T0 | PASS：`native32` 独立模块 `go test -count=1 .` PASS（新增 2 例：抄前缀、块首有实活不动）；`goc32` 各包 PASS；root `go build ./...` / `go vet ./...` PASS；root `go test ./...` 仅既有 `TestPinnedToolchainSources` |
| T1（三架构 release 镜像） | NOT RUN |
| T2（QEMU） | PASS（仅正确性）：与 `TOSCC_NO_JDUP=1` 失败集合逐行相同 |
| T3 | PASS：上表，真板 `coremark 2000` 交替 A/B，CRC 逐位相同 |
| T4（soak） | NOT RUN |
| RP2040 / ARM 真板 | NOT RUN |

## 结论

"热路径少一条 taken 分支"第三次换到 tick（−10、−8、−11），这一轮几乎零结构风险：
只抄 1~2 条分支，静态代价 +6 条指令。归并循环现在的每元素形态是

```
mv s5,s4 | bge(nt) | beqz s3(nt) | bnez s0(T) | lw lw mv mv jalr(T) blt(nt) | mv lw addi j .L23(T) | beqz s5(nt) sw mv
```

16 条 / 3 taken，clang 是 16 条 / 3 taken——分支数与指令数都已对等，剩余差距在
`jalr` 后面的 `cmp_complex`（88 条 vs 61：80 B 帧、两处绕栈）和 `.L31` 之后的
`j .L23`（跳到紧邻标号，属 OPEN-ITEMS §40 的同形，需要门禁 + 真板 A/B）。
下一轮试 `rv32DropFallthroughJump`：删掉"目标就是下一个标号、中间只有 `.balign`"的 `j`，
但只在真正相邻时生效，并先在归并循环上单独 A/B。
