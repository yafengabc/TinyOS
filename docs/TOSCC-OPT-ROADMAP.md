# toscc / native32 性能优化路线图

> 日期：2026-12-18  
> 基线：`105a005`（`native32: RV32 grouped loop unrolling with scalar tail`）  
> 范围：纯 Go 的 TinyOS 用户态 C 编译器 `toscc`（`goc32/`）及其后端 `goc32/internal/native32`，重点覆盖
> RV32 和 ARM Thumb-1/Thumb-2。本文是给后续 agent 的交接单，不是对外特性承诺。

## 0. 目标与硬约束

- 做**通用代码质量优化**，不针对 `fib / loop / array / div` 四个 benchmark 写特判。
- `toscc` 不链接、不内嵌 LLVM；算法可以参考 rcc / LLVM / GCC 的思路，用纯 Go 自研。
- 目标是代码执行速度，编译速度不是主要指标；但不要为了优化把编译时间拖到不可用。
- 生成代码要兼顾**体积**：板上脚本容量以 `rcc` 为界，`toscc` 不能为了跑分无限展开或制造代码膨胀。
- 不改变 TinyOS 的脚本容量口径：`rvm` / `csc` 的限制不约束 `rcc`；host 侧不设人为程序规模上限。
- 推送到板子 `/bin` 的 `.tos` 必须是 LZ4TOS 信封；测试部署用 `tos deploy` 或 `shared/tosfmt + tosxfer`。
- 每次优化必须：
  1. 有单元测试（覆盖边界值/别名/溢出/非目标目标代码）；
  2. 过 T0；
  3. 至少在一个真机目标上做 3 轮测速并检查校验和；
  4. 记录前后体积（raw `.text` 和 LZ4TOS 大小），避免只报速度不报膨胀。

## 1. 当前进度与基线

### 1.1 已落地（按提交顺序）

| 提交 | 内容 |
|---|---|
| `319e52f` | Thumb-2 计数指针循环分组、高寄存器 literal 修复 |
| `38ed719` | ARM 三寄存器 `stmia/ldmia` 指针循环分组、小循环展开 |
| `11f0efa` | 小循环展开收敛回 4x（后已调整） |
| `04f0a98` | ARM 通用栈帧收缩 `armShrinkFrameSpace` |
| `27c3d6e` | ARM 小循环恢复 16x（body <= 4），中等 body 4x / 2x |
| `b2eb64c` | RV32 条件分支反转、循环旋转 `rv32RotateLoops`、数组循环指针化、循环常量外提、ARM/RV32 叶子函数不保存 `ra/lr`、RV32 栈帧收缩、Thumb1 小循环旋转 |
| `2b329d8` | RV32 有符号常量除法/取模的 magic multiply（`mulhsu`）、2 的幂移位；汇编器补 `mulh/mulhsu/mulhu` 编码 |
| `105a005` | RV32 分组循环展开（guarded unroll + scalar tail），阈值：body <=4 → 16x，<=8 → 8x，<=12 → 4x |

### 1.2 真机性能基线

测试内核：`D:\projects\tinyos-script\tmp\bench\kernels\benchbig_clang.c`（`fib / loop / array / div`，带 `printf` 和校验和）。  
脚本：`D:\projects\tinyos-script\tmp\bench\collect-bench.ps1`，3 轮平均；原始日志留在该目录，不提交 git。

| 目标 / 固件 | fib | loop | array | div |
|---|---:|---:|---:|---:|
| RP2350 **RV32**（Hazard3 RV32IMAC @150 MHz，`rpi-pico2-rv32-smp`，`105a005`） | 383.00 ms | 216.33 ms | 299.00 ms | 408.67 ms |
| RP2350 **ARM**（Cortex-M33 @150 MHz，`rpi-pico2-smp`，16x + leaf 参考基线） | 260.00 ms | 190.33 ms | 131.00 ms | 283.67 ms |

注意：

- 当前 COM27 上的 RP2350 刷的是 **RV32 固件** `build/tinyos-rpi-pico2-rv32-smp.uf2`。要测 ARM 需要重新刷
  `build/tinyos-rpi-pico2-smp.uf2`（或对应 ARM UF2）。刷机流程见仓库 `docs/RP2040-BOOTSEL.md` 和
  `docs/TESTING.md`；PowerShell 发送 Ctrl-D 必须用 `$p.BaseStream.Write([byte[]](4),0,1)` + `Flush()`，
  不要用 `$p.Write([byte[]]@(4))`。
