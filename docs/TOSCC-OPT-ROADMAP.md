# toscc / native32 优化路线图（2026-12-20 实测版）

> 范围：Go 实现的 TinyOS 用户态 C 编译器 `toscc`（`goc32/`，后端在
> `goc32/internal/native32/`），覆盖 RV32 与 ARM Thumb-1/Thumb-2。
> 本版取代 2026-12-18 的旧路线图，数值全部来自 2026-12-20 真板实测。
>
> 硬件验证约定（用户要求，后续优化沿用以避免反复刷板）：
> - **ARM 版本在 RP2350 Pico 2（COM10，Cortex-M33 @150 MHz）测试**；
>   本次已把板子从 RV32 镜像刷成单核 ARM 镜像 `rpi-pico2` 并保持该状态，
>   后续 ARM 只上传测试 `.tos`，不再反复刷写。
> - **RV32 版本在 ESP32-C6（COM11，CH343 UART0 @115200，160 MHz）测试**；
>   本次没有重刷 C6，只通过 `tos deploy`/xfer 上传测试程序。
> - QEMU 只做功能正确性、差分、行为与回归验证，**不用于速度结论**。
> - 速度基线使用单核镜像/单核板，减少 SMP 调度干扰；CoreMark、生成体积与
>   各微基准均给出「同一块板、同一份源码、同为 `-O2`」的 clang 对照。
> - RV32 真板目前仍需手动 `-no-rvc`（见 §4 P0-4）：Hazard3/C6 的 4 KiB PMP
>   粒度下，RVC 指令跨页会 `instruction access fault`；clang 侧由构建器自动
>   回退，toscc 尚未实现自动回退。因此下面的 RV32 toscc 数据是
>   `-O2 -no-rvc`（rv32im），clang 是 `-O2 rv32imac`；这对 toscc 是偏保守的
>   （体积）且带性能代价的比较，在路线图中把自动 RVC/跨页回退列为 P0。

## 0. 本轮结论（2026-12-20）

1. **正确性先于性能**：本轮把三个真板暴露的代码生成/IR 正确性问题修掉，
   并补上单测：
   - ARM `piperace` 失败（`verified 0 KiB`）：`armFoldMoves` / 寄存器折叠
     把 `r0`（返回值）的赋值折进 `str` 后删掉，共享 epilogue 返回垃圾值。
     修复为按函数返回类型开启 `armReturnValueLive` 保护，已在 RP2350 上
     实测 `piperace ok`（64/64 KiB，与 clang 同为 ~64-65 ms）。
   - RV32 peephole 把 `q0`（`a4`）当成非 call 读取寄存器：`mv q0, a0;
     sw q0, ...` 被折叠后，后续依赖 `q0` 缓存的下一次 call 参数丢失，
     导致 toscc 编译出的 `csc` 生成越界 RIR8 记录。修复为
     `rv32ReadBeforeWrite` 在隐式 call 参数检查时先 `canonReg(q0/q1)`。
   - ARM 参数寄存器 `paramReg` 没有在 `loadAggWord`（`trunc` 等 cast 路径）
     读取，参数被当成未初始化的栈槽加载。修复后 `trunc`/cast 走寄存器。
   - `forwardDirectLoads` 的 must-analysis 从 bottom 改为 top 迭代收敛，
     使循环内可证明未改写的 alloca load 也能转发；修复了跨循环 load
     转发缺失。新增 `ir_bool.go`（短路条件临时 alloca 的 CFG 线程化）、
     `sextload.go`（RV32 `lh/lb` 融合）、`ir_licm.go`（循环不变量外提）。
2. **RV32 明显缩小差距（真板）**：
   - CoreMark 旧基线（RP2350 RV32，clang 2215 ticks / 451 it/s）toscc
     13325 ticks / 75 it/s（**6.02× 慢**）；新版本在 C6 上 clang
     2163 ticks / 500 it/s、toscc 7977 ticks / 142 it/s（**3.69× 慢**），
     相对 clang 的差距缩小约 39%。
   - `bench`（4096 B × 256 reps）旧 151/41/151 ms vs clang 41/10/41；
     新 83/24/83 ms vs clang 44/8.7/44（a1/a2 从 3.7× 降到
     ~1.9×，b-word 从 4.1× 降到 ~2.7×）。
   - `mbench` 相对 clang：memcpy 1.40×、memset 1.60×、memmove 1.24×
     （旧基线 1.45×/2.69×/1.17×；memset 改善最明显）。
   - `benchk`：fib 12 ms（clang 13）、loop 11-12 ms（clang 14）、
     div 13-14 ms（clang 19）、array 16-17 ms（clang 14）。
     除 array 外已与 clang 持平或更快；div 的常数除法 magic 明显领先。
   - `smp` worker blocks：725 vs clang 667（旧 503 vs clang 510）；
     `smpbench` single 45 ms（clang 45）；`piperace` 79 ms（clang 80）。
   - `floattest` 仍是明显短板：fix16 45 ms（clang 14）、float 332 ms
     （clang 108），分别约 3.2× / 3.1×。
   - 体积：64 程序 RV32 `.tos` 341148→338665 B（−0.7%），raw ELF
     542944→527432 B（−2.9%）；相对 clang O2 仍有 `.tos` +12.4%、
     raw +28.4% 的差距。
