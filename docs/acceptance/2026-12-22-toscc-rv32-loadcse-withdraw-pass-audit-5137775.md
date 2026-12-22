# toscc RV32 第三十轮：汇编级 load-CSE 撤回 + 各 pass 实测贡献审计

- 日期：2026-12-22
- 变更对象：`goc32/internal/native32`（本轮**无代码合入**，两次试验均已撤回）
- 代码基线 commit：`5137775`（第三轮地址折叠修补，已推）
- 目标：ATK-DNRP2350AM，RP2350A，Hazard3 RV32 ×2 @150 MHz，USB CDC `COM26`（`2e8a:000a`），tick 1 kHz
- 镜像：`-target rv32 -no-rvc`，LZ4TOS 信封，14032 B（与 `5137775` 一致）

## 结论

1. **汇编层面的"相邻同址 load 合并"整类不成立**，本轮实现后在上板时立刻暴露为
   `clock_ms` 读不到计时器；已撤回，理由与正确落点（IR + volatile）记入
   `docs/OPEN-ITEMS.md` §67。
2. **没有任何一个现有 pass 在当前形态下是负收益**：逐个 `TOSCC_NO_<PASS>=1`
   上板，全部不快于基线 7871 ticks；各 pass 的实测贡献见 `OPEN-ITEMS` §68，
   `POOLREG` 最高（+227）。
3. RVC 比 `-no-rvc` 慢 3% 的机制已定位：`peephole.go` 给分支目标标签插
   `.balign 4`，标签若同时是条件分支的落空路径（`beqz → .balign → 标签`），
   补齐字节会被**执行**；`-no-rvc` 下所有指令 4 字节对齐，补齐宽度恒为 0，
   所以只有 RVC 付这笔钱。

## 本轮试验与证据

### A. 汇编级重复 load 折叠（撤回）

规则：同一基本块内、无 store/call 夹在中间、地址 token 完全相同的两条
`lw/lh/lhu/lb/lbu`，第二条删除并把将死寄存器的后续读改名到存活寄存器；
遇标签、store、call、未知指令清表（5 个单测：基本折叠、store 阻断、
源寄存器被改写阻断、RMW 保留自有目的寄存器、不同地址不折叠，全 PASS）。

对 `core_state_transition` 的动机形状：

```
	lbu a4, 0(a3)          # for (; *str && ...) 的循环条件
	beqz a4, .L4
	lbu s0, 0(a3)          # NEXT_SYMBOL = *str
	xori a4, s0, 44
```

实际结果：

- 整份 coremark 只命中 4 处（`core_list_join.s` −1、`core_portme.s` −1、
  `softfloat32.s` −2 行），`core_state.s` **一处未中**——目标形状里源寄存器
  `a4` 随后被 `xori a4, s0, 44` 写掉，`s0` 又被各 case 体继续当字节读，
  在"无活跃性信息"的前提下必须放弃合并。
- 镜像 14032 → 14037 B（`.balign 4` 把省下的 4 条指令又补回来 5 字节）。
- 上板：`cse1 2000` → CRC 全对，但 `Total time (secs): 0` +
  `ERROR! Must execute for at least 10 secs` + `Errors detected`，即
  `clock_ms` 失效。撤回。

### B. 各 pass 实测贡献（保留为测量结论）

```
RESULT p2            ticks=7871 crc=e9f5,e714,1fd7,8e3a,4983 ok=True   (基线)
RESULT wpoolreg      ticks=8098   (+227)   NO_POOLREG
RESULT wboolthread   ticks=7971   (+100)   NO_BOOLTHREAD
RESULT wlicmload     ticks=7927   (+56)    NO_LICMLOAD
RESULT wloopacc      ticks=7909   (+38)    NO_LOOPACC
RESULT wmulticopy    ticks=7873   (+2)     NO_MULTICOPY
```

两次"再铺一遍"的尝试同样 0 变化，均已撤回：
`spill-slot` 之后追加 `rv32PromotePoolValues`（`TOSCC_NO_POOLREG2` 开关），
以及把 spare 候选扩到 `a0/a1/t0/t1/t2`——两者都是 14032 B / 7871 ticks。

### C. RVC 落后 3% 的机制

RVC 镜像 `rv4.tos`（`-target rp2350rv`，17268 → 12131 B）里
`core_state_transition` 的热路径：

```
	lbu a4, 0(a3)
	beqz a4, .L_core_state_transition_L4
	.balign 4
.L_core_state_transition_L5:
```

`-no-rvc` 全部指令 4 字节，`.balign 4` 宽度恒为 0；RVC 下 2 字节指令让补齐
落在落空路径上，每字符多执行若干 `c.nop`。这与上一轮测到的
8110（RVC）vs 7871（`-no-rvc`）一致，故 RV32 继续默认 `-no-rvc`。

## T0（本机，Windows，go 工具链）

```
go build ./...            PASS
go vet ./...               PASS
go test -count=1 ./...     FAIL tinyos/internal/build: TestPinnedToolchainSources（既有，OPEN-ITEMS §15）
                          其余包 ok（cmd/tostest, internal/menu 等）
cd goc32/internal/native32 && go test -count=1 .   PASS
```

## 未运行（NOT RUN）

- T2 QEMU（按用户要求不作判据）
- T1 全目标矩阵、T4 soak、RP2040（`scripts/rp2040/accept.py`）、ARM 真板
- `toscc-behavior` rv32 全表、`toscc-diff`

## 下一轮方向（按投入产出排序）

1. `core_state_transition`（占 1.69× 总差距的 49%）：需要在 IR 层做
   load-CSE（§67）与状态机 unswitching/threading 之一，才能消掉
   重复 `lbu`、每字符 6~7 层状态比较链。
2. `POOLREG` 铺开（§68 里最高单项 227 ticks）：把 pool 值提升从"整函数不
   提及该寄存器"放宽到"跨区间不活跃"。
3. `core_bench_matrix` 1.34%（544 ms）：`matrix_mul_matrix` 内层每 4 个元素
   还有一次"累加器写回内存再读"的往返（`sw t4, 0(s5)` / `lw t4, 0(s5)`），
   属 loop store sinking 范畴。