- `div` 的 RV32 提速来自常量 `% 7` 改 `mulhsu` magic；`array` 的提速来自内循环 16x 展开 + 指针化。
- **Thumb-1 / RP2040 目前没有同一套 3 轮真机基线**，接手后先补一条基线再动 Thumb-1，否则只能看到“改完后”的结果。

## 2. 编译器结构地图

入口与后端都在 `D:\projects\TinyOS\goc32`：

- **IR 定义**：`internal/native32/ir.go`（`Module/Func/Block/Inst/Value`）。
- **模块级 IR pass**：`internal/native32/simplify.go`（目前主要去 no-op cast）、`dce.go`（纯指令 DCE）、
  `inline.go`（`InlineSmall`，目前只内联**单调用点**的 `static` 函数）。
- **寄存器/栈分配**：`ssa_alloc.go`（`planBlockAlloc`，块内无 call 的值分配到 caller-saved `a0-a3/a6/a7`）、
  `allocas.go`（`planRegVars` / `planParamRegs`）、`slots.go`、`frames.go`。
- **RV32 后端**：`rv32.go`，窥孔管线在 `peephole.go:peepholeRV32Func`，当前顺序大致是：
  `rv32ThreadBlocksFunc` → slot DSE/forwarding → `rv32FuseSetcc` →
  `rv32FoldImmediates` → `rv32FoldCopies` → `rv32FoldAllocaAddrs` → `rv32ZeroStores` →
  `rv32InvertBranches` → `rv32DropJumps` → `rv32RotateLoops` → `rv32TryPointerizeFunc` →
  `rv32HoistLoopConstants` → `rv32UnrollLoops` → `rv32ShrinkFrameSpace` → `rv32RenameScratch`（`q0/q1` → `a4/a5`）。
  RV32 专用文件：`rv32_layout.go`（反转/旋转）、`rv32_ptrloop.go`（指针化）、`rv32_hoist.go`（循环常量外提）、
  `rv32_unroll.go`（分组展开）、`rv32_constdiv.go`（常量除法 magic）、`rv32_frame.go`（栈帧收缩）。
- **ARM 后端**：`arm.go` + `arm_*.go`，窥孔管线在 `peepholethumb.go:armPeephole`：
  `armThreadBlocks` / `armSlotForward` / `armFoldReload` / `armFoldToFixpoint` / `armJumpPeephole` /
  `armRotateLoops`；`wide`（Thumb-2）额外有 `armPointerizeLoops`、`armUnrollLoops`、`armDeferColdArms`、
  `armShrinkWrapEarlyReturn`。Thumb-1 目前只有旋转、槽转发、跳转窥孔和叶子函数优化。
- **汇编器**：`internal/as/rv32.go`、`internal/as/thumb.go`；新增指令编码必须同步 `internal/as/as_test.go` 的
  `TestRV32Encodings` / Thumb 编码测试，并用 clang 反汇编对拍一次。
- **ABI/布局**：`internal/abi/` 与 `rv32.go`/`arm.go` 的寄存器约定；改 `q0/q1`、`t0-t6`、callee-saved 使用前先确认
  现有 pass 的占用约定（例如 `rv32PtrLoop`/`rv32Hoist` 会用整个函数内未出现的 `t` 寄存器，窥孔阶段不能随意
  假定 `t2-t4` 永远空闲）。

## 3. 优先级总览

