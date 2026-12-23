# toscc RV32 第五十四轮：条件跳转穿过"已被决定的测试"（−10 ticks）

- **commit**: `7b85944`
- **环境**: 真板 ATK-DNRP2350AM（Hazard3 RV32 ×2 @150 MHz，tick 1 kHz），USB CDC COM26
- **镜像**: `build/opt/t54.tos`（LZ4 信封 14322 B，裸文本 22796 B）／基线 `build/opt/sw9.tos`（14326 B）
- **构建**: `.\build\toscc.exe -target rv32 -no-rvc -tos . -o build\opt\t54.tos user\coremark`

## 变更

第五十三轮量出 `core_list_mergesort` 每个归并元素要跨 3 条 taken 分支才到比较器，
其中一条是"刚测过的寄存器再测一遍"：

```
.L13:
	blt zero, s1, .L14      # taken 意味着 s1 > 0
	.balign 4
.L16:
	bge zero, s3, .L15
.L19:
	beqz s0, .L15
.L14:
	bnez s1, .L24           # 这条在从 .L13 过来的路上必然 taken
```

边的符号已经决定第二条分支，于是第一条可以直接写 `.L24`。新增
`rv32ThreadCondJumps`（`rv32_conthread.go`，门禁 `TOSCC_NO_THREAD`），挂在
`rv32FoldReloadAfterBranch` 之后，处理两种形状：

1. 条件分支的 **taken 边** 落在一个首条就是"测同一寄存器"的块上；
2. `bCC r, X` + `j .M`，`j` 走的是 **落空边**，而 `.M` 首条测的就是 `r`。

判定规约：分支先归一成 `(主体寄存器, taken 边符号掩码)`（`{<0, ==0, >0}` 的位掩码，
落空边取补集），两条分支主体 `sameReg` 且 `掩码 ⊆ 对方 taken 掩码` 才改目标；只改跳转
目标，不删任何指令（避开 §40 记录的"删跳转致 `load access fault`"）。

整份 coremark 命中 2 处：

| 位置 | 改动 |
|---|---|
| `core_list_mergesort`（归并循环） | `blt zero,s1,.L14` → `blt zero,s1,.L24` |
| `strncmp` | `beqz a7,.L3` → `beqz a7,.L11`（`.L3` 首条正是 `beqz a7,.L11`） |

指令数 9410 不变（只换目标，不删行），镜像 14323 → 14322 B。

## 真板结果

| 镜像 | 内容 | ticks |
|---|---|---|
| `sw9` | 第五十二/五十三轮基线 | 5730 / 5730 |
| `t54` | 本轮穿线 | **5719 / 5720 / 5720** |

交替 A/B（`sw9`,`t54`,`sw9`,`t54`）。CRC `e9f5,e714,1fd7,8e3a,4983` 五次逐位相同。
**−10 ticks（−0.17%）**，对 clang -O2（4495）1.275× → 1.274×。

## 途中抓到的错误版本（记 OPEN-ITEMS §81）

第一版把 `o[0]` 当主体寄存器，于是 `bge zero,s1,.L16` 与目标块首条
`bge zero,s3,.L15` 都被判成"测 `zero`"，把前者错误改指 `.L15`（跳过 `s3`/`s0` 两处
退出检查）。汇编 diff 只有一行、coremark 的 CRC 也没露出来（那条路径没被走到），
是逐行比对汇编时发现的；改成按主体寄存器归一后消失。

## 层级

| 层级 | 结果 |
|---|---|
| T0 | PASS：`native32` 独立模块 `go test -count=1 .` PASS（新增 4 例：taken 边穿线、跨主体不穿、落空边穿 `j`、落空边不可推断）；`goc32` 的 `goc32`/`abi`/`internal/as`/`internal/ld`/`cmd/rcc` PASS；root `go build ./...` / `go vet ./...` PASS；root `go test ./...` 仅既有 `TestPinnedToolchainSources` |
| T1（三架构 release 镜像） | NOT RUN |
| T2（QEMU） | NOT RUN（QEMU RV32 不作判据） |
| T3 | PASS：上表，真板 `coremark 2000` 交替 2×2 + 1，CRC 逐位相同 |
| T4（soak） | NOT RUN |
| RP2040 / ARM 真板 | NOT RUN |

## 结论

§40 以来第一次"少一条 taken 分支"在真板上换成 tick：这条消的是**热循环里的取指重定向**
（Hazard3 无分支预测，taken 就是一次重取指），不是指令数。但一条分支只值 10 tick，
而归并循环还剩 2 条同样的边（`.L35` 的 `j .L24`、`.L16` 那串退出检查），它们挡在
**块布局**上：热路径要从 `.L35` 前向跳到 `.L16` 再落回 `.L14`。下一轮转基本块重排，
让"两边都非空"的主路径直落。
