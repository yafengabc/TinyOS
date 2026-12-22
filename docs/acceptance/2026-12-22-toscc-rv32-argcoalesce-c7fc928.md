# toscc RV32 第二十七轮：调用点实参搬运就地折叠 + 死保存清理

- 日期：2026-12-22
- 变更提交：`c7fc928`（`toscc/rv32: fold a copy into its producer across a call's argument setup`）
- 环境：Windows 本机 + ATK-DNRP2350AM（RV32 Hazard3 ×2 @150 MHz，tick 1 kHz），USB CDC COM26
- 结论：T0 PASS；真板 T3 PASS，CoreMark 2000 迭代 **8035 → 7939 ticks**（−1.20%），五个输出值与上一轮、与 clang 构建逐字节相同；相对 clang -O2 4476 由 1.795× 降到 **1.774×**

## 先搞清了计时区间里到底在跑什么

`user/coremark` 是 2K profile（size 666）。`core_main.c` 的计时区间只包住 `iterate()`，而 `iterate()` 的循环体只有：

```c
crc = core_bench_list(res, 1);  res->crc = crcu16(crc, res->crc);
crc = core_bench_list(res, -1); res->crc = crcu16(crc, res->crc);
```

矩阵与状态机只在 `main` 里跑一次、不在这段里。所以**这 7939 ticks 全是链表 find / reverse / mergesort / remove**，`crcu8` 查表（前几轮盯着看的 63 行逐位循环）对分数几乎没有影响。此后不再往 CRC 惯用法上投入。

按函数静态规模对照（`core_list_join.s`，本编译器 vs clang -O2）：

| 函数 | 本轮前 | clang | 备注 |
|---|---|---|---|
| `core_bench_list` | 189 | 305 | 我们内联得多 |
| `calc_func` | 119 | 64 | mergesort 的比较器，热 |
| `core_list_find` | 33 | 19 | 内环 |
| `core_list_reverse` | 14 | 9 | 内环 |
| `core_list_mergesort` | 109 | 96 | |
| `cmp_idx` | 37 | 9 | 不在计时路径 |

`core_list_find` 内环：clang 每元素 5 条（`lw`/`lhu`/`beq`/`lw`/`bnez`），我们 6 条——多出的是每轮重读 `info->data16`（`lh a0, 0(a2)`），属于循环不变量提升的缺口，本轮未动。`core_list_reverse` 两边都是每元素 5 条。

## 改动一：拷贝折叠要能跨过整个实参准备（`rv32_coalesce.go`）

上一轮留下的 coalesce 在真板上是会误编译的，根因找到了：窗口没有在 `call` 处截断。`core_state` 里

```asm
        addi a0, sp, 84
        addi a1, sp, 48
        call core_state_transition
        mv   s2, a0                  # 取的是返回值，不是那条 addi
```

3 条指令的窗口恰好跨过 `call`，`s2` 被写成栈地址，板上 `load access fault at 0x20024540`。现在窗口遇到 `call`/`jal`/`jr`/`ret`/`tail`/`ecall`/任何条件分支立即放弃。

修好之后再做两件事：

1. **允许 load 当生产者。** 这个折叠本来就不移动指令——生产者留在原位，只把目标寄存器换成拷贝的目标，然后删掉 `mv`。所以 `lw`/`lh`/`lhu`/`lb`/`lbu` 完全安全。
2. **窗口放到 12 条，并跑到不动点。** 一次折叠会跳过它保留的那些行，而一个调用的六个实参正是交错的六对，所以需要一轮一对。

效果（`calc_func` 调 `core_bench_state` 的实参准备）：

```asm
        lw   s11, 24(s2)          ->   lw   a0, 24(s2)
        addi a2, s2, 8                 addi a2, s2, 8
        lw   s10, 12(a2)               lw   a1, 12(a2)
        lhu  s9, 0(s2)                 lhu  a2, 0(s2)
        lhu  s8, 2(s2)                 lhu  a3, 2(s2)
        lhu  s7, 56(s2)                lhu  a5, 56(s2)
        mv   a0, s11                   mv   a4, s1
        mv   a1, s10                   call core_bench_state
        mv   a2, s9
        mv   a3, s8
        mv   a4, s1
        mv   a5, s7
        call core_bench_state
```

## 改动二：死保存清理（新文件 `rv32_saves.go`）

