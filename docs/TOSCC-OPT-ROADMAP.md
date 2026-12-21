# toscc / native32 优化路线图（2026-12-21 实测版）

> 范围：Go 实现的 TinyOS 用户态 C 编译器 `toscc`（`goc32/`，后端在
> `goc32/internal/native32/`），覆盖 RV32 与 ARM Thumb-1/Thumb-2。
> 本版取代 2026-12-18 的旧路线图，数值来自 2026-12-20 至 2026-12-21 真板实测。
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

## 0b. 本轮结论（2026-12-21，RV32 池槽 DSE + 指令计数基线）

本轮没有真板（COM10/COM11 都未连接），因此改用**确定性指令计数**作为代码质量的
量化依据，并据此判断每个改动的去留。指令数与周期数不同源，不能替代 §1 的
tick 表，但同一份源码、同一个 QEMU，两条路径的比值是可比的，而且完全不依赖板子。

1. **测量链路（新增，可复用）**：QEMU `-icount shift=0,align=off,sleep=off`
   下 1 条指令 = 1 ns 虚拟时间，而 CoreMark 端口用 `clock_ms()`
   （`user/coremark/core_portme.c`），所以 guest 毫秒数 / 1e6 = 执行过的指令数。
   `build/opt/cm_pair.py` 一次 boot 内先后跑 clang 版 `/bin/coremark` 与
   toscc 版 `files.local/bin/cm_tu`，同时比对四组 CRC。本轮基线
   （100 迭代，rv32im，两边同为 `-O2`）：

   | 目标 | clang | toscc | 比值 | CRC |
   |---|---|---|---|---|
   | rv32（QEMU virt） | 26 ms | 78 ms → **76 ms** | 3.000× → **2.923×** | 四组全等 |
   | arm（QEMU mps2-an385） | 24 ms | 60 ms | 2.500× | 四组全等 |

2. **一条被测量否掉的路（勿重复）**：跨块 load CSE + store→load 转发
   （`ir_memcse.go`，基于前驱表交集的 available-definitions 数据流）。IR 指令数
   确实下降（`core_state_transition` 207→182），但 rv32 CoreMark **78→94 ms
   （+20%）**：更少的 load 换来了更多的寄存器拷贝与更大的帧（ARM 上帧 40→64 B、
   保存寄存器 5→11 个）。与 §0 里 LICM 类改动同一模式，已回退，未提交。

3. **本轮落地（RV32）**：
   - `rv32DropPoolStores`：ARM 早就有 `armPoolDSE`（按汇编 CFG 求活跃性），
     RV32 一直没有。RV32 的 per-block 池槽被所有块复用，主 peephole 的
     "这个偏移有没有被读过"是**全函数**判断，于是每个块里死掉的池槽
     store 都被保留。现在 emitter 给池槽 store 打 `# goc32pool`，peephole 做
     单块反向扫描（只在**分支目标标签**处重置，合成标签仍然贯穿；`call`
     不结束块，被调方看不到调用者的帧）。矩阵函数 782→734 条静态指令。
   - `rv32FoldSelfUpdate`：`mv d, s` + `op d, d, ...`（原地更新）合并为
     `op d, s, ...`。这是 emitter 把 cast/掩码结果物化到 home 寄存器再原地
     运算留下的拷贝；被删除的寄存器紧随其后被重定义，因此即使它 live-out
     也安全。`core_state_transition` 174→167 条。
   - CoreMark 78→76 ms（−2.6%），CRC 与 clang 逐位相同；
     `toscc-behavior.py --arch rv32` 全 PASS，`toscc-compile-all.py`/
     `toscc-user.py` 双架构 PASS。

4. **剩余 2.9× 的静态证据**（同一份产物直接数指令，见 `build/opt/`）：
   - `matrix_mul_matrix` 内层 27 条/MAC，clang 8 条。逐条看：`lw/sw` 槽流量
     8 条、`mv` 2 条、地址链 `i*N+k` → `slli` → `add` 每次重算 6 条、
     累加器 `lw`+`sw` 2 条、循环自增 5 条。
   - `core_state_transition` 每字符 ~18-20 条，clang ~7 条：状态分派是 6 条
     线性比较链（二叉决策树已试过，§0 记录为回退），另有 2 条 `mv` 拷贝。
   - 根因排序：①只有 `q0/q1` 两个 scratch，值只能落槽（`planBlockAlloc`
     只覆盖块内、且把 `phi` 排除在外，累加器因此每轮 `lw`+`sw`）；
     ②没有归纳变量强度削减，`a[i*N+j]` 的地址每次重算（`rv32_ptrloop.go`
     只认"单下标 + 全局基址"的形状）；③home 之间的 `mv` 拷贝（循环携带量的
     phi 与 regVar 落不同寄存器）。这三件事都不是 peephole 能补的，需要
     动 `planSSARegs`/`planBlockAlloc` 与 IR 层 LSR。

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

