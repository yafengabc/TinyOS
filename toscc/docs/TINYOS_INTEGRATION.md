# toscc 的 TinyOS 集成与实验记录

本目录是原 `rv32c` 编译器向 TinyOS 移植的实验分支（`exp/toscc`，工作区
`TinyOS-toscc`）。目标是先把 `toscc` 做成可用的 TinyOS 用户程序编译器，
逐步缩小体积/功能差距，再讨论是否替换 `goc32`；`goc32/` 保留为回退路径。

## M0：可构建、可检查

- TinyOS preprocessing uses goc32's built-in C preprocessor (`goc32/toolchain`); assembly and linking run in-process through goc32's RV32 assembler/linker (`goc32/internal/as`, `goc32/internal/ld`), with no external clang/lld invocation (standalone `-pp` uses the same built-in preprocessor).
- `__attribute__((section/aligned/noreturn/used...))` 的常用组合已能解析；
  `.note.tos` 的 stack/heap/window note 走正常数据段输出。
- `cmd/tosccprobe` 可对目标做构建探针并输出 JSON：

```powershell
go run ./cmd/tosccprobe -tos .. -target rv32 -out docs/m0/probe-rv32.json
go run ./cmd/tosccprobe -tos .. -target arm  -out docs/m0/probe-arm.json
```

## TinyOS 用户程序体积与同 march clang 对比

`toscc -tos <TinyOS 根> -target rp2350rv-generic` 直接生成 `.tos`（LZ4TOS）。
同表列出同 target、同 march `rv32imac_zba_zbb_zbs_zcb_zcmp` 的 clang 对照
（`go run ./cmd/tos deploy ... -target rp2350rv-generic`；双方 ELF 的
`Tag_RISCV_arch` 一致）。raw 为链接后 ELF，payload 为 LZ4TOS 压缩块（不含
28 B 头），span 为 task window 跨度（`PT_LOAD` 起止按 4 KiB 向上取整）。
**内存主指标是 raw 与 span；LZ4TOS payload 只是传输体积，压缩是顺带的，不作为
是否保留体积优化的门槛**（测试预算也按 raw/span 判定，payload 仅用于诊断；
若追求镜像文件大小应换 zlib 等压缩率更高的格式，但会引入解压器与缓冲开销）。

默认 size 模式（toscc 默认；clang 用 `-Oz`）：

| 程序 | toscc raw / payload / span | 页修复 | clang -Oz raw / payload / span | toscc / clang payload |
|---|---:|---:|---:|---:|
| `hello` | 896 / 639 / 4,096 | 0 | 960 / 603 / 4,096 | 1.060× |
| `hello_printf` | 1,424 / 1,063 / 4,096 | 0 | 1,344 / 991 / 4,096 | 1.073× |
| `ls` | 2,848 / 2,261 / 4,096 | 0 | 2,736 / 2,150 / 4,096 | 1.052× |
| `stk`（TOS_STACK=16 KiB） | 832 / 457 / 4,096 | 0 | 704 / 407 / 4,096 | 1.123× |
| `floattest` | 4,044 / 3,476 / 4,096 | 0 | 3,872 / 3,369 / 4,096 | 1.032× |
| `rvm` | 9,632 / 8,103 / 28,672 | 1 | 9,040 / 7,776 / 28,672 | 1.042× |
| `csc` | 34,800 / 28,560 / 98,304 | 4 | 34,864 / 27,992 / 98,304 | 1.020× |
| `rcc` | 29,312 / 24,173 / 126,976 | 1 | 29,008 / 23,299 / 126,976 | 1.038× |

要点：

- `rvm` / `csc` / `rcc` 的 clang 列是同一 march 的**完整 RVC** 重链结果，仅作
  纯体积对照。TinyOS 构建器（`[user] rvc = auto`）实际会因 4 KiB 跨页指令把
  这三个程序重建成无 C/Zc（`rv32ima_zba_zbb_zbs`），实际可部署产物的 payload
  为 9,669 / 33,715 / 28,039 B，span 为 32,768 / 110,592 / 135,168 B；该产物
  的最终 march 已与 toscc 不同。toscc 用页修复保留 RVC（`rvm`/`csc`/`rcc`
  分别 1/2/3 处）。
- 对同 march 完整 RVC 的 clang，size 模式 toscc 的 payload 在小程序上高
  3.2%~12.3%，大工具上高 4.2%（`rvm`）/ 2.0%（`csc`）/ 3.8%（`rcc`）。
- `floattest` 经过单调用点内联 `printfloat -> printfloat_n` 和 size-aware 布局后
  窗口从 8 KiB 降到 4 KiB；`rvm` / `rcc` 窗口与 clang 相同，`csc` 高一档。
- 之前 `csc` 在真板运行失败暴露出的数据布局问题已修复：负 `tp` 偏移的全局
  原先放在独立 `.rvneg` section，`--gc-sections` 会丢弃它，而且多个 TU 的
  `.rvdata` 会改变以 `.Lrv_globals` 为基准的相对位置。现在每个 TU 的负窗口
  全局、`.Lrv_globals`、正窗口全局都放在同一个 `.rvdata` 输入 section 中，
  `TestFullCNegativeTPWindowStaysInRVVData` 守护这一布局。
- `csc` 的 raw 已略低于同 march 完整 RVC clang（34,800 vs 34,864），payload
  仍大（28,560 vs 27,992，+2.0%），size 共享基址后窗口同为 98,304 B。

## `-O2`：加速优先模式

默认仍是 size 优先（类似 Os/Oz：函数序言/尾声与重复直线序列 outlining、
叶函数压缩基址优化、优先最短布局）。需要速度时显式加 `-O2`，在少量体积
换速度的范围内启用以下取舍：

1. 多调用点小函数的内联上限从 10 条指令提高到 14 条，并允许内联极小的
   调用包装器（例如只做一次调用的 accessor/helper，减少调用/返回开销）。
2. 关闭跨函数 prologue/epilogue/重复直线/尾序列 outlining，避免为省字节
   给热路径增加 `jal`/跳板调用。
3. 关闭叶函数的压缩基址/地址暂存 trampoline（减少额外保存/恢复与搬运）。
4. 基本块布局评分在纯字节成本之外惩罚无条件 `j`，即使多几个字节也优先
   选择 fallthrough 更少的布局。
5. Built-in preprocessor/assembler/linker replacing external clang/lld: completed (`goc32/toolchain`, `goc32/internal/as`, `goc32/internal/ld`); `-clang`/`-lld` are accepted but ignored.
   `static` 函数直接从调用者继承本 TU 的 `tp`/`gp`，不再每次调用都保存/恢复
   旧基址并执行 `auipc` 重载。导出函数、`main` 和地址被取用（`OpAddrFunc`、
   全局 pointer relocation、内联/文件级原始 asm）的入口仍自行安装并在需要时
   保存/恢复基址；入口只在自身或可达内部 helper 需要基址时才安装。
6. 寄存器分配按自然循环嵌套加权 spill cost（块权重 1/8/64/512，use 再
   ×4），让热循环值优先留在寄存器、冷路径值承担 spill；通常还能减少
   溢出槽与帧大小。
