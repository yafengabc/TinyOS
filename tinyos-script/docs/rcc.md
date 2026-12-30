# rcc — RIR8 到原生代码 · RIR8 to native code

[中文](#中文) | [English](#english)

## 中文

`rcc` 把 RIR8 镜像变成 TinyOS 可加载的原生程序：

```text
rcc input.rir output.tos
```

这是让整套工具链不止是"脚本环境"的那一半。`rcc` 是真正的代码生成器：三个机器码后端、寄存器分配、
分支松弛、窥孔选择、运行时辅助函数裁剪。它的对标对象是 `clang -O2`，不是另一个解释器——而在常量
除法上它是直接赢的。

它还能跑在目标机上。同一份源码按板上配置编译后就是一个板上编译器，因此一台运行 TinyOS 的机器可以
自己把 RIR8 镜像变成原生代码。

产物是 ELF32 `ET_DYN`，包在存储式 LZ4TOS 信封里。同一份源码树可以产出任一目标：`rcc.c` 是共享
驱动，只包含一个后端，

```text
../user/rcc/rcc.c       RIR8 读取/解码、分析、两遍驱动、ELF/LZ4TOS、布局
../user/rcc/rv32.inc    RV32IM 后端
../user/rcc/thumb2.inc  Thumb-2 后端（ARMv7-M / ARMv8-M Mainline）
```

按构建期架构选择（`__riscv` / `RCC_ARCH_RV32`、`__arm__` / `RCC_ARCH_THUMB2`）。因此一块板上只带
自己的后端——ESP32-C3 与 Pico 2 的构建互不承担对方的指令选择开销。

### 输出镜像

```text
file 0x000  LZ4TOS 头（28 字节）
file 0x01c  存储式 LZ4 token + ELF
file 0x100  ELF .text      （vaddr 0，RX）
            对齐到 16/32
            ELF data       （vaddr = align(text, arch)，RW）
```

- ELF：`ET_DYN`、`e_entry = 0`、两个 `PT_LOAD`、无节表。
- `e_machine`：243（`EM_RISCV`）或 40（`EM_ARM`）；`e_flags`：0 或 `0x05000000`（EABI v5）。
- 内核按装载偏移重定位；`rcc` **不产生重定位表**，也没有 `PT_DYNAMIC`（见下文"地址物化"）。
- 数据段依次包含：可变 arena（`dsize` 字节）、全局（`gsize` 个字，至少一个）、64 字节参数缓冲区、
  12 字节 PWM 请求块，然后是 `.bss`（由加载器清零）。
- `TEXT_OFF = 0x100`：text 段的文件偏移；其虚拟地址为 0。

没有重定位表不是优化细节，而是设计承诺：每个地址都用位置无关算术物化，因此镜像在目标机上不需要链接
步骤，内核里也不需要动态加载器。

#### LZ4TOS 头（28 字节）

| 偏移 | 字段 |
|---:|---|
| 0 | `"LZ4TOS"` |
| 6 | `u16` 版本（1） |
| 8 | `u32` 原始 ELF 大小 |
| 12 | `u32` LZ4 块大小 |
| 16 | `u32` span 提示（按 4 KiB 取整） |
| 20 | `u32` 保留（0） |
| 24 | `u32` 保留（0） |

`exec()` 先按 span 预留窗口，再直接解压进去；没有该提示的文件会被拒绝。内核侧的确切布局在
`kernel/process.c`（`lz4_wrap_info_prefix`）。

### 寄存器映射与 ABI

#### RV32

| RIR | 机器寄存器 | 说明 |
|---|---|---|
| 0..1 | `s0..s1` | callee saved |
| 2..11 | `s2..s11` | callee saved |
| 12 | `gp` | callee saved |
| 13..15 | `t0..t2` | 本 ABI 中为 callee saved |
| scratch | `t3..t6`、`a0..a7` | |
| args | `a0..a7` | 前 8 个调用参数；溢出/遗留路径用 `data_argbuf[]` |
| globals | `tp` | 固定 `data_g` 基址，入口处初始化一次 |
| return | `a0` | |
| syscall | `a7` = 号，`a0..a2` = 参数 | `ecall` |

#### Thumb-2

| RIR | 机器寄存器 | 说明 |
|---|---|---|
| 0..6 | `r4..r10` | callee saved |
| 7..15 | 栈帧槽 | `[sp, 4*(n-7)]` |
| scratch | `r0..r3`、`r12` | |
| args | `r0..r3` | 前 4 个调用参数；溢出/遗留路径用 `data_argbuf[]` |
| return | `r0` | |
| syscall | `r0` = 号，`r1..r3` = 参数 | `svc #0` |

辅助函数（打印、字符串、浮点、边界）保存 `r4-r11` 且只使用 scratch 寄存器，因此一次调用不可能破坏
存活的 RIR 值。栈帧还包含寄存器分配器的 spill slot，从第 9 个 RIR 槽之后开始。最多 8 个参数（RV32）
或 4 个（Thumb）的调用走这些参数寄存器；更大的调用与 `NATIVEC` 原生参数暂存走 `data_argbuf[]`。
`csc` 把每次调用的 `R_ARG` 记录作为紧邻调用之前的连续块发出，因此没有参数寄存器需要跨过另一次调用
存活；非规范镜像在所有位置回退到 `data_argbuf[]`。

RIR 寄存器分配刻意偏向 callee-saved 密度：跨调用存活的值保存成本为零，这正是递归密集的代码能停在
C 编译器输出几十条指令之内的原因。

### 代码生成

- **两遍，外加 RV32 分支布局。** 第一遍发出尺寸与标签，第二遍发字节。RV32 在两者之间插入一次布局
  扫描做分支松弛：首遍目标距离落在 `-4096..4094` 的条件分支，在其 16 位 `pc_label[]` 条目的空闲高位
  打标记，并作为单条直接 `Bcc`（4 字节）发出，而不是"反向分支跨过 `JAL`"（8 字节）。松弛只会让指令
  变短，所以最终距离不可能越界；更大的目标保留反向 `Bcc`/`JAL` 对以覆盖完整 ±1 MiB。辅助函数与
  Thumb-2 代码尺寸固定（`e_la` 总是同时发出 `movw` 与 `movt`）。
- **标签。** 每条 IR 指令按顺序分配一个标签，因此分支目标是链接期偏移。所以 `LABEL_MAX` 与
  `PC_MAX` 一样会限制程序规模。
- **分支。** Thumb-2 使用 `B.W`（±16 MiB）、`Bcc.W`（±1 MiB）和 `BL`（±16 MiB）；RV32 无条件跳转
  用 `JAL`，目标在 ±4 KiB 内时用直接 `Bcc`，否则回退为跨 `JAL` 的反向近分支。
- **序言裁剪。** 对 IR 无法调用辅助函数或函数的函数，RV32 跳过 `ra` 保存/恢复；当同时没有
  callee-saved 寄存器与 spill slot 需要保存时，整个栈帧一并省略。`main` 的第一条 IR 指令若在不读取
  的情况下覆盖 RIR0，则跳过 `data_rir_argc` 读取。恰好有两条 `R_RET` 的函数在提前返回处内联
  epilogue，而不是跳到共享的那一条。没有 spill slot 的栈帧按实际保存的寄存器计算尺寸并打包，而不是
  预留完整的 callee-save/spill 区域；寄存器参数函数入口处的 `if (arg0 <cmp> imm) return arg0;`
  会作为从 `a0` 直接 `ret` 的形式在序言之前发出，因此 base case 不付任何栈保存或帧搭建成本。这从叶子
  函数里去掉两次内存操作、从多数入口去掉三条指令、从常见提前返回去掉一次被执行的跳转。
- **RV32 调用/返回序列融合。** 单参数调用若其参数生产者是简单寄存器运算，且临时值在 `CALL` 之后即死，
  就直接写入参数寄存器，`ARG` 拷贝随之消失。最终返回值生产者直接写 `a0` 并跳过最后的 `RET` 移动；
  该临时值若别处未被触碰，它的 callee-saved 寄存器也不必保存。当 `CALL` 结果正好喂给这个最终生产者
  且别处不再使用，它就留在 `a0`，临时值同样被消除。被分支目标或不受支持的模式仍走正常路径。
- **地址物化。** RV32 使用 `auipc`+`addi`（以及 `tp` 相对短偏移）。Thumb-2 保留 `r11` 作为固定
  `data_g` 基址，因此全局、数组与多数数据缓冲区使用 `r11` 相对或比例寻址；PC 相对标签用 `e_la`
  （`bl .+4`、`bic`、`movw`/`movt` 在 LR 中做差），并保持镜像无重定位。
- **数据对齐。** `rcc_arch_data_align()` 在 RV32 上是 16，在 ARM 上是 32；ARM MPU 的最小区域是
  32 字节，而 16 对齐的 arena 会让数据段头几个字落进只读代码区。
- **除法。** RV32 对变量除数使用 `div/divu/rem/remu`；Thumb-2 使用 `sdiv`+`mls`，或对非负循环归纳
  操作数配非常量幂除数使用无符号 `umull` 倒数。已知编译期常量除数时，Thumb-2 还会跳过 `sdiv` 的
  零保护。循环内，编译期非零常量除数会做强度削减：`/`、`%` 用 `?1`、二的幂用移位、其它常量用 32 位
  倒数乘高位。规范非负 `for` 归纳操作数直接用向上取整倒数，跳过 abs/符号包装与商修正分支。直线常量
  除法仍保持一条硬件指令，以免 `bigir`/`hugeir` 代码体积增长。当边界不小于 4 且含此类除数的规范循环
  存在空闲 callee-saved RIR 寄存器时，两条指令的 32 位 magic 在循环 preheader 装载一次并跨轮复用。
- **RV32 指令选择。** 小的 `R_ADDI`/`R_SUBI` 立即数变成一条 `addi`，而不是 `li t3 + add/sub`；
  `R_ADDI`/`R_SUBI` 0 变成移动；`R_MULI` 乘 0/1/-1/二的幂变成一条指令；与 0 比较的立即数分支直接用
  `x0` 比较。当除数是前面非零的 `R_CONST`，或被提升进外层循环 preheader 且循环内未被重写的非零常量时，
  `R_DIV`/`R_MOD` 跳过除零保护；循环体常量除数使用上面的倒数机制（读取已提升的存活除数寄存器而不是
  重新物化）；内部调用使用单条 `jal`（镜像在 ±1 MiB 内）而不是 `auipc+jalr`；最终 `R_RET` 直接
  fallthrough 进 epilogue。所有后端也只保存函数实际用到的 callee-saved 寄存器：RV32 去掉未使用的
  `sw`/`lw` 序言条目，Thumb 只 push/pop 子集（仅 `r4..r7` 存活时用 16 位形式）。这让
  `bigir`/`hugeir` 的原生 text 缩减约 26–40%。
- **Thumb-2 后端。** RIR 0..7 放在 callee-saved 的 `r4..r10` 与 `r12`（`r11` 保存 `data_g`；
  辅助函数保护 `r12`）。操作数与目的直接用这些寄存器，立即数折叠进 add/sub/compare 形式，全局/数组
  访问使用 `r11` 或比例索引 `ldr`/`str`，而不是反复做 PC 相对地址物化。它与 RV32 共享规范循环边界
  检查消除，把简单 `for` 循环旋转为底测形式（优先内层循环），把函数入口与循环头对齐到 4 字节，只对
  实际触达的栈槽/spill 计算 8 字节对齐帧，在序言之前从 `r0` 返回简单参数检查，并融合简单单参数生产者、
  最终返回值生产者、调用结果消费者与 `LOADA`+消费者对。已提升 magic 的常量 `%` 若喂给立即数 `ADD`，
  用 `add + mls` 把商乘减折叠进累加。对 scratch 安全的算术循环，常量倒数 magic 与除数提升到
  `r0`/`r1`；而 `csc` 的 2x/4x 循环展开在两个后端上都削减每轮比较/分支开销。
- **全局寻址与边界检查。** RV32 保留 `tp` 作为固定 `data_g` 基址，而不是每次访问都物化它；当 arena、
  参数缓冲区、stat 缓冲与 argc 槽能用一条 `addi` 容纳时，通过固定 `tp` 相对偏移访问；小的全局/字段
  字节偏移直接折叠进 `lw`/`sw` 立即数。对边界提升之后（无外部入口、`i`/边界未被重写）的规范
  `for (i = 0; i < len; i = i + 1)` 循环，匹配的 `LOADA`/`STOREA` 访问省略每次访问的无符号边界检查。
  带匹配数组访问的简单循环还会把 `tp + i*4` 保存在 scratch `t4`，把每次访问变成直接的
  `lw`/`sw offset(t4)`，而不是重算索引地址。若此类循环无分支、边界是匹配所有数组长度的正常量、且索引
  在循环后即死，循环头改为拿 `t4` 与保存在（现已空闲的）索引寄存器中的结束指针比较，并去掉索引自增
  （循环体/回边从每轮五条指令降为四条）。
- **浮点。** 只有 Q16.16：乘法用 `smull`，除法用 16 步移位/减法循环。`print(float)` 最多打印四位
  小数并去掉尾随零；`printf("%.Nf")` 保留恰好 N 位。

配合 `csc` 的不可达尾部清理、RV32 近分支松弛、寄存器参数传递、序言裁剪与调用/返回生产者融合，
`benchloop` 原生 text 为 368 B（原 388 B），`benchfib` 为 404 B（原 516 B）；提升后的循环条件每轮
执行一条 `bge` 而不是 `blt` + `j`，`fib` 把参数放在 `a0` 而不是 `data_argbuf`，其 base guard 在
序言之前返回，递归尾部直接在 `a0` 产出结果。同板 ESP32-C3 A/B 测得 `benchloop` 458 -> 327 ms；
递归 `fib(24)` 现为 18 ms（宿主机构建镜像，同一板次）。TinyOS `bench/bench.c` 在同块 C3 上当时测得
`fib` 18、`loop` 15-16、`array` 32、`div` 17 ms；`bench.c` 原生镜像为 1,844 B（上述 C3 数字早于
循环展开）。在 RP2350（Raspberry Pi Pico 2，150 MHz）上，当前 `bench/bench.c` 的校准均值
（7 次运行，四个校验和全部核对；设备时基相对宿主墙钟校准至 0.06% 以内）为：

| 内核 | M33 Thumb-2 `rcc` | M33 `clang -O2` | Hazard3 RV32 `rcc` | Hazard3 `clang -O2` |
|---|---:|---:|---:|---:|
| `fib(24)` | 15.0 | 13.0 | 14.6 | 14.6 |
| `loop`（300,000） | 13.0 | 9.0 | 10.7 | 15.3 |
| `array`（256x1000x2） | 16.6 | 9.7 | 16.1 | 15.3 |
| `div`（200,000 次 `% 7`） | 10.0 | 33.0 | 9.9 | 20.3 |

TinyGo 0.42（`-target=pico2`，默认 `-opt=z`）在 M33 上测得 12.0 / 14.0 / 24.0 / 18.0 ms，`-opt=2`
为 11.0 / 8.0 / 7.0 / 26.0 ms。MicroPython 1.29.0 在 M33 上测得 1096.9 / 1219.9 / 2014.7 /
695.0 ms（字节码）与 634.8 / 530.1 / 1148.5 / 367.3 ms（`@micropython.native`）。完整双语对比与
时基校准方法在仓库 README。

关于演进轨迹的诚实说明：Thumb-2 后端在优化序列开始前是 37 / 43-44 / 111 / 43-44 ms。今天与
`clang` 的这个差距是具体优化换来的，不是挑基准挑出来的。

### 上限

| 上限项 | 宿主 | 板上（`__riscv` / `__arm__`） |
|---|---:|---:|
| RIR8 镜像（`RIR_MAX`） | 1 MiB | 1 MiB |
| IR 指令（`PC_MAX`） | 65,536 | 8,192 |
| 标签（`LABEL_MAX`） | 131,072 | 12,288 |
| Text（`TEXT_MAX`） | 1 MiB | 128 KiB |
| 函数（`FUNC_MAX`） | 1,024 | 1,024 |
| 字符串池（`RCC_STR_MAX`） | 4,096 B | 4,096 B |
| Arena（`RCC_ARENA_MAX`） | 2,048 B | 2,048 B |
| 窗口（ESP32-C3 / rv32） | — | 128 KiB |

`rcc` 生成原生代码，因此其输出不受 `rvm` 固定全局/字符串/arena/帧窗口的限制：输入侧的字符串/arena/
函数缓冲区刻意大于 `rvm`（4 KiB 字符串、2 KiB arena、1024 个函数），全局不设上限，帧大小跟随程序实际
使用的 spill slot。板上编译器自己的指令/标签表仍要装进它的 C3 窗口，这就是板上 `PC_MAX`/`LABEL_MAX`
小于宿主的原因。

这个不对称正是成对存在的实际理由：在限制宽松的宿主上写和测，在限制紧张的地方部署，而同一份 IR 原样
跨过这条边界。

RIR8 输入**不**驻留内存：8 字节记录通过 2 KiB 滑动块加一个记录解码缓存读取，u16 函数表、字符串池与
arena 各自只拷贝一次。RIR8 分支目标在解码期由 PC 相对转换为绝对。若镜像使用 `argc`/`argv` 原生，
`rcc` 在 arena 尾部预留 `16 * 4 + 256 = 320` 字节用于 argv 偏移表与参数字符串。每个后端（RV32、
Thumb-2、Thumb-1）在启动时从 TinyOS 初始栈填充该表，因此 IR 程序看到的是普通的 arena 字符串偏移。
板上标签/PC 表保持窄：第二遍的 `label_seen`/`label_used` 是位图（各 1.5 KiB，而不是 16 KiB 字节），
`pc_label` 与标签引用是有符号 16 位索引，函数 PC/顺序/argc 表是 16 位；`label_off` 把每个偏移压进
24 位（3 字节，12,288 个标签共 36 KiB，而不是 64 KiB；16 位装不下 128 KiB 板上 text）。
板上 `rcc.o` 的 `.bss` 现为 79,104 B，配合 `PC_MAX=8192`/`LABEL_MAX=12288`。加上 RIR8+ ALU
与 RIR8 v2 支持后，C3/RV32 ELF 跨度为 112,916 B（112 KiB 窗口）、Thumb-2 109,516 B
（108 KiB 窗口）、Thumb-1 107,956 B（108 KiB 窗口），均低于 128 KiB 预算；C3/RV32 距下一个
116 KiB 档还剩 1,772 B。`LABEL_MAX` 按实测拟合 `labels ≈ nir + 2.05 × nfunc + 35` 定，
理论上界 11,271，留 9% 余量。

容量说明：标签成本约为每条 IR 指令 1.45 个，因为 `%` 与 `/` 需要符号修正。超出上限的程序会带具名诊断
停止（`pc out of range`、`too many labels`、`text overflow`、`cannot read input`）。

### 支持的 IR

所有后端都实现了每个 RIR8 v1 操作码以及普通（4 × 有符号 12 位）与宽记录（常量、算术、比较、分支、
调用/递归、全局、带边界的数组、`LOADD/STORED`、字节字符串、Q16.16 浮点、打印族、原生 syscall，
以及所有后端上的 `argc`/`argv` 原生）。RIR8+ 追加的 ALU 操作码（69–83：`AND/OR/XOR/NOT`、
`SHL/SHRU/SHR/LSRI`、`LTU/LEU/GTU/GEU`、`DIVU/MODU`、`PUTC`）在 RV32、Thumb-2、Thumb-1
三个后端上均已实现。RIR8 v2（84–97，字节内存模型：`LD*/ST*`、`ENTER/LOCAL`、`CALLR`、
`MEMCPY/MEMSET*`）也在三个后端上实现：初始化数据放在 arena 0 起，BSS/参数/栈帧位于同一块
按镜像大小计算出的 arena（静态数据、BSS、参数区，加上按 IR 的 `R_ENTER` 帧大小和调用图估算的
栈帧需求，最多 `max(44, nfunc)` 层），`CALL`/`CALLR` 在原生调用点保存/恢复 v2 帧基址与
栈指针，间接调用经共享分派辅助函数查函数表。不支持的未来操作码会以
`rcc: thumb2: NN not implemented yet` 停止，而不是发出错误代码。

### 运行时辅助函数

`rcc` 只发出镜像实际用到的辅助函数组。扫描会遍历 RIR 操作码并选择：

| 组 | 由谁选中 |
|---|---|
| 边界/panic | `BOUNDS`、`LOADA`、`STOREA`、`STOREA_I`、`LOADB`、`STOREB` |
| 整数打印 | `PRINT`、`PRINTV`，以及浮点打印 |
| 字符串打印 | `PRINTSTR` |
| 字符串长度/比较/拷贝/拼接 | `STRLEN`、`STRCMP`、`STRCPY`、`STRCAT` |
| `atoi` | `ATOI` |
| 浮点乘/除/打印 | `FMUL`、`FDIV`、`PRINTFIX`、`PRINTFIXV`、`PRINTFIXN` |
| capture | `capture` 原生 |

依赖会被折叠进去（字符串比较会带上长度辅助函数，浮点打印会带上整数打印器）。被调用但从未绑定的辅助
函数是编译错误，因此缺失依赖会让构建失败，而不是跳到第一遍遗留的旧偏移。

对 `.tos` 信封的影响，三个原生后端，同一批 44 个测试程序：

| 后端 | 之前 | 之后 |
|---|---:|---:|
| RV32 | 236,029 | 144,425（61.2%） |
| Thumb-2 | 284,425 | 180,435（63.4%） |
| Thumb-1 | 225,635 | 142,623（63.2%） |

小程序获益最大，因为固定运行时原本占了它们镜像的绝大部分：

| 用例 | 之前 | 之后 |
|---|---:|---:|
| `hello`（RV32） | 3,595 | 527 |
| `hello`（Thumb-2） | 3,113 | 447 |
| `hello`（Thumb-1） | 2,599 | 415 |
| `arith`（RV32） | 3,017 | 817 |
| `str`（Thumb-2） | 5,619 | 4,366 |

最大的镜像由自身代码主导（`bigir` 为 87.7%）。给个尺度：原生 `hello world` 在 RV32 上 527 字节、
Thumb-2 上 447 字节——小到让板上就地编译成为现实选项，而不是炫技。

### 测试

宿主构建（不需要目标机就能检查产物）：

```sh
gcc -std=gnu11 -O2 -I include -I ../user -DRCC_ARCH_RV32 ../user/rcc/rcc.c -o build/rcc
gcc -std=gnu11 -O2 -I include -I ../user -DRCC_ARCH_THUMB2 ../user/rcc/rcc.c -o build/rcc-arm
# ARMv6-M (RP2040):
gcc -std=gnu11 -O2 -I include -I ../user -DRCC_ARCH_THUMB1 ../user/rcc/rcc.c -o build/rcc-m0
```

`tools/test.py` 构建宿主 `rcc` 后端，并把每个黄金用例跑两遍：一遍走 `rvm`，一遍作为原生 RV32 代码
（`PASS name (+native, ELF OK)`）。它比对两侧的期望输出子串，然后用 `tools/check_tos.py` 校验
`.tos` 信封：LZ4TOS 头、存储式 LZ4 字面量长度，以及一个 `e_machine` 正确、`e_entry = 0`、至少有一个
`PT_LOAD` 的 ELF32 `ET_DYN`。它还会把每个用例（含 `args`/`args2`）过一遍 Thumb-2 与 Thumb-1 后端
并校验 ARM ELF 头；这些只做到构建 + ELF 校验，因为宿主测试不执行 ARM 代码。更深的检查（程序头，以及
由 PT_NOTE 栈提示推导的 `exec()` 窗口）使用 TinyOS `scripts/elfwin.py`。板侧验证把 `.tos` 放进
TinyOS 的 `files.local/bin/`，用 `configs/rv32-rir.conf` 或 `configs/arm-rir.conf` 构建，然后跑
`tostest smoke`。原生输出必须等于同一镜像在 `rvm` 下的输出（去掉 summary 行）。完整流程见 TinyOS
`docs/TESTING.md` §4.4/4.5。

### Porting

The TinyOS on-device sources are the single source of truth in `../user/rcc/`
(rcc.c, rv32.inc, thumb2.inc, thumb1.inc). This repository has no separate
source copy to sync.

## English

`rcc` turns a RIR8 image into a TinyOS-loadable native program:

```text
rcc input.rir output.tos
```

This is the part that makes the toolchain more than a scripting environment. `rcc` is a real code
generator with three machine-code backends, register allocation, branch relaxation, peephole
selection and runtime-helper pruning. Its benchmark peer is `clang -O2`, not another interpreter —
and on constant division it wins outright.

It also runs on the target. The same source file compiled for the board becomes an on-device
compiler, so a machine running TinyOS can turn a RIR8 image into native code by itself.

The output is an ELF32 `ET_DYN` wrapped in a stored-LZ4TOS envelope. One source tree emits either
target: `rcc.c` is the shared driver and includes exactly one backend,

```text
../user/rcc/rcc.c       RIR8 reader/decoder, analysis, two-pass driver, ELF/LZ4TOS, layout
../user/rcc/rv32.inc    RV32IM backend
../user/rcc/thumb2.inc  Thumb-2 backend (ARMv7-M / ARMv8-M Mainline)
```

Selection is by architecture at build time (`__riscv` / `RCC_ARCH_RV32`, `__arm__` /
`RCC_ARCH_THUMB2`). A board therefore carries only its own backend — the ESP32-C3 and Pico 2 builds
never pay for each other's instruction selection.

### Output image

```text
file 0x000  LZ4TOS header (28 bytes)
file 0x01c  stored-LZ4 token(s) + ELF
file 0x100  ELF .text      (vaddr 0, RX)
            padding to 16/32
            ELF data       (vaddr = align(text, arch), RW)
```

- ELF: `ET_DYN`, `e_entry = 0`, two `PT_LOAD` segments, no section table.
- `e_machine`: 243 (`EM_RISCV`) or 40 (`EM_ARM`); `e_flags`: 0 or `0x05000000` (EABI v5).
- The kernel relocates by load bias; `rcc` emits **no relocation table** and no `PT_DYNAMIC` (see
  *Address materialisation* below).
- The data segment holds, in order: the mutable arena (`dsize` bytes), globals (`gsize` words, at
  least one), the 64-byte argument buffer, the 12-byte PWM request block, then `.bss` (zero-filled
  by the loader).
- `TEXT_OFF = 0x100`: the text segment's file offset; its virtual address is 0.

The absence of relocations is not an optimisation detail, it is a design commitment: every address
is materialised with position-independent arithmetic, so an image needs no linker step on the target
and no dynamic loader in the kernel.

#### LZ4TOS header (28 bytes)

| Offset | Field |
|---:|---|
| 0 | `"LZ4TOS"` |
| 6 | `u16` version (1) |
| 8 | `u32` raw ELF size |
| 12 | `u32` LZ4 block size |
| 16 | `u32` span hint (rounded to 4 KiB) |
| 20 | `u32` reserved (0) |
| 24 | `u32` reserved (0) |

`exec()` reserves the window from the span before decompressing straight into it; a file without the
hint is refused. The exact kernel-side layout is in `kernel/process.c` (`lz4_wrap_info_prefix`).

### Register mapping and ABI

#### RV32

| RIR | Machine | Notes |
|---|---|---|
| 0..1 | `s0..s1` | callee saved |
| 2..11 | `s2..s11` | callee saved |
| 12 | `gp` | callee saved |
| 13..15 | `t0..t2` | callee saved in this ABI |
| scratch | `t3..t6`, `a0..a7` | |
| args | `a0..a7` | first 8 call arguments; overflow/legacy uses `data_argbuf[]` |
| globals | `tp` | fixed `data_g` base, initialised once at entry |
| return | `a0` | |
| syscall | `a7` = number, `a0..a2` = args | `ecall` |

#### Thumb-2

| RIR | Machine | Notes |
|---|---|---|
| 0..6 | `r4..r10` | callee saved |
| 7..15 | frame slots | `[sp, 4*(n-7)]` |
| scratch | `r0..r3`, `r12` | |
| args | `r0..r3` | first 4 call arguments; overflow/legacy uses `data_argbuf[]` |
| return | `r0` | |
| syscall | `r0` = number, `r1..r3` = args | `svc #0` |

Helpers (print, strings, float, bounds) save `r4-r11` and use only the scratch registers, so a call
cannot clobber a live RIR value. The frame also holds the register allocator's spill slots, starting
after the nine RIR slots. Calls with up to 8 arguments (RV32) or 4 (Thumb) pass them in those
argument registers; larger calls and `NATIVEC` native argument staging use `data_argbuf[]`. `csc`
emits each call's `R_ARG` records as one contiguous block immediately before the call, so no
argument register has to survive another call; non-canonical images fall back to `data_argbuf[]`
everywhere.

The RIR register assignment is chosen for callee-saved density: values that live across a call cost
nothing to preserve, which is what keeps recursion-heavy code within tens of instructions of a C
compiler's output.

### Code generation

- **Two passes, plus RV32 branch layout.** Pass 1 emits sizes and labels; pass 2 emits bytes. On RV32
  a layout pass runs between them for branch relaxation: a conditional branch whose first-pass
  target distance fits `-4096..4094` is marked in the spare high bit of its 16-bit `pc_label[]`
  entry and emitted as one direct `Bcc` (4 bytes) instead of an inverted branch over `JAL`
  (8 bytes). Relaxing only shrinks instructions, so the final distance cannot leave range; larger
  targets keep the inverted `Bcc`/`JAL` pair for the full ±1 MiB range. Helper and Thumb-2 code has
  fixed sizes (`e_la` always emits `movw` *and* `movt`).
- **Labels.** One label per IR instruction is allocated in order, so branch targets are link-time
  offsets. `LABEL_MAX` therefore bounds the program as much as `PC_MAX` does.
- **Branches.** Thumb-2 uses `B.W` (±16 MiB), `Bcc.W` (±1 MiB) and `BL` (±16 MiB); RV32 uses `JAL`
  for unconditional jumps and a direct `Bcc` when the target fits ±4 KiB, falling back to an
  inverted near branch over `JAL` otherwise.
- **Prologue trimming.** RV32 skips the `ra` save/load for functions whose IR cannot call a helper
  or function, and omits the stack frame entirely when there are also no callee-saved registers or
  spill slots to save. `main` skips the `data_rir_argc` load when its first IR instruction
  overwrites RIR0 without reading it. Functions with exactly two `R_RET` instructions inline the
  epilogue at the early return instead of branching to the shared one. Frames without spill slots are
  sized and packed from the actually saved registers instead of reserving the full callee-save/spill
  area, and an entry guard `if (arg0 <cmp> imm) return arg0;` in a register-argument function is
  emitted before the prologue as a direct `ret` from `a0`, so base cases pay no stack saves or frame
  setup. This removes two memory operations from leaf functions, three instructions from most entry
  points, and a taken jump from common early returns.
- **RV32 fused call/return sequences.** A single-argument call whose argument producer is a simple
  register op writes directly into the argument register when the temporary is dead after the
  `CALL`, so the `ARG` copy disappears. A final return producer writes `a0` and skips the final
  `RET` move; if that temporary is untouched elsewhere, its callee-saved register is not saved. When
  a `CALL` result feeds that final producer and is unused elsewhere, it stays in `a0` and its
  temporary is elided too. Branch-targeted or unsupported patterns stay on the normal path.
- **Address materialisation.** RV32 uses `auipc`+`addi` (and `tp`-relative short offsets). Thumb-2
  reserves `r11` as the fixed `data_g` base, so globals, arrays and most data buffers use direct
  `r11`-relative or scaled index addressing; PC-relative labels use `e_la` (`bl .+4`, `bic`,
  `movw`/`movt` delta in LR) and keep the image relocation-free.
- **Data alignment.** `rcc_arch_data_align()` is 16 on RV32 and 32 on ARM; the ARM MPU's smallest
  region is 32 bytes, and a 16-aligned arena made the first words of the data segment land in the
  read-only code region.
- **Division.** RV32 uses `div/divu/rem/remu` for variable divisors; Thumb-2 uses `sdiv`+`mls`, or an
  unsigned `umull` reciprocal for a non-negative loop induction operand with a non-power-of-two
  constant divisor. Thumb-2 also skips the `sdiv` zero guard when a compile-time constant divisor is
  known. Inside loops, compile-time non-zero constant divisors are strength-reduced: `/` and `%` by
  `?1`, power-of-two shifts, and a 32-bit reciprocal multiply-high for other constants. A canonical
  non-negative `for` induction operand uses the ceil reciprocal directly, skipping the abs/sign
  wrapper and quotient correction branch. Straight-line constant divisions stay one hardware
  instruction so `bigir`/`hugeir` code size does not grow. When a canonical loop with a constant
  bound of at least four contains such a divisor and a callee-saved RIR register is free, the
  two-instruction 32-bit magic is loaded once in the loop preheader and reused across iterations.
- **RV32 instruction selection.** Small `R_ADDI`/`R_SUBI` immediates become one `addi` instead of
  `li t3 + add/sub`; `R_ADDI`/`R_SUBI` 0 become moves, `R_MULI` by 0/1/-1/power-of-two becomes one
  instruction, and immediate branches against 0 compare with `x0` directly. `R_DIV`/`R_MOD` skip
  their divide-by-zero guard when the divisor is a preceding non-zero `R_CONST` or a non-zero
  constant hoisted into an enclosing loop preheader and never rewritten in the loop, and loop-body
  constant divisors use the reciprocal machinery above (reading a live hoisted divisor register
  instead of rematerialising it); internal calls use a single `jal` (the image fits the ±1 MiB
  range) instead of `auipc+jalr`; and a final `R_RET` falls through into the epilogue. All backends
  also save only the callee-saved registers a function actually uses: RV32 drops unused `sw`/`lw`
  prologue entries, while Thumb pushes/pops a subset (using the 16-bit form when only `r4..r7` are
  live). This cuts `bigir`/`hugeir` native text by about 26–40%.
- **Thumb-2 backend.** RIR 0..7 live in callee-saved `r4..r10` and `r12` (`r11` holds `data_g`;
  helpers preserve `r12`). Operands and destinations use those registers directly, immediates fold
  into add/sub/compare forms, and global/array accesses use `r11` or scaled-index `ldr`/`str` instead
  of repeated PC-relative address materialisation. It shares the canonical-loop bounds-check elision,
  rotates simple `for` loops to bottom-tested form with inner loops preferred, aligns function entries
  and loop headers to 4 bytes, sizes 8-byte-aligned frames only for touched stack slots/spills,
  returns simple argument guards from `r0` before the prologue, and fuses simple single-argument
  producers, final return producers, call-result consumers and `LOADA`+consumer pairs. A
  hoisted-magic constant `%` feeding an immediate `ADD` uses `add + mls` to fold the quotient
  multiply/subtract into the accumulation. For scratch-safe arithmetic loops, constant reciprocal
  magic and the divisor are hoisted to `r0`/`r1`, while `csc`'s 2x/4x loop unroll cuts the
  per-iteration compare/branch overhead on both backends.
- **Global addressing and bounds checks.** RV32 reserves `tp` as the fixed `data_g` base instead of
  materialising it at every access, and reaches the arena, argument buffer, stat buffer and argc slot
  via fixed `tp`-relative offsets when they fit one `addi`; small global/field byte offsets fold
  directly into `lw`/`sw` immediates. For canonical `for (i = 0; i < len; i = i + 1)` loops after
  bound hoisting (no external entry, no rewrite of `i`/bound), matching `LOADA`/`STOREA` accesses
  omit the per-access unsigned bounds check. Simple loops with matching array accesses also keep
  `tp + i*4` in scratch `t4`, turning each access into a direct `lw`/`sw offset(t4)` instead of
  recomputing the index address. If such a loop is branch-free, its bound is a positive constant
  matching every array length, and the index is dead after the loop, the header compares `t4` against
  an end pointer held in the now-unused index register and the index increment is dropped (five
  instructions per iteration become four for the loop body/back-edge).
- **Float.** Q16.16 only: `smull` for multiply, a 16-step shift/subtract loop for divide.
  `print(float)` prints up to four decimals with trailing zeros removed; `printf("%.Nf")` keeps
  exactly N digits.

With `csc`'s unreachable-tail cleanup, RV32 near-branch relaxation, register argument passing,
prologue trimming and fused call/return producers, `benchloop` native text is 368 B (was 388 B) and
`benchfib` is 404 B (was 516 B); the hoisted loop condition executes one `bge` per iteration instead
of `blt` + `j`, `fib` passes its argument in `a0` instead of `data_argbuf`, its base guard returns
before the prologue, and its recursive tail produces the result directly in `a0`. A same-board
ESP32-C3 A/B measured `benchloop` 458 -> 327 ms; recursive `fib(24)` is now 18 ms (host-built
images, same board session). On TinyOS `bench/bench.c` on the same C3 the four kernels measured
`fib` 18, `loop` 15-16, `array` 32 and `div` 17 ms at that point; the `bench.c` native image is
1,844 B (the C3 figures above predate the loop-unroll pass). On RP2350 (Raspberry Pi Pico 2,
150 MHz), the current calibrated means from `bench/bench.c` (7 runs, all four checksums verified;
device timebases calibrated against the host wall clock to within 0.06%) are:

| kernel | M33 Thumb-2 `rcc` | M33 `clang -O2` | Hazard3 RV32 `rcc` | Hazard3 `clang -O2` |
|---|---:|---:|---:|---:|
| `fib(24)` | 15.0 | 13.0 | 14.6 | 14.6 |
| `loop` (300,000) | 13.0 | 9.0 | 10.7 | 15.3 |
| `array` (256x1000x2) | 16.6 | 9.7 | 16.1 | 15.3 |
| `div` (200,000 `% 7`) | 10.0 | 33.0 | 9.9 | 20.3 |

TinyGo 0.42 (`-target=pico2`, default `-opt=z`) measured 12.0 / 14.0 / 24.0 / 18.0 ms on M33 and
11.0 / 8.0 / 7.0 / 26.0 ms with `-opt=2`. MicroPython 1.29.0 measured 1096.9 / 1219.9 / 2014.7 /
695.0 ms bytecode and 634.8 / 530.1 / 1148.5 / 367.3 ms with `@micropython.native` on M33. The full
bilingual comparison and time-base calibration method are in the repository README.

For honesty about the trajectory: the Thumb-2 backend started at 37 / 43-44 / 111 / 43-44 ms before
this optimization sequence, i.e. the distance to `clang` here was earned by specific passes, not by
a favourable benchmark choice.

### Limits

| Limit | Host | Board (`__riscv` / `__arm__`) |
|---|---:|---:|
| RIR8 image (`RIR_MAX`) | 1 MiB | 1 MiB |
| IR instructions (`PC_MAX`) | 65,536 | 8,192 |
| Labels (`LABEL_MAX`) | 131,072 | 12,288 |
| Text (`TEXT_MAX`) | 1 MiB | 128 KiB |
| Functions (`FUNC_MAX`) | 1,024 | 1,024 |
| String pool (`RCC_STR_MAX`) | 4,096 B | 4,096 B |
| Arena (`RCC_ARENA_MAX`) | 2,048 B | 2,048 B |
| Window (ESP32-C3 / rv32) | — | 128 KiB |

`rcc` compiles native code, so its output is not capped by `rvm`'s fixed global/string/arena/frame
windows: input-side string/arena/function buffers are deliberately larger than `rvm`'s (4 KiB
strings, 2 KiB arena, 1024 functions), globals are not capped, and frame size follows the spill
slots the program uses. The board compiler's own instruction/label tables still have to fit its C3
window, which is why the board `PC_MAX`/`LABEL_MAX` are smaller than the host's.