3. **ARM 仍是大头，且本轮 ARM 收益不均衡**：
   - CoreMark 25081→23797 ticks（39→43 it/s，约 −5% ticks），但 clang
     2005 ticks / 500 it/s，仍 **11.9× 慢**；这是当前 P0 第一位。
   - `bench` 138/35/137→80/19/80 ms（约 −42%），clang 31/7/31，仍
     2.6–2.7×；`smpbench` single 99→29 ms（clang 29），改善 3.4×；
     `piperace` 从 FAIL 恢复到 OK。
   - `mbench` memcpy/memset/memmove 72/34/67→69/37/67 ms（clang
     21/11/21）：memset 仍 3.4×；`benchk` array 37→38 ms（clang 9，
     4.2×）；`floattest` 60/416 ms（clang 19/112，3.2×/3.7×）。
   - 体积：64 程序 ARM `.tos` 375577→361395 B（−3.8%），raw ELF
     614872→586600 B（−4.6%）；与 clang O2 的 `.tos` 差距缩到 +1.1%，
     raw 仍 +24.7%。
4. **RV32 自动 RVC / 4 KiB 跨页页内填充（P0-4）已实现并升级**：
   toscc 默认用 RVC 汇编；`-target esp32c6` / `-target rp2350rv` 在链接器
   布局阶段检测跨 4 KiB 页的 32 位指令（或 8 字节 auipc+jalr 对），
   在其前插入 2 字节 `c.nop` 并同步修正符号/重定位，保留 RVC；其他
   RV32 目标可用 `-rvc-fallback` 显式开启。C6 真板上 9 个 `-O2` 程序
   全部保留 RVC 并通过校验（无一个需要整程序回退）；`.tos` 相对旧
   no-rvc 小 15%–18%（mbench 5624 vs 6850、smpbench 3200 vs 3876、
   piperace 3659 vs 4482、smp 3613 vs 4374、swcost 1882 vs 2357、
   coremark 13523 vs 15886、bench 2400 vs 2921、floattest 6353 vs 7642、
   benchk 2061 vs 2461）；C6 上 toscc 编译的 csc/rvm/rcc 也直接运行
   通过（state.c -> turns=8/sum=10/readsum=405）。另有安全兜底：若
   填充后仍残留跨页（理论上不应发生），自动重编译为 no-rvc。
5. **实验记录（避免重复踩坑）**：
   - 去掉 `ssa_alloc.go` 的 `moveUses == 0` 跳过条件（让所有块内标量
     临时值都占寄存器）在 RV32 上让 `benchk` array 从 ~17 ms 回退到
     ~32–35 ms、loop 也从 11 ms 回退到 20 ms；虽然 CoreMark/`bench`
     在某些轮次更快，但综合收益为负，**已回退**，保留更细的
     type/subword 支持和 call-safe 寄存器，不在本轮做粗暴全分配。
   - `licmModule` 放进共享 `ParseModule` 会同时作用于 ARM：实测 ARM
     `mbench` memset 从 35 ms 变 51 ms、`benchk` array 38→43 ms；
     已将 LICM 做成按目标开关（`ParseModuleWithLICM`，ARM 关闭，RV32
     保持），并把这一点列入 ARM P1（需要带 cross-block SSA 寄存器后
     再启用）。
   - 本轮 `floattest`/`mbench` 在 RV32 上仍明显落后 clang，下一步优先
     看软浮点与循环体代码生成，而不是只看 CoreMark 单点。

6. **ARM P0-1 第 3 轮（`98492ee`，2026-12-20）**：
   - CoreMark 23797→**19985 ticks**（52 it/s，约 −16%；对 clang 2005 仍
     **9.97×**）；`bench` 80/19/80→65/18–19/65；`mbench` 69/37/67→
     39/16/44 ms；`floattest` 60/416→42/389 ms；`benchk` array 38→32 ms、
     loop 20→16 ms；`smp` blocks 735→约 879（已超过 clang 823）。
   - 代码量下降：ARM 64 程序 `.tos` 361395→**345696 B（−4.3%，比 clang
     小 3.3%）**、raw 586600→**541580 B（−7.7%）**；RV32 因共享布尔线程化
     `.tos` 338665→331997 B（−2.0%）、raw 527432→516232 B（−2.1%）。
   - 关键修复/实现：ARM 块内 r2/r12/r3 分配、r4 第 8 局部、直接分支/CBZ、
     GEP 偏移/载入 home/复制折叠、3 操作数 mul/位运算、MLA、`ldrsb/ldrsh`、
     布尔 join 边值传播；修正 Thumb-2 modified-immediate 编码（修复
     `toscc-diff arm/bits`）。ARM LICM 重测仍会让 bench/benchk/memset 回退，
     继续关闭，下一步做跨块 SSA 寄存器分配后再评估。

## 1. 真板实测环境与原始数据

### 1.1 ARM：RP2350 Pico 2（Cortex-M33 @150 MHz，单核 `rpi-pico2`）

- 镜像：`build/tinyos-rpi-pico2.uf2`，USB CDC console `COM10`。
  本次只刷写了一次（从旧 RV32 镜像切到 ARM）；所有测试程序通过
  `tos deploy <x>.tos -port COM10 -remote /bin/<name>` 上传。
- 测试源码：`user/{bench,mbench,floattest,smpbench,piperace,swcost,smp}.c`、
  `user/coremark/`、`bench/clang/benchclang.c`（`benchk`）。
- 编译：
  - toscc：`-target rp2350 -no-build-defines -O2 -D TOS_KTHREADS
    -D TOS_PIO -D TOS_RIR -D TOS_USB_PUMP`；
  - clang：`go run ./cmd/tos deploy <src> -target rpi-pico2 -opt -O2`。
- 结果（取多次运行稳定值；ticks 为 1 kHz 计时，ms 为取整）：