7. 无调用热循环（循环体内无 `OpCall`/间接调用/原始 asm）中的大常量在入口
   或循环前统一物化：`li` 需要 ≥4 字节的循环边界/算术常量（含乘法、LCG
   常数、比较边界）不再每轮执行 `li/lui+addi`。带调用的循环不提升，避免
   为跨调用保存而额外占用 callee-saved 寄存器/增大帧。
8. 有符号除以/模正 2 的幂常量在 `-O2` 下强度削减为偏置+移位序列
   （`x/2^k = (x + ((x>>31)>>> (32-k))) >> k`，`x%2^k = x - q<<k`），
   不再使用多周期硬件 `div/rem`；覆盖 k=1..30 与负数/INT_MIN 截断语义。
   无符号形式此前已分别折成 `srl`/`and`。
9. 结果被物化的立即数比较（`x == c`、`x < c` 等）直接使用
   `slti/sltiu` 或 scratch `addi+seqz/snez`，不再先 `li` 到临时寄存器；
   两种模式都生效，属于少指令、缩体积的改动（如 `ls` payload −4 B、
   `csc`/`rcc` 各 −1~2 B），边界语义由 `TestRV32ImmediateCompareValues`
   覆盖（含 2047/−2048/−1/0xffffffff 等）。

体积与速度取舍（同一源码、同 `rp2350rv-generic`、同 march；clang 用 `-O2`）：

| 程序 | toscc size raw / payload / span | toscc `-O2` raw / payload / span | clang `-O2` raw / payload / span | `-O2` toscc / clang payload |
|---|---:|---:|---:|---:|
| `hello` | 896 / 639 / 4,096 | 896 / 629 / 4,096 | 960 / 624 / 4,096 | 1.008× |
| `hello_printf` | 1,424 / 1,063 / 4,096 | 1,424 / 1,110 / 4,096 | 1,472 / 1,072 / 4,096 | 1.035× |
| `ls` | 2,848 / 2,261 / 4,096 | 2,848 / 2,315 / 4,096 | 2,880 / 2,313 / 4,096 | 1.001× |
| `stk` | 832 / 457 / 4,096 | 832 / 463 / 4,096 | 832 / 441 / 4,096 | 1.050× |
| `floattest` | 4,044 / 3,476 / 4,096 | 4,044 / 3,462 / 4,096 | 4,032 / 3,495 / 4,096 | 0.991× |
| `rvm` | 9,632 / 8,103 / 28,672 | 10,144 / 8,469 / 28,672 | 10,704 / 8,897 / 28,672 | 0.952× |
| `csc` | 34,800 / 28,560 / 98,304 | 39,648 / 31,132 / 106,496 | 61,360 / 46,330 / 126,976 | 0.672× |
| `rcc` | 29,312 / 24,173 / 126,976 | 34,944 / 26,696 / 131,072 | 64,464 / 40,292 / 159,744 | 0.663× |

小程序的 span 不变（`floattest` 仍为 4,096 B）；`-O2` 相对 size 的 payload
变化为 `hello` −10 B、`hello_printf` +47 B、`ls` +54 B、`stk` +6 B、`rvm`
+366 B、`floattest` −14 B；大工具 `csc`/`rcc` payload 分别约 +2.5/+2.5 KiB、
窗口分别 +8/+4 KiB。clang `-O2` 列同样取同 march 的完整 RVC 重链结果（实际
构建器对 `rvm`/`csc`/`rcc` 回退无 RVC，payload 为 10,602/51,984/45,409 B，
更大）；相对该完整 RVC clang，toscc `-O2` 在小程序上为 -0.9%~+5.0%，在
`rvm`/`csc`/`rcc` 上反而小 4.8%/32.8%/33.7%，`csc`/`rcc` 窗口也分别低
20 KiB/28 KiB。测试套件用 `TestTinyOSProgramSizeBudgets` 对
`hello`/`hello_printf`/`ls`/`stk`/`floattest`/`rvm` 的 raw/payload/span 设上限
（并保证 O2 span 不高于 size），`TestTinyOSRVCPageFixupKeepsRVC*` 另行约束
`csc`/`rcc` 的 payload/span；`TestO2AndSizeSemanticsCases` 用 9 个 C 用例
在 size/O2 两种模式下核对独立期望值。共享 static 基址、循环加权 spill、热循环
常量提升和有符号 2 的幂强度削减等改动之后，O2 的 `csc` payload 从最初 32,632
降到 31,132、`rcc` 从 28,042 降到 26,696，同时去掉了内部调用热路径上的每次
基址保存/恢复/重载、循环内大常量物化和慢速硬件 div/rem。

速度验证（O2 对照分别关闭对应优化）：

- 循环常量提升（`nohot` vs 当前 O2 `hot`）：QEMU `-icount` 紧求和循环
  26 → 19 ticks（约 -27%），LCG 乘法循环（`x = x*1103515245 + 12345`）
  29 → 16 ticks（约 -45%）。真板 `uptime` 同一循环（16×200,000 次）：
  C3 207 → 144 ticks（约 -30%），C6 186 → 124 ticks（约 -33%），
  RP2350 226 → 158 ticks（约 -30%）。
- 有符号 2 的幂 div/mod 强度削减（`nodiv` vs 当前 O2，16×200,000 次
  `x = x/8 + x%16 + 12345`）：C3 1422 → **309 ticks**（约 -78%），
  C6 560 → **290 ticks**（约 -48%），RP2350 1037 → **338 ticks**（约 -67%）；
  三块板输出 `x & 255 = 29` 一致；对真实程序体积影响仅数十字节
  （`csc` payload +9 B、`rcc` 不变、`rvm` +12 B）。

### `-O2` 内联暴露并修复的掩码/比较折叠 bug

- `immediateCmpTarget` 的 `x == imm` 原地折叠 `addi x, x, -imm; b* x, zero`
  只检查了寄存器分配并删除 no-op move 之后的 `useCount`。如果一个 phi 边
  copy 被合并成同色并被 `pruneNoopMoves` 删除，原值在 IR 里看似只有比较这
  一个显式使用，实际仍通过共享寄存器沿控制流边携带到 join。
- O2 给小函数内联 `die` 到 `csc` 的 `next()` 后触发了这个问题：`'A'`（65）
  被改成 `65 - 92 = -27`，导致 `vm` 解释 `state.rir` 的 `readsum=-147`。
- 修复：在删除 no-op move 前保存 `rawUseCount`，所有破坏性单使用折叠
  （本地/全局地址融合、Cmp+BrCond 融合、immediateCmpTarget、fusedAddr、
  remat）一律用原始计数/比较原始与最终计数。新增
  `TestRV32CoalescedPhiCopyNotClobberedByCmpFold`（size 与 O2 两种模式都跑）。
- 修复后 O2 的 `csc` 在 QEMU 上重新编译 `state.c`，`rvm` 得到
  `turns=8 sum=10 readsum=405`，与默认模式一致。

## 真机验证（C3 / C6 / RP2350RV）与 target 支持