7. **ARM P0-1 第四轮（`1e5c663`，2026-12-20）**：
   - CoreMark 19985 → **17152 ticks**（52 → 58 it/s，约 −14.2%；对 clang 2005 为 **8.55× 慢**）；
     `bench` 65/18/65 持平；`mbench` 37/18/42–43 ms（memcpy −2 ms、memmove −2 ms，memset +1–2 ms）；
     `floattest` 42/389 → 38–39/376 ms；`benchk` loop 16 → 15 ms、array 32 ms 不变；
     `smp` 878–884 blocks（上轮同场 869–879）；`piperace` 同场 r3/r4 均 86–87 ms（ok）。
   - 64 程序：ARM `.tos` 345696 → **346760 B**（+0.3%，布局/压缩噪声），raw 541580 → **539216 B**（−0.4%）；
     对 clang（357366 / 470560 B）为 **−3.0% / +14.6%**；RV32 本轮代码未变（`.tos` 331867、raw 516232）。
   - 改动：块内分配把空闲 callee-saved 寄存器用于 call/sdiv/64-bit/GEP 块并允许 select/cast；
     `sdiv/srem` 结果强制留 r0 以保住常量除法 magic 路径；跨块 SSA/phi 分配到剩余空闲
     callee-saved 寄存器且 phi 入口直接写寄存器；常量上界 ≤ 展开因子的循环不再盲目展开。
   - 试验未采用：允许驱逐冷 regVar 给跨块 SSA 时 `bench` a1 65 → 73 ticks 且 CoreMark 不变；
     ARM LICM 临时开启 CoreMark 17152 → 16065 ticks，但 `bench` 65 → 88、`mbench memset` 18 → 20、
     `benchk array` 32 → 37，继续关闭。下轮做统一加权寄存器预算/复制合并与 LICM 收益评估。

8. **ARM P0-1 第五轮（`2c05c4f`，2026-12-21）**：
   - `bench` a1/a2 **65 → 29–30 ticks**（−55%；clang 31，已快于 clang）、b-word 18 → 8（clang 7）；
     `benchk` array 32 → **8–9 ms**（clang 9）、loop 16 → **9–10 ms**（clang 9）、div 15 → **10 ms**（clang 33）、
     fib 13 持平；CoreMark 17152 → **17030 ticks**（58 it/s，对 clang 2005 为 8.49× 慢）；
     `floattest` 38–39/376 → 37/377 ms；`mbench` 39/18/42–43（memcpy 因函数布局 36–37→39，memset/memmove 持平）；
     piperace 同场 r4/r5 均 91–92 ms（ok）；`smp` 875–889（中位 880）。
   - 64 程序：ARM `.tos` 346760 → **346316 B**（−0.13%），raw 539216 → **543660 B**（+0.82%，展开指令增加但 LZ4 压缩后仍略小）；
     对 clang（357366/470560 B）为 **−3.1% / +15.5%**；RV32 未改代码生成（331787 / 516232 B）。
   - 改动：`armPoolDSE` 改为按汇编 CFG 活跃性删除块内池死 store（保留注解/异常寻址保守 pin），
     消除 inlined `copy_bytes` 每字节冗余 store；清理及池 DSE/fold 后重跑指针化与展开；
     `armPointerizeLoops` 写循环支持乘法临时与写值寄存器分离，统一 r0 累加并启用三寄存器 stmia/ldmia 分组。
   - 剩余：CoreMark 8.49× 慢、`floattest` 1.95/3.37×、`mbench` 1.86/1.64/2.05×、smp 1.07×；raw ELF +15.5%。
     下一步：函数/热循环对齐与布局稳定化（memcpy 36→39 的布局敏感）、统一加权寄存器预算 + LICM（需避免
     bench/memset/benchk 回退）、软浮点/mbench 内核与 32-bit 体积收敛。

9. **ARM P0-1 第六轮（`57b8ac7`，2026-12-21）**：
   - CoreMark 17030 → **15846–15847 ticks**（58 → 66 it/s，−6.9%；对 clang 2005 为 **7.90× 慢**）；
     `bench` 29–30/8/29–30 → **29/7/29–30**（b-word 8→7，clang 31/7/31）；
     `floattest` 37/377 → **34–35/371 ms**（clang 19/112）；
     `mbench` 39/18/42–43 → 39/18/43；`benchk` 保持 13/9–10/9/9–10；`smp` 中位 878（clang 823）；
     piperace 91 ms（ok）；`swcost` ~5.4–5.5k / 43.4k ns。
   - 64 程序：ARM `.tos` 346316 → **344752 B**（−0.45%，比 clang 小 3.53%），raw 543660 → **535980 B**（−1.41%，
     对 clang +13.90%）；RV32 未改代码生成（331905 / 516232 B，`.tos` +0.04% 属 map/布局噪声）。
   - 改动：`ParseModuleForTarget` 让 ARM 以 `hoistAllocaLoads=false` 启用 LICM（只外提纯 ALU/比较/转换/GEP）；
     Thumb-2 `emitICmp` 改发不透明伪指令 `goc32itset`，在全部 peephole/pool DSE/fold/unroll/cbz 后展开为
     `cmp/movw/it/movs`（汇编器新增 IT 编码）。修复直接发射 IT 时 peephole 把后续 `mov` 折入条件 `movs`
     导致 extended_ops float_test 哈希错误的回归，并新增对应单测。
   - 试验未采用：函数 `.balign 4` 对 memcpy/CoreMark 无变化、`.balign 8` 只增大 `.tos`；
     多调用点小函数内联 CoreMark 17029→16957 但 core_state_transition 218→406 行、`.tos` +63 B。
     剩余：CoreMark 7.90× 慢、`floattest` 1.82/3.31×、`mbench` 1.86/1.64/2.05×、smp 1.07×；raw ELF +13.9%。
     下一步：CoreMark 状态机/矩阵热循环的重复 load/store 与结构字段偏移折叠；softfloat/mbench 内核；
     热循环对齐/布局稳定化；继续压缩 raw ELF 与 `-Oz`。