| 指标 | clang `-O2` | toscc 本轮 `98492ee` | toscc 上一轮 `c7a12d6` | 本轮/ clang |
|---|---:|---:|---:|---:|
| CoreMark 1000 ticks / it/s | 2005 / 500 | 19985 / 52 | 23797 / 43 | 9.97× 慢 |
| bench a1 / b / a2 (ms/ticks) | 31 / 7 / 31 | 65 / 18–19 / 65 | 80 / 19 / 80 | 2.1 / 2.6 / 2.1× |
| mbench memcpy / memset / memmove (ms) | 21 / 11 / 21 | 39 / 16 / 44 | 69 / 37 / 67 | 1.9 / 1.5 / 2.1× |
| floattest fix16 / float (ms) | 19 / 112 | 42 / 389 | 60 / 416 | 2.2 / 3.5× |
| benchk fib / loop / array / div (ms) | 13 / 9 / 9 / 33 | 13 / 16 / 32 / 15 | 16 / 20 / 38 / 16 | 1.0 / 1.8 / 3.6 / 0.45× |
| smp -w 0 50 blocks | 823 | 874–898（中位 879） | 735 | 1.07× |
| smpbench single (ms) | 29 | 29 | 29 | 1.00× |
| piperace 1×64 KiB (ms / 结果) | 77（同场重测） | 78–79 / ok | 79 / ok（同场旧二进制） | ~1.0× |
| swcost getpid / yield (ns) | 5.2k / 43.0k | 5.4–5.5k / 43.1–43.5k | 5.4k / 43.4k | ~1.0× |

\* 旧基线来自 `build/tmp-size/hwlog/rpi-pico2-smp-*` 的历史真板日志
（Cortex-M33 SMP 镜像）；本轮按新要求改用单核 ARM 镜像 `rpi-pico2`，
单线程指标不受影响；旧 `smpbench` 99 ms 是单核/多核实现差异较大的项目，
参考时注意镜像差异。

### 1.2 RV32：ESP32-C6（160 MHz 单核，`esp32c6-generic`）

- 板子保持原 `esp32c6-generic` 镜像，未刷写；串口 `COM11`（UART0）。
  测试 `.tos` 通过 `tos deploy -port COM11 -remote /bin/<name>` 上传。
- 编译：
  - toscc：`-target esp32c6 -no-build-defines -O2 -D TOS_I2C -D TOS_PWM
    -D TOS_SPI`（`esp32c6` 目标默认做 4 KiB 跨页自动 RVC 回退；下表保留
    自动回退实现前 `-target rv32 -no-rvc` 的稳定基线数据作历史对照）；
  - clang：`go run ./cmd/tos deploy <src> -target esp32c6-generic -opt -O2`
    （coremark 用同源码的既有 RV32 clang `-O2 rv32imac` 产物；
    均为同一份 `user/` 源码）。
- 结果：

| 指标 | clang `-O2` | toscc 本轮（`-O2 -no-rvc`） | 旧 toscc 基线*（RP2350 RV32） | 本轮/ clang |
|---|---:|---:|---:|---:|
| CoreMark 1000 ticks / it/s | 2163 / 500 | 7977 / 142 | 13325 / 75 | 3.69× 慢 |
| bench a1 / b / a2 (ticks) | 44 / 8.7 / 44 | 83 / 24 / 83 | 151 / 41 / 151 | 1.9 / 2.7 / 1.9× |
| mbench memcpy / memset / memmove (ms) | 25 / 12 / 26 | 35 / 19 / 32 | 32 / 35 / 28 | 1.40 / 1.60 / 1.24× |
| floattest fix16 / float (ms) | 14 / 108 | 45 / 332 | 48 / 332 | 3.2 / 3.1× |
| benchk fib / loop / array / div (ms) | 13 / 14 / 14 / 19 | 12 / 11 / 17 / 14 | 13 / 13 / 16 / 14 | 0.92 / 0.81 / 1.19 / 0.72× |
| smp -w 0 50 blocks | 667 | 725 | 503 | 1.09× |
| smpbench single (ms) | 45 | 45 | 38 | 1.00× |
| piperace 1×64 KiB (ms / 结果) | 80 / ok | 79 / ok | 81 / ok | ~0.99× |
| swcost getpid / yield (ns) | 4.94k / 26.9k | 4.99k / 27.1k | 6.9k / 38.5k | ~1.0× |

\* 旧 RV32 基线是 RP2350 Hazard3 @150 MHz 上的历史真板日志
（`build/tmp-size/hwlog/rpi-pico2-rv32-smp-*`）；本轮按用户要求在 C6
@160 MHz 上测，不把跨板绝对 ms 直接相减；用「相对同板 clang 的比值」
和归一化趋势对比。`bench` 的 b-word 行本轮 clang 8–9 ticks，取 8.7。

自动 RVC 页内填充验证（2026-12-20，C6 COM11，commit `c0cf6e2`）：用
`-target esp32c6` 默认编译并上传 `/bin/auto_*`，9 个程序全部保留 RVC、
无整程序回退，运行/校验和/CRC 全部通过；`.tos` 大小：bench 2400、
mbench 5624、floattest 6353、smpbench 3200、piperace 3659、swcost 1882、
smp 3613、benchk 2061、coremark 13523 B（旧 no-rvc 对应 2921/6850/7642/
3876/4482/2357/4374/2461/15886 B）。计时：coremark 8050 ticks、bench
83/24/83、mbench 34/18/35 ms、floattest 45/339 ms、benchk 13/11/16/14 ms、
smp 713-717 blocks、piperace 93 ms（ok）、swcost ~5.0k/27.0k ns。
另用同一模式编译的 csc/rcc/rvm 在 C6 上运行 `csc state.c` -> `rvm` ->
`rcc` -> 本地 ELF 输出 `turns=8/sum=10/readsum=405`，证明大程序页填充
正确。C6 `accept.py --no-reset` 复跑 48/48 PASS。

