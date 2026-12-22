# toscc RV32 第二十九轮：地址折叠穿过基址改写（`5137775`）

## 变更

`goc32/internal/native32/peephole.go` · `rv32FoldAllocaAddrs`：

原来只要窗口内任何一处写了基址寄存器，整段 `addi p, base, off` 与随后的
访存折叠全部作废。而结构体字段访问恰好是这个形状：

```
	addi a0, a4, 2
	lh   a5, 0(a0)      ->  lh a5, 2(a4)
	lw   a4, 80(sp)     <- 改写基址，整段作废
```

写入基址之前的折叠本身仍然有效，只是折叠后不能再使用 `p`。改为：记住
clobber 位置并在其之后继续扫描到直线窗口结束，只有当 `p` 在“被改写之前”
又被读到时才放弃整个运行；否则提交已收集的折叠并删掉 `addi`（`p` 允许
继续存活，因为它此后必然先被写才被读）。

## 真板结果（ATK-DNRP2350AM RV32-SMP，USB CDC COM26，tick 1 kHz）

```
.\build\toscc.exe -target rv32 -no-rvc -tos . -o build\opt\fold2.tos user\coremark
tosput COM26 build\opt\fold2.tos /bin/p2
p2 2000 -> RESULT p2 ticks=7871 crc=e9f5,e714,1fd7,8e3a,4983 ok=True
```

- CoreMark 2000 迭代 **7904 → 7871 ticks（−33，−0.42%）**，五项 CRC 不变。
- 镜像 14063 → **14032 字节**；`csc` 49411、`sh` 16435 不变。
- `core_list_find` 的元素环 6 → 5 条（与 clang 同形）。

## 同板分项（本轮新建的干净基准 `%TEMP%\cmQ`）

同一份 C、两个编译器、每段只在两端各一次 `clock_ms`（开销可忽略），
2000 次迭代：

| 段 | clang | toscc | 比 |
|---|---|---|---|
| list（2000×2 `core_bench_list`） | 4669 ms | 7871 ms | 1.69× |
| `core_bench_state` | 347 ms | 739 ms | 2.13× |
| 其中 `core_init_state` | 87 ms | 124 ms | 1.43× |
| `core_bench_matrix` | 395 ms | 531 ms | 1.34× |
| `core_list_init` | 87 ms | 199 ms | 2.29× |

计数器（临时副本）给出 list 段内 **state 8000 次、matrix 8000 次**
（= 每次 `core_bench_list` 各 2 次）。按此折算，3202 ms 的总差距里
**state 1568 ms、matrix 544 ms、list 自身 1089 ms（1.23×）**。

## 附带结论：RVC fault 的根因（docs/OPEN-ITEMS.md §65b）

`instruction access fault at 0x20021ffe / 0x20023ffe` 是**32 位指令跨 4 KiB
PMP 页取指**，不是 RVC 编码坏了：

1. 所有 fault PC 都 ≡ 0xffe (mod 0x1000)，4 字节对齐的 `-no-rvc` 代码不可能。
2. 扫当前 RVC 镜像（`%TEMP%\pgchk.py`）恰好一条 32 位指令在 vaddr `0x1ffe`
   （`637b8608`），装载到 `0x20020000` 即 `0x20021ffe`。
3. `-target rp2350rv`（打开 `PadPages`）重链后 0 条跨页，同一个 RVC 镜像
   上板跑通：`p3 2000 → ticks=8110 crc 全对`。

即 RVC 可用（体积 −30%）但**慢 3.0%**（8110 vs 7871），故 RV32 继续默认
`-no-rvc`。另：`tos deploy` 不带 `-config` 时拿不到板级 `[user] rvc = auto`，
clang 参考镜像也会随机踩同一坑（本轮一次 `qC` 死在 `0x20021ffe`）。

## 单元测试 / T0

```
cd goc32/internal/native32 && go test -count=1 .   # ok
go build ./... && go vet ./... && go test -count=1 ./...   # 仅既有 TestPinnedToolchainSources
```

既有 `rv32FoldAllocaAddrs` 覆盖在 `peephole_test.go`；本次是放宽门禁，行为
只在原本整段放弃的形状上新增，未新增失败用例。

## 层级结论

| 层级 | 结论 |
|---|---|
| T0 build + vet + test | PASS（唯一失败为既有 `TestPinnedToolchainSources`） |
| 真板 T3（ATK-DNRP2350AM RV32-SMP） | PASS：CoreMark 7904 → 7871，CRC 全对 |
| T1（21 目标全构建） | NOT RUN |
| T2（QEMU smoke） | NOT RUN（本任务不以 QEMU 为判据） |
| T4 soak | NOT RUN |
| RP2040 行 | NOT RUN |
| ARM 真板行 | NOT RUN |