| 优先级 | 任务 | 预期收益 | 风险/成本 | 主要文件 |
|---|---|---|---|---|
| **P0** | RV32 常量乘法强度削减 | array/指针地址/乘法循环直接收益 | 低 | `rv32.go` 或 RV32 peephole |
| **P0** | RV32 无符号非 2 幂常量除法/取模补全 | 通用整数算法收益 | 中（需要精确 magic） | `rv32_constdiv.go`、`divmagic.go` |
| **P0** | 建立 Thumb-1 真机基线 + 补齐 Thumb-1 循环优化 | RP2040 上明显收益 | 中（低寄存器/±254B 风险） | `arm_unroll.go`、`arm_hoist.go`、`arm_ptrloop.go`、`peepholethumb.go` |
| **P1** | 全局（跨 block）寄存器分配 | 通用最大单点收益之一 | 高 | `ssa_alloc.go`、`rv32.go`、`arm_alloc.go` |
| **P1** | 标量 alloca 的 mem2reg / SSA 提升 | 全身收益，减少栈访存 | 高 | 新 pass + IR `phi` 支持 |
| **P1** | IR 通用优化：常量折叠/代数化简/GVN/DSE/LICM、扩展多调用点内联 | 通用收益、减少后端压力 | 中高 | `simplify.go`、`dce.go`、`inline.go` |
| **P2** | 地址模式/调用开销窥孔、分支布局、代码体积调优 | 中 | 中 | `peephole.go`、`rv32.go`、`arm.go` |
| **P2** | 扩展通用 benchmark 矩阵与体积看板 | 防止只优化四个内核 | 低 | 本地 bench 脚本（不污染仓库） |

## 4. P0 详细任务

### P0-1 RV32 常量乘法强度削减

**现状**：`arm.go` 已有 `armMulByConst`（处理 0/1、2 的幂、以及 `2^a ± 2^b` 形状），RV32 的 `rv32.go:emitBin`
对所有 `mul` 仍直接发 `mul`。实际汇编里 `array` 内层会出现：

```asm
li t4, 3        # 已被 hoist 提到循环外
...
mul a4, s0, t4  # 每轮仍是 MUL
```

**做法建议**：

1. 在 RV32 发射 `mul` 前识别常量操作数（`VInt`，包括负数和 `<= 0xffffffff` 的无符号常量），或复用
   `armMulPow2` / `armMulTwoPower` 的判定逻辑：
   - `x*0` → `li 0`；
   - `x*1` → `mv`；
   - `x*2^k` → `slli`；
   - `x*(2^a ± 2^b)` → 移位 + 加减（例如 `x*3 = (x<<1)+x`、`x*7 = (x<<3)-x`、`x*10 = ...`）；
   - 更一般的小常数可以选择移位加法展开或保留 `mul`，以代码大小为约束。
2. 注意如果常量在 RV32 被 `rv32HoistLoopConstants` 变成了寄存器 `tN`，发射阶段看到的可能是 `VInt` 已变成局部
   寄存器；因此建议在**发射阶段做常量操作数识别**（`in.Ops[i].Kind == VInt`），同时如果 IR 里常量被前端提升为
   临时 `li`，在 RV32 peephole/hoist 前补一个“寄存器常量传播”小 pass，或在 `rv32HoistLoopConstants` 替换
   使用处时保留常量信息，使 `mul` 能继续强度削减。
3. 覆盖有符号 32-bit 溢出语义：移位加法按 32 位模运算即可。

**验收**：

- 新增 `native32` 单测：至少覆盖 0/1/2/3/4/5/7/8/9/10/15/16/17/负常数/`0x40000000`；
- 生成汇编中 `array` 内层 `mul` 被替换为 `slli`/`add`/`sub`（或 `mul` 次数明显减少）；
- 真机校验和一致；记录 `bench-rv32.s` 大小和 LZ4TOS 大小变化。

### P0-2 RV32 无符号非 2 幂常量除法/取模补全

**现状**：`rv32_constdiv.go` 已支持：

- 有符号正除数的 magic（复用 `armSignedDivMagic` + `mulhsu`），包括 2 的幂；
- 无符号 2 的幂；
- 无符号非 2 幂**仍走硬件 `divu/remu`**。

**待做**：

1. 补齐全范围 `uint32` 的不精确 magic（参考 clang 对 `unsigned x % 7` 生成的 `mulhu + sub + srli + add`
   形式，或用 Hacker's Delight 的 `magicu` 生成“add 修正”方案），保证对 `0..0xffffffff` 全范围精确。
2. 有符号负常数的 strength reduction（至少 `-1` 特殊化为 `neg`/取模 0；其他负常数可转正后按符号修正，
   注意 `INT_MIN / -1` 的 C 溢出边界）。