最终提交 `98492ee` 的 C6 复核（`-target esp32c6 -O2`，页内填充保留 RVC，
只上传 `.tos`）：coremark 7936 ticks（CRC `d340`；clang 2163）、bench
83/23/83、mbench 34/17–18/35 ms、floattest 46/333 ms、benchk 13/12/16/13–14 ms、
smp 718–722 blocks、smpbench single 45 ms、piperace 97 ms（ok）、swcost
~5.0k/27.1k ns；9 个 `.tos`：coremark 13312、bench 2362、mbench 5521、
floattest 6185、smpbench 3177、piperace 3622、swcost 1915、smp 3582、
benchk 2050 B。64 程序体积见 §0 第 6 条与验收卡。

### 1.3 正确性验证状态

- QEMU（本轮最终代码）：`toscc-compile-all.py`（rv32/arm 各 53/53
  顶层 + 11/11 目录）、`toscc-diff.py --arch all`、`toscc-user.py`、
  `toscc-regress.py`、`toscc-behavior.py --arch all` 全部 PASS；
  根仓库与 `goc32`/`native32` 单测、`go vet` PASS。详见验收卡。
- 真板功能：ARM RP2350 上 toscc 程序的 `coremark` 校验通过、
  `mbench selfcheck ok`、`floattest` 正常、`bench`/`benchk` 校验和
  与 clang 一致、`piperace` 64 KiB 完整校验通过；RV32 C6 同样全部
  校验通过（`piperace` 在单核上也能完整验证）。
- C6 `scripts/esp-c6/accept.py -p COM11 --no-reset` 已复跑 **48/48 PASS**。
- **NOT RUN**：ARM/RV32 全量 T4 soak、内核/文件系统压力、RP2040
  Thumb-1 真板本轮未测。

## 2. 体积全量对比（64 个用户程序）

口径：53 个顶层 `user/*.c`（含 `main`）+ 11 个目录程序
（`coremark/cpuprobe/csa/csc/msh/pvm/py/rcc/rvm/sh/tools`）；
全部用 `toscc -target rv32|arm -tos . [-O2|-Oz]` 与 clang `-O2` 编译
同一源码。`.tos` 为 LZ4TOS 容器文件字节数，raw 为未压缩 ELF 字节数。
（完整逐程序 64 行表见 §6；clang 数据来自同树既有 `clang_sizes.json`，
本轮未改 clang 工具链/源码。）

| 汇总 | toscc 旧 O2 | toscc 本轮 O2 | clang O2 | 本轮 toscc 相对 clang |
|---|---:|---:|---:|---:|
| RV32 `.tos`（64 程序合计） | 341,148 | 338,665 (−0.7%) | 301,323 | +12.4% |
| RV32 raw ELF 合计 | 542,944 | 527,432 (−2.9%) | 410,672 | +28.4% |
| ARM `.tos` 合计 | 375,577 | 361,395 (−3.8%) | 357,366 | +1.1% |
| ARM raw ELF 合计 | 614,872 | 586,600 (−4.6%) | 470,560 | +24.7% |

- `-Oz`：RV32 本轮 `.tos` 338,443 / raw 524,856（旧 340,875/540,768）；
  ARM 的 O2 与 Oz 相同（`arm.go` 当前未按 size level 区分展开策略）。
- 上表是通用 `-target rv32` 默认 RVC 编译（QEMU/TOR 等不按页拆 RX 的目标）。
  `esp32c6`/`rp2350rv` 现在通过链接器页内 2 字节 `c.nop` 填充保留 RVC
  （仅每处跨页 +2 B），不再把整个程序退回 `-no-rvc`；因此上表体积与
  硬件部署体积基本一致（差异仅填充字节）。
- 最大下降程序：ARM `csc` −2,498 B（raw −5,760）、`rcc` −1,700 B、
  `sh` −1,672 B；RV32 `rcc` −1,400 B、`csc` −830 B、`rvm` −541 B。
- 最大回退：RV32 `py` +762 B（raw +1,584）、`csa` +277 B
  （raw 反而 −1,728）、`tools` +242 B；多为新 pass 后代码布局变化/对齐，
  需要 P1 体积专项分析。
- 结论：ARM `.tos` 已基本追平 clang O2（+1.1%），但 **raw ELF 普遍
  比 clang 大 25–28%**，说明差距主要来自链接后节区对齐、重定位/符号表、
  `.rodata`/字符串池与可裁剪项，而非单纯指令数；RV32 `.tos` 仍多 12%，
  需要同时压指令/常量池/对齐。

## 3. 本轮已落地的优化（工作树）

- `ir.go`：`ParseModule` 增加直接 alloca load 转发、短路布尔线程化、
  重复 CSE/GVN/LICM/fold/mem2reg/dce 流水线；新增 `ParseModuleWithLICM`
  让 ARM 可选择关闭 LICM（避免循环外提造成的 ARM 退化）。
- `forward.go`：must-analysis 从 bottom 改 top 乐观初始化 + 迭代收敛，
  修复循环内 alloca load 不转发；带单测。
- `ir_bool.go`：短路条件布尔临时 alloca 的 CFG 线程化，删除 join block；
  带单测。
- `ir_licm.go`：自然循环检测 + 循环不变量/未写 direct-alloca load 外提；
  对超大 switch/VM 主循环（rvm 栈帧暴涨问题）加规模上限；带单测。
