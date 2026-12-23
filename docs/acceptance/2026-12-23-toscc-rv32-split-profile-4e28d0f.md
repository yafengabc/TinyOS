# toscc RV32 第五十三轮：动态分项测量——`list` 的 84% 在两次 mergesort，不在 `calc_func`

- **commit**: （本轮只改文档，卡随 `docs(toscc)` 提交推送）
- **环境**: 真板 ATK-DNRP2350AM（Hazard3 RV32 ×2 @150 MHz，tick 1 kHz），USB CDC COM26
- **镜像**: `build/opt/sp7.tos`（分项+分片基准，LZ4 9298 B）

## 动机

第 52 轮的结论是 peephole 层已经没有余量，差距在"结构面"。此前所有判断都靠**静态**指令
对照（`census.py`），而 `list` 分项 5733 ms vs clang 4669 ms 的 1114 ms 到底落在哪个函数，
一直没有实测过。本轮先补这个测量，再决定下一轮动哪里。

## 方法

`core_bench_list` 的副本 `x_bench_list(res, finder, skip)`（`%TEMP%\cmP\zz_split.c`，不在
仓库内）带一个 `skip` 位图：bit0 跳过循环里的 `core_list_find`、bit1 跳过 `core_list_reverse`、
bit2 跳过 `cmp_complex` 那次 mergesort、bit3 跳过 `cmp_idx` 那次 mergesort。同一份 C 用
toscc 编出，板上跑 6 个位图各 500 次调用，其余分项（list/state/matrix/stateinit/listinit）
照旧一起跑。

## 结果（真板，500 次调用）

| skip | 含义 | ms |
|---|---|---|
| 0 | 完整副本 | 1194 |
| 1 | 去掉循环内的 `core_list_find` | 1105 |
| 2 | 去掉 `core_list_reverse` | 1129 |
| 4 | 去掉 `cmp_complex` 那次排序 | **209** |
| 8 | 去掉 `cmp_idx` 那次排序 | **237** |
| 15 | 四个全去掉 | 35 |

同一次运行的分项：`list 5733`、`state 455`、`matrix 475`、`stateinit 119`、`listinit 131`
（clang -O2：4669 / 347 / 395 / 87 / 87）。

**结论一：两次 `core_list_mergesort` 占 `core_bench_list` 的 84~90%**（985 + 957 ms / 1194），
`core_list_find` 只占 7.5%，`core_list_reverse` 5.4%。

**结论二：`calc_func` 不是主因。** 两次排序代价几乎相同（209 vs 237），而
`cmp_complex`（→ 两次 `calc_func`，可能进 `core_bench_state`/`core_bench_matrix`）比
`cmp_idx`（只做 `data16` 半字交换 + `idx` 相减）只贵 28 ms。也就是说排序的时间花在
**merge 循环自身的簿记**上，比较函数只是零头。之前几轮盯着 `calc_func` 的 88 vs 61 条
是看错了地方。

## 为什么 merge 循环慢：取指/分支，不是指令数

两边的 `core_list_mergesort` 静态规模相当（我们 146 条、clang 131 条）。但归并一个元素
走到比较器之前的路径是：

```
.L34:  sw s4, 0(s5)
       j  .L35            <- 跳过 .L36，取指重定向
.L36:  mv s9, s4
.L35:  mv s5, s4
       bge zero, s1, .L16
       j  .L14            <- 又一次重定向（目标在函数上方）
.L14:  bnez s1, .L24
.L24:  beqz s3, .L28
.L25:  bnez s0, .L30
.L30:  lw a0, 4(s2)
       lw a5, 4(s0)
       mv a1, a5
       mv a2, s11
       jalr ra, s10, 0
```

每个元素要跨 3 条 taken 分支（其中 2 条是无条件 `j`）才到比较器。Hazard3 没有分支预测，
taken 分支就是取指重定向；clang 用 block 顺序把其中一条折成直落。静态指令数一样、动态
执行的分支数不一样，这正是"指令数相同但慢 23%"的来源。

同轮顺手核了两件事：

1. `.L34` 的 `j .L35` 之所以还在，是因为 `.L36`（本轮第一段的收尾）被排在中间；
   `j` 到**紧跟其后**标号的情形整份镜像只有 11 处，全在 `aeabi.s` 的 64 位除法里，
   coremark 一处也没有。所以"删跳到下一标号的 `j`"对 benchmark 无意义（与第四十轮的
   中性测量一致），也不必再冒 §40 记录过的风险。
2. `.balign 4` 在 4 字节定长指令下是空操作，不构成对齐收益，也不是开销。

## 顺带发现的编译器缺陷（记入 OPEN-ITEMS §80）

用分片副本量测时撞到两个真 bug，都会静默产生错误代码：

- **未声明的函数名当值使用**：`x_bench_list` 里 `core_list_mergesort(list, cmp_complex, res)`
  而 `cmp_complex` 未在本 TU 声明时，后端把函数地址发成 `li a1, 0`，板上
  `illegal instruction at 0x00000000`。加上 `extern` 声明即正常。隐式声明应当至少给出符号。
- **`extern int a[];` 的下标访问读垃圾**：`m = g_masks[k]` 读出 `-268435456`，
  换成把掩码当函数参数传入就正确。

## 层级

| 层级 | 结果 |
|---|---|
| T0 | 不涉及编译器改动（仅文档）。本轮构建用的 `build/toscc.exe` 仍是 `4e28d0f` 构建 |
| T1（三架构 release 镜像） | NOT RUN |
| T2（QEMU） | NOT RUN（不作判据） |
| T3 | PASS：真板分片基准 `sp7` 一次运行 6 个位图 + 5 个分项，数字见上表；`sp7` 与原 `qT46` 的分项在同一档（list 5733 vs 5783） |
| T4（soak） | NOT RUN |
| RP2040 / ARM 真板 | NOT RUN |

## 下一轮

按测量结果，目标是 `core_list_mergesort` 的 merge 循环，手段是**基本块顺序**而不是再折一条
指令：让"取一个元素→比较→接链"的主路径尽量直落，把 `.L36`（每段第一次的特殊路径）和
出错/收尾块排到函数尾部。这需要一个"按前驱热度重排基本块 + 重定位标号"的 pass，属结构性
改动，先做函数内 CFG 与前驱计数，再决定是否合并 `j`。