- `-target` 支持 TinyOS 目标名：`esp32c3-generic`、`esp32c6-generic`、
  `rpi-pico2-rv32`（别名 `esp32c3` / `esp32c6` / `rp2350rv`），自动读取
  `targets/*.conf` 的 `march`、`board/*/board.conf` 的 `[user] rvc = auto`
  以及 `build/build-config-<target>.txt` 的 `TOS_APP_GRAIN`。
  C3 使用 `rv32imc`，C6 使用 `rv32imac`，RP2350 Hazard3 目标使用
  `rv32imac_zba_zbb_zbs_zcb_zcmp`（见下节），无 RVC 回退使用
  `rv32ima_zba_zbb_zbs`；`rpi-pico2-rv32` 自动启用页修复。
- 真板实测（`toscc` 生成的 `.tos`，经 `tos deploy` 上传到 `/tests/`）：
  - **ESP32-C3**（COM4，RV32IMC）：`hello`、`hello_printf`、`ls`、`stk`、
    `floattest`、`csc -> rvm -> rcc -> 原生 .tos` 全链通过；`csc` 1 处页修复，
    `rcc` 2 处页修复，输出 `turns=8 sum=10 readsum=405`。
  - **ESP32-C6**（COM11，RV32IMAC）：同一组程序全部通过。
  - **RP2350 Pico 2 Hazard3 RV32**（COM10，RV32IMAC）：刷入
    `build/tinyos-rpi-pico2-rv32.uf2` 后同一组程序全部通过，页修复生效，
    原生 `out_state.tos` 输出一致。
  - **`-O2` 真板版本**：用最终共享基址 + 循环加权 spill + 热循环常量提升 +
    有符号 2 的幂 div/mod 强度削减版本重新编译并上传
    `hello`/`floattest`/`rvm`/`csc`/`rcc`，在上述三块板上全部通过；
    `csc -> rvm -> rcc -> 原生 .tos` 输出 `turns=8 sum=10 readsum=405`，
    `floattest` 结果与计时正确（fix16/float：C3 20/153 ms、C6 20/146 ms、
    RP2350 20/144 ms）。最终目标构建保留 RVC，没有整程序回退；页修复回归由
    `TestTinyOSRVCPageFixupKeepsRVCWithRelaxation` 覆盖（本轮最终布局已无跨页
    指令，修复器本身仍通过带松弛场景单测）。

## Zba 地址生成指令（RP2350 Hazard3）

RP2350 的 Hazard3 核实现 Zba/Zbb/Zbs 等扩展。第一阶段只接入 **Zba**
（`sh1add/sh2add/sh3add`），且仅在 `-march` 明确包含 `zba` 时启用：

- `RV32Options.Zba` 控制选指令；`RV32MarchHasZba(march)` 解析
  `rv32imac_zba` / `_zba_zbb_zbs` / 裸 `b`，不会因 `zbkb` 误判。
- RV32 后端把单次使用（`rawUseCount == 1`）的 `(index << 1/2/3) + base`
  融合为一条 `shNadd`；Zba 关闭或模式不匹配时仍走 `slli+add`。switch 跳转表
  的 `table + index*4` 和旧数组路径同样使用 `sh2add`。
- RP2350 的五个 RV32 目标 conf（`rp2350rv-generic`、`rpi-pico2-rv32*`、
  `atk-dnr2350am-rv32*`）最终为 `march = rv32imac_zba_zbb_zbs_zcb_zcmp`；
  ESP32-C3/C6 与 QEMU 目标保持原 march，不生成 Zba。Clang 汇编/内核构建也
  使用同一 march。
- 内置 RV32 模拟器支持 `sh1add/sh2add/sh3add` 解码。回归：
  `TestRV32ZbaShiftAdd`（size + O2、开关 Zba、switch 跳转表、模拟器执行）、
  `TestRV32MarchHasZba`、`TestTinyOSRP2350UsesZba`。
- `toscc -target rv32 -zba` 可显式启用；单独汇编/链接时需使用
  `-march=rv32imc_zba`（或更高）且目标硬件支持 Zba。当前尚未接入 Zbb/Zbs。

## Zcb 16 位压缩指令（RP2350 Hazard3）

第二阶段接入 **Zcb**：不复用 Zce 全组（RP2350 无 Zcmt），也暂不做需要
改函数序言/帧布局的 Zcmp。toscc 仍只发普通指令，由 clang 汇编器按
`-march=..._zcb` 自动选 16 位形式（`lbu/lh/lhu/sb/sh` 在小偏移与压缩
寄存器子集上、`mul`、`not`、`zext.b` 等）；toscc 的后端无需新选项。

- 五个 RP2350 RV32 目标 conf 的 march 先追加 `_zcb`，随后 Zcmp 阶段追加
  `_zcmp`，Zbb/Zbs 阶段追加 `_zbb_zbs`（当前
  `rv32imac_zba_zbb_zbs_zcb_zcmp`）。
  `withoutRVC` / `hasRVC`（toscc 与根 `internal/build`）现将所有 `zc*`
  扩展（Zca/Zcb/Zcmp/Zcmt/Zce/Zcf/Zcd/Zclsd…）视为压缩代码并在 no-RVC
  回退时一并删除，否则 `.option norvc` 只能关 C 而 Zcb 仍会发出 16 位
  指令，导致页检查失败。
- 页修复的 `c.nop` 兜底改为沿同一 `.text` 区段向前寻找安全插入点：
  若目标行带 `%pcrel_lo`，直接插在它前面会破坏与 `%pcrel_hi` 的配对
  （TinyOSPIE 的 gp 基址），现在会退到相邻的安全行重试，直到重汇编/重链
  成功且有进展。回归 `TestTinyOSRP2350ZcbPageFixup`。
- 内置 RV32 模拟器补齐 Zcb 解码（`c.lbu/c.lhu/c.lh/c.sb/c.sh/c.mul/
  c.not/c.zext.b/c.sext.b/c.zext.h/c.sext.h`）；回归
  `TestRV32EmulatorZcb` 与 `TestRV32ZcbCompressedExecution`（还检查 clang
  确实发出 Zcb 编码）。TinyOS 回归：`TestTinyOSRP2350UsesZcb` 比较开关
  Zcb 的 payload，`TestTinyOSRP2350NoRVCStripsZcb` 验证 no-RVC 真正清掉 Zcb。
- 当前实测（rp2350rv-generic，size 模式，payload）：`ls` 2546→2527 B
  （−19 B），`hello_printf` 1242→1241 B，`csc` 30643→30547 B（−96 B，
  raw 38896→38768，页修复 4 处保留 RVC），`rcc` 25856→25723 B（−133 B，
  raw 32640→32384，页修复 2 处），`rvm` 10528/8609/28672 B；span 均不变。
  `-O2` 下 `csc` 43360/31996→43104/31808 B（页修复 4 处），
  `rcc` 38144/27279→37760/27185 B（页修复 3 处）。
- 真板 RP2350 Pico 2 Hazard3（COM10，现有镜像）：上传 `zcb_hw` 输出
  `zcb=181`（ELF 内 6 条 Zcb 指令）；用 Zba+Zcb 编译的 `csc`/`rvm`/`rcc`
  跑通 `csc /tests/state.c -> zcb_state.rir -> rvm (turns=8 sum=10
  readsum=405) -> rcc -> run zcb_out.tos` 同结果。

## Zcmp 序言/尾声（RP2350 Hazard3）

第三阶段接入 **Zcmp**（`cm.push` / `cm.pop` / `cm.popret`），由 toscc 自己
在汇编里发射（clang 汇编器支持这些写法，但不会把 toscc 手写的普通序言指令
自动融合）：