- `sextload.go`、`rv32.go`：`sext(load i8/i16)` 融合为 `lb/lh`。
- `allocas.go`：按循环加权选择热 alloca/参数（cycle block 权重 8）；
  支持 1/2/4 字节标量 alloca；`planSSARegs` 给跨块热 SSA 值分配
  未用 callee-saved 寄存器；`analyzeAllocas` 排除 1–3 字节 struct/union
  被当成标量寄存器。
- `ssa_alloc.go`：允许块内标量 subword/cast 值进寄存器；call-safe
  扩展 unused callee-saved；**保留 `moveUses == 0` 跳过策略**（回退
  全分配实验），并跳过 phi 输入（含单块回环 phi）防止区间回收错误。
- `arm.go`：新增 ARM `paramReg` 参数寄存器分配；subword store 归一化；
  `loadAggWord` 读取 `paramReg`；`armPeepholeRet`/`armFoldToFixpointRet`
  接入返回值存活保护。
- `peephole.go`：`rv32VolatileReg` 扩展 a0–a7；`rv32ReadBeforeWrite`
  对 call 隐式参数做 `canonReg(q0/q1)`；返回值寄存器跨标签存活保护。
- `peepholethumb.go`：修复 `mov r0, rX` 折叠破坏返回值的 `piperace`
  问题；新增 `armReturnValueLive` 和回归单测。
- 新增/更新测试：`ir_licm_test.go`、`ir_bool_test.go`、
  `arm_return_test.go`、`opt_tests_test.go`、`forward_test.go` 等。
- 硬件测试资产（本地 `build/tmp-size/new-hw/`，不提交）：
  `measure_new_hw.py` 可重复跑上述 RP2350/C6 真板基准。

## 4. 下一步路线图（按优先级）

### P0-1 ARM 代码生成追平（当前最大差距：CoreMark 9.97×）

**第 3 轮进展（`98492ee`）**：块内 r2/r12/r3 池、r4 第 8 局部、直接分支/CBZ、
GEP 偏移/load-home/复制/MLA/3 操作数位运算/`ldrsb/ldrsh`、布尔边值传播已落地；
CoreMark 19985 ticks（对 clang 9.97×，较上轮 11.9× 改善），bench 2.1–2.6×，
mbench 1.5–2.1×，floattest 2.2/3.5×，benchk array 3.6×；64 程序 ARM `.tos`
已比 clang 小 3.3%。LICM 重测仍使 bench/benchk/memset 回退，继续关闭。

**现状/剩余**：ARM 仍是栈机式 slot 分配；r4–r11 之外没有跨块 SSA/phi 寄存器
分配，跨块循环变量与矩阵/列表临时仍靠帧槽；CoreMark 的矩阵/列表/状态机与
clang 相比热点指令/分支仍偏多。bench 2.1×、mbench memset/memmove 1.5–2.1×、
floattest 2.2/3.5×、benchk array 3.6×。

**做法**：
1. 给 ARM 做类似 `planSSARegs` 的跨块 SSA callee-saved 寄存器分配
   （先做只用剩余 r8–r11/r5–r7 的保守版本），把循环不变量/归纳变量
   从栈槽提升到寄存器；为 ARM 重新打开 LICM，并用真板回归确认
   `mbench memset`/`benchk array` 不回退（本轮因无 SSA 寄存器而导致
   这两项回退，已用目标开关临时关闭）。
2. 把 RV32 已经有效的循环优化同步到 Thumb-2：`armHoistLoopConstants`
   条件扩展、`armPointerizeLoops` 覆盖更多数组/结构体寻址、强度削减
   与指针化在 CoreMark/bench/benchk 上的实测调参。
3. 逐函数对比 clang `-O2` 汇编，优先消除循环内重复 load/store、重复
   `lsr/lsl`、重复地址计算和冗余 mov；给 ARM 增加类似 `armFoldCopies`
   的 copy/coalesce 规则时补 `armReturnValueLive` 类保护。
4. 目标（RP2350 ARM，对同板 clang -O2）：CoreMark 差距从 9.97× 继续降到
   ≤4×；bench ≤1.5×；mbench ≤1.8×；floattest ≤2×；`benchk array`
   ≤1.5×。每步必须：T0 + toscc-diff/behavior 全过 + RP2350 真板复测。

### P0-2 RV32 性能剩余差距（CoreMark 3.69×、floattest 3.2×、bench 1.9–2.7×）

1. **CoreMark/循环体**：分析新版 CoreMark 汇编与 clang 差距热点（链表、
   矩阵、状态机）；补 RV32 的块间/循环寄存器分配、循环版本化、更多
   寻址模式融合和分支布局；避免重新引入全局 moveUses=0 分配导致的
   array 回退，改为只对「高权重循环块 + 有多次 use」的值分配。
2. **软浮点/floattest**：`fix16`/`float` 差距来自 softfloat 调用约定、
   传参/返回、临时 spill 与 Q16.16 运算序列；优化 softfloat32.c 的
   内联边界/调用开销与 RV32 浮点强度削减，目标 fix16 ≤1.8× clang、
   float ≤1.6× clang。
3. **bench/memcpy**：字节/字循环继续做范围检查消除、指针化、展开与
   循环内常量提升；目标 bench a1/a2 ≤1.3×、b-word ≤1.5×、mbench
   memcpy/memmove ≤1.2×。
4. **验证**：每轮在 C6 上跑 coremark/bench/mbench/floattest/benchk/
   piperace；QEMU 差分与行为门禁全过。

### P0-3 正确性与回归门禁