3. 把 `sdiv/srem` 常量 magic 的模型测试扩展到全边界值：`0, ±1, ±d, ±(d-1), ±(2^31-1), INT_MIN` 及随机值。
4. 若引入新的指令（例如 `mulhu` 已有编码，`mulh` 已有），确认 `internal/as` 编码测试覆盖。

**验收**：单测模型 + 真机校验和；改动同时对比 `div` 内核与一个非 7 常量（如 10/100）的小程序，避免只针对 7。

### P0-3 建立 Thumb-1 基线并补齐 Thumb-1 循环优化

**现状**：

- `armUnrollLoops(src, wide)` 在 `!wide` 时直接返回；
- `armPeephole` 的非 wide 分支只做旋转/转发/跳转窥孔，没有 `armPointerizeLoops`、`armHoistLoopConstants`、
  `armUnrollLoops`；
- `armRotateLoops` 已对 Thumb-1 小循环开启（`!wide` 时限制跳转距离 `i-hEnd > 24` 跳过）；
- Thumb-1 只有低寄存器 `r0-r7`、条件分支范围约 ±254B，任何展开都要先处理分支距离和寄存器压力。

**步骤**：

1. **先测基线**：构建/刷写 RP2040 Thumb-1 固件（或对应 RP2350 ARM 镜像），用同一 bench 源码在真机跑 3 轮，
   记录 `fib/loop/array/div` 与 `.text`/LZ4TOS 大小；把命令和结果写进验收卡。
2. **常量/字面量外提**：Thumb-1 循环里大常量通过 literal pool `ldr rX, .Llit` 加载，`armHoist` 目前主要依赖
   Thumb-2 高寄存器。为 Thumb-1 增加低寄存器版：只在有确定空闲低寄存器、循环内无 call、且收益大于 spill 时外提；
   注意 literal pool 位置和 `.ltorg` 不能跨分支布局破坏。
3. **指针化**：把 ARM wide 的 `armPointerizeLoops` 思路适配 Thumb-1，但受低寄存器限制，必须做寄存器可用性检查；
   优先处理简单数组读/写循环（`base + i*scale` → 循环前指针、循环内 `ldr/str + add`）。
4. **小循环展开**：给 Thumb-1 做分组展开或 2x/4x 安全展开时，必须处理 `b<cc>` 的 ±254B 范围：
   - 超出范围时用“短条件跳转跨过一条长 `b`”或分支岛；
   - 保持 `armUnrollUnsafeInsn` 的安全检查（不展开含 call/内部署分支的 body）；
   - 优先 body <= 4 的小循环，倍数从 4x/8x 起步，不要一开始 16x 造成膨胀。
5. 每次改动后在 RP2040/RP2350 真机做校验和与 3 轮测速。

**验收**：Thumb-1 前后 3 轮真机数据、`.text`/LZ4TOS 体积、单元测试覆盖分支范围与低寄存器不足时保守放弃。

## 5. P1 详细任务

### P1-1 全局寄存器分配（跨 basic block）

**现状**：

- RV32 `planBlockAlloc` 只处理单个 block 内、且 block 内无 `call` 的值，使用 caller-saved `a0-a3/a6/a7`；
- `planRegVars` 只把一部分局部变量提升到 `s0-s7`/参数寄存器；
- 跨块值仍大量通过栈槽 `lw/sw`，`rv32ThreadBlocksFunc`/窥孔只做局部的槽转发和 DSE。

**建议**：

1. 先实现保守的**线性扫描/区间分配**：基于 CFG 活跃分析，把跨 block、活跃区间不冲突的 SSA 值分配到 caller-saved
   或 callee-saved 寄存器；遇到 `call` 时把活跃值 spill 到栈槽，或优先放到 callee-saved（需在函数入口/出口
   仅保存实际使用的 callee-saved）。
2. 与现有 `planBlockAlloc` 并存：先用开关/单测验证，命中失败回退旧分配；不要一次性删除旧路径。
3. ARM 侧可参考 `arm_alloc.go` 的现有思路，保持 ARM/RV32 分配策略一致，避免两后端行为分叉。
4. 重点测试：含 call 的循环、嵌套循环、if/else、switch、指针参数、可变参数函数、叶子/非叶子函数、栈帧大小。