- `RV32Options.Zcmp` 控制；`RV32MarchHasZcmp(march)` 识别 `_zcmp`（及 `_zce`）。
  TinyOS 目标 march 追加 `_zcmp` 后，支持压缩的函数都可能尝试 Zcmp：
  非叶子函数、带局部状态/压缩基址的叶子函数；frameless 叶子仍直接 `ret`。
- 满足约束才发射：保存列表按 Zcmp 编码只能是 `{ra, s0}`…`{ra, s0-s9}` 或
  `{ra, s0-s11}`；toscc 取已用 callee 寄存器最大编号，必要时补 0..2 个空位
  寄存器（不补过多）。帧 16 字节对齐：不超过该 rlist 的 Zcmp `stack_adj`
  上限（RV32 最大 112 B）时直接 `cm.push ... -frame`；超过上限时先
  `cm.push ... -maxAdj`，再额外 `addi sp, sp, -extra` 调整（尾声反向
  `addi sp, sp, extra` 后 `cm.popret ... maxAdj`），因此大帧也可用 Zcmp。
- Zcmp 帧布局：局部/溢出槽/对象放低地址，`cm.push` 把 `ra` 放保存区最低
  地址、`s0..` 依次向上；`tp/gp` 仍在普通槽中存取，尾声先恢复 `tp/gp`，
  再调整 extra 后 `cm.popret`；尾调用用 `cm.pop` 后 `j` 目标。
- 内置模拟器补齐 `cm.push/cm.pop/cm.popret/cm.popretz` 解码与保存/恢复布局
  （含 `rlist=15`）。回归：`TestRV32EmulatorZcmp`、`TestRV32ZcmpWithLocalObjects`、
  `TestRV32ZcmpLargeFrameAndLeaf`、`TestRV32ZcmpMovePairCodegen`、
  `TestRV32ZcmpPrologueAndExecution`、`TestRV32MarchHasZcmp`、
  `TestTinyOSRP2350UsesZcmp`、`TestTinyOSRP2350ZcmpPageFixup`（rcc 保留 RVC）。
- 指令选择：相邻的 `mv sX, a0/a1` 两对折叠为 `cm.mvsa01`，相邻的
  `mv a0/a1, sX` 两对折叠为 `cm.mva01s`（s 寄存器为 s0-s7 且互不相同），
  覆盖参数拷贝/调用实参搬运；模拟器同步解码，`TestRV32ZcmpMovePairCodegen`
  验证 mva/mvsa 成对出现且结果一致。
- 首次接入时（当时 march 为 Zba+Zcb+Zcmp，相对 Zba+Zcb）：size `ls`
  3104/2494/4096（raw/payload/span，payload −33 B），`rvm` 10272/8562/28672
  （−47 B），`csc` 38128/30032/102400（−515 B，页修复 4 处），
  `rcc` 32000/25350/126976（−373 B，页修复 1 处）；`-O2` `csc`
  41824/31700/106496（payload −108 B，页修复 2 处），`rcc`
  36736/27005/131072（payload −180 B，span 135168→131072，页修复 2 处）。
- Zcmp 叶子混合寄存器调色板：Zcmp 目标的叶子函数默认仍优先使用 caller-saved
  `a0-a7/t6`；若基线调色板产生 stack spill，则同时生成使用 `s0-s11` 的候选，
  按 `estimateBodyBytes` 选较小者。`s0/s1` 若已被分配器占用，压缩基址优化不再
  占用它们；无 spill 的简单叶子保持无帧。回归
  `TestRV32ZcmpLeafMixedPalette`（高压力叶子用 `cm.push {...,s}` 且无栈溢出，
  简单叶子仍无帧）。`tos_vsnprintf` 646→584 B，`ls` payload 2407→2343
  （−64），`hello_printf` 1186→1126（−60）；`-O2` `ls` 2375→2354、
  `hello_printf` 1172→1160；span 不变，其余程序不变。
- 常量返回 switch 查表（`foldSwitchLookup`）：密集 `cmp.eq` 链折叠成
  `OpSwitch` 后，如果所有 case/default 目标都是只返回常量的私有块，且常量
  全落在 signed/unsigned 8/16-bit 范围，就改写成一个 `OpLookup` + `OpRet`，
  用 `.byte`/`.short` 表替代 4B 跳转表与逐 case `li/ret`；越界走默认值。
  回归 `TestRV32SwitchLookup`（覆盖 full-z 与 plain `rv32imc`、size/O2，
  执行 + `.byte`/`.short`/`lb`/`lhu` 且无 `_swtbl`）。该优化对所有 RV32
  Full-C 目标启用；普通 `rv32imc` O2 rcc raw −640 B（38272→37632）、
  span 不变，虽然高熵查表 + 页布局使 LZ4 payload +98 B（27368→27466），
  但内存镜像/窗口变小才是目标，因此测试预算改为约束 `RawSize` 与 `Span`
  而不是 payload。RP2350 上 `csc` raw/payload 37616/29736→36976/29575
  （−640/−161，页修复 2→1），`rcc` 31616/24947→30976/24852
  （−640/−95，页修复 3→2）；`-O2` `csc` 40800/31447→40288/31317
  （−512/−130），`rcc` 35968/26723→35328/26650（−640/−73）；`arith_op`
  从跳转表 12 个返回块变为 11 字节查表；span 均不变。
- TinyOSPIE 少全局访问函数直接 PC 相对寻址：size 模式下每个 tp/gp 基址需要
  保存+`auipc`/`addi` 设置+恢复约 12 B，而每次直接访问只比基址偏移多约 4 B；
  当函数对某个基址的 `OpAddrGlobal` 引用数 ≤2 时不再安装/保存该基址，改发
  `auipc t3,%pcrel_hi(sym); lw/sw ...,%pcrel_lo(label)(t3)`（8 B 成对访问）。
  `TestTinyOSDirectGlobalBase` 覆盖 1/2 次引用直连与 3+ 次保留基址；
  `TestFullCTinyOSPIEAndNotesEmit` fixture 保留 3 个 tp 引用以同时覆盖基址路径。
  结果：`csc` raw/payload 36848/29433→36464/29355（−384/−78，页修复 2→1），
  `rcc` raw 30976→30848（−128），payload 24852→24868（+16，按内存口径接受），
  `hello_printf` 1126→1121、`ls` 2343→2340、`rvm` 8396→8395 的 payload 略降，
  raw 因对齐不变；span 均不变；`-O2` 的共享基址路径不变。
- RV32 默认 plain `char` 改为无符号，匹配 clang RISC-V 的 `__CHAR_UNSIGNED__`：
  parser 按目标设置 plain char 类型（`Program.CharUnsigned`），显式
  `signed char`/`unsigned char` 仍覆盖；RIR8/ARM 保持原 signed char 行为。
  字符串字面量、hidden `argv`、csc `argv` 等合成 `char`/`char *` 类型同步使用
  目标 plain char。回归 `TestRV32PlainCharUnsigned`（rv32 `load1z`/`lbu` vs
  rir8/arm `load1s`）与 `TestRV32PlainCharUnsignedRuntime`（赋值、cast、数组、
  全局、指针和字符串执行语义）。结果：`ls` raw/payload
  2976/2340→2848/2304（−128/−36），`hello_printf` payload 1121→1108，
  `hello` 644→639，`stk` 460→457，`floattest` 3485→3476，`rvm` 8395→8369，
  `csc` 29355→29325，`rcc` 24868→24856；除 `ls` 外 raw 因对齐不变，
  span 均不变；`-O2` payload：`hello` 634→629、`ls` 2354→2345、`stk` 467→463、
  `floattest` 3478→3462、`rvm` 8486→8469、`csc` 31162→31127、`rcc` 26650→26643，
  `hello_printf` 1160 不变，raw/span 均不变。