- 保持本轮新增单测，并把真板发现的三类问题固化为回归：
  1) ARM `r0` 返回值跨 store/call/标签存活；2) RV32 `q0/q1` 与 a4/a5
  别名在 call 参数/peephole 缓存中的语义；3) `loadAggWord`/cast 必须
  走 `paramReg`。
- 任意 peephole/fold/寄存器分配改动必须同时满足：
  `toscc-diff --arch all`、`toscc-user`、`toscc-regress`、
  `toscc-behavior --arch all` 与 `native32` 单测；不得用跳过/删除测试
  换绿；新增 golden 期望前先确认语义变化。
- 补一个可重复的随机/差分 C 程序生成回归（尤其结构体返回、短路条件、
  `char/short` 截断、循环 phi、嵌套 switch），在 QEMU rv32/arm 跑并
  与 clang 逐行比对输出。

### P0-4 RV32 自动 RVC + 4 KiB 跨页回退（已完成：页内填充保留 RVC）

**已完成（commit `18ba6b6` + `c0cf6e2`）**：
- `goc32/internal/ld/link.go` 的 `padRV32Pages` 在文本布局/调用松弛
  收敛后扫描每个可执行段：识别 16/32 位指令以及 8 字节 auipc+jalr
  对（按 reloc 类型避免拆开 8 字节对），若指令区间跨 4 KiB 页，则在
  其前插入 2 字节 `c.nop`，并把同段内所有 reloc.Off 与符号 Value
  同步后移；外层布局循环迭代到 layout/relax/pad 均收敛。
- `-target esp32c6` 与新增 `-target rp2350rv` 默认开启 `PadPages`；
  `-rvc-fallback` 可对任何 RV32 目标开启；`-target rv32` 保持
  QEMU/TOR 原有 RVC 行为，`-no-rvc` 仍可强制关闭 RVC。
- 保留安全兜底：链接后 `rv32CodeStraddle` 再次检查，若仍检测到跨页
  （理论上不会）则清空帧/堆状态并自动以 `-no-rvc` 重新编译。
- 单元测试：`goc32/rvc_test.go`（跨页检测/目标策略）、
  `goc32/internal/ld/link_test.go:TestRV32PagePadding`（验证插入
  `c.nop` 后指令/符号前移 2 字节、输出 ELF 正确）。
- C6 真板结果：9 个 `-O2` 基准全部保留 RVC、无回退且运行正确；
  `.tos` 相对旧 no-rvc 小 15%–18%（mbench 5624 vs 6850、
  smpbench 3200 vs 3876、piperace 3659 vs 4482、smp 3613 vs 4374、
  swcost 1882 vs 2357、coremark 13523 vs 15886、bench 2400 vs 2921、
  floattest 6353 vs 7642、benchk 2061 vs 2461）；toscc 编译的
  csc/rvm/rcc 也在 C6 上跑通完整 state 链路；accept 48/48 PASS。

**后续可选优化**：
- 当前每处跨页插入 2 字节，代码体积增量极小（约每 4 KiB 最多 2 B）；
  可进一步在汇编/寄存器分配阶段用 NOP 调度避免插入或把 `c.nop`
  替换为有用的填充（如对齐函数入口），但已不再需要整程序回退。
- 真板（C6）RVC 计时与 no-rvc 基本一致、个别略慢（piperace 93 vs
  79 ms / coremark 8050 vs 7977 ticks）；若某些程序明确追求速度可在
  `-target rp2350rv`/`esp32c6` 上选择 `-no-rvc`，体积优先时保持默认 RVC。

### P1-1 体积专项（raw +25–28%，RV32 .tos +12%）

1. 对比 clang 与 toscc 的 ELF 节区/符号表/重定位大小（`.text`、
   `.rodata`、`.data`、`.note`、对齐填充），先查清楚 raw ELF 差 25%
   的来源；优先做：
   - 字符串常量池去重/合并（重复 `printf` 格式串、`.const.*` 段合并）；
   - 节区/段合并与对齐收紧（4/8 字节边界按目标对齐，不额外填充）；
   - 链接期裁剪未引用 static/helper（gc-sections / DCE）、共享运行时
     按需链接（当前每个 `.tos` 链接的公共 libc/softfloat 代码重复）；
   - 函数内联阈值按 size level 调整，默认 `-O2` 避免无脑展开导致
     `.text` 膨胀；`-Oz` 要有明显体积收益（ARM 当前 O2/Oz 相同）。
2. 目标（64 程序合计）：RV32 `.tos` 差距 ≤5%、raw ≤15%；
   ARM raw ≤15%；`-Oz` 比 `-O2` 至少小 5%（指令/池/对齐合计）。
3. 每轮记录 `.text`、raw ELF、LZ4TOS `.tos`、运行时间四列，避免
   「压了 `.text` 但 LZ4 变差」。

### P1-2 寄存器分配与 IR 质量

- RV32：把 block-local 分配启发式改为基于块权重/循环深度与 use 位置；
  评估对 `moveUses==0` 值仅在循环块/多 use 时分配；补 phi/循环回边
  live-range 保守处理（本轮已修 phi 输入跳过）。
- ARM：先做 P0-1 的跨块 SSA 寄存器 + LICM；补 ARM copy coalescing/
  寄存器重命名，减少 `mov`/`ldr` 往返；评估 `planParamRegs` 在更多
  程序上的真实收益（本轮 ARM `bench` 79→80 ms 与旧基线相当，但
  `piperace` 必需；需在 ARM 真板按程序统计）。
