# toscc 第十六轮：冗余扩展消除 + 全函数 SSA 提升 + 池值驻留寄存器（真板测量，2026-12-21）

```text
commit:            4d94ac6（本轮全部效果，已推送）
change:            RV32 后端（goc32/internal/native32）与共享 IR 五处：
                   - rv32_ext.go：rv32DropRedundantExtensions。上一条指令已经
                     蕴含的 16 位扩展链（`andi d,d,mask` 后再 `slli/srli/srai`）
                     直接删除；只有当源和目的同一寄存器时才成立——`slli s2,a4,16`
                     是 s2 的唯一定义，删掉它 s2 就是未定义值，真板 CRC 立错。
                   - ir_ssa.go：ssaPromoteModule。完整 SSA 构造（候选判定 → 前向
                     must 分析 → 支配者/支配边界 → 迭代支配边界放 phi → 沿支配树
                     rename），接在 mem2reg 之前。当前策略只提升"零 phi"的单元：
                     这个后端的每个 SSA 值都占一个帧槽，phi 每条入边一次写、每次
                     使用一次读，比原来的 load 还贵（core_list_mergesort 110→271
                     条、帧 288 B），phi 机器留在代码里但未启用。
                   - rv32_poolreg.go：rv32PromotePoolValues。把帧池里的值放进一个
                     本函数从不提及的 caller-saved 寄存器。两个根因修复才有收益：
                     (1) 它原来跑在循环展开之前，而池的 store/reload 对正是展开才
                     造出来的，所以在展开后的 body 上再跑一次；(2) 找"根定义"用
                     rv32HasReg，而它连目的寄存器一起匹配，`lh a5,0(t0)` 于是被看成
                     "读了 a5"，一个 pair 都没提升过。另外展开复制 body 时丢掉了
                     `# goc32pool` 注释，展开器现在把注释一起复制。
                   - rv32_fwdsl.go：rv32ForwardStoreLoads。展开后累加器每个元素写回
                     一次再读回一次，中间不碰内存，读回删掉。
                   - ir_licm.go：外提按块号顺序遍历、外提列表按依赖重排，消除
                     同一源码两次编译产物不同的非确定性。
baseline:          `641d548`（本轮之前，同一次 boot 内 9842 ticks）
                   `64434a7`（第十二轮基线，静态指令数对照）
target/config:     真板 ATK-DNRP2350AM，Hazard3 RV32 ×2 @150 MHz，tick Hz 1000，
                   `atk-dnr2350am-rv32-smp` 镜像，原生 USB CDC COM26，`-no-rvc`
board/port/image:  COM26（USB CDC），`/bin/pr2` 由 tosput 经 LZ4TOS 推入
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4（板上 `/bin/coremark`）；
                   python 3.14.9 + pyserial（本机 `python` 是 sandbox 运行时，必须写全
                   `C:\Program Files\Python314\python.exe`）
host:              Windows 11 / PowerShell 7.6.4
T0:                PASS（goc32 与 goc32/internal/native32 两模块 go build/vet/
                   test -count=1；toscc-compile-all rv32 54/54 + 11/11、arm
                   54/54 + 11/11；toscc-regress ALL PASS；toscc-user rv32+arm
                   ALL PASS；新增 rv32_poolreg_test.go 5 例、rv32_ext_test.go 6 例）
                   `toscc-behavior.py --arch rv32` **NOT RUN 完成**：单会话 smoke
                   在 900 s 内置超时，放宽到 2400 s 后 28 分钟仍未结束（QEMU 进程
                   30 分钟只用了 296 s CPU，是等待而不是自旋）。改为按段重跑，
                   各段单独 PASS（floattest/mbench/smp/coremark 段、cover/state/
                   ready/small/args 各链段），见下方"QEMU 现状"
T1:                NOT RUN（`go run ./cmd/tos build all` 21 目标未跑）
T2:                PARTIAL：QEMU rv32 smoke 分段 PASS（见上），整条命令表未在
                   一个会话里跑完
T3:                PASS（RV32 真板 CoreMark 2000 迭代，crcfinal 0x4983 与 clang
                   逐位相同；ARM(M33) 侧产物与本轮已测 `acm.tos` **逐字节相同**，
                   SHA256 25C0C12E…8F86，沿用该枚镜像上 10845 ticks / CRC 全对的结论）
T4:                NOT RUN（soak 未跑）
logs:              build/opt/{r_core*.s,s_core*.s,pr2.tos,pr3.tos,am_new_*.s,am_old_*.s}；
                   本机工具与产物，不入库