10. **ARM P0-1 第七轮（`492143e`，2026-12-21）**：
   - CoreMark 15846–15847 → **15798 ticks / 66 it/s**（对 clang 2005 为 **7.88× 慢**）；
     `bench` 29–30/7–8/29–30 → **30/8/29 ticks**（clang 31/7/31；b-word 随 lib 布局 7–8 浮动）；
     `mbench` 39/18/43 → **23/16–17/28 ms**（clang 21/11/21，memcpy 1.10×、memset 1.45–1.55×、memmove 1.33×）；
     `floattest` 34–35/371 → 34/371 ms；`benchk` 13/9/8–9/10；`smp` 中位 884（clang 823）；
     piperace 90 ms（ok）；`swcost` ~5.5k / 43.3k ns。
   - 64 程序：ARM `.tos` 344752 → **343837 B**（−0.26%，比 clang 小 3.79%），raw 535980 → **534028 B**（−0.36%，
     对 clang +13.49%）；RV32 未改代码生成（331781 / 516232 B，`.tos` −0.04% 属 map/布局噪声）。
   - 改动：`armFoldAddrBases` 把 `adds/mov` 地址折叠扩展到多用途内存基址并带标志/活跃性保守检查；
     新增指针 `movs/subs/mov` 三连折叠与 `ldrb+uxtb` 冗余扩展消除；汇编器新增 Thumb-2 32 位 LDMIA/STMIA；
     memcpy/memmove 四字块折叠为 LDMIA/STMIA（写回去掉两次 `adds #16`，反向块保持先读后写重叠安全）；
     memset 四字存储循环折叠为 `stmia base!` 旋转循环。
   - 剩余：CoreMark 7.88× 慢、`floattest` 1.79/3.31×、`mbench` 1.10/1.45/1.33×、smp 1.07×；raw ELF +13.5%。
     下一步：CoreMark 状态机 switch 分支布局（状态 7 长比较链）、矩阵内层地址重复计算/累加器提升；
     软浮点与 mbench 内存带宽/展开；继续压缩 raw ELF 与 `-Oz`。


11. **toscc 第八轮（`a9dd076`，2026-12-21）**：
   - ARM CoreMark 1000：15798 → **6091–6092 ticks / 166 it/s（−61.4%）**；
     对 clang 2005/500 为 **3.04× 慢**（上轮 7.88×）；1000 迭代 6.1 s < 10 s
     故不打印 validated，另跑 2000 迭代 **12183 ticks / 166 it/s /
     Correct operation validated / CRC 0x4983**。C6 CoreMark 7935 → **6974–6975
     ticks / 166 it/s（−12.1%）**，对 clang 3.22× 慢。
   - `matrix_mul_matrix_bitextract` ARM 177→97 行、帧 192→72 B，内层消除
     `__aeabi_lmul` 与 64 位移位/掩码和大量 spill；ARM CoreMark `.tos`
     13500→13368 B，C6 13350→13165 B。
   - 其余 ARM 基准：bench 29/7/29–30、mbench 23–24/16/27–28 ms、floattest
     35/371、benchk 13/10/9/9–10、smp 中位 878、piperace 91 ms（ok）；
     C6 其余基准基本持平（piperace 113 ms 布局漂移）。
   - 64 程序：ARM `.tos` 343837 → **343670 B**（−0.05%，比 clang 小 3.83%），
     raw 534028 → **533900 B**（−0.02%，对 clang +13.46%）；RV32 `.tos`
     331781 → **331595 B**（−0.06%）、raw 516232 → **515944 B**（−0.06%）。
   - 根因/改动：C11 6.4.4.1 规定无后缀非十进制常量若不适合 int 但适合
     unsigned int（0x80000000..0xffffffff），类型是 unsigned int；原前端把
     它们一律当 8 字节有符号 long，导致 `bit_extract` 的 `0xffffffff << to`
     与后续乘法/掩码全变 i64。lexer hex/binary/octal 分支修正 Unsig，并新增
     `_Generic`/无 i64 IR 单测。
   - 下一步：CoreMark 已到 3.04×，继续做状态机 switch 比较链/矩阵内层地址与
     累加器；同时修复前端 `constExprType` 对无后缀 unsigned 字面量的宽度。