- RV32 copy-fed ALU 下沉（`sinkPureALU`）：phi 消除后、寄存器分配前，把结果
  只被 `OpMov` 消费的纯 ALU 指令在同一基本块内下沉越过独立的完整 C
  load/store；只有这类指令能解除 phi-copy 合并障碍，避免把其他 ALU 靠近
  远距离使用而拉长操作数 live range、增加大函数压力。指令从块尾向前处理，
  不跨调用/内联汇编/print/字符串内建/mov/其他 ALU/终止符，并检查寄存器
  依赖。`TestRV32SinkPostfixIncrementForPhiCoalescing` 覆盖 size/O2 的
  结构检查（无回跳 `j`、最多一个入口 `mv`）和运行语义。结果：size
  `hello_printf` payload 1108→1107，`ls` 2304→2301，`rvm` raw/payload
  10144/8369→10016/8352（−128/−17），`csc` 29325→29302（−23），
  `rcc` 24856→24826（−30）；`-O2` `hello_printf` 1160→1157，`ls`
  2345→2331（−14），`rvm` 10400/8469→10272/8441（−128/−28），`csc`
  31127→31078（−49），`rcc` raw/payload 35328/26643→35200/26614
  （−128/−29）；其余程序不变，span 均不变。
- RV32 switch 跳转表密度门限：`foldSwitchChainsRatio` 保持 ARM 旧
  `foldSwitchChains` 的 ratio 4 行为，RV32 以 ratio 3（`span <= cases*3`）
  折叠比较链，避免稀疏 switch 生成 `4*span` 字节跳转表加分发代码。
  `TestRV32SparseSwitchStaysCompareChain` 覆盖稀疏 switch 保持比较链
  （无 `_swtbl`/`_lut`）、稠密 switch 保留 `_swtbl`，size/O2 均执行验证。
  结果 raw 均非增、span 均不变；LZ4 payload 因跳转表重复数据压缩率高而混合
  变化（按内存口径以 raw/span 为准）：size `hello_printf` raw/payload
  1552/1107→1424/1063（−128/−44），`ls` 2304→2287（−14），`rvm`
  10016/8352→9888/8376（−128/+24），`csc` 36464/29302→36080/29326
  （−384/+24，页修复 2→3），`rcc` 30848/24826→30336/24735
  （−512/−91，页修复 2→1）；`-O2` `hello_printf` 1552/1157→1424/1110
  （−128/−47），`ls` 2976/2331→2848/2315（−128/−16），`rvm`
  10272/8441→10144/8469（−128/+28），`csc` 40032/31078→39648/31132
  （−384/+54），`rcc` 35200/26614→34944/26696（−256/+82）；其余不变。
- TinyOSPIE 共享 `tp`/`gp` 基址扩展到 size 模式：静态非导出且地址未取用的
  helper 继承调用者的 TU 基址，只有入口函数（导出/main/地址取用）安装、保存
  并恢复基址，且仅在自身或可达 helper 需要时安装；含 raw 顶层 asm 的 TU 仍
  逐函数独立设置。新增 `TestTinyOSSharedStaticBaseSize` 覆盖 helper 继承、
  main 安装和地址取用回调自装基址；测试 fixture 提交 `ced0e19` 把
  `TestTinyOSRP2350ZcmpPageFixup` 从 rcc 改为 csc（共享基址后 rcc size 不再
  跨页，csc 仍跨页且使用 Zcmp）。结果（span 非增、raw 均非降，`-O2` 不变）：
  size `ls` payload 2287→2262（−25）；`rvm` raw/payload 9888/8376→9760/8302
  （−128/−74）；`csc` raw/payload/span 36080/29326/102400→
  35312/28752/98304（−768/−574，窗口 −4 KiB，页修复 3→2）；`rcc` raw/payload
  30336/24735→29824/24390（−512/−345）；`hello`/`hello_printf`/`stk`/
  `floattest` 不变。
- RV32 Full-C 压缩全局基址（`s0 = tp/gp + shift`）：`decideCompressedFullCBase`
  扫描可融合的 `tp`/`gp` word 全局访问（仅统计值寄存器已分配到可压缩寄存器
  的 load/store），在 `tp`/`gp` 中选 124 字节窗口最大化 `c.lw`/`c.sw` 收益；
  保守扣除 4 B setup 与 8 B s0 保存/恢复后仍须净省才启用。非叶函数额外尝试
  在调色板中保留 s0 的候选版本（按实际函数体大小与基线取小），避免挤占 s0
  导致回退。`compBaseFor` 重写偏移，prologue 发 `addi s0, gp, shift` 或
  `mv s0, tp`。回归 `TestRV32ShiftedCompressedGlobalBase`（结构断言
  `addi s0, gp, -2048`/`sw a0, 0..28(s0)` + TinyOSPIE 模拟执行）。结果 size
  `csc` raw/payload 35312/28752→35184/28713（−128/−39，页修复 2→1），`rvm`
  payload 8302→8286（−16，页修复 0→2、raw/span 不变），`rcc` payload
  24390→24384（−6），`ls` 2262→2261（−1）；其余不变；所有程序 raw/span
  非增，`-O2` 全部不变。
- RV32 size 模式 16 位 PC 相对 switch 跳转表：在分发点发 `auipc t4, 0` 作
  PC 锚点，表项改 `.short target-anchor`，分发用 `sh1add`（无 Zba 时
  `slli t0,idx,1`+`add`）+`lh`+`add t4,t4,t3`+`jr t4`；每表比 32 位表省
  2*span 字节、分发多 4 B。为安全，含 inline asm/native 的函数禁用短表，
  函数文本保守上界（`asmUpperBoundTextBytes`：`.size` 前每条指令行按 8 B）
  超过 30 KB 时回退 `.word` 表；`-O2` 保持原 `.word` 表。回归
  `TestRV32ShortSwitchJumpTable`（size 结构断言 `_swtbl`/`auipc t4, 0`/`lh`/
  `.short` + 运行），并更新 `TestRV32ZbaShiftAdd` 期望 size 短表用 `sh1add`、
  `-O2` 用 `sh2add`。结果 size `rvm` raw/payload 9760/8286→9632/8103
  （−128/−183，页修复 2→1），`csc` 35184/28713→34800/28560
  （−384/−153，页修复 1→4，span 不变），`rcc` 29824/24384→29312/24173
  （−512/−211，页修复 0→1）；其余程序不变；raw/span 均非增，`-O2` 全部不变。