That asymmetry is the practical reason the pair exists: write and test on the host where limits are
loose, deploy where they are tight, and let the same IR cross the boundary unchanged.

The RIR8 input is **not** held in memory: 8-byte records are read through a 2 KiB sliding block with
a one-record decode cache, and the u16 function table, string pool and arena are each copied once.
RIR8 branch targets are converted from PC-relative to absolute during decode. If the image uses the
`argc`/`argv` natives, `rcc` reserves `16 * 4 + 256 = 320` extra bytes at the end of the arena for an
argv offset table and argument strings. Every backend (RV32, Thumb-2 and Thumb-1) fills that table at
startup from the TinyOS initial stack, so the IR program sees ordinary arena string offsets. The
board label/PC tables are kept narrow: pass-2 `label_seen`/`label_used` are bitsets (1.5 KiB each
instead of 16 KiB bytes), `pc_label` and label references are signed 16-bit indices, and function
PC/order/argc tables are 16-bit; `label_off` packs each offset into 24 bits (36 KiB for 12,288 labels
instead of 64 KiB, since 16 bits cannot cover 128 KiB of board text). The board `rcc.o` now has
79,104 B of `.bss` with `PC_MAX=8192`/`LABEL_MAX=12288`. With RIR8+ ALU and RIR8 v2 support the
C3/RV32 ELF span is 112,916 B (112 KiB window), Thumb-2 is 109,516 B (108 KiB) and Thumb-1 is
107,956 B (108 KiB), all under the 128 KiB budget; C3/RV32 is 1,772 B below the next 116 KiB
bucket. `LABEL_MAX` comes from the measured fit `labels ≈ nir + 2.05 × nfunc + 35`, whose analytical
ceiling is 11,271 — 9% of headroom.