分配器在晚期 pass 之前就定下了 callee-saved 集合；实参折叠让那些值彻底没了用处，函数却还在为它们付每次调用两次访存。`rv32DropUnusedSaves` 在流水线**最末尾**统计：某个 `s` 寄存器在全函数只出现两次、且正好是 `sw r, N(sp)` 与 `lw r, N(sp)`，就把这两条删掉。放在末尾是必须的——一开始放在开头，计数时还看得见折叠前的指令（`s9:4` 而不是 2），一条都没删掉。

`calc_func` 的栈帧因此从保存 `s0-s3,s7-s11`（10 组 20 条访存）降到 `s0-s3,s11`。目标文件 14144 → 14067 B。

## 效果（真板 ATK-DNRP2350AM RV32-SMP，CoreMark 2000 迭代）

| 版本 | 内容 | ticks | 输出五项 |
|---|---|---|---|
| `pt` | 上一轮 `04ba954` | 8035 | e9f5,e714,1fd7,8e3a,4983 |
| `px` | coalesce 修好（窗口 3，无 load） | 7970 | 同上 |
| `p1` | 本轮 `c7fc928` | **7939** | 同上 |

相对 clang -O2（`cmkr`，同板 4476）：**1.795× → 1.774×**。

样例：csc rv32 49784 → 49411、sh rv32 16471 → 16435、coremark rv32 14213 → 14067、coremark arm 13255 不变（本轮 pass 只在 RV32 路径上）。

## 单测

`rv32_coalesce_test.go` 新增 4 例并全 PASS：跨 `call` 不折叠（本轮误编译的回归）、load 当生产者、六实参逐对折叠到不动点、死保存删除 / 活保存保留。既有 coalesce / bitxor 用例不变。`native32` 全量 PASS。

## 踩到的两件事

1. 实参折叠看起来"没生效"其实是叠加顺序：`rv32DropUnusedSaves` 必须在所有折叠之后统计，否则它数的是折叠前还在的那些指令。
2. 板子挂在一次实验里：跑一个把 mergesort 裁掉的 CoreMark 变体（`/bin/cb`）之后串口只剩回显、没有 `tos>`，DTR/RTS、1200 bps touch、Ctrl-D 都唤不回，需要物理 RESET。以后做这种"裁掉一段代码看时间差"的实验要先算好退路。

## 下一步

- `core_list_find` 内环每元素多出的那条 `lh a0, 0(a2)`：循环不变量提升——`a2` 在环内不变且环内没有写内存，可提到环外（每元素 6 → 5，`find` 是 `core_bench_list` 里最内层的循环）。
- `calc_func` 里仍有重复的零扩展对与一次 `# goc32pool` 往返：`andi s1,a4,15` 之后 `slli/srli 16` 做两遍，再 `sw a4,8(sp)` + `lw a4,8(sp)`，随后还有一条对已零扩展值多余的 `and s1,a4,65535`。
- `calc_func`/`cmp_complex` 是 mergesort 的比较器（每轮 2000×2 次 mergesort，每次约 n log n 次比较、每次 2 次 `calc_func` 调用），栈帧仍 80 B、`s11` 与 `s3` 反复落栈。

## 复现命令

```powershell
cd D:\projects\TinyOS\goc32; go build -o ..\build\toscc.exe .
cd D:\projects\TinyOS; build\toscc.exe -target rv32 -no-rvc -tos . -o build\opt\p1.tos user\coremark
tools\tosput\tosput.exe COM26 build\opt\p1.tos /bin/p1
python %TEMP%\runline.py "p1 2000" 240     # RESULT p1 ticks=7939 crc=e9f5,e714,1fd7,8e3a,4983 ok=True
```

## T0 / 回归

- root `go build ./...` rc=0、`go vet ./...` rc=0、`go test -count=1 ./...` 仅既有 `--- FAIL: TestPinnedToolchainSources`（OPEN-ITEMS §15）。
- 样例编译：csc rv32 49411、sh rv32 16435、coremark rv32 14067、coremark arm 13255，均 PASS。
- 真板 smoke：`p1 2000` 输出五项与上一轮、与 clang 构建相同。

## NOT RUN

T2 QEMU（用户明确不作判据）、T1 全 21 目标、T4 soak、RP2040 行、`toscc-behavior` rv32 全表、`tests/toscc_diff`、ARM 真板回归、**csc/sh 在真板上的运行**（板子在本轮末挂死，需物理 RESET 后补跑）。
