# toscc RV32 第二十八轮：循环不变 load 提升（`d083cb8`）

## 变更

`goc32/internal/native32/rv32_licm_load.go` 新增 `rv32HoistInvariantLoads`：
把循环内"地址不变、只喂一条条件分支"的 load 提到 header 之前，用空闲
`t` 寄存器承载，分支改读该寄存器。`rv32HoistLoopInvariants` 只认纯 ALU
（`rv32PureLICMOp`），所以 `core_list_find` 内环里的 `lh a0, 0(a2)`
（`info->idx`）一直留在环内，每节点 6 条 vs clang 的 5 条。

门禁（全部满足才提升，`TOSCC_NO_LICMLOAD` 可关）：

- 循环体内无 store（`sw/sh/sb`）、无 `call/tail/jal/jalr/ecall/ebreak`；
- 该 load 在环内恰好出现一次；
- base 寄存器在环内无任何写入，偏移为纯数字；
- 紧邻的下一条是读该目的寄存器的条件分支，且环内其余位置不读它；
- 环之后该寄存器先被写、后被读（否则删定义会改变观测值）；
- 整个 `[hPos, backIdx]` 有一个空闲 `t` 寄存器（复用 `rv32PickTRegs`）。

流水线位置：`rv32HoistLoopConstants → rv32HoistLoopInvariants →
rv32HoistInvariantLoads`（`peephole.go`）。

## 真板结果（ATK-DNRP2350AM，RV32 Hazard3 ×2 @150 MHz，USB CDC COM26，tick 1 kHz）

```
toscc  -target rv32 -no-rvc -tos . -o build\opt\licm.tos user\coremark   # 14063 B（7939 轮为 14067）
tosput COM26 build\opt\licm.tos /bin/p1        # verified: 14091 bytes, crc32 160cdbd9
p1 2000   -> RESULT p1 ticks=7904 crc=e9f5,e714,1fd7,8e3a,4983 ok=True
```

- CoreMark 2000 迭代 **7939 → 7904 ticks（−35，−0.44%）**，五项 CRC 与
  上一轮、与 clang 构建完全一致。
- 同一次上电的 clang `-O2` 参考（unity 单 TU，`deploy -opt -O2`）：
  `cmk3 2000 → ticks=4495`，故本轮后为 **1.758×**（上一轮 1.766×）。
- `core_list_find` 内环 6 → 5 条指令（`lh t0, 0(a2)` 提到 header 之前，
  `beq a5, t0`）。

## 样例

| 样例 | 上一轮 | 本轮 |
|---|---|---|
| csc（rv32） | 49411 | 49411 |
| sh（rv32） | 16435 | 16435 |
| coremark（rv32） | 14067 | 14063 |

板上回归：`sh4 /t1.sh`（脚本 `echo hi` + `ls /bin | head`）正常输出，
管道生效；`csc4` 无参打印 `usage: csc [-b ir|mc] input output`。

## 单元测试

```
cd goc32/internal/native32 && go test -count=1 .
ok  native32
```

新增 4 例（`rv32_licm_load_test.go`）：正常提升（含"提升后位于 header
之前"的断言）、有 store 不提升、base 在环内被改不提升、环后读该寄存器
不提升。

T0：root `go build ./... && go vet ./... && go test -count=1 ./...`，
仅既有 `--- FAIL: TestPinnedToolchainSources`（OPEN-ITEMS §15，
`user/rvm/rvm.c` 与 `tinyos-script/src/rvm.c` 不一致，与本次无关）。

## 本轮附带查明（写入 docs/OPEN-ITEMS.md §65/§66）

Clang 参考二进制在本轮开始时已不在板上（`cmkr` → `unknown applet`），
用 `%TEMP%\cmR`（给 `coremark.h` 补 include guard 后 unity）重建。随后
把计时段按函数拆开（同板、同一次上电、N=2000；`core_bench_state` /
`core_bench_matrix` / find+reverse / 两次 mergesort 分别计时）：

| 分项 | clang | toscc | 比 |
|---|---|---|---|
| `core_bench_state` | 337 ms | 740 ms | 2.20× |
| `core_bench_matrix` | 397 ms | 531 ms | 1.34× |
| find + reverse | 235 ms | 730 ms | 3.11× |
| mergesort(cmp_complex，热) | 125 ms | 177 ms | 1.42× |
| mergesort(cmp_idx) | 67 ms | 129 ms | 1.93× |

反推 7939 与 4495 的差距：约 65% 在 `calc_func` 冷路径（state/matrix），
约 29% 在 find+reverse 环，mergesort 合计 6%。最小 pointer-walk 复现
（同一份 C、两边都带步数计数器，步数完全相同 10,962,000）给出每节点
**9.0 周期 vs 3.4 周期**。即剩下的 1.7× 不是"少一两条指令"能拿回的。

另记录两处坏点：给 rv32 打开 RVC 可编译但上板立刻
`instruction access fault at 0x20023ffe`；隐式声明函数取址得 0（
`illegal instruction at 0x00000000`）。

## 层级结论

| 层级 | 结论 |
|---|---|
| T0 build + vet + test | PASS（唯一失败为既有 `TestPinnedToolchainSources`） |
| 真板 T3（ATK-DNRP2350AM RV32-SMP） | PASS：CoreMark 7939 → 7904，CRC 全对；csc/sh 板上运行 OK |
| T1（21 目标全构建） | NOT RUN |
| T2（QEMU smoke） | NOT RUN（本任务按用户要求不以 QEMU 为判据） |
| T4 soak | NOT RUN |
| RP2040 行 | NOT RUN |
| ARM 真板行 | NOT RUN（未刷 ARM 镜像） |