Capacity note: labels cost about 1.45 per IR instruction because `%` and `/` need sign fixups. A
program over a limit stops with a named diagnostic (`pc out of range`, `too many labels`,
`text overflow`, `cannot read input`).

### Supported IR

Every RIR8 v1 opcode and both normal (4 × signed 12-bit) and wide records are implemented on all
backends (constants, arithmetic, comparisons, branches, calls/recursion, globals, arrays with
bounds, `LOADD/STORED`, byte strings, Q16.16 float, print family, native syscalls, and the
`argc`/`argv` natives on all backends). The appended RIR8+ ALU opcodes (69–83: `AND/OR/XOR/NOT`,
`SHL/SHRU/SHR/LSRI`, `LTU/LEU/GTU/GEU`, `DIVU/MODU`, `PUTC`) are implemented on RV32, Thumb-2 and
Thumb-1. RIR8 v2 (84–97, byte-addressed memory model: `LD*/ST*`, `ENTER/LOCAL`, `CALLR`,
`MEMCPY/MEMSET*`) is implemented on all three backends too: initialized data starts at arena
offset 0, BSS/args/stack frames share the same arena, and the generated native program sizes that
arena from the image's data/BSS/argument area plus the stack-frame need computed from the IR's
`R_ENTER` frames and call graph (up to `max(44, nfunc)` activations; no fixed 64 KiB reservation).
`CALL`/`CALLR` save and restore the v2 frame base and stack pointer around native calls, and
indirect calls dispatch through a shared function table helper. Unsupported future opcodes stop
with `rcc: thumb2: NN not implemented yet` rather than emitting wrong code.