12. **toscc 第九轮（`6663a59`，2026-12-21）**：
   - ARM CoreMark 1000：6091–6092 → **5718 ticks / 200 it/s（−6.1%）**，对 clang
     2005/500 为 **2.85× 慢**（上轮 3.04×）；2000 迭代 `11436 ticks / 181 it/s /
     Correct operation validated / CRC 0x4983`；
   - C6 CoreMark 1000：6974–6975 → **6540 ticks / 166 it/s（−6.2%）**，对 clang
     2163/500 为 **3.02× 慢**；C6 `.tos` 13276 B；
   - 改动：共享 IR 新增 `foldRangeChecks`，把
     `(x>=LO)&(x<=HI)`（signed/unsigned、交换、ne/eq 0）折成
     `(uint32)(x-LO) <= HI-LO`；`InlineSmall` 允许 5–8 调用点 internal 微小
     helper（size<=16 且 size*n<=3*limit），让状态机内联 `ee_isdigit`；
   - 其他基准基本持平：ARM bench 29–30/7–8/29–30、mbench 24/17/28、floattest
     34–35/372、benchk 13–14/10/8–9/9、smp 中位 878；C6 主要指标持平（piperace 96）；
   - 64 程序体积上升：ARM `.tos` 343670 → **345273 B**（+0.47%，比 clang 小 3.38%）、
     raw 533900 → **538608 B**（+0.88%，对 clang +14.46%）；RV32 `.tos`
     331595 → **332583 B**（+0.30%）、raw 515944 → **517528 B**（+0.31%）。
     内联复制是主因（CoreMark ARM .tos 仅 +17 B，C6 +111 B）；下轮应限制为
     热循环块内调用点以回收大小。
   - 试验未采用：ARM switch 二叉决策树 CoreMark +48 ticks（6091→6139），
     已回退；LICM alloca-load 全量外提仍 6091→6384 ticks，继续关闭。


13. **toscc 第十轮（`6b29e82`，2026-12-21）**：
   - ARM CoreMark 1000：5718 → **5348 ticks / 200 it/s（−6.5%）**，对 clang
     2005/500 为 **2.67× 慢**；2000 迭代 `10696 ticks / 186 it/s /
     Correct operation validated / CRC 0x4983`；
   - C6 CoreMark 1000：6540 → **6011 ticks / 166 it/s（−8.1%）**，对 clang
     2163/500 为 **2.78× 慢**；2000 迭代 validated（12021 ticks / 166 it/s /
     CRC 0x4983）；C6 `.tos` 13085 B；
   - 改动：`InlineSmall` 后新增 `threadBoolPhis`：识别内联 tiny helper 留下的
     `phi [1,0]` + 截断/`icmp eq/ne 0`（及 xor true）条件菱形，把前驱 trampoline
     直接改投最终分支目标，删除不可达物化块，合并单前驱块；`ee_isdigit` 6 个
     内联点直接变成 `subs/cmp/bhi/bls`，`core_state_transition` ARM
     230→157 条指令、栈帧 104→40 B；
   - 其他基准基本持平：ARM bench 29/7/29–30、mbench 23–24/16/27–28、floattest
     35/371–372、benchk 13/10/9/9–10、smp 中位 879；C6 主要指标持平，
     piperace 104 ms 属布局漂移；
   - 64 程序体积下降：ARM `.tos` 345273 → **345200 B**（比 clang 小 3.40%）、
     raw 538608 → **538432 B**（对 clang +14.42%）；RV32 `.tos`
     332583 → **332436 B**、raw 517528 → **517272 B**；
   - 当前对 clang：CoreMark 2.67×（ARM）/2.78×（C6）；下一轮继续看状态机剩余
     分支/内存操作、list 归并排序与矩阵内层。


## 1. 真板实测环境与原始数据

### 1.1 ARM：RP2350 Pico 2（Cortex-M33 @150 MHz，单核 `rpi-pico2`）

- 镜像：`build/tinyos-rpi-pico2.uf2`，USB CDC console `COM10`。
  本次未刷写，镜像保持原单核 ARM；所有测试程序通过
  `tos deploy <x>.tos -port COM10 -remote /bin/<name>` 上传。
- 测试源码：`user/{bench,mbench,floattest,smpbench,piperace,swcost,smp}.c`、
  `user/coremark/`、`bench/clang/benchclang.c`（`benchk`）。
- 编译：
  - toscc：`-target rp2350 -no-build-defines -O2 -D TOS_KTHREADS
    -D TOS_PIO -D TOS_RIR -D TOS_USB_PUMP`；
  - clang：`go run ./cmd/tos deploy <src> -target rpi-pico2 -opt -O2`。
- 结果：