- IR：增强 `InlineSmall`（多 call-site 小函数）、常量折叠/GVN、跨块
  DSE、switch/条件分支降级、数组边界与索引强度削减；所有 IR pass
  都要按目标（ARM 无 LICM/SSA 寄存器时）做真板回归，避免像本轮
  LICM 一样在 ARM 退步。

### P1-3 软浮点与运行时

- 优化 `user/softfloat32.c` 在 toscc 下的热点（当前 RV32 float 332 ms vs
  clang 108 ms，ARM 416 vs 112；fix16 也 ~3×）。先定位是调用约定、
  参数复制还是具体算子慢，再针对性改内联/寄存器使用。
- `memset/memcpy/memmove` 的字节/字循环（lib.c）在 RV32/ARM 上分别
  与 clang 差 1.6×/3.4×，检查编译器对 `volatile`/别名/循环的生成；
  源码侧可增加对齐分支与字尺寸快路径，同时保留 toscc 优化空间。

### P2-1 真板基准与持续测量

- 把本轮本地 `build/tmp-size/new-hw/measure_new_hw.py` 等脚本整理成
  仓库可复现脚本（带端口/board/镜像参数，默认 ARM RP2350 COM10、
  RV32 C6 COM11），放到 `scripts/bench/` 或 `scripts/`，每次优化跑
  固定程序集并输出 JSON/摘要到 `docs/acceptance/`；不提交原始大日志。
- 基准集稳定版本：CoreMark 1000、bench 4096×256、mbench 4、floattest、
  benchk（`bench/clang/benchclang.c`）、smpbench、piperace、smp、
  swcost、swcost；体积跑全量 64 程序。
- 目标：每轮优化记录「真板 ms/ticks、clang 比值、64 程序 `.tos`/raw」，
  不再用 QEMU 速度数据做结论。

### P2-2 Thumb-1（RP2040）与其它目标

- 本轮未刷 RP2040 真板，Thumb-1 的 LICM/跨块寄存器分配/指针化/展开
  仍为 `NOT RUN` 状态；在 P0-1/P1-1 完成后按 `scripts/rp2040/accept.py`
  补 RP2040 真板（USB CDC）门禁。
- 保持 C3/C6/P4 等目标只在有板时做 T3；无板明确写 `NOT RUN`。

## 5. 每轮执行的验证矩阵（沿用 AGENTS.md）

```powershell
# T0
go build ./...; go vet ./...; go test ./... -count=1
cd goc32; go test ./... -count=1; cd internal/native32; go test . -count=1; cd ../..
gofmt -l <modified .go files>
python scripts/toscc-compile-all.py --keep-log
python scripts/toscc-diff.py --arch all --keep-log
python scripts/toscc-user.py --keep-log
python scripts/toscc-regress.py --keep-log
python scripts/toscc-behavior.py --arch all --keep-log

# 真板 ARM（RP2350 Pico 2 ARM 单核镜像 rpi-pico2，COM10）
#   仅首次/必要时刷 build/tinyos-rpi-pico2.uf2；随后只 tos deploy 上传
python build/tmp-size/measure_new_hw.py COM10 arm-toscc tu
python build/tmp-size/measure_new_hw.py COM10 arm-clang cl

# 真板 RV32（ESP32-C6，COM11；不重刷）
python build/tmp-size/measure_new_hw.py COM11 c6-toscc tu
python build/tmp-size/measure_new_hw.py COM11 c6-clang cl
# C6 硬件编译用 -target esp32c6（默认 4 KiB RVC 自动回退），或
# -target rp2350rv；-target rv32 默认保留 RVC，可加 -rvc-fallback 开启回退。
# 需要登记 C6 全量验收时另跑：
python scripts/esp-c6/accept.py -p COM11 --no-reset

# T1（目标/构建变更时）
go run ./cmd/tos build all
```

## 6. 附录：64 个用户程序完整体积（本轮 `-O2`）

口径：`.tos` 为 LZ4TOS 容器字节数（含 28 B 头）；raw 为未压缩 ELF 字节。
所有 64 个程序（53 顶层 + 11 目录）均在表中。