**验收**：增加汇编/行为单测；真机 3 轮；体积不能明显失控；`go test` 全绿。

### P1-2 标量 alloca 的 mem2reg / SSA 提升

**现状**：前端把 C 局部变量放在 alloca 里；后端有 `findDirectAllocas`、`planRegVars`、`forwardDirectLoads`
等局部优化，但地址未逃逸的标量仍可能每个读写都走栈。

**建议**：

1. 在 IR 层做逃逸分析：只对地址未转义、无 `&x` 泄漏的标量 alloca 做 mem2reg；
2. 构造 SSA 值：普通 block 内直接替换 load/store；跨 block 用现有 IR 的 `phi`（先确认 `ir.go` 的 phi 语义与
   三后端支持情况）；
3. 先做单 block 的局部提升，再做带简单 if/loop 的 phi 版本；
4. 增加别名/逃逸用例（数组、结构体、指针参数、递归地址传参）确认不会被误提升。

**验收**：对比移植前后栈访存指令数和真机性能；对包含指针传递的程序做校验和/回归。

### P1-3 IR 通用优化与内联扩展

**现状**：`simplify.go` 只消除 no-op cast；`dce.go` 只删纯指令；`inline.go` 的 `InlineSmall` 只处理**单调用点**的
`static` 函数。其余常量折叠、代数化简、GVN、LDS/LICM 基本没有系统实现。

**建议按顺序做**：

1. **常量折叠与代数化简**：`x+0`、`x*1`、`x*0`、`x-0`、`x ^ x`、`and x,-1`、比较常量、可证明的窄化/扩展等；
2. **局部 CSE/GVN**：消除同一 block（或支配路径）重复的纯运算、重复全局地址计算、重复 load（无别名且中间无
   store/call 时）；
3. **DSE**：对非逃逸 alloca、连续 store 到同一地址且中间无 load/call 的情况删除死 store（后端已有部分槽 DSE，
   IR 层做可减少后端负担并去掉计算）；
4. **LICM**：把循环内不变的纯表达式/全局符号地址/无别名 load 外提（RV32 已有常量外提，可推广到地址和计算）；
5. **多调用点内联**：在 `InlineSmall` 上增加“总代码增长预算 + 调用点数量/函数体大小阈值”，允许小 `static`
   函数在多调用点内联，避免重复展开大函数。

**验收**：每条 pass 单独提交、单独单测；用 3-5 个非 benchmark 程序（指针、结构体、switch、字符串）和四个
benchmark 一起比较，确认没有用 benchmark 特判。

## 6. P2 候选优化

- **地址模式与栈访问**：
  - 识别 `la base, sym; addi tmp, i, k; slli ...; add addr, base, tmp; lw/sw 0(addr)` 的组合，做偏移折叠
    （RV32 `lw/sw` 支持 ±2047 立即数；超出则分两步）；
  - 复用同一 base 指针的连续 load/store，避免重复 `la`；
  - 调用参数准备区减少 `sw`/`lw` 往返（当前 printf 调用附近仍可见 `sw a4, 320(sp)` 后立刻 `lw a0, ...` 的模式）。
- **分支布局与代码体积**：
  - 冷块/错误路径移出热路径（ARM 已有 `armDeferColdArms`，RV32 尚未做）；
  - 合并重复的 `li large_const`（同一 block 内或循环外的常量驻留）；
  - 评估 16x 展开阈值对代码体积的影响，给不同目标设置可调的体积预算。
- **Thumb-2 / RV32 后端补齐**：例如 RV32 目前没有 ARM 那种 `armMod` 的除法融合/常量 mul 处理，可把成功算法
  移植到 RV32；Thumb-1 除法/乘法仍走运行时调用，需避免误改 ABI。
- **扩展 benchmark 矩阵**：除现有 `benchbig_clang.c` 外，补几类通用内核：指针追逐/结构体复制、switch/跳转表、
  函数调用+内联、字符串/printf、位运算；用来验证优化不是只对四个内核有效。benchmark 放本地 `tinyos-script/tmp/bench`，
  不要把临时脚本提交到主仓库。

## 7. 测试、基准与提交命令

### 7.1 T0（每次提交前）