### Runtime helpers

`rcc` emits only the helper groups an image actually uses. The scan walks the RIR opcodes and
selects:

| group | selected by |
|---|---|
| bounds/panic | `BOUNDS`, `LOADA`, `STOREA`, `STOREA_I`, `LOADB`, `STOREB` |
| integer printing | `PRINT`, `PRINTV`, and float printing |
| string printing | `PRINTSTR` |
| string length/compare/copy/cat | `STRLEN`, `STRCMP`, `STRCPY`, `STRCAT` |
| `atoi` | `ATOI` |
| float mul/div/print | `FMUL`, `FDIV`, `PRINTFIX`, `PRINTFIXV`, `PRINTFIXN` |
| capture | the `capture` native |

Dependencies are folded in (a string compare pulls in the length helper, float printing pulls in the
integer printer). A helper that is called but never bound is a compile error, so a missing
dependency fails the build instead of jumping to a stale pass-1 offset.

Effect on the `.tos` envelope, all three native backends, the same 44 test programs:

| backend | before | after |
|---|---:|---:|
| RV32 | 236,029 | 144,425 (61.2%) |
| Thumb-2 | 284,425 | 180,435 (63.4%) |
| Thumb-1 | 225,635 | 142,623 (63.2%) |

Small programs gain the most because the fixed runtime was most of their image:

