# toscc RV32 第二十六轮：if/else 菱形物化的标志在两条臂上就地消解

- 日期：2026-12-22
- 变更提交：`04ba954`（`toscc/rv32: resolve an if/else diamond's materialised flag at each arm`）
- 环境：Windows 本机 + ATK-DNRP2350AM（RV32 Hazard3 ×2 @150 MHz，tick 1 kHz），USB CDC COM26
- 结论：T0 PASS；真板 T3 PASS，CoreMark 2000 迭代 **8136 → 8035 ticks**（−1.24%），CRC 全对；相对 clang -O2 4476 由 1.818× 降到 **1.795×**（首次进 1.8× 以内）

## 动机

`user/coremark/core_util.c` 的 `crcu8` 里有 `carry` 变量：两个 `if/else` 分别把 1/0 写进 `s3`，下一条指令就按它分支。上一轮之后环内每位还有：

```asm
        li s3, 1
        j .L6
.L7:    li s3, 0
.L6:    srli s0, s0, 1
        beqz s3, .L10
```

标志寄存器只为了被测试而存在，两个 `li` 和那条 `beqz` 都是记账。

## 改动（新文件 `goc32/internal/native32/rv32_boolthread.go`）

`rv32ThreadBoolBranches` 把测试在两条臂上各自解决。合并标签与分支之间的代码两条路都要跑，所以**必须复制到两臂**——这是分支得以删除的原因；原地那一份随后删掉：

```asm
.L5:    srli s0, s0, 1
        j .L8
.L7:    srli s0, s0, 1
        j .L10
```

每位 6 条变 4 条。接受条件（任一不满足即整体放弃）：

1. 合并标签的引用数恰好为 1，且是 `j`（另一臂是直落），因此到达分支的标志值只能来自这两臂；
2. 合并标签到分支之间：无标签（无第三个入口）、无 call、不读也不写该标志；
3. 第二臂只被一条条件分支引用；
4. 标志在分支之后是死的 —— 用单寄存器的**全函数**后向活跃性判定（`rv32RegLiveAfter`：per-line 后继含分支目标与直落，`ret/jr` 无后继，`j/tail` 只有目标），所以经环回边再读到也会被算成活。

`taken(k)` 按 `beqz`/`bnez` 解释常量，两臂各自 `j <目标>`；落空目标取分支后面那个标签（无标签则放弃，因为没有名字可跳）。

开关 `TOSCC_NO_BOOLTHREAD`。

## 效果（真板 ATK-DNRP2350AM RV32-SMP，CoreMark 2000 迭代，同 boot 交错）

| 版本 | 内容 | ticks | CRC |
|---|---|---|---|
| `pp` | 上一轮 `d98e4c1` | 8136 / 8135 | 全对 |
| `pt` | 本轮 `04ba954` | 8035 | 全对 |

相对 clang -O2（`cmkr`，同板 4476）：**1.818× → 1.795×**。

`crcu8` 行数仍是 64（删掉的 3 条被复制进两臂的 1 条抵消），但环内每位 6 → 4 条。

目标文件：coremark rv32 14223 → 14213；csc rv32 49784、sh rv32 16471、coremark arm 13255 均不变。

## 单测

`rv32_boolthread_test.go` 4 例：正常改写（逐行比对）、标志在分支后仍被读时保留、合并块改写标志时保留、合并标签有第二个引用时保留。`native32` 全量 PASS。

## 踩到的一件事

本轮第一次上板时把产物推到 `/bin/ps`，运行结果是板子的**内置 `ps`**（进程列表）——与 shell 内建 applet 重名。改推 `/bin/pt` 后正常。板上脚本命名要避开内建：`ps`、`ls`、`cat`、`sh`、`edit`、`hello`、`top`、`rvm`、`bench`、`adc`、`cpuprobe`、`mem`、`mbench`。

## 下一步

环体里还剩 `bne s4, t1, .L7`，所以 `rv32UnrollLoops`（要求环体无内部分支）仍然展不开这个 8 次循环。要让展开生效，得允许"内部菱形"被复制：复制循环体时同时给体内标签加后缀重映射。展开后 8 次的比较/自增尾巴（`addi`/`andi`/`slti`/`bnez`）消失，且 `andi s1,1` + `srli s1,1` 链在常量位序上可以合并成 `srli k` + `andi 1`。clang 在 `crcu8` 上做的是 CRC 惯用法识别 + 256 项查表（算法级），仍是 P0/P1 剩余差距的主因。

## 复现命令

```powershell
cd D:\projects\TinyOS\goc32; go build -o ..\build\toscc.exe .
cd D:\projects\TinyOS; build\toscc.exe -target rv32 -no-rvc -tos . -o build\opt\r26b.tos user\coremark
tools\tosput\tosput.exe COM26 build\opt\r26b.tos /bin/pt
python %TEMP%\runline.py "pt 2000" 240     # RESULT pt ticks=8035 crc=e9f5,e714,1fd7,8e3a,4983 ok=True
```

## T0 / 回归

- root `go build ./...` rc=0、`go vet ./...` rc=0、`go test -count=1 ./...` 仅既有 `--- FAIL: TestPinnedToolchainSources`（OPEN-ITEMS §15）。
- 样例编译：csc rv32 49784 / arm 52890、sh rv32 16471、coremark arm 13255，均 PASS。
- 真板 smoke：`pt 2000` CRC 五项全对。

## NOT RUN

T2 QEMU（用户明确不作判据）、T1 全 21 目标、T4 soak、RP2040 行、`toscc-behavior` rv32 全表、`tests/toscc_diff`、ARM 真板回归。