```powershell
$env:GOSUMDB='off'; $env:GOPROXY='off'
Set-Location D:\projects\TinyOS
go build ./...
go vet ./...
go test ./... -count=1

Set-Location D:\projects\TinyOS\goc32
go test ./... -count=1
Set-Location D:\projects\TinyOS\goc32\internal\native32
go test ./... -count=1
```

改汇编器编码时同时跑 `internal/as` 测试；改 ABI/共享头时按 `AGENTS.md` 增加 toscc 单文件样例编译与 QEMU 回归。

### 7.2 生成 / 反汇编 / 真机测速（RV32）

```powershell
$env:GOSUMDB='off'; $env:GOPROXY='off'
Set-Location D:\projects\TinyOS\goc32
go run . -target rv32 -tos D:\projects\TinyOS -S `
  -o D:\projects\tinyos-script\tmp\bench\out\bench-rv32.s `
  D:\projects\tinyos-script\tmp\bench\kernels\benchbig_clang.c

Set-Location D:\projects\TinyOS\goc32
go run . -target rv32 -tos D:\projects\TinyOS `
  -o D:\projects\tinyos-script\tmp\bench\out\bench-new-rv32.tos `
  D:\projects\tinyos-script\tmp\bench\kernels\benchbig_clang.c

Set-Location D:\projects\TinyOS
go run ./cmd/tos deploy D:\projects\tinyos-script\tmp\bench\out\bench-new-rv32.tos `
  -port COM27 -remote /tests/k-rv32

Set-Location D:\projects\tinyos-script\tmp\bench
.\collect-bench.ps1 -Cmd '/tests/k-rv32' -Rounds 3 -Port COM27 `
  *> k-rv32-new.log
Get-Content k-rv32-new.log -Encoding utf8
```

ARM（RP2350 Cortex-M33）同理把 `-target rv32` 换成 `-target rp2350`，部署名用 `/tests/k-leaf`；但当前 COM27
刷的是 RV32 固件，**先刷 ARM UF2 再测**。RP2040 Thumb-1 用 `-target rp2040`，需要 RP2040 对应固件/串口。

### 7.3 判定标准

- 3 轮平均，校验和必须全部 `OK`；
- 任何性能结论都要同时列出 `.text`（或 raw `.tos`）与 LZ4TOS 大小；
- 对 `benchbig_clang.c` 的成绩下降或体积显著膨胀时，优先回退/调阈值，不用针对某个内核打补丁。

## 8. 交接注意事项与已否决方向

- **本机当前板卡状态（2026-12-18）**：COM27 是 Pico 2 克隆板 RP2350，已刷 `tinyos-rpi-pico2-rv32-smp.uf2`，
  `/proc/cpuinfo` 显示双 Hazard3 RV32IMAC @150 MHz；测 RV32 可直接用。没有可用 COM19 UART 适配器。
- **不要提交的脏文件**：`scripts/tmp-cap.py`、`scripts/tmp-p4soak.py`、`tools/tosput/tosput`（以及任何
  `D:\projects\tinyos-script\tmp\` 下的日志/脚本）。提交前 `git status --short` 只包含本次改动。
- **已否决/已回退的方向**（不要重复踩坑）：
  - Thumb-2 用 `it ge / subge` 做无分支循环：实测 `loop` 190.33→更慢，已删除；
  - 块内跨调用临时值放 callee-saved：`fib` 260.67→272，已回退；
  - 小循环 24x 展开：用户明确否决，恢复 16x 阈值；
  - 小循环 4x 展开：太慢，恢复 16x/8x 策略；
  - 不引入 LLVM 链接/内嵌；
  - 不为任何瓶颈强行扩大栈帧或牺牲代码体积。
- **RV32 当前仍缺的能力**（接手时优先确认是否已在后续提交补上）：无符号非 2 幂常量 div/rem、常量 mul 强度削减、
  跨块全局寄存器分配、Thumb-1 unroll/hoist/pointerize、RP2040 真机基线。
- **提交规范**：沿用 `native32: ...` 前缀，一个 pass 一个提交；每个提交附命令、目标、3 轮结果与体积对比；
  新增 pass 必须有独立单测文件（参考 `rv32_constdiv_test.go`、`rv32_unroll_test.go`、`divmagic_test.go`）。