| 指标 | clang `-O2` | toscc 本轮 `6b29e82` | toscc 上轮 `6663a59` | 本轮 / clang |
|---|---:|---:|---:|---:|
| CoreMark 1000 ticks / it/s | 2005 / 500 | **5348 / 200** | 5718 / 200 | **2.67× 慢** |
| bench a1 / b / a2 (ms/ticks) | 31 / 7 / 31 | 29 / 7 / 29–30 | 29–30 / 7–8 / 29–30 | **0.94 / 1.00 / 0.94–0.97×** |
| mbench memcpy / memset / memmove (ms) | 21 / 11 / 21 | 23–24 / 16 / 27–28 | 24 / 17 / 28 | 1.10–1.14 / 1.45 / 1.29–1.33× |
| floattest fix16 / float (ms) | 19 / 112 | 35 / 371–372 | 34–35 / 372 | 1.84 / 3.31–3.32× |
| benchk fib / loop / array / div (ms) | 13 / 9 / 9 / 33 | 13 / 10 / 9 / 9–10 | 13–14 / 10 / 8–9 / 9 | 1.0 / 1.1 / 1.0 / 0.27–0.30× |
| smp -w 0 50 blocks | 823 | 874–884（中位 879） | 876–884（中位 878） | 1.07× |
| smpbench single (ms) | 29 | 29 | 29–30 | ~1.0× |
| piperace 1×64 KiB (ms / 结果) | 77（早期同场） | 94 / ok | 93–94 / ok | 同场持平* |
| swcost getpid / yield (ns) | 5.2k / 43.0k | 5.40–5.47k / 43.26–43.38k | 5.42k / 43.23–43.43k | ~1.0× |

\\* CoreMark 2000 迭代验证：10696 ticks / 186 it/s / `Correct operation validated` / CRC 0x4983。mbench/piperace 的 ±1–2 ms 属库/链接布局漂移。

### 1.2 RV32：ESP32-C6（160 MHz 单核，`esp32c6-generic`）

- 板子保持原 `esp32c6-generic` 镜像，未刷写；串口 `COM11`（UART0）。
  测试 `.tos` 通过 `tos deploy -port COM11 -remote /bin/<name>` 上传。
- 编译：
  - toscc：`-target esp32c6 -no-build-defines -O2 -D TOS_I2C -D TOS_PWM
    -D TOS_SPI`；clang：`go run ./cmd/tos deploy <src> -target esp32c6-generic -opt -O2`
    （coremark 用同源码既有 RV32 clang `-O2 rv32imac` 产物）。
- 结果：

| 指标 | clang `-O2` | toscc 本轮 `6b29e82` | toscc 上轮 `6663a59` | 本轮 / clang |
|---|---:|---:|---:|---:|
| CoreMark 1000 ticks / it/s | 2163 / 500 | **6011 / 166（CRC d340*）** | 6540 / 166 / d340 | **2.78× 慢** |
| bench a1 / b / a2 (ticks) | 44 / 8.7 / 44 | 83 / 24 / 83 | 83 / 23–24 / 83 | 1.9 / 2.8 / 1.9× |
| mbench memcpy / memset / memmove (ms) | 25 / 12 / 26 | 34 / 18 / 35 | 34 / 17–18 / 35 | 1.36 / 1.50 / 1.35× |
| floattest fix16 / float (ms) | 14 / 108 | 46 / 333 | 46 / 333 | 3.3 / 3.1× |
| benchk fib / loop / array / div (ms) | 13 / 14 / 14 / 19 | 13 / 11–12 / 16–17 / 14 | 13 / 12 / 16 / 13–14 | 1.0 / 0.8 / 1.1–1.2 / 0.7× |
| smp -w 0 50 blocks | 667 | 722–726（中位 726） | 720–724 | 1.09× |
| smpbench single (ms) | 45 | 45 | 45–46 | ~1.0× |
| piperace 1×64 KiB (ms / 结果) | 79–80 | 104 / ok | 96 / ok | 1.3×（布局漂移） |
| swcost getpid / yield (ns) | 4.94k / 26.9k | 4.99–5.12k / 27.0–27.1k | 5.00k / 27.0–27.1k | ~1.0× |

\\* `coremark` 1000 次迭代 6.01 s（<10 s），不打印 `Correct operation validated`，CRC 仍为 `d340`；2000 迭代 validated：12021 ticks / 166 it/s / CRC 0x4983。C6 9 个 `.tos`：coremark 13085、bench 2334、mbench 5493、floattest 6160、smpbench 3163、piperace 3597、swcost 1842、smp 3580、benchk 1978 B。
- `scripts/esp-c6/accept.py -p COM11 --no-reset`：**48/48 PASS**。

### 1.3 正确性验证状态

- QEMU（本轮最终代码 `6b29e82`）：`toscc-compile-all.py`（rv32/arm 各 53/53 顶层 + 11/11 目录）、
  `toscc-diff.py --arch all`（RV32 33 样例/99 对、ARM 33 样例/66 对）、`toscc-user.py`（rv32/arm 各 11 文件）、
  `toscc-regress.py`（rv32 8 + arm 3 artifact）、`toscc-behavior.py --arch all`（rv32/arm RIR+scripting）全部 PASS
  （本机 RV32 QEMU TCG 很慢，临时运行副本把 commandwait/timeout 调大；仓库脚本未改）；
  root/goc32/native32 `go build`/`go vet`/`go test -count=1` PASS；root 仅既有
  TestLittlefsImageRoundTrip skip（zig 缺失），无新增 skip（T1 build all 后复跑
  root -v 确认 mini ELF 测试均通过、仅剩该项环境 skip）；新增 ir_boolphi 单测 PASS。
