# toscc RV32 第二十三轮：只喂给分支的拷贝、掩码链、帧内存存取重算

- 日期：2026-12-22
- 变更提交：`34d7eec`（`toscc rv32: fold branch-only copies and and-mask chains, rematerialise frame saves`）
- 环境：Windows 本机 + ATK-DNRP2350AM（RV32 Hazard3 ×2 @150 MHz，tick 1 kHz），唯一串口 USB CDC `2e8a:000a` COM26
- 结论：T0 PASS（含新增单测）；真板 T3 PASS，CoreMark 2000 迭代 **9034 → 8747 ticks**（−3.18%），CRC 全对

## 动机

上一轮把 `core_bench_list` / `core_bench_state` 的内层环压到 8 条/元素后，真板只 −0.12%，说明环内已不是纯指令计数问题。逐条读 `crcu8`（P0 与 P1 共用的热点，每元素调用 2 次、每次 8 位迭代）发现三种纯粹由分配器留下的浪费：

```asm
.Lcrcu8_L2:
        andi a4, s1, 1
        sw a4, 0(sp)        # 值没被任何东西改写，却先存回帧
        andi a4, s0, 255    # 宽掩码
        andi a0, a4, 1      # 紧接着的窄掩码
        lw a4, 0(sp)        # 再读回来
        srai a2, s1, 1
        xor a4, a4, a0
        andi s4, a4, 255
        andi s1, a2, 255
        mv a4, s4           # 只为下面这条分支做的拷贝
        bne a4, t1, .Lcrcu8_L7
```

瓶颈不在算术，在访存：那条 `sw`/`lw` 对在每次位迭代里产生一次存取和一次 store-forwarding 依赖，而且这条链正是下一轮的判据。三个 pass 都做在后期（late copy 折叠、掩码折叠、死常量之后），因为只有到那时分配器的真实形态才固定下来。

## 改动（`goc32/internal/native32/rv32_fold2.go`，新）

1. `rv32FoldAndiChains`（`TOSCC_NO_ANDICHAIN`）：`andi t,x,M1` 紧跟 `andi d,t,M2` → `andi d,x,M1&M2`。要求 `t` 是 `rv32VolatileReg`、`t` 在第二条之后不再被读（`rv32ReadBeforeWrite`），交集落在 `andi` 的 12 位立即数范围内。
2. `rv32FoldBranchCopies`（`TOSCC_NO_BRNCOPY`）：`mv d,s` 紧跟一条只读 `d` 一次的寄存器条件分支，且 `d` 在落空路径上不被读到 → 分支改读 `s`，拷贝删除。`d` 必须是块边界即死的临时寄存器（`rv32VolatileReg`），因为分支目标块可能仍然读它。
3. `rv32RematSpillLoads`（`TOSCC_NO_REMAT`）：`sw d,off(sp)` … `lw d,off(sp)` 之间没有 `call`、没有同槽位的其它访问、没有 `addi x,sp,off` 这类地址外泄。若 `d` 在这段里没被改写，两条都删（值本来就在）；若被改写，用 `d` 的定义式重算（只接受 `li/andi/addi/ori/xori/slli/srli/srai` 这类一遍就能重算的），把重载换成一次 ALU。

`peepholeRV32FuncOpt` 在 `rv32DropDeadLoadImms` 之后依次接这三个 pass，再进 `rv32ShrinkFrameSpace`。

## 效果（真板 ATK-DNRP2350AM RV32-SMP，CoreMark 2000 迭代，同一次上电内交错）

| 版本 | 内容 | ticks | CRC |
|---|---|---|---|
| `pf` | 上一轮（`6c71d33`） | 9034 / 9033 | 全对 |
| `pn` | 本轮（`34d7eec`） | 8747 / 8747 | 全对 |

- 相对 clang -O2（`cmkr`，同板 4476 ticks）：**2.019× → 1.954×**，首次进 2 以内。
- 同一 boot 内两次重复完全一致（9034/9033、8747/8747），改动量 3.2% 已超出 ±2.5% 的漂移带。

`crcu8` 内层从 81 行降到 77 行，热路径上的 `sw`/`lw` 对消失：

```asm
.Lcrcu8_L2:
        andi a4, s1, 1
        andi a0, s0, 1
        srai a2, s1, 1
        xor a4, a4, a0
        andi s4, a4, 255
        andi s1, a2, 255
        bne s4, t1, .Lcrcu8_L7
```

目标文件（LZ4TOS 载荷）大小：

| 目标 | 改前 | 改后 |
|---|---|---|
| coremark rv32 | 14313 | 14280 |
| coremark arm | 13390 | 13255 |
| csc rv32 | 49813 | 49747 |
| csc arm | 52890 | 52890 |
| sh rv32 | 16490 | 16479 |

## 单测

`goc32/internal/native32/rv32_fold2_test.go`，10 例，全 PASS：掩码链折叠、掩码链在中间值仍被读时保留、超范围掩码保留、分支拷贝折叠、落空路径仍读时保留、saved 寄存器保留、无用存/取对删除、被改写时重算、跨 `call` 保留、地址外泄保留。

## 复现命令

```powershell
cd D:\projects\TinyOS\goc32; go build -o ..\build\toscc.exe .
cd D:\projects\TinyOS; build\toscc.exe -target rv32 -no-rvc -tos . -o build\opt\r23c.tos user\coremark
cd D:\projects\TinyOS\goc32\internal\native32; go test -count=1 .
tools\tosput\tosput.exe COM26 build\opt\r23c.tos /bin/pn
python %TEMP%\runline.py "pn 2000" 200     # RESULT pn ticks=8747 crc=e9f5,e714,1fd7,8e3a,4983 ok=True
```

`TOSCC_NO_ANDICHAIN` / `TOSCC_NO_BRNCOPY` / `TOSCC_NO_REMAT` 三个开关全开即等价于 `6c71d33` 的产物（coremark rv32 回到 14313 B，真板 9034 ticks）。

## 同时记录的负面结果

见 `docs/OPEN-ITEMS.md` §64：放宽 `callee.Private` 允许把外部链接的叶函数（`core_list_find`/`core_list_reverse`）内联进 `core_bench_list` 元素环，CRC 全对但同 boot 内 **慢 1.33%**（9331 → 9455）。静态证据：`core_bench_list` 296 行 / 56 条栈访问 / 7 次 call，对照 219 行 / 35 条 / 9 次 call，省下的两次调用被多出的 21 条 `sp` 访问吃掉。代码已回退，未提交。

## T0 / 回归

- root `go build ./...` rc=0、`go vet ./...` rc=0、`go test -count=1 ./...` 仅 `--- FAIL: TestPinnedToolchainSources`（既有漂移，OPEN-ITEMS §15），`cmd/tostest`、`internal/menu` ok。
- `goc32` build rc=0；`goc32/internal/native32` 全量 PASS（含新增 10 例）。
- 样例编译：`user/csc` rv32 49747 / arm 52890，`user/sh` rv32 16479，`user/coremark` arm 13255，均 PASS。

## NOT RUN

T2 QEMU（用户明确不作判据）、T1 全 21 目标、T4 soak、RP2040 行、`toscc-behavior` rv32 全表、`tests/toscc_diff`（目录为空）、ARM 真板回归（本轮三个 pass 位于 `peepholeRV32` 流水线，ARM 产物仅因共享前端少了 135 B）。