```

## CoreMark 真板（2000 迭代，同一次 boot 内交替跑两次，`Total ticks` @1 kHz）

| 版本 | ticks | 相对 clang |
|---|---|---|
| clang -O2（`/bin/coremark`） | 4519 | 1.000× |
| `641d548`（`/bin/final`） | 9842 / 9842 | 2.177× |
| `4d94ac6`（`/bin/pr2`） | **9345 / 9345** | **2.068×** |

两次交替结果完全一致（9842/9842、9345/9345），本轮 −5.05%。四组 CRC
（`0xe714 / 0x1fd7 / 0x8e3a / 0x4983`）与 clang 逐位相同。CoreMark 自己的
`Errors detected` 是"总时间不足 10 s"那条检查，不是 CRC 不一致。

## 静态指令数（`-target rv32 -O2 -S`，7 个 `user/coremark` TU）

| TU | `64434a7` | `641d548` | 本轮 `4d94ac6` |
|---|---|---|---|
| core_list_join | 1505 | 1470 | **1465** |
| core_main | 2575 | 2506 | 2506 |
| core_matrix | 1315 | 1333 | **1292** |
| core_portme | 519 | 518 | 518 |
| core_state | 1092 | 1081 | 1081 |
| core_util | 816 | 769 | **766** |
| ee_printf | 1917 | 1889 | **1877** |
| 合计 | 9739 | 9566 | **9505** |

`core_matrix` 上一轮 +18 不是退化：`matrix_mul_vect` / `matrix_mul_matrix` 这时才
开始展开（静态变大，动态每元素变少），本轮连同池值驻留一起降回来。

## matrix_mul_vect 展开内层：10 条/元素 → 5 条/元素

本轮之前（每个元素都把元素值和累加器各写回帧池一次，再各读回一次）：

```asm
	lh a5, 0(t0)
	sw a5, 8(sp)          # 元素值写回池
	lh a0, 0(t1)
	lw a4, 8(sp)          # 立刻读回
	mul a1, a4, a0
	lw a4, 0(sp)          # 累加器读回
	add a4, a4, a1
	sw a4, 0(s6)
	mv a5, a4
	sw a5, 0(sp)          # 累加器写回池
```

本轮之后（元素值和累加器都留在 a6/a7 里，clang 约 5 条）：

```asm
	lw a7, 0(s6)
	lh a6, 0(t0)
	lh a0, 0(t1)
	mul a1, a6, a0
	add a7, a7, a1
	sw a7, 0(s6)
	lh a6, 2(t0)          # 下一份展开，与上面同形
	...
```

## QEMU 现状（本轮实测，下一步别再重复排查）

`scripts/toscc-behavior.py --arch rv32` 的 rir 阶段是**一条** 60+ 命令的
`tostest smoke` 会话。本机上这条会话在 900 s 内置超时打不完；把内部 timeout 放宽到
2400 s 后 28 分钟仍在跑，期间 `qemu-system-riscv32` 只累计 296 s CPU、`go` 只有
0.4 s —— 说明卡在"等提示符"，不是算力不够。分段重跑每一段都是 PASS：

```powershell
go run ./cmd/tostest smoke -target rv32 -commandwait-ms 25000 `
  -commands "floattest,tu_floattest,mbench,tu_mbench"          # PASS
go run ./cmd/tostest smoke -target rv32 -commandwait-ms 25000 `
  -commands "smp,tu_smp,smp -w 0 50,tu_smp -w 0 50,coremark 1,tu_coremark 1"  # PASS
```

同一条命令表拆成两段跑会丢 `boot` 之间的 `/tests`（RAM fs），所以分段的
`tu_rvm /tests/beh_small_tu.rir` 会报 `rvm: bad or missing image`——那是分段跑法
的产物，不是编译器问题。整表跑完需要先修掉这个"某些命令不发提示符"的 shell 问题。

## 复跑命令

```powershell
cd D:\projects\TinyOS\goc32; go build -o ..\build\toscc.exe .
cd ..
build\toscc.exe -target rv32 -no-rvc -tos . -o build\opt\pr2.tos user\coremark
tools\tosput\tosput.exe COM26 build\opt\pr2.tos /bin/pr2
C:\Program Files\Python314\python.exe build\opt\ser_probe.py COM26 115200 "pr2 2000" 90
# 期望 Total ticks 9345、crcfinal 0x4983、四组 CRC 与 /bin/coremark 相同
```

旁路开关（诊断用，语义已与卡上一致）：`TOSCC_NO_EXT`、`TOSCC_NO_PTRIDX`、
`TOSCC_NO_POOLREG`、`TOSCC_NO_FWDSL`；`TOSCC_EXT_MODE=nop|pad`、
`TOSCC_EXT_LOG=1` 只用于 ext pass 取证。