- 真板功能：ARM RP2350 本轮 9 个 `-O2` 程序校验通过（CoreMark 1000 CRC d340、2000 validated CRC 0x4983）；
  RV32 C6 9 个程序同样全部校验通过（1000 与 2000 CRC/validated）；`scripts/esp-c6/accept.py -p COM11 --no-reset` 48/48 PASS。
- QEMU smoke 三目标 `SMOKE TEST OK`，`prot stack` expect 两项 PASS；`rselftest: FAIL`
  是既有 clang 镜像问题（`docs/OPEN-ITEMS.md` §63），与本轮 toscc 无关，不计 PASS。
- **NOT RUN**：ARM/RV32 T4 soak（10/30 分钟）、RP2040 Thumb-1 真板、RP2350 RV32 真板、
  ATK-DNRP2350AM/C3 真板；本轮未刷新任何板级镜像。

## 2. 体积全量对比（64 个用户程序）

口径：53 个顶层 `user/*.c`（含 `main`）+ 11 个目录程序
（`coremark/cpuprobe/csa/csc/msh/pvm/py/rcc/rvm/sh/tools`）；
全部用 `toscc -target rv32|arm -tos . [-O2|-Oz]` 与 clang `-O2` 编译
同一源码。`.tos` 为 LZ4TOS 容器文件字节数，raw 为未压缩 ELF 字节数。
数据来自本轮覆盖的 `build/tmp-size/toscc_sizes.json` 与同树 `clang_sizes.json`；
逐程序 64 行表见 §6。

| 汇总 | toscc 上轮 O2 | toscc 本轮 O2 | clang O2 | 本轮 toscc 相对 clang |
|---|---:|---:|---:|---:|
| RV32 `.tos`（64 程序合计） | 332,583 | **332,436**（−0.04%） | 301,323 | +10.33% |
| RV32 raw ELF 合计 | 517,528 | **517,272**（−0.05%） | 410,672 | +25.96% |
| ARM `.tos` 合计 | 345,273 | **345,200**（−0.02%） | 357,366 | **−3.40%** |
| ARM raw ELF 合计 | 538,608 | **538,432**（−0.03%） | 470,560 | +14.42% |

- `-Oz`：RV32 本轮 `.tos` 332,031 / raw 514,472；ARM `.tos` 345,213 / raw 538,432。
- 体积下降来自布尔 phi 线程化与块合并（CoreMark ARM `.tos` −92 B、RV32 −159 B；
  C6 专用 `.tos` 13085 B）。

## 3. 累计已落地的优化

- 第 10 轮：`InlineSmall` 后 `threadBoolPhis` 布尔 phi 线程化（0/1 物化菱形 → 直接条件分支）、
  空块/不可达块清理与单前驱块合并；新增 `ir_boolphi_test.go`。
- 第 9 轮：`foldRangeChecks` 范围检查折叠（signed/unsigned/交换/ne-eq 0
  归约为单次 unsigned 比较）；`InlineSmall` 5–8 调用点微小 internal helper
  扩展（size<=16 且 size*n<=3*limit）；新增 `ir_range_test.go` 与 inline 预算单测。
- 第 8 轮：前端 `constExprType` 对无后缀 `0x80000000..0xffffffff`
  （hex/octal/binary）按 C11 类型规则归为 32 位 unsigned int，消除
  CoreMark bitextract 的 i64/`__aeabi_lmul` 退化。
- 第 7 轮：`armFoldAddrBases` 多用途地址折叠、指针 `movs/subs/mov` 三连折叠、`ldrb+uxtb` 等冗余扩展消除、
  Thumb-2 32 位 LDMIA/STMIA 编码、memcpy/memmove 四字块折叠、memset 四字循环折叠；
  新增对应 peephole 与汇编编码单测。
- 第 6 轮：`ParseModuleForTarget` 让 ARM 以 `hoistAllocaLoads=false` 启用纯运算 LICM（RV32 保持原策略）；
  `emitICmp` 用 `goc32itset` 不透明伪指令 + 后置展开实现 IT 无分支比较，避开文本 peephole 对条件指令的错误折叠；
  `internal/as/thumb.go` 支持 IT 前缀编码；新增 `TestLICMSkipDirectAllocaLoads`、
  `TestArmCondSetPseudoSurvivesPeepholeAndExpands`、`TestArmEmitICmpUsesIT` 与 IT 编码单测。
- 第 5 轮：`armPoolDSE` 汇编 CFG 活跃性删除拷贝循环死 store；清理及池 DSE/fold 后重跑 pointerize/unroll；
  `armPointerizeLoops` 写循环支持非 r0 临时寄存器并统一 r0 累加/分组 stmia/ldmia。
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

### P0-1 ARM 代码生成追赶（当前 2.67× clang 慢）

**第 10 轮进展（`6b29e82`，2026-12-21）**：`InlineSmall` 之后新增共享 IR 的
布尔 phi 线程化与块合并，消除 `ee_isdigit` 内联后物化的 0/1、二次比较和空 trampoline：
- ARM CoreMark 1000：5718 → **5348 ticks / 200 it/s（−6.5%）**，对 clang
  2005/500 为 **2.67× 慢**；2000 迭代 validated（10696 ticks / 186 it/s / CRC 0x4983）；