| program | RV32 toscc O2 .tos | RV32 toscc O2 raw | RV32 clang O2 .tos | RV32 clang O2 raw | ARM toscc O2 .tos | ARM toscc O2 raw | ARM clang O2 .tos | ARM clang O2 raw |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| adc | 2203 | 2972 | 1787 | 2246 | 2234 | 2864 | 2491 | 3136 |
| bench | 2400 | 3044 | 1722 | 2182 | 2836 | 4116 | 2860 | 3408 |
| coremark | 13509 | 21732 | 10157 | 12454 | 14250 | 22440 | 15799 | 18944 |
| cpuprobe | 1162 | 1376 | 1047 | 1318 | 1362 | 1620 | 1319 | 1600 |
| crash | 478 | 528 | 483 | 710 | 597 | 680 | 464 | 672 |
| csa | 30383 | 48044 | 35990 | 50662 | 33365 | 62292 | 32314 | 40752 |
| csc | 48261 | 82488 | 47850 | 64102 | 52882 | 99632 | 53031 | 68432 |
| deep | 642 | 760 | 545 | 742 | 515 | 556 | 548 | 752 |
| dhcp | 690 | 788 | 604 | 886 | 860 | 1032 | 686 | 944 |
| dma | 1828 | 2660 | 1463 | 1862 | 1806 | 2348 | 2525 | 3104 |
| edit | 6252 | 8868 | 5048 | 6742 | 6970 | 10880 | 8025 | 9712 |
| fb | 4305 | 5860 | 3315 | 3958 | 4567 | 5940 | 4911 | 5872 |
| floattest | 6353 | 8136 | 4199 | 4758 | 6815 | 9684 | 5791 | 6896 |
| fsbench | 2075 | 2844 | 1586 | 2006 | 2111 | 2700 | 2306 | 2912 |
| gpio | 3849 | 5820 | 3196 | 4438 | 4199 | 6164 | 4515 | 5920 |
| hello | 829 | 928 | 778 | 1030 | 1052 | 1200 | 989 | 1216 |
| hello_printf | 1507 | 2164 | 1250 | 1622 | 1594 | 2080 | 1897 | 2448 |
| help | 2440 | 3240 | 2356 | 3270 | 2951 | 4040 | 2569 | 3360 |
| hold | 413 | 476 | 423 | 614 | 379 | 408 | 467 | 672 |
| host | 696 | 800 | 638 | 870 | 796 | 956 | 647 | 864 |
| http | 769 | 892 | 697 | 934 | 883 | 1048 | 708 | 944 |
| i2c | 3131 | 4296 | 2842 | 3478 | 3245 | 4256 | 3515 | 4368 |
| kthreadtest | 427 | 472 | 432 | 662 | 532 | 612 | 420 | 640 |
| lcdconsole | 1901 | 2716 | 1516 | 1990 | 2050 | 2836 | 2324 | 2944 |
| ls | 3388 | 4496 | 2646 | 3238 | 3568 | 5000 | 3549 | 4288 |
| mailtest | 435 | 480 | 439 | 662 | 541 | 620 | 430 | 640 |
| mbench | 5639 | 7908 | 3534 | 4486 | 6019 | 8588 | 6994 | 8784 |
| mem | 1837 | 2148 | 1343 | 1654 | 2049 | 2620 | 1830 | 2128 |
| msh | 6944 | 9992 | 5416 | 6566 | 7490 | 12640 | 6760 | 8176 |
| net | 581 | 648 | 607 | 854 | 678 | 812 | 578 | 816 |
| ping | 767 | 920 | 715 | 966 | 885 | 1076 | 756 | 992 |
| pio | 426 | 468 | 434 | 662 | 527 | 608 | 416 | 640 |
| piperace | 3675 | 5176 | 2700 | 3254 | 3816 | 5608 | 3893 | 4752 |
| prodcons | 426 | 468 | 432 | 662 | 527 | 608 | 420 | 640 |
| prot | 1181 | 1420 | 964 | 1318 | 1260 | 1532 | 974 | 1248 |
| pvm | 13639 | 24288 | 11068 | 14806 | 13180 | 23520 | 9807 | 11584 |
| pwm | 2310 | 3220 | 1854 | 2358 | 2479 | 3248 | 2681 | 3360 |
| py | 39765 | 68520 | 28775 | 40998 | 41413 | 73184 | 34921 | 45712 |
| rawsink | 1969 | 2732 | 1615 | 2006 | 2095 | 2652 | 2331 | 2912 |
| rcc | 35016 | 52360 | 43188 | 69766 | 36800 | 58624 | 42622 | 74448 |
| reboot | 435 | 496 | 425 | 646 | 544 | 620 | 417 | 624 |
| reloc | 1135 | 1316 | 918 | 1190 | 1284 | 1548 | 1157 | 1424 |
| rgb | 1351 | 1760 | 1216 | 1702 | 1681 | 2304 | 1324 | 1744 |
| rselftest | 465 | 528 | 472 | 710 | 590 | 680 | 459 | 672 |
| rvm | 15409 | 32164 | 9441 | 11398 | 15827 | 29580 | 10811 | 13008 |
| samp | 1638 | 2280 | 1346 | 1718 | 1700 | 2188 | 1956 | 2512 |
| screen | 4770 | 7660 | 3816 | 5126 | 5371 | 8048 | 4795 | 6192 |
| sh | 14540 | 21968 | 11943 | 14342 | 15222 | 24404 | 16199 | 19584 |
| sleep | 912 | 1068 | 637 | 918 | 1427 | 1848 | 619 | 864 |
| smp | 3619 | 5200 | 2735 | 3334 | 3724 | 5192 | 4278 | 5536 |
| smpbench | 3229 | 4708 | 2473 | 2998 | 3245 | 4404 | 3493 | 4928 |
| spi | 3024 | 4276 | 2366 | 3046 | 3177 | 4336 | 3511 | 4384 |
| spin | 1488 | 2152 | 1310 | 1718 | 1560 | 2040 | 1991 | 2576 |
| splash | 1163 | 1540 | 1030 | 1606 | 1326 | 1824 | 1162 | 1712 |
| stk | 682 | 840 | 584 | 838 | 559 | 648 | 605 | 848 |
| swcost | 1884 | 2692 | 1508 | 1926 | 1932 | 2496 | 2242 | 2848 |
| threadbench | 455 | 504 | 464 | 694 | 561 | 644 | 448 | 672 |
| tools | 14201 | 20456 | 12023 | 15382 | 14725 | 22068 | 15391 | 18768 |
| top | 2466 | 3408 | 1947 | 2390 | 2565 | 3620 | 2782 | 3408 |
| uart | 2291 | 3152 | 1890 | 2342 | 2348 | 3036 | 2725 | 3328 |
| wheap | 2364 | 3248 | 1675 | 2086 | 2391 | 3164 | 3231 | 3968 |
| wificonn | 778 | 940 | 720 | 982 | 915 | 1112 | 794 | 1040 |
| wifiscan | 555 | 644 | 523 | 790 | 672 | 836 | 517 | 784 |
| xfer | 5310 | 7284 | 4207 | 4998 | 5871 | 8636 | 6376 | 7504 |