- RV32 压缩基址分配与体积估算：`compressBenefit` 后处理现在遵守调色板，
  不再把 reserve-s0 候选保留的 s0 赋给普通值；需要腾出 s0/s1 时，被顶替的
  低收益邻居可改分配到任意允许的空闲调色板颜色（不限于候选旧寄存器），
  使多个热指针基址能同时落到 s0/s1。reserve-s0 候选仅在确实启用压缩全局
  基址时参与比较，避免只损失 s0 的伪候选。`estimateBodyBytes` 增加精确
  RVC/Zcb 指令宽度模式（`lw/sw/lbu/sb`、`li/mv/addi/add/and/or/xor/sub`、
  `slli/srli/srai/andi` 等），size 模式的布局和候选选择使用该模式；`-O2`
  布局与 outliner 继续使用旧的 3 字节均值模型，避免 O2 布局回退。回归
  `TestRV32NonLeafReservedCompressedGlobalBase`（非叶函数 `addi s0, gp, -2048`、
  `sw s1, 0..60(s0)` + 模拟运行）和 `TestRV32EstimateBodyBytesPrecise`。
  结果 size `rvm` payload 8103→8091（−12，页修复 1→0），`csc` raw/payload
  34800/28560→34672/28509（−128/−51），`rcc` 29312/24173→29056/24144
  （−256/−29），`hello`/`floattest` payload 各 −2/−4；其余不变，span 均不变，
  `-O2` raw 非增（`csc` −128），`floattest`/`csc`/`rcc` payload +6/+7/+15。
- 多文件/多对象 TinyOS 构建与编译器正确性修复：`Options.Sources` 与 CLI
  位置参数支持多个 `.c`、目录（按文件名排序展开 `*.c`）及预编译 `.o`；
  每个用户 TU 独立编译为 `.s`/`.o`，与运行时对象一起交给 `ld.lld` 链接，
  与 clang 的多对象流程一致；单个输入仍保留 `userprog.s` 对象名以兼容
  现有测试/`-work` 脚本。多 C TU 允许各自的独立编译后再检查 main 定义，
  多 `.o` 输入直接进入链接列表；heap note 扫描取所有编译 TU 的并集。
  编译器修复两个被 coremark 暴露的缺陷：`foldSimplify` 合并嵌套掩码
  `(x & m1) & m2` 时不得丢掉内层掩码（此前 `(data >> 7) & 1` 赋给
  `unsigned char` 会被折成 `data >> 7`），以及 `patchIncompleteTagType`
  解析指向已完成自引用结构体的字段时加入 visiting 集合避免栈溢出。
  回归 `TestNestedMaskFoldingKeepsInnerMask`、
  `TestSelfReferentialStructInAnotherStruct`、`TestTinyOSMultiFileBuild`、
  `TestExpandUserInputsOrderingAndObjects`、`TestTinyOSMultiFileCoremarkBuild`。
  `user/coremark`（7 个 TU）现在可直接构建并通过模拟器/真板校验：
  size raw/payload/span 9440/7813/12288（0 页修复），`-O2`
  9568/8002/12288；真板 `coremark 2000` 输出 crclist/crcmatrix/crcstate/
  crcfinal = `0xe714/0x1fd7/0x8e3a/0x4983`，198 iter/s。修复掩码折叠后
  `rcc` size raw/payload 29056/24144→29184/24198（+128/+54，页修复仍 2），
  `-O2` 34944/26711→34944/26746（+35），其余既有 8 程序不变。
- RV32 64 位乘法改用 M 扩展 `mul`/`mulhu`（`OpMulHigh` + `mul64Wide32`）：
  低位 `a.lo*b.lo`，高位 `mulhu(a.lo,b.lo) + a.lo*b.hi + a.hi*b.lo`，替代原先
  的 16-bit 分块乘法；仅 RV32 目标走该路径，RIR8/ARM 保持旧 lowering。回归
  `TestRV32Uint64MulUsesMulhu`（常量/变量/32x32 乘法执行 + `mulhu` 断言）。
  `csc`（FNV-1a `str_hash`）size raw/payload 36976/29575→36848/29433
  （−128/−142），`-O2` 40288/31317→40032/31162（−256/−155）；其余程序不变。
- 大帧/叶子扩展、`cm.mvsa01/cm.mva01s` 移动对折叠、Zbb/Zbs 常量提升修复、
  Zcmp 叶子调色板选择、常量返回 switch 查表、64 位 `mulhu`、少全局访问直连、
  RV32 无符号 plain char、copy-fed ALU 下沉、switch 密度门限、size 共享基址、
  压缩全局基址、16 位 switch 跳转表、压缩基址分配、多文件构建及掩码/递归结构修复后，
  当前全部启用时（size，raw/payload/span）：`ls` 2848/2258/4096，
  `hello_printf` 1424/1079/4096，`rvm` 9504/8009/28672，`csc`
  34800/28854/98304，`rcc` 29056/24378/126976，`floattest`
  4044/3449/4096，`coremark` 9312/7700/12288；`-O2` `ls` 2848/2296/4096，
  `hello_printf` 1424/1114/4096，`rvm` 10144/8472/28672，
  `csc` 39776/31456/106496，`rcc` 34560/26999/131072，`coremark`
  9568/7876/12288；`hello` size 896/636/4096、O2 896/626/4096。
  min/max 折叠在部分函数中生成 min/minu/max/maxu，带来体积收益；
  Zbb 其余指令与 Zbs 寄存器形式以覆盖为主（这组 TinyOS 程序未使用
  clz/ctz/cpop/rev8/orc.b/rol/ror，体积不变）。
- RV32 循环/代码生成速度优化（`49c0b743`；fixture 单测 `cf2c9db8`）：
  LICM（`licm.go`）把纯 ALU/比较/移位/乘加提升到唯一 preheader，不提升
  地址物化以免大函数 spill；LSR 支持运行期步长 `iv*N`（矩阵
  `B[k*N+j]`）、带寄存器初值的偏移归纳、多地址共享派生索引，并把不变
  偏移折进归纳指针初值；`foldAddressOffsets` 把同一字段地址的多个
  load/store（读改写）都折进访存偏移；`(x>=lo)&(x<=hi)` 折为无符号范围
  测试、`cond?1:0` 菱形折为条件值、布尔值掩码化简（ASCII digit 检查变
  `addi+sltiu`）；DCE 改为从有副作用/终止指令反向标记，清掉 phi 自循环
  死归纳；零/一比较用压缩零寄存器分支；s 寄存器中间接调用目标直接
  `jalr` 不再复制到 t3；掩码约束下省略多余窄化扩展；线性化 `a-b` 直接
  `sub`。布局成本加入循环嵌套加权动态控制转移代价（size 以精确字节为
  主、平局看动态代价；O2 用 3 B/权重动态分支代价），并对最佳布局尝试
  整体与贪心单循环旋转（header 移到 latch 后、exit 紧随 header）。O2
  额外启用：高压力 Zcmp 叶子在基线有 spill 时可选混合 s 寄存器变体；
  小函数（<=64 块且<=256 指令）中静态重复>=2 次的 `c.li` 小常量按循环
  权重提升，大解释器/编译器函数保持 rematerialize。新增
  `TestLoopRuntimeStrideStrengthReduction`、
  `TestDigitRangeSelectAndAddressOffsets`。
  `TestTinyOSRVCPageFixupKeepsRVCWithRelaxation` 的 fixture 因 O2 rcc 现
  只需 1 处页修复，改为 `rp2350rv-generic` O2 csc（仍需 2 处），仍断言
  PagePads>=2、保留 RVC、无跨页（单独测试提交 `cf2c9db8`）。
  rp2350rv-generic 全部 9 程序 span 均不变；size raw 除 `csc` +128
  （0.37%，对齐桶；总汇编字符数约 -10）外均不变或 -128，O2 raw `rcc`
  -384、`csc` +256（0.65%）、其余不变；coremark size
  9440/7813→9312/7700，O2 9568/8002→9568/7876。真板 COM10 coremark
  固定 2000 次：size 198→244 iter/s（ticks 10090→8172），O2 203→253
  iter/s（ticks 9817→7895）；O2 3000 次 ticks 11842、`Correct operation
  validated.`（crcfinal 0xcc42）；2000 次 CRCs 全一致。