- C6 CoreMark 1000：6540 → **6011 ticks / 166 it/s（−8.1%）**，对 clang
  2163/500 为 2.78×；2000 迭代 validated（12021 ticks / CRC 0x4983）；
- `core_state_transition` ARM 从 230 条指令/104 B 栈帧降到 157 条/40 B 栈帧；
- 其他基准基本持平：ARM bench 29/7/29–30、mbench 23–24/16/27–28 ms、floattest
  35/371–372、benchk 13/10/9/9–10、smp 中位 879；
- 64 程序体积下降：ARM `.tos` 345200 B（比 clang 小 3.40%）、raw 538432 B（+14.42%）；
  RV32 `.tos` 332436 / raw 517272 B。

**现状/剩余**：CoreMark 已到 2.67×（ARM）/2.78×（C6）。2026-12-21 主/真板插桩估算
（ARM 1000 迭代）：state 状态机仍是最大单项，本轮已清掉内联 boolean 物化与块碎片；
下一步继续看状态机剩余比较/内存访问、list 归并排序/CRC，以及矩阵内层；floattest
1.84/3.32×、smp 1.07×。

**下一步**：
1. 状态机剩余热点：`core_state_transition` 的 switch 比较链/布局与循环内
   重复 load；避免重蹈此前未配合本轮 IR 清理的 switch 决策树实验回退。
2. list 归并排序/CRC 与矩阵内层循环不变量/累加器；保持 ARM 8 个 callee-saved
   已满时的寄存器约束。
3. 软浮点与 mbench（floattest 1.84/3.32×、memset/memmove 带宽）；继续压缩
   raw ELF 与 `-Oz`。

### P0-2 RV32 性能剩余差距（CoreMark 2.78×、floattest 3.3×/3.1×、bench 1.9–2.8×）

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

### P1-1 体积专项（RV32 raw +25.7%，ARM raw +13.9%）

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
- ARM：纯运算 LICM 已在第 6 轮启用；继续做统一加权寄存器预算与 copy coalescing/
  寄存器重命名，减少 `mov`/`ldr` 往返；评估 `planParamRegs` 在更多
  程序上的真实收益（`piperace` 必需；需在 ARM 真板按程序统计）。
- IR：增强 `InlineSmall`（多 call-site 小函数）、常量折叠/GVN、跨块
  DSE、switch/条件分支降级、数组边界与索引强度削减；所有 IR pass
  都要按目标（ARM 无 LICM/SSA 寄存器时）做真板回归，避免像本轮
  LICM 一样在 ARM 退步。

### P1-3 软浮点与运行时

- 优化 `user/softfloat32.c` 在 toscc 下的热点（当前 RV32 float 333 ms vs
  clang 108 ms，ARM 371 vs 112；fix16 RV32 46 vs 14、ARM 34–35 vs 19）。先定位是调用约定、
  参数复制还是具体算子慢，再针对性改内联/寄存器使用。