| case | before | after |
|---|---:|---:|
| `hello` (RV32) | 3,595 | 527 |
| `hello` (Thumb-2) | 3,113 | 447 |
| `hello` (Thumb-1) | 2,599 | 415 |
| `arith` (RV32) | 3,017 | 817 |
| `str` (Thumb-2) | 5,619 | 4,366 |

The largest images are dominated by their own code (87.7% for `bigir`). For scale: a native
`hello world` is 527 bytes on RV32 and 447 on Thumb-2 — small enough that on-device compilation is a
practical option rather than a curiosity.

### Testing

Host build (output can be inspected without a target):

```sh
gcc -std=gnu11 -O2 -I include -I ../user -DRCC_ARCH_RV32 ../user/rcc/rcc.c -o build/rcc
gcc -std=gnu11 -O2 -I include -I ../user -DRCC_ARCH_THUMB2 ../user/rcc/rcc.c -o build/rcc-arm
# ARMv6-M (RP2040):
gcc -std=gnu11 -O2 -I include -I ../user -DRCC_ARCH_THUMB1 ../user/rcc/rcc.c -o build/rcc-m0
```

`tools/test.py` builds the host `rcc` backends and runs every golden case twice: once through `rvm`
and once as native RV32 code (`PASS name (+native, ELF OK)`). It matches the expected output
substrings from both sides, then validates the `.tos` envelope with `tools/check_tos.py`: the LZ4TOS
header, the stored-LZ4 literal length, and an ELF32 `ET_DYN` with the expected `e_machine`,
`e_entry = 0` and at least one `PT_LOAD`. It also compiles every case (including `args`/`args2`)
through the Thumb-2 and Thumb-1 backends and validates their ARM ELF headers; those stop at build +
ELF validation because the host test does not execute ARM code. Deeper inspection (program headers,
and the `exec()` window derived from the PT_NOTE stack hint) uses TinyOS `scripts/elfwin.py`.
Board-side verification stages the `.tos` under `files.local/bin/` in TinyOS, builds with
`configs/rv32-rir.conf` or `configs/arm-rir.conf`, and runs `tostest smoke`. The native output must
equal `rvm`'s output for the same image, minus the summary line. See TinyOS `docs/TESTING.md`
§4.4/4.5 for the full procedure.

### Port

TinyOS uses the same files directly from `../user/rcc/`; there is no pinned copy
or timestamp workaround. See `port/tinyos/README.md` for host/test commands.