- RV32 热循环、选择与分支优化（`e96915a0`；fixture 单测 `57284c5c`）：
  `loopacc.go` 在严格别名（TBAA）下把单 preheader 常量 store 的
  `c[i] += ...` 循环提升为 SSA phi 并在退出写回（覆盖结构体字段读出的
  声明指针，拒绝同类型别名/call/asm/字符指针）；`knownbits.go` 增加前向
  must 已知位分析、循环 phi 乐观不动点与 unsigned char/short/bool 参数
  零扩展种子；`selectfold.go` 把 bool 条件 `x op C : x` 菱形改为无分支
  移位/掩码算术；`licm.go` 在只读函数中复用支配循环头的同地址 load；
  `loopcount.go` 去掉不溢出窄计数器的位宽掩码并转倒计数；
  `threadcmp.go` 用源边已证明关系跳过重复比较分支。RV32 后端对 <=8 例
  小 switch 发直接比较链（省跳转表/间接 jr），已知位证明范围时省越界
  检查；<=4 B memset 展开为字节 store；ALU 下沉允许跨独立 ALU/访存并把
  phi 边计为 copy-use，改善循环 phi 合并。新增
  `TestKnownBitsOptimisticLoopPhiAndNarrowSeeds`、
  `TestBoolSelectCrcLoopAndNarrowParam`、`TestReadOnlyLoopLoadReuse`、
  `TestThreadImpliedCompareBranches`、`TestRV32SmallSwitchCompareChain`、
  `TestLoopAccumulatorPromotion`。fixture 单独提交 `57284c5c`：
  switch 密度/Zba 测试改用 10 例 switch 保持跳转表覆盖；RP2350 Zba 探针
  用直接缩放索引；O2 共享基址 helper 加不可折叠分支保持 out-of-line。
  最终真板 COM10 coremark 固定 2000 次：size 244→292 iter/s
  （ticks 8172→6834），O2 253→300 iter/s（ticks 7895→6665）；size 3000
  次 ticks 10250、O2 3500 次 ticks 11665 均 `Correct operation validated.`，
  crclist 0xe714/crcmatrix 0x1fd7/crcstate 0x8e3a 一致；同板既有 clang
  参考 -Oz 312 / -O2 464 iter/s。rp2350rv-generic 9 程序 span 全部不变，
  raw 全部不变或 -128；coremark size raw/payload/span 9184/7589/12288，
  O2 9440/7737/12288；payload 仅诊断（floattest 布局高熵 +12/+15 B）。
  csc/rcc 页修复 1/2（size）与 2/3（O2），保留 RVC；T4 `NOT RUN`。
- 真板补测（COM10，现有镜像）：`zbb_full` 使用内建 + 常量旋转模式，输出
  `zbbfull=192`，汇编包含 `clz/ctz/cpop/rev8/orc.b/rol/ror/rori` 全部八种；
  含 Zba+Zbb+Zbs+Zcb+Zcmp 的 `zbb4_csc -> zbb4_rvm(405) -> zbb4_rcc ->
  run zbb4_out.tos` 全链结果一致。
- 真板 RP2350 Pico 2 Hazard3（COM10，现有镜像）：Zba+Zcb+Zcmp 编译的
  `csc`/`rvm`/`rcc` 跑通 `/tests/zcmp_csc /tests/state.c ->
  /tests/zcmp_state.rir -> zcmp_rvm -s (turns=8 sum=10 readsum=405) ->
  zcmp_rcc -> run zcmp_out.tos`，输出与上一阶段一致。
- Zbb/Zbs 见下一节；Zcmt 在 RP2350 上没有硬件支持。

## Zbb/Zbs 位操作（RP2350 Hazard3）

Zbb RV32 指令已全部覆盖（`andn/orn/xnor/clz/ctz/cpop/min/minu/max/maxu/
orc.b/rev8/rol/ror/rori/sext.b/sext.h/zext.h`），Zbs 八条指令也已全部覆盖
（`bset/bseti/bclr/bclri/binv/binvi/bext/bexti`）：

- `RV32Options.Zbb/Zbs` 与 `RV32MarchHasZbb/RV32MarchHasZbs`；解析 `_zbb`/
  `_zbs`（裸 `b` 也视为启用两者）；`-zbb`/`-zbs` 可单独启用。
- Zbb：`x & 0xffff` 选 `zext.h`；相邻的 `(x << 16/24)` + `>> 16/24`（单次
  使用）融合为 `sext.h`/`sext.b`（`<<16` + 逻辑右移为 `zext.h`）。
- Zbs：单比特立即数掩码 `x | (1<<k)`/`x ^ (1<<k)` 发 `bseti`/`binvi`；
  `x & ~(1<<k)` 发 `bclri`（仅当掩码不能用可压缩的 `andi` 表示，避免把
  16 位 `c.andi` 换成 32 位）；`(x >> k) & 1` 融合为 `bexti`（立即数 k）或
  `bext`（寄存器 k），算术/逻辑右移均可，因抽取的是原 bit k。
- 寄存器位/逻辑：单次使用的 `(1<<k)` 与 `|`/`^`/`&~` 融合为 `bset`/`binv`/
  `bclr`（`&~` 经相邻 `xor -1` 融合）；`~y` 被 `&`/`|`/`^` 消费时融合为
  `andn`/`orn`/`xnor`。
- min/max：在 RV32 代码生成前（phi 消除后的 CFG）识别
  `cmp + br + 两个仅含 mov+jmp 的边块` 的三元选择菱形，改写为晚期的
  `OpMin/OpMax`（带 Unsigned），后端发 `min/minu/max/maxu`；仅当 Zbb
  启用时运行，其他后端不受影响。回归 `TestRV32ZbbMinMaxCodegen`。
- 其他 Zbb 指令：
  * 前端识别 `__builtin_clz/ctz/popcount`（`clz/ctz/cpop`）、
    `__builtin_bswap32`（`rev8`）、`__builtin_orcb` / `__builtin_riscv_orc_b`
    （`orc.b`）、`__builtin_rotateleft32` / `__builtin_rotateright32`
    （`rol`/`ror` 或常量 `rori`）；这些内建当前要求目标启用 Zbb，否则在
    RV32 后端报错；
  * `foldZbbRotates` 在基本块内识别 `(x<<k)|(x>>(32-k))` 及其反方向
    （两个移位结果均单次使用、源寄存器相同、立即数和为 32），折叠为
    `OpRor` 立即数形式；后端发 `rori`；
  * 模拟器补齐 `clz/ctz/cpop/rev8/orc.b/rol/ror/rori` 解码（含
    `rotl/rotr` 低位掩码与 `orc.b` 字节非零转 0xff）；回归
    `TestRV32ZbbFullCoverage`（内建 + 旋转模式，size/O2，核对独立期望值）。