- `memset/memcpy/memmove` 的字节/字循环（lib.c）在 RV32 上差 1.3–1.5×、ARM 上差 1.6–2.1×，
  检查编译器对 `volatile`/别名/循环的生成；源码侧可增加对齐分支与字尺寸快路径，同时保留 toscc 优化空间。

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
| adc | 2167 | 2940 | 1787 | 2246 | 2073 | 2544 | 2491 | 3136 |
| bench | 2362 | 2980 | 1722 | 2182 | 2611 | 4052 | 2860 | 3408 |
| coremark | 13099 | 21220 | 10157 | 12454 | 13293 | 20096 | 15799 | 18944 |
| cpuprobe | 1162 | 1376 | 1047 | 1318 | 1291 | 1508 | 1319 | 1600 |
| crash | 478 | 528 | 483 | 710 | 595 | 664 | 464 | 672 |
| csa | 30150 | 47260 | 35990 | 50662 | 32496 | 56752 | 32314 | 40752 |
| csc | 46777 | 80024 | 47850 | 64102 | 51298 | 92896 | 53031 | 68432 |
| deep | 642 | 760 | 545 | 742 | 455 | 480 | 548 | 752 |
| dhcp | 690 | 788 | 604 | 886 | 825 | 984 | 686 | 944 |
| dma | 1842 | 2644 | 1463 | 1862 | 1740 | 2172 | 2525 | 3104 |
| edit | 6209 | 8772 | 5048 | 6742 | 6539 | 10016 | 8025 | 9712 |
| fb | 4216 | 5764 | 3315 | 3958 | 4124 | 5236 | 4911 | 5872 |
| floattest | 6184 | 7976 | 4199 | 4758 | 6366 | 7952 | 5791 | 6896 |
| fsbench | 2012 | 2828 | 1586 | 2006 | 1916 | 2348 | 2306 | 2912 |
| gpio | 3830 | 5804 | 3196 | 4438 | 3998 | 5652 | 4515 | 5920 |
| hello | 829 | 928 | 778 | 1030 | 982 | 1136 | 989 | 1216 |
| hello_printf | 1521 | 2148 | 1250 | 1622 | 1472 | 1856 | 1897 | 2448 |
| help | 2440 | 3240 | 2356 | 3270 | 2944 | 4024 | 2569 | 3360 |
| hold | 413 | 476 | 423 | 614 | 336 | 348 | 467 | 672 |
| host | 696 | 800 | 638 | 870 | 791 | 924 | 647 | 864 |
| http | 769 | 892 | 697 | 934 | 864 | 1000 | 708 | 944 |
| i2c | 3031 | 4248 | 2842 | 3478 | 3035 | 3888 | 3515 | 4368 |
| kthreadtest | 427 | 472 | 432 | 662 | 529 | 596 | 420 | 640 |
| lcdconsole | 1899 | 2684 | 1516 | 1990 | 1907 | 2532 | 2324 | 2944 |
| ls | 3358 | 4464 | 2646 | 3238 | 3442 | 4664 | 3549 | 4288 |
| mailtest | 435 | 480 | 439 | 662 | 538 | 604 | 430 | 640 |
| mbench | 5536 | 7828 | 3534 | 4486 | 5866 | 8552 | 6994 | 8784 |
| mem | 1796 | 2100 | 1343 | 1654 | 1880 | 2284 | 1830 | 2128 |
| msh | 6817 | 9864 | 5416 | 6566 | 7188 | 11884 | 6760 | 8176 |
| net | 581 | 648 | 607 | 854 | 662 | 796 | 578 | 816 |
| ping | 767 | 920 | 715 | 966 | 856 | 1012 | 756 | 992 |
| pio | 426 | 468 | 434 | 662 | 525 | 592 | 416 | 640 |
| piperace | 3651 | 5144 | 2700 | 3254 | 3569 | 4828 | 3893 | 4752 |
| prodcons | 426 | 468 | 432 | 662 | 525 | 592 | 420 | 640 |
| prot | 1182 | 1404 | 964 | 1318 | 1199 | 1436 | 974 | 1248 |
| pvm | 13268 | 23776 | 11068 | 14806 | 12059 | 19952 | 9807 | 11584 |
| pwm | 2292 | 3156 | 1854 | 2358 | 2282 | 2848 | 2681 | 3360 |
| py | 39157 | 67656 | 28775 | 40998 | 40136 | 67228 | 34921 | 45712 |
| rawsink | 1960 | 2716 | 1615 | 2006 | 1944 | 2428 | 2331 | 2912 |
| rcc | 34307 | 50936 | 43188 | 69766 | 35445 | 54836 | 42622 | 74448 |
| reboot | 435 | 496 | 425 | 646 | 539 | 604 | 417 | 624 |
| reloc | 1135 | 1316 | 918 | 1190 | 1267 | 1564 | 1157 | 1424 |
| rgb | 1342 | 1744 | 1216 | 1702 | 1549 | 2064 | 1324 | 1744 |
| rselftest | 465 | 528 | 472 | 710 | 590 | 680 | 459 | 672 |
| rvm | 14941 | 30788 | 9441 | 11398 | 15480 | 28080 | 10811 | 13008 |
| samp | 1609 | 2264 | 1346 | 1718 | 1570 | 1932 | 1956 | 2512 |
| screen | 4692 | 7564 | 3816 | 5126 | 4898 | 7160 | 4795 | 6192 |
| sh | 14041 | 21488 | 11943 | 14342 | 15112 | 23676 | 16199 | 19584 |
| sleep | 889 | 1052 | 637 | 918 | 1362 | 1704 | 619 | 864 |
| smp | 3610 | 5168 | 2735 | 3334 | 3521 | 4744 | 4278 | 5536 |
| smpbench | 3185 | 4612 | 2473 | 2998 | 3066 | 3836 | 3493 | 4928 |
| spi | 3028 | 4308 | 2366 | 3046 | 3046 | 4096 | 3511 | 4384 |
| spin | 1469 | 2136 | 1310 | 1718 | 1456 | 1816 | 1991 | 2576 |
| splash | 1163 | 1540 | 1030 | 1606 | 1297 | 1776 | 1162 | 1712 |
| stk | 682 | 840 | 584 | 838 | 513 | 584 | 605 | 848 |
| swcost | 1873 | 2676 | 1508 | 1926 | 1818 | 2224 | 2242 | 2848 |
| threadbench | 455 | 504 | 464 | 694 | 558 | 628 | 448 | 672 |
| tools | 14057 | 20216 | 12023 | 15382 | 13592 | 19252 | 15391 | 18768 |
| top | 2425 | 3392 | 1947 | 2390 | 2420 | 3300 | 2782 | 3408 |
| uart | 2267 | 3136 | 1890 | 2342 | 2199 | 2732 | 2725 | 3328 |
| wheap | 2339 | 3200 | 1675 | 2086 | 2192 | 2780 | 3231 | 3968 |
| wificonn | 778 | 940 | 720 | 982 | 867 | 1048 | 794 | 1040 |
| wifiscan | 555 | 644 | 523 | 790 | 671 | 820 | 517 | 784 |
| xfer | 5197 | 7140 | 4207 | 4998 | 5021 | 7140 | 6376 | 7504 |