- 内置模拟器补齐全部 Zbb/Zbs 解码（含 `andn/orn/xnor`、
  `min/minu/max/maxu` 与全量 Zbb/Zbs 指令）。回归：
  `TestRV32EmulatorZbbZbs`、`TestRV32ZbbZbsCodegen`、
  `TestRV32ZbbMinMaxCodegen`、`TestRV32ZbbFullCoverage`、
  `TestRV32MarchHasZbbZbs`、`TestTinyOSRP2350UsesZbbZbs`（控制组不带
  `_zbb_zbs` 时不得出现上述助记符）。
- 常量提升成本模型识别 Zbb/Zbs 立即数形式：`x & 0xffff`（`zext.h`）及
  `x | (1<<k)`/`x ^ (1<<k)`/`x & ~(1<<k)`（`bseti`/`binvi`/`bclri`）不再把重复
  掩码提升成函数入口的 `li` + 寄存器 ALU，而是每条指令直接消费立即数；新增
  `TestRV32ZbbZbsConstHoistKeepsImmediateForms`。rp2350rv-generic 上：
  `floattest` raw/payload 4172/3565→4044/3485（−128/−80），`rvm` payload
  8441→8396，`csc` 29750→29736，`rcc` 24998→24947（页修复 0/1/1→1/2/3）；
  O2 `rcc` raw/payload 36224/26811→35968/26723，`floattest` payload
  3558→3478，`rvm` 8516→8486，`csc` 31456→31447；span 均不变。
- 体积（rp2350rv-generic，相对 Zba+Zcb+Zcmp；Zbb/Zbs 首次接入时）：
  `ls` 3104/2494→3104/2483（payload −11），`rvm` 10272/8562→10272/8542
  （−20），`csc` 38128/30032→38000/29985（−47），`rcc`
  32000/25350→32128/25307（raw +128、payload −43；页修复 1 处）；`-O2`
  `csc` 41824/31700→41568/31615（−85），`rcc` 36736/27005→36608/26954
  （−51），span 均不变。
- 真板 RP2350 Pico 2 Hazard3（COM10）：`zbb_hw` 输出 `zbb=53`（覆盖
  zext.h/sext.b/sext.h/bseti/bclri/binvi/bexti/bext）；`zbb_full` 输出
  `zbbfull=192`（覆盖 clz/ctz/cpop/rev8/orc.b/rol/ror/rori）；用完整
  march 编译的 `csc`/`rvm`/`rcc` 跑通 `csc /tests/state.c ->
  zbb_state.rir -> rvm (turns=8 sum=10 readsum=405) -> rcc -> run
  zbb_out.tos` 同结果。常量提升修复后 `ch_hw` 输出 `ch=-9874196`；
  `floattest` 正常；`ch_csc -> ch_rvm(405) -> ch_rcc -> run` 全链结果一致。
  Zcmp 叶子调色板后 `lm_hprintf`、`lm_ls /tests`、`lm_float` 正常，
  `lm_csc -> lm_rvm(405) -> lm_rcc -> run` 全链结果一致。
  switch 查表后 `lut_hw` 输出 `lut=39872`，`lut_csc -> lut_rvm(405) ->
  lut_rcc -> run` 全链结果一致。
  64 位乘法改用 mulhu 后 `m64_csc -> m64_rvm(405) -> m64_rcc -> run` 全链
  结果一致。少全局访问直接 PC 相对后 `dg_hprintf`、`dg_ls /tests`、
  `dg_csc -> dg_rvm(405) -> dg_rcc -> run` 全链结果一致。RV32 无符号 plain
  char 后 `cu_hprintf`、`cu_ls /tests`、`cu_csc -> cu_rvm(405) -> cu_rcc ->
  run` 全链结果一致。copy-fed ALU 下沉后 `sk_hprintf`、`sk_ls /tests`、
  `sk_csc -> sk_rvm(405) -> sk_rcc -> run` 全链结果一致。switch 密度门限后
  `sw_hprintf`、`sw_ls /tests`、`sw_csc -> sw_rvm(405) -> sw_rcc -> run`
  全链结果一致。size 共享基址后 `sb_hprintf`、`sb_ls /tests`、
  `sb_csc -> sb_rvm(405) -> sb_rcc -> run` 全链结果一致。压缩全局基址后
  `cb_hprintf`、`cb_ls /tests`、`cb_csc -> cb_rvm(405) -> cb_rcc -> run`
  全链结果一致。16 位 switch 跳转表后 `st_hprintf`、`st_ls /tests`、
  `st_csc -> st_rvm(405) -> st_rcc -> run` 全链结果一致。

## RVC 指令跨 4 KiB PMP 页

Hazard3（RP2350 RV32）与 ESP32-C6 的 PMP 粒度是 4 KiB；32 位指令不能跨
页取指，否则会触发 instruction access fault。clang/TinyOS 构建器会在
`[user] rvc = auto` 时回退到 no-RVC，而 toscc 尽量保留 RVC：

- `-rvc-fallback`: the in-process linker pads every 32-bit instruction that would cross a 4 KiB page by inserting a 2-byte `c.nop` before it, then relayouts until the image has no straddling instruction (`ld.Options.PadPages`; `Result.PagePads` is the inserted count). No DWARF/source rewriting or clang reassembly is involved; `%pcrel_lo` pairs stay valid. If padding cannot converge, the build retries the whole program without RVC.
- `-no-rvc`: forces non-compressed assembly; the final ELF has no `EF_RISCV_RVC`.
- `-target rv32`: keeps RVC; RP2350RV/ESP32-C6 board `rvc=auto` enables the same page padding.
- Regression coverage: `TestTinyOSRVCPageFixupKeepsRVC`, `TestTinyOSRVCPageFixupKeepsRVCWithRelaxation` (O2 csc still needs >=2 fixups), `TestTinyOSRP2350ZcbPageFixup`, `TestTinyOSRP2350ZcmpPageFixup`.
- `-clang` / `-lld`: retained only for CLI/API compatibility and ignored; preprocessing, assembly and linking are entirely in-process.

## M1 剩余工作

1. 通用 `__attribute__` 语义（`section`、`aligned`、`packed`、`noreturn`、`used`）
   的更多组合，特别是 `.note.tos` 以外的 section 放置与对齐。
2. extended inline asm（带操作数与 memory clobber）；目前 syscall 走
   `usys.h` shim + `syscall_rv32.S`。
3. 结构化 TinyOS 用户程序回归矩阵：更多 `user/*.c`、`csc/rvm/rcc` 的 QEMU
   与真板自动化；ARM 目标支持。
4. `rcc`/`csc` 继续压缩 raw ELF 与 payload，缩小相对 clang 的体积差。
5. 内置纯 Go 预处理器/汇编器/链接器替换外部 clang/lld（长期目标）。
