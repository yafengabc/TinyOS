# rv32c — typed SSA IR + RV32 / RIR8 双后端验证工程

这是一个用 Go 写的小型 C 子集编译器验证工程，目标是：

```text
C 源码
  → 前端 / 类型检查 / TIR（typed three-address IR + VarGet/VarSet）
  → SSA 构造（Cytron 支配边界 + phi）+ SSA 优化 + 小型函数内联
  → 全局标量转发/死存储删除/常量传播 + 尾调用优化
  → 退出 SSA（并行复制 / phi 消除）+ CFG 清理
  → RV32IM / RV32IMC 后端（主攻代码体积，体积优先；默认用压缩指令 C 扩展）
  → RIR8 后端（紧凑字节码 / 交给 TinyOS Script rvm 执行）
```

用同一批 C 用例与 `clang -Oz` 对比 RV32 的 `.text` 体积，并验证：

- 我们的 RV32 输出在自带 RV32IM/RV32C 模拟器中运行；
- 我们的 RIR8 镜像在 TinyOS Script 参考解释器 `rvm` 中运行；
- `clang -Oz` 编译的 RV32IM/RV32IMC ELF 也跑在同一个模拟器中；
- 三者的返回值逐例一致。

RIR8 在这里**不是**编译器 IR，只是两个输出后端之一。

## 目录

```text
cmd/toscc/              命令行：-target ir | rir8 | rv32 | arm | thumb1 | pp | parse
cmd/bench/              基准/对拍驱动：RIR8 + RV32 + clang -Oz
cmd/armbench/           ARM Thumb-2/Thumb-1 标量基准：QEMU mps2 结果 + clang -Oz 体积
cmd/goc89/              goc C89 用例对拍：gcc 输出正确性 + clang -Oz 体积（RV32/ARM）
cmd/aot/                完整 C → 预处理 → RV32 → 运行时链接为 ELF
cmd/elfrun/             在内置 RV32 模拟器中运行 ELF（可传 argv）
compat/rvm/             rvm.c 用的最小目标兼容头（libc/TinyOS API 声明）
compat/goc/             goc c89 用例用的标准头（printf/string/stdlib/ctype/limits/float/stdarg）
runtime/rv32_runtime.c  面向内置模拟器的最小 freestanding RV32 运行时
runtime/arm_runtime.c   ARMv7-M/QEMU mps2 运行时（semihosting 启动/文件/输出 + 软除法）
runtime/rv32_goc_runtime.inc  可选 C89 库实现（printf 格式化/string/stdlib/FILE/atexit，RV32/ARM 共用）
internal/compiler/
  lexer.go parser.go ast.go      C 前端（字符/字符串、指针、struct/union/enum、typedef、switch/goto、sizeof 等）
  preprocess.go                  clang -E 预处理（-I/-D、riscv32 目标）
  ir.go lower.go                 typed TIR 与变量/短路条件降低（旧标量子集路径）
  full_module.go full_lower.go   完整 C 语义降低：指针/数组/结构体/全局数据/栈对象/常量初始化
  ctypes.go sema.go              ILP32 类型布局与字段偏移
  ssa.go                         mem2reg/SSA 构造、phi 消除、CFG 清理
  inline.go                      SSA 函数内联（小型非递归函数，仅标量子集路径）
  linear.go                      仿射线性表达式规范化（仅标量子集路径）
  loops.go                       纯常量循环的编译期求值（仅标量子集路径）
  opt.go                         SSA 常量折叠、代数化简、全局转发/DSE/常量传播、DCE、尾调用
  regalloc.go                    活性分析、干涉图着色、move 合并、spill、块布局
  rv32.go                        RV32IM/RV32IMC 汇编后端（体积优先优化 + 完整 C 内存/数据段）
  arm.go                         ARM Thumb-2/Thumb-1 ???????????????????/?????
  arm_fold.go                    ARM ???????+??<<????????
  arm_layout.go                  ARM ???????
  arm_outline.go                 ARM ?????? outliner
  arm_toolchain.go               ARM 汇编/链接/QEMU mps2 semihosting 运行辅助
  rv32emu.go                     内置 RV32IM + RV32C 解释器（含小型文件/argv/输出系统调用）
  rir8.go                        RIR8 v1 容器/记录编码与后端
  toolchain.go                   clang 汇编/基准编译、运行时编译、ld.lld 链接、ELF 尺寸读取
  consteval.go                   常量求值规则
  *_test.go                      Go 单元/端到端测试（含 rvm.c 编译运行测试）
tests/cases/                    C 用例与基准语料
```

## 依赖与构建

- Go 1.24+（本机用 Go 1.27 验证）
- `clang` 和 `ld.lld`：用于汇编/链接我们的 RV32 汇编，以及编译 `clang -Oz` 基准
- 可选：TinyOS Script 的 `rvm`（参考 RIR8 解释器），默认路径
  `../tinyos-script/build/rvm.exe`，也可用 `-rvm` 或环境变量 `TINYOS_SCRIPT_RVM`

```bash
go build ./...
go test ./...

# 查看 typed SSA IR（已完成内联/转发/尾调用优化后的最终 IR）
go run ./cmd/toscc -target ir tests/cases/sieve.c

# 生成 RV32IM 汇编（再用 clang + ld.lld 汇编链接）
go run ./cmd/toscc -target rv32 -o out.s tests/cases/sieve.c

# 速度优先 -O2：默认仍是 Os/Oz 体积优先；-O2 用少量代码体积换更少调用/跳转
go run ./cmd/toscc -target rv32 -O2 -o out-o2.s tests/cases/sieve.c

# Zba 地址生成指令（RP2350 Hazard3）：独立汇编需用支持 zba 的 -march 汇编
go run ./cmd/toscc -target rv32 -zba -o out-zba.s tests/cases/sieve.c

# Zcmp 序言/尾声（RP2350 Hazard3）：需用支持 zcmp 的 -march 汇编
go run ./cmd/toscc -target rv32 -zcmp -o out-zcmp.s tests/cases/sieve.c

# Zbb/Zbs 位操作（RP2350 Hazard3）：需用支持 zbb/zbs 的 -march 汇编
go run ./cmd/toscc -target rv32 -zbb -zbs -o out-bitmanip.s tests/cases/sieve.c

# TinyOS 用户程序直接生成 .tos（默认 size 模式，可加 -O2）
go run ./cmd/toscc -tos .. -target rv32 -o hello.tos ../user/hello.c
go run ./cmd/toscc -tos .. -target rv32 -O2 -o hello-o2.tos ../user/hello.c

# 生成 RIR8 镜像并交给参考解释器运行
go run ./cmd/toscc -target rir8 -o out.rir tests/cases/sieve.c
../tinyos-script/build/rvm.exe -s out.rir

# 跑完整对比（RIR8 + RV32 + clang -Oz；默认 RV32IMC 压缩指令）
go run ./cmd/bench -cases tests/cases -rvm ../tinyos-script/build/rvm.exe -work build/bench

# 只比较未压缩 RV32IM
go run ./cmd/bench -march rv32im -cases tests/cases -rvm ../tinyos-script/build/rvm.exe -work build/bench

# 用 goc 的 36 个 C89 用例验证 RV32 输出，并与 clang -Oz 对拍目标文件 .text
go run ./cmd/goc89 -cases ../goc/tests/cstd/cases -work build/goc89

# ARM Thumb-2：生成汇编 + 标量基准（clang 汇编/链接，QEMU mps2-an385 运行）
go run ./cmd/toscc -target arm -o out-arm.s tests/cases/arith.c
go run ./cmd/armbench

# 同一组 goc C89 用例在 ARM 上验证（QEMU semihosting）
go run ./cmd/goc89 -target arm -cases ../goc/tests/cstd/cases -work build/goc89-arm
```

## 当前基准结果

环境：Windows x64，Go 1.27，`clang 23.1.4`（Target `riscv32-unknown-elf`），`ld.lld`；
参考解释器 `../tinyos-script/build/rvm.exe`。默认对比使用 `-march=rv32imc`（压缩指令）。

clang 基准参数：

```text
clang --target=riscv32-unknown-elf -march=rv32imc -mabi=ilp32 -Oz \
      -ffreestanding -fno-builtin -fno-asynchronous-unwind-tables \
      -fno-unwind-tables -fno-stack-protector -fno-ident -fno-common -c
```

我们的 RV32 汇编与 clang 目标文件都使用同一份 `_start` 和同一个链接脚本链接。表里的
`RV32 B` 与 `clang Oz` 是链接后输出 `.text` 节的字节数（不含独立的 `.text.start` 启动桩）；
`RIR8 B` 是完整 RIR8 容器大小（32B 头 + 8B/条记录 + u16 函数表），`IR` 是 RIR8 记录条数。

### RV32IMC（默认，压缩指令）

| 用例 | 返回值 | RIR8 B | IR 条数 | RV32 B | clang -Oz B | RV32/clang | RIR8/RV32 |
|---|---:|---:|---:|---:|---:|---:|---:|
| arith | 259 | 50 | 2 | 6 | 6 | 1.00x | 8.33 |
| calls | 405 | 232 | 24 | 12 | 62 | **0.19x** | 19.33 |
| crc32 | 1271955429 | 282 | 31 | 104 | 98 | 1.06x | 2.71 |
| fib | 46368 | 148 | 14 | 56 | 54 | 1.04x | 2.64 |
| globals | 651 | 324 | 36 | 98 | 94 | 1.04x | 3.31 |
| ifexpr | 894 | 100 | 8 | 12 | 32 | **0.38x** | 8.33 |
| loops | 1484 | 50 | 2 | 6 | 32 | **0.19x** | 8.33 |
| matmul | 857034624 | 394 | 45 | 186 | 164 | 1.13x | 2.12 |
| sieve | 46 | 250 | 27 | 100 | 122 | **0.82x** | 2.50 |
| sort | 53002 | 314 | 35 | 158 | 144 | 1.10x | 1.99 |
| spill | 20559 | 84 | 6 | 8 | 24 | **0.33x** | 10.50 |
| unsigned | -16203920 | 140 | 13 | 10 | 44 | **0.23x** | 14.00 |
| **合计** | | **2368** | **243** | **756** | **876** | **0.86x** | **3.13** |

### RV32IM（未压缩，`-march rv32im`）

同一份 `.s` 用 `rv32im` 汇编时：RV32 合计 **1068B** vs clang `-Oz -march=rv32im` **1304B**
（**0.82x**）；各用例大小为 `arith 8, calls 16, crc32 144, fib 104, globals 136, ifexpr 16,
loops 8, matmul 260, sieve 144, sort 208, spill 12, unsigned 12`。

结果解读：

- RV32IMC 合计 **756B vs 876B（0.86x）**，绝对代码体积比未压缩的 1068B 小约 **29%**；内部
  模拟器也支持 RVC，clang 的 rv32imc 目标码同样在同一模拟器中执行对拍。
- RV32 输出在发射前裁剪了 `main` 不可达的函数（类似 GCC 把 helper 放 `.text`、主函数放
  `.text.startup` 后用 `--gc-sections` 丢弃，但这里只影响 RV32，不改变 RIR8 字节码），
  因此 `calls`、`spill`、`unsigned`、`ifexpr`、`globals` 等常量折叠/内联后不再引用的
  helper 不再占用 `.text`。
- `matmul`（1.13x）、`sort`（1.10x）、`crc32`（1.06x）的差距主要来自 clang/GCC 的循环
  归纳变量强度削减、指针递增和底测循环（用递增指针替代每轮 `slli+add`，用倒计数 `bnez`
  代替顶部比较）。`fib` 仍只差 2 字节，`arith`、`sieve`、`sort` 已接近或小于 clang。
- RIR8 合计 2368B / 243 条记录；RIR8 字节码未因 RV32 函数裁剪或 SROA 改变。
- 所有 12 个用例：RIR8（rvm 解释）返回值 == RV32（自研后端 + 内置模拟器，含 RVC）返回值 ==
  clang -Oz（同一模拟器）返回值。

### 真实 C 程序：编译并运行 `rvm.c`

在保留原标量子集优化路径的同时，`rv32c` 新增了完整 C 路径（`full_lower.go` /
`full_module.go`）。遇到指针、数组、结构体/联合、枚举、`typedef`、`switch/goto`、
`sizeof`、字符/字符串、宽窄整数、全局/局部初始化器或 `main(argc, argv)` 时自动切换
到完整路径；原有 12 个基准仍走原子集路径，RIR8 结果与字节码不变（RV32 输出会额外裁剪
不可达 helper）。

已实现并用 `rvm.c` 验证的能力：

- 预处理：`clang -E --target=riscv32-unknown-elf -march=rv32im -nostdinc`，支持 `-I/-D`；
- 类型：`char/short/int/long/long long/unsigned`、`_Bool`、`float/double/long double`、
  指针、数组（含多维）、结构体/联合（含位域、匿名成员、前向/自引用标签）、枚举、`typedef`、
  `const/static/extern/inline/volatile/restrict/auto/register/_Noreturn`、函数原型与可变参数声明；
  无原型旧式声明 `int f();`、块作用域函数声明与局部 `extern` 声明也按 C89 合并检查；
  预处理启用 `-trigraphs`；旧的 K&R 参数列表定义、隐式 `int`、digraph 等少见老语法未纳入；
- 浮点：`float/double/long double` 均支持常量、算术、比较、整数转换、全局/局部/结构体/数组
  初始化和函数参数/返回值。RV32 目标使用内建纯整数 binary32 soft-float 辅助函数；
  **RIR8 目标（`-target rir8`）按 csc 语义使用 Q16.16 定点**：字面量/全局数据为定点值，
  加减用整数运算，乘除直接发射 `R_FMUL`/`R_FDIV`，打印用 `R_PRINTFIX*`，不再附带 soft-float
  辅助函数。`double/long double` 仍为 8 字节存储（`sizeof` 为 8）；
- csc 兼容超集：支持 `string` 类型、`print`/`printf`/`puts`、`strlen`/`strcmp`/`strlcpy`/
  `strlcat`/`atoi`，以及 csc 的 native 表（`gpio_*`/`adc_*`/`pwm_*`/`sleep`/`uptime`/`run`/
  `open`/`create`/`read`/`write`/`close`/`unlink`/`capture`/`readdir`/`isdir`/`yield`/`ready`/
  `argc`/`argv`）。发射 RIR8 时这些操作直接对应 csc 操作码（`R_PRINT*`、`R_STR*`、`R_ATOI`、
  `R_NATIVE*` 等），`main(argc, argv)` 的 `argv[i]` 与 `argc()`/`argv(i)` 也按 csc 语义处理；
  `../tinyos-script/tests` 的 52 个确定性用例（含 `str`/`float3`/`args`/`args2`/`sa3`/`native`
  等，排除依赖 csc 越界 abort 的 `file1` 和计时用例的数值行）与 csc 输出逐字节一致；
- 表达式：强制类型转换、`sizeof`、`_Alignof`/`alignof`、`&`/`*`、指针算术与下标、成员
  访问 `.`/`->`、函数指针与间接调用（`fp(...)`、`(*fp)(...)`、回调、函数指针数组/结构体
  字段/全局初始化、返回函数指针）、复合赋值、前后缀 `++/--`（含指针步长）、短路逻辑、
  三元（含结构体/联合与 `void` 分支）、逗号、字符串/字符字面量（含八进制/十六进制转义与
  相邻字符串拼接）、`_Static_assert`；
- 声明与初始化：暂定定义/重复声明合并、`extern` 与定义合并、局部静态变量；局部/全局
  聚合初始化支持 C89 嵌套花括号省略（brace elision）、标量花括号 `{x}`、花括号字符串
  `{"abc"}`、C99 指定初始化器（`.field =`、`[index] =`、嵌套 designator 与未指定长度
  的数组）、位域初始化、静态地址常量（`&global`、`&arr[i]`、`&s.field`、`ptr + const`、
  函数/字符串地址及重定位 addend）、复合字面量与聚合 `{0}` 初始化；与 gcc/goc 一样
  忽略超出数组/结构体成员个数的多余初始化项；
- 语句：`switch/case/default`（含连续 case 标签与贯穿）、`goto`/标签、局部静态变量、
  块作用域声明；
- 数据：全局/静态标量与数组初始化（`.data`/`.rodata`）、零初始化（`.bss`）、
  字符串常量池、局部栈对象与聚合初始化/零初始化、结构体按值返回（隐藏 sret 指针）；
- IR/后端：新增 `OpAddrGlobal/OpAddrLocal/OpLoad/OpStore/OpMemcpy/OpMemset`，
  支持 8/16/32 位有符号/无符号读写、大栈帧（>2KB）、全局符号绝对寻址；
- 变参函数定义：RV32 完整 C 路径支持 `va_list`/`va_start`/`va_arg`/`va_end`
  （4 字节参数槽，`int`/`double` 各占一个槽；函数入口保存 `a0..a7`，最多覆盖 8 个
  寄存器实参）；调用最多 16 个 ABI 参数，第 9 个起按 RV32 ABI 放到调用栈；
  变参函数不参与内联；
- 运行时与模拟器：`runtime/rv32_runtime.c` 提供 `puts/putchar/putint/atoi/strcmp/memset`
  和 TinyOS 风格文件/外设桩；`rv32_goc_runtime.inc` 提供 goc C89 用例需要的标准库子集
  （格式化 `printf/sprintf/sscanf`、`string.h`、`ctype.h`、`malloc/realloc/free`、
  `strtol/strtoul`、`qsort/bsearch`、`rand`、`atexit`、简易 `FILE` I/O），按函数段由
  `--gc-sections` 裁剪；启动桩在 `main` 返回后通过弱符号调用 `__rv_atexit_run`；
  内置模拟器支持 argv、宿主文件读写/lseek/close/stat/unlink 以及捕获输出。

### ARM Thumb-2 / Thumb-1 后端

新增两个 ARM 目标：

- `-target arm`：`thumbv7m-none-eabi` / Cortex-M3（ARMv7-M，Thumb-2）
- `-target thumb1`：`thumbv6m-none-eabi` / Cortex-M0+（ARMv6-M，Thumb-1，仅 16 位
  ALU/访存指令 + BL/BLX），同一套 TIR/寄存器分配/前端，可执行于 QEMU `mps2-an385`
  （Cortex-M3 兼容 v6-M 子集）

`clang` 负责汇编、`ld.lld -m armelf` 负责按 `arm_toolchain.go` 的 mps2 链接脚本
链接，运行时 `runtime/arm_runtime.c` 用 ARM semihosting 输出/退出，并实现
`__arm_start`、软除法 helper、`__aeabi_idivmod/uidivmod`（供 clang 编译的 Thumb-1
运行时代码使用）、文件 I/O 与 goc C89 库（通过共用 `rv32_goc_runtime.inc`）。

ARM 后端复用共享的 SSA-out 图着色寄存器分配器（`allocRegisters`）：Thumb-2 使用
`r4..r11`（callee-saved）与 `r0..r1`（caller-saved，并通过 `Pref` 优先承接调用参数/返回值），
`r2/r3/r12` 为临时寄存器；Thumb-1 受 16 位低寄存器指令限制，使用 `r4..r6` 与 `r0..r2`，
`r3/r7` 为 scratch。溢出值才落栈槽（ARM 启用非干扰溢出槽复用），完整 C 路径的全局/字符串数据、
指针/结构体、函数指针、软浮点 helper、可变参数（入口保存 `r0-r3` + 4 个字栈参数到
`$va_save`）和 goc C89 库均可工作。

体积优化包括：`OpCmp`+`OpBrCond` 融合、按 fallthrough 选择块布局并做多候选布局搜索、
共享函数尾声、Thumb-1 分支范围定点迭代（短 `B/Bcc` ↔ 长 `BL` 合成）、Thumb-2 硬件
`sdiv/udiv/mls` 除法/取模、`addw/subw`、修改立即数 `mov.w/mvn/and.w/orr.w/eor.w/cmp.w`、
`uxtb/uxth/ubfx` 与 `(x>>s)&mask` 融合、基址+变址<<比例 的索引访存融合
（`OpLoadIndexed/OpStoreIndexed`）、稠密 switch 的 `tbh` 紧凑查表、字面量池在块边界/块内
自动刷新（Thumb-1 全部函数使用字面量池）、Thumb-1 直接 SP 相对溢出访存与低寄存器偏移访存、
`noreturn` 传播删除死返回路径，以及针对已保存 `lr` 函数的直线指令序列 outliner。
ARM 还启用了带权溢出代价与按函数规模选择的度平方启发式、全局打包/基址偏移融合、
重复尾序列合并、局部溢出槽缓存与 scratch 复制折叠、Thumb-2 `cbz/cbnz` 转换与
冗余 `cmp #0` 删除，以及按编码字节估算的字面量池刷新周期。
Thumb-1 不使用 IT/条件执行指令，长条件分支合成为"反条件短跳 + 无条件 B"。

验证结果：

- `internal/compiler` 测试：12 个旧标量基准在 Thumb-2 和 Thumb-1 上结果全部与
  RIR8/clang 一致；另覆盖完整 C 基础、可变参数 + `printf` 和 binary32 软浮点；
- `go run ./cmd/goc89 -target arm` 与 `go run ./cmd/goc89 -target thumb1`：
  goc 的 36 个 C89 用例均 **36/36 通过**（31 个逐字节一致，5 个为已知 ILP32 指针
  大小 / binary32 double 的 ABI 调整项）；
- `go run ./cmd/armbench`（Thumb-2）：12 个标量基准结果与 clang -Oz 一致；目标文件
  `.text` 合计 **710 B vs clang -Oz 756 B（0.94x）**；
- `go run ./cmd/armbench -thumb1`（Thumb-1）：12 个标量基准结果一致；目标文件
  `.text` 合计 **748 B vs clang -Oz armv6m 760 B（0.98x）**；
- goc 36 例目标 `.text`：Thumb-2 **7,704 B**（clang 4,846 B，1.590x）、Thumb-1
  **7,976 B**（clang 4,918 B，1.622x）；RV32 9,000 B（clang 7,282 B，1.236x）；
- csc 三件套（`csc.c`/`rvm.c`/`rcc.c`，与 clang 基线使用相同运行时/启动代码，链接后 `.text`）：
  Thumb-2 分别为 **35,716 / 10,532 / 28,820 B**（clang 34,016 / 9,792 / 26,424 B，
  1.050x / 1.076x / 1.091x）；Thumb-1 分别为 **38,016 / 12,036 / 31,356 B**
  （clang 35,156 / 11,184 / 29,068 B，1.081x / 1.076x / 1.079x）；
- 原有标量基准保持不变：RIR8 **2,368 B / 243 IR**，RV32 `.text` **756 B**（clang 876 B）。

暂未覆盖：ARM 上的 csc/fixed 专用分数操作码（`OpFMul/OpFDiv/Print*/Str*/Native`
会明确报错）以及直接生成 TinyOS LZ4TOS 镜像。

### goc C89 用例对拍

`cmd/goc89` 用 `compat/goc` 头文件把 goc 的 36 个 `c89_*.c` 编译成 RV32 ELF 在内置
模拟器运行，输出与宿主 `gcc -std=c89` 参考逐行比较，同时把 rv32c 汇编目标文件和
`clang --target=riscv32-unknown-elf -Oz -march=rv32imc` 目标文件的 `.text` 比较
（均不含运行时，头文件与调用的运行时入口一致）。

结果：**36/36 通过**（31 个与宿主 gcc 逐字节一致，5 个为已知 ABI 差异）；其中
ILP32 指针大小（4 字节 vs 宿主 x86-64 8 字节）影响 `c89_types`/`c89_lit_str`/
`c89_struct`/`c89_lib_varargs`/`c89_lib_limits` 的 `sizeof` 行，`c89_lib_limits`
另因 `double` 当前为 binary32 精度/范围而 DBL 宏值不同；`c89_lib_stdio` 和
`c89_lib_varargs` 分别覆盖 10 参数 `printf` 与用户变参函数，`c89_trigraph` 覆盖
trigraph 预处理。

目标文件 `.text` 合计：rv32c **9,000 B** vs clang -Oz **7,282 B**（**1.236x**）；
36 例中 rv32c 更小 25 例、更大 11 例，中位数 138 B vs 156 B。rv32c 偏大的主要用例是
`c89_lib_varargs`（1470 vs 236，每目标都内嵌 binary32 soft-float 辅助函数，而 clang
把 `__adddf3/__muldf3` 留给 libgcc）、`c89_arith`（682 vs 220）和 `c89_types`
（638 vs 162，clang 对常量浮点表达式折叠而 rv32c 仍调用 soft-float helper）、
`c89_init`（380 vs 162）。排除这 3 个浮点 helper 用例后的 33 例合计
rv32c 6,210 B vs clang 6,664 B（**0.93x**）。

复现命令：

```bash
# 1) 编译 rvm.c 并链接为 RV32 ELF（使用 compat/rvm 最小兼容头）
go run ./cmd/aot -o build/rvm-aot.elf -I compat/rvm -I ../tinyos-script/src \
    ../tinyos-script/src/rvm.c

# 2) 用编译出的 rvm 解释 RIR8 镜像
go run ./cmd/elfrun build/rvm-aot.elf -s build/bench/arith.rir
# result=259 ir=2 reps=1 ...

go run ./cmd/elfrun build/rvm-aot.elf -s build/bench/unsigned.rir
# result=-16203920 ir=13 reps=1 ...
```

`go test ./...` 中的 `TestFullCRVMCompileAndRun` 会自动编译 `../tinyos-script/src/rvm.c`，
用生成的 rvm 运行 `arith/loops/calls/globals/unsigned/ifexpr` 的 RIR8 镜像，并覆盖
`-r 2` 的重复执行/lseek/arena 重载路径。手工验证中，`build/bench` 下 12 个 RIR8 镜像
（含 `fib/crc32/sort/sieve/matmul`）的结果全部与参考解释器一致。
### 完整 C 路径的联合优化（`rvm` / `csc` / `rcc` 共用）

在三个程序都能正确生成一致输出后，做了一轮共用的体积优化（同 `compat/rvm` 头、
同一 `cmd/aot` 链接流程；数字为链接后 ELF 的 `.text` 符号合计，含公共运行时）：

| 程序 | 优化前 | 当前我们 | clang -Oz 同流程 | 当前/clang |
|---|---:|---:|---:|---:|
| `rvm.c` | ~25.9KB（完整路径早期 90KB） | **8,300 B** | 8,312 B | **1.00x（少 12B）** |
| `csc.c` | ~73.9KB（裁剪前 142 函数） | **30,938 B** | 33,272 B | **0.93x** |
| `rcc.c` | ~52.9KB | **28,232 B** | 27,438 B | 1.03x |

补充对照：同一预处理的 `rvm.c` 用 `riscv32-unknown-elf-gcc 14.2 -Oz` 编译、
链接同一份启动/运行时/脚本后 `.text` 为 8,838 B（含运行时）；本编译器当前
8,300 B 已比 clang 少 12 B、比 GCC 少 538 B。

另用 GCC `-Oz` 编译了 12 个标量基准并与 clang 对照。GCC 小于 clang 的用例是
`unsigned`（10 vs 44）、`ifexpr`（16 vs 32）、`sieve`（100 vs 122）、`sort`（124 vs 144）、
`crc32`（86 vs 98）、`loops`（30 vs 32）、`fib`（52 vs 54）。主要可借鉴点：
GCC 把主函数放在 `.text.startup` 并用 `--gc-sections` 丢弃内联/常量折叠后不再引用的
helper（已在 `EmitRV32Opts` 中对可达函数做同样裁剪）；GCC 对局部聚合体/返回值临时量
做完整 SROA，而 clang 在 CRC32 里还会把内层 `if` 变成无分支掩码并用倒计数 `bnez`
缩短循环（无分支转换和底测循环仍是下一步方向）。

同时优化了数据段与 ELF 布局：只有热点全局（tp 2KB 窗口内）放进 `.rvdata`（`.data` 起始），
其余零初始化全局退回 `.bss`（NOBITS），只读常量/字符串放 `.rodata`；链接器用
`KEEP(*(.rvdata))` 保住 tp 相对访问的窗口段。链接时加 `-s` 去掉符号表/字符串表，
完整 ELF 文件大小从早期 `rvm 50,744 / csc 144,784 / rcc 151,832 B` 降到：
`rvm 13,916 / csc 41,368 / rcc 35,856 B`（其中 `.text` 见上表）。

主要优化：

1. **剪枝 SSA（pruned SSA）**：只在变量 live-in 的支配边界插入 phi，解决循环内
   `switch` case 局部变量/`?:` 临时量产生大量循环头 phi 和复制环的问题；循环内局部标量
   重新走 SSA，主函数从约 79KB 降到 9KB；
2. **`tp` 相对全 C 数据段**：所有全局数据连续放入 `.rvdata`（链接在 `.data` 起始、
   `__rv_globals` 处），按访问频度贪心把热点小全局放进前 2KB 立即数窗口；
   标量访问融合为 `lw/sw off(tp)`，远偏移融合为 `lui+%lo` 形式；函数内重复使用的
   全局数组/结构体基址提升到入口寄存器；
3. **字段偏移直接折叠进 load/store**（不再为 `p->field` 额外生成地址 `add`）；
4. **表达式折叠**：比较结果再与 0 比较的 `seqz/snez` 合并、嵌套 `& mask` 合并、
   同类型宽窄整数转换快速路径；
5. **初始化器裁剪**：完全覆盖所有成员的初始化列表/复合字面量不再先清零；未显式初始化
   的自动聚合对象不再生成零初始化循环（遵循 C 的未定义初值语义）；
6. **混合 caller/callee-saved 寄存器分配**：完整 C 的非叶子函数改用
   `s0..s11 + a0..a7,t6` 混合池；跨调用活跃的值限制在 `s` 寄存器，其余值优先分配
   `a` 寄存器，并按不跨调用的参数位置优先保留入参寄存器，显著减少保存/恢复和参数搬运；
7. **常量地址偏移折叠**：`base + const` 单用途地址直接并入 `load/store` 的立即数偏移，
   并与 `OpAddrGlobal` 融合链式生效；
8. **窄存储去冗余扩展**：`store1/store2` 前仅用于该存储的 `char/short` 掩码或
   符号扩展移位链直接删除（低位存储本身已截断）；
9. 同类型窄整数转换快速路径、嵌套 `& mask` 合并、比较结果与 0 再比较折叠；
10. **密集 switch 跳转表**：`foldSwitchChains` 在 RV32 后端把同一值的连续
    `cmp.eq 常量 + br` 比较链改写成 `OpSwitch`（`bgeu` 越界检查 + `lw` 相对表项 +
    `jr`），阈值放宽到 ≥6 个 case、跨度 ≤4×case 数（表放 `.rodata`）；
11. **基本块内 CSE**：消除同一基本块内重复的纯算术/比较/常量地址计算；
12. **窄 load 扩展折叠**：`lb/lh + &0xff/&0xffff` 合并为 `lbu/lhu`，
    `lbu/lhu + 移位符号扩展链` 合并为 `lb/lh`；
13. **运行时自身裁剪**：`runtime/rv32_runtime.c` 用 `-Oz -ffunction-sections
    -fdata-sections` 编译，链接启用 `--gc-sections`，按程序丢弃未用到的运行时函数；
14. 远偏移全局访问（含结构体字段偏移）融合为 `lui+%lo(sym+off)` 形式；
15. **ABI 寄存器偏好**：调用参数偏好目标 `aN`、调用结果/返回值偏好 `a0`，
    减少调用前后的 `mv`；叶子与非叶子混合池都生效；
16. **单调用点内联**：完整 C 仅内联全模块只有一个调用点的函数（≤68 块/500 指令，
    调用方 ≤4000 指令），内联后重新裁剪不可达函数，不复制代码只去掉调用开销；
17. **溢出代价启发式**：图着色溢出候选由“最大度”改为最小 `(use+def)/degree`，
    `rvm` 主函数与 spill 流量显著下降（该轮 `rvm` 再省约 1KB）；
18. **基本块内存 CSE/转发**：同一地址/偏移的重复 load 在没有中间写/调用时合并，
    4 字节 store 后紧跟同地址 load 直接转发 store 值；
19. **叶函数 / 压缩对齐**：无栈帧叶函数每个 return 直接 `ret`，不再跳到共享 epilogue；
    RV32C 下函数标签按 2 字节对齐（原标量基准合计从 894B 降到 886B）；
20. **条件上下文直接短路降级**：`if/while/for/?:` 的条件以及 `&&`/`||`/`!` 直接递归
    降低成控制流分支，不再先物化 0/1 临时变量再分支；省掉大量比较链、
    `seqz/beqz` 与合并块（本轮三个程序分别再降 7%/7%/6%）；
21. **立即数相等比较折叠**：单用途、可压缩的 `x == imm` / `x != imm` 在立即数
    超出 `c.li` 范围时，改成 `addi x,x,-imm` 后对 0 分支/`seqz/snez`，
    省掉 `li+beq/xor` 组合；
22. **无使用结果的调用**：结果无人使用的 call 直接清掉目标寄存器，不生成调用后的
    `mv`/spill；
23. **数据段分流**：热点窗口全局放 `.rvdata`，其余零初始化全局放 `.bss`（不占 ELF
    文件内容），只读全局/字符串放 `.rodata`；`KEEP` 保留 tp 窗口段；
    链接加 `-s` 去除符号表后处理，实际 ELF 文件再缩小 45–53%；
24. 裁剪从 `main` 不可达的静态函数；对 32 位整数/指针重新启用仿射线性规范化
    （`linearizeFunc`）；
25. 按调用图权重对函数做贪心聚类布局，让更多 `call/j` 落在 2 字节 RVC 短跳转范围内
    （链接器随后自动压缩 `jal` → `c.jal`、`j` → `c.j`）；
26. 对多调用点的无分支极小函数（≤10 条指令、单基本块）也允许内联；
    单调用点的 69–120 块大函数（≥260 条 IR）也允许内联。
27. 跨基本块可用表达式/加载 CSE（`cseGlobal`）：结构体字段读取和算术在分支/合并后
    不重复计算（比较结果保留块内，避免破坏分支融合）；
28. 单 phi 分支穿线（`threadPhiBranches`）：短路的 `&&`/`||`/三元合并块消去 phi，
    每个前驱直接分支，并可与比较指令融合；
29. 相同返回/尾跳/跳转块合并（`mergeIdenticalReturnBlocks`），switch 的等价分支共享目标；
30. 穷尽型 noreturn 调用优化：`exit` 及只会尾调 `exit` 的 `die` 类函数调用变为终结
    尾跳（保留栈帧，参数指向调用者局部变量也安全），裁掉不可达后续代码；
31. 结构体/联合体复合字面量直接初始化目标地址，省去栈临时和逐字复制；
32. 栈对象按访问频率与尺寸重排，热点对象保持在 `sp` 的 2KB 直接寻址窗口内；
    寄存器分配后把访存收益最高的跨调用指针换入可压缩基址寄存器 `s0/s1`。
33. 双基址 4KB 有符号偏移全局窗口：`tp` 窗口以 `__rv_globals` 为中心，初始化/只读数据
    放在 `.rvneg`（负偏移）和 `.rvdata`（正偏移）；`gp` 指向 `.rvbss2` 中点，覆盖 4KB
    零初始化窗口（NOBITS，不占 ELF 文件），并允许一个热点大对象以窗口内基址收尾；
34. 溢出常量/地址（单定义、≤4 次使用）在使用点重算（`li`/`addi tp|gp|sp`），省去
    溢出存储和重载；未初始化的自动标量变量不再生成死清零存储；
35. 指针来源别名分析：区分局部对象与命名全局对象，给 `cseGlobal`/`cseMemoryBlock`
    提供轻量别名信息，一个对象的存储不再无差别清空其他对象的已缓存加载；
36. 函数布局在调用图聚类后按估算函数大小评分旋转（运行时函数固定在末尾作为锚点），
    并以相邻交换爬山微调，最大化 12 位短调用/短跳转覆盖；
37. 跨基本块 store→load 转发：4 字节存储值（寄存器或立即数）沿支配路径通过数据流
    传递到同地址加载，省去先写栈/指针再从内存读回；
38. 位域写入先按位域低位掩码再左移（`(v & lowMask) << shift`），让连续掩码能被
    化简成小立即数 `andi`，避免宽掩码 + 移位 + 移位后掩码的冗余链；
39. 纯函数常量参数特化内联：对无副作用且小型的多调用点函数，若调用点有常量实参
    （或多常量实参，或单个常量直接参与分支比较），按调用点内联后由常量折叠消除
    分支和掩码计算（如 `rir8_get_bits`/`rir8_mask` 常量宽度展开）；
40. SSA 层循环地址强度削减：`base + i*stride` 在基址循环不变时变为指针归纳 phi
    （+step*stride），否则非 2 的幂常数乘法变为偏移归纳 phi，去掉循环内重复
    `mul`/`shl+add` 链；
41. 偏移量感知的别名分析 + 局部聚合体死存储消除（类 SROA）：区分同一对象内
    不重叠的字段读写，使局部 struct（如 rvm 主循环的 `RIR q = *ip++`）各字段的
    跨分支 store→load 转发可以同时生效；转发后不再被读取的非逃逸栈对象存储整体
    删除，避免整块拷贝到栈再逐字段重载；
42. 多引用全局地址折叠：当 `OpAddrGlobal` 全部使用点都是可直接对齐到 tp/gp
    窗口的 load/store，且不会损失超过一个 RVC 压缩访存时，删掉地址物化指令，
    每个访问直接用 `off(tp/gp)`，对应 clang GlobalMerge 的单基址+偏移效果；
43. 局部栈对象 SROA（针对 4 字节对齐访问）：对地址不逃逸、访问均为常量偏移
    4 字节读写的小对象（≤64B），把每个字替换为合成前端变量并复用 `promoteVars`
    生成 SSA phi，随后由 DCE 删除地址计算和栈对象，最后压缩 `fn.Objects` 与栈帧；
    这消除了 `decode8fast`/结构体返回/结构体赋值产生的 20 字节栈临时及双重逐字拷贝
    （如 rvm 的 `map_chunk`），同时修正二次 `promoteVars` 时已有 phi 参数与删除后
    `VarGet` 的替换；
44. RV32 输出前按 `main` 调用图裁剪不可达函数（RIR8 模块不变），对应 GCC
    `.text.startup` + `--gc-sections` 对常量折叠/内联后 helper 的消除；标量基准
    RV32IMC 合计从 886B 降到 772B（clang 876B，0.88x）；
45. 循环地址强度削减增强：把循环体内定义的纯 `OpAddrGlobal/OpAddrLocal` 基址
    克隆到 preheader，使全局数组索引（此前不会被 LSR 识别）也能转成指针归纳
    phi，去掉循环内重复的 `shl+add`；
46. 简单计数循环倒计数改写（`loopcount.go`）：当归纳变量只被循环比较和
    latch 的 ±1 更新使用、且初始计数无需新增指令时，把比较改成对 0 的
    `cmp.ne/cmp.eq`（覆盖常量界、无符号 0 起点 `<`、`!=` 等安全情形），
    让 RV32C 使用压缩 `c.beqz/c.bnez` 并省去循环头对界常量的物化；并修正
    嵌套循环中把外层 preheader 误判为第二回边的检测；
47. 基本块布局多启发式试排（`layoutBlocksMode`）：对每个函数尝试 9 种
    后继选择策略（优先未放置前驱最少、优先侧支而非 join、优先跳转链等），
    在临时缓冲中生成函数体并用 RV32C 字节估算（含跳转/压缩条件分支范围）
    选最短布局，消除 `if` 侧支/join 处多余的 `j`，同时兼顾短分支距离；
48. 重复大常量提升（`consthoist.go`）：按指令上下文估算 `li` 的真实物化
    字节数（立即数 ALU/移位形式不重复计费），把高频大立即数在函数入口用
    合成 vreg 物化一次，交给寄存器分配器（跨调用时由 callee-saved/溢出策略
    权衡），避免同一常量在各使用点重复 `lui+addi` 或 `li`；
49. 着色后移动合并回收（`regalloc.go`）：在初始着色/压缩基址重排之后，
    利用 copy 伙伴关系在干扰图约束内尝试把两端收敛到同一物理寄存器，要求
    不放弃 ABI 偏好寄存器且严格增加同色 copy 数（避免破坏已合并副本），
    减少 phi 边复制与循环携带值搬移；
50. 条件分支公共纯运算提升（`prehoist.go`）：将被同一条件分支两个单前驱
    分支共同执行的相同纯指令提升到分支块、合并为一个结果，删除重复计算；
    对超过 500 块的大型分发函数跳过，避免扩张活跃区间导致寄存器压力反增；
51. 块布局候选扩展：新增“优先后继/总前驱最少且末位优先”等排序策略，并
    对每个布局额外尝试把 `OpRet` 块移到函数末尾，使其直接落入共享 epilogue
    并省去末尾 `j .Lret`；
52. 跨函数 prologue/epilogue outlining（`outliner.go`）：类似 clang -Oz 的
    MachineOutliner，对汇编输出中完全相同的函数序言/共享尾声指令块，提取到
    `.text` 末尾的共享局部标签；重复序言改为 `jal t3, helper`（`t3` 是后端
    保留 scratch，helper 以 `jr t3` 返回），重复尾声改为 `j helper`（helper
    以 `ret` 直接返回原调用者），按字节估算筛选有正收益的序列；
53. 通用直线指令序列 outlining：在 prologue/epilogue 处理后继续扫描长度
    3–24 的重复直线指令片段（不含标签/跳转/调用，且所在直线段内完全不出现
    `t3` 以保证链接寄存器安全），全局按保守字节收益贪心选择不重叠出现点，
    替换为 `jal t3, .LoutseqN`，helper 末尾 `jr t3`；覆盖 `slli/add/lw`
    索引序列等高频重复片段，大幅缩小 `rvm`/`csc`/`rcc`；
54. 重复函数尾序列 outlining（`outlineRepeatedTails`）：提取以 `j`/`ret`
    结尾的重复直线尾序列（如公共返回路径、尾调用前的参数搬移），原位置
    改为 `j .LouttailN` 尾跳，helper 保留原尾指令；不使用链接寄存器，因此
    可覆盖含 `t3` 的片段，进一步减少返回路径与尾调用公共后缀。

验证：`go test -count=1 ./...` 通过；`rvm-aot.elf` 在默认 2 亿步上限内跑完
`build/bench` 全部 12 个 RIR8 镜像且结果一致（`fib.rir` 约 4 秒）；`csc-aot.elf` 与
`rcc-aot.elf` 对 `tinyos-script/tests` 的 56 个正常用例输出仍与参考实现逐字节一致
（另外 4 个 lexical/语法错误用例仍按预期失败）；原 12 个标量子集基准仍通过
（RV32IMC 合计 756B，RIR8 2368B/243 IR）。

### `csc.c` / `rcc.c` 也已编译通过

在完整 C 路径补齐以下能力后，`csc.c` 和 `rcc.c` 也能用同一套 `cmd/aot` 流程编译成
可运行的 RV32 ELF：

- 复合字面量 `(Type){...}`（`csc` 的 `(RIR){...}` 等）；
- 结构体位域、匿名 `union`/`struct` 成员、前向 `typedef struct Tag Tag` 补全；
- 结构体按值传参（项目内约定：调用方复制并通过指针传递参数副本）与结构体返回；
- 64 位整数基础支持：`long long`/`int64_t` 局部变量、转换、加减、常数乘、比较；
- 全局/静态嵌套初始化器与字符串指针 relocation（`.data` 中 `.word symbol`）；
- 预处理 stderr 与源码分离（clang 警告不再污染预处理文本）。

验证方式：

```bash
go run ./cmd/aot -o build/csc-aot.elf -I compat/rvm -I ../tinyos-script/src ../tinyos-script/src/csc.c
go run ./cmd/aot -o build/rcc-aot.elf -I compat/rvm -I ../tinyos-script/src \
    -I ../tinyos-script/src/rcc -D RCC_ARCH_RV32 ../tinyos-script/src/rcc/rcc.c

go run ./cmd/elfrun build/csc-aot.elf -S
# Node=24 Sym=10 IR=16 SYMS_MAX=128 NODE_MAX=512
```

手工对比结果（使用 `compat/rvm` 头文件）：

- `csc-aot.elf` 对 `../tinyos-script/tests/` 中 `arith/fib24/arrays2/flow/switch/str/ops/many20/sret`
  生成的 RIR8 与参考 `csc.exe` **逐字节一致**；
- `rcc-aot.elf` 对上述 RIR8 生成的 TOS 与参考 `rcc.exe` **逐字节一致**（已验证其中 8 个用例）；
- `TestFullCCSCAndRCC` 覆盖 `csc -S` 布局检查以及 `C -> csc -> RIR8 -> rcc -> LZ4TOS`
  的端到端冒烟；
- 对不可达静态函数做了裁剪（`rvm` 31→23 个函数、`csc` 142→136、`rcc` 153→136），
  `rvm.c` 汇编进一步降到约 141KB。

### 关于 RV32 的 `tp` 数据基址约定

为了让全局标量和数组访问尽量短，RV32 后端采用与 TinyOS Script `rcc` 类似的 freestanding
约定：`tp` 固定指向 `.bss` 起始的 `__rv_globals`，全局访问直接变成 `lw/sw off(tp)`，
数组变量索引变成 `slli; add t4,tp; lw baseOff(t4)`。共享启动桩 `_start` 在调用 `main` 前初始化
`tp`，链接脚本在 `.bss` 开头定义 `__rv_globals`。因此本工程生成的 RV32 代码不是带 TLS 的标准
Linux 用户态 ABI；与 clang 基准对比时，clang 目标码不使用 `tp`（用 `lui/%lo` 绝对寻址）。

### RIR8 与 TinyOS Script `rcc` 的兼容性

当前 RIR8 镜像由参考 `rvm` 验证。我们也试过用仓库里的 `rcc.exe`（RIR8 → 原生）：
`signed` 且未使用 RIR8+ 新 ALU 的用例能通过；使用了 RIR8+ 追加的位运算/无符号操作码的镜像
（如 `globals`/`unsigned`/`crc32`）会报 `rcc: unknown opcode`，这是上游 RIR8+ 的已知缺口。

## 编译器设计

### 前端与 typed IR

支持的基础 C 语法：

- 类型：`int`、`unsigned (int)`、`void`（函数返回）；局部标量变量、全局标量和全局固定长度数组
  （全局变量零初始化，暂不支持全局初始化器）
- 函数：定义、原型、前向调用、递归、最多 8 个参数、`main(void)` / `main()`
- 语句：块、声明（可带初始化）、`if/else`、`while`、`do-while`、`for`（含声明式 init）、
  `break`、`continue`、`return`、表达式语句
- 表达式：赋值与复合赋值、前后缀 `++/--`、三元 `?:`、短路 `&&`/`||`、位运算、移位、
  整型/无符号比较、算术、一元 `+ - ~ !`、函数调用、全局数组下标
- 字面量：十进制/十六进制整数，`u/U` 后缀；`//`、`/* */` 注释；`#` 开头行会被忽略（无预处理器）

明确不支持（第一阶段范围之外）：指针/取地址、`char`/字符串、局部数组、结构体/联合/枚举、
`switch/goto`、强制类型转换语法、可变参数、浮点、`long long`、全局初始化器、独立编译/链接。
局部变量未显式初始化时确定性置 0（C 中为不确定值）。

TIR 是低层类型化三地址表示：

- 标量值：`i32`/`u32` 语义，操作码携带 signed/unsigned 属性（`div/div.u`、`shr/ashr` 等）；
- 显式内存：全局 load/store、带长度的全局数组 load/store；标量局部变量在前端用
  `VarGet/VarSet` 表示，随后被 SSA 构造消除；
- 每个表达式临时值都是新的虚拟寄存器；
- 条件上下文（`if/while/for/do`、`&&`、`||`、`!`）直接降低到分支，不物化 0/1 临时值；
- `?:` 和值上下文中的 `&&`/`||` 用匿名变量建模，SSA 构造时自动变成 phi。

SSA 构造与优化（`ssa.go`/`opt.go`）：

1. 从 terminators 构建 CFG，删除不可达块；
2. 计算支配树和支配边界，在迭代支配边界处插入 phi（Cytron 风格）；
3. 沿支配树重命名，替换 `VarGet`/`VarSet`，得到标量 SSA；
4. 常量折叠、代数恒等式、乘除强度削减（2 的幂）、平凡 phi 消除、常量条件分支消除、
   无用纯指令删除、不可达块/过时 phi 参数清理；
5. **线性块合并**：A 以 `Jmp B` 结尾且 B 只有 A 一个前驱时合并（单前驱 phi 直接替换成入边值），
   从而把分支折叠/内联产生的跳转链重新变成直线代码；
6. **仿射线性表达式规范化**（`linear.go`）：把 `+`、`-`、常数乘、常数左移组成的表达式
   规范成 `常数 + Σ(系数_i × 原子_i) mod 2^32`；只展开单使用子表达式，避免复制代码。
   例如 18 个局部变量的加权和会被重建成 `mul n,566; add ...,7231`，使原本较大的辅助函数
   缩小到可内联、可常数折叠；若常加数无法用 12 位立即数表示，还会尝试重结合为
   `566*(n+12)+439`（常数 7231 拆进一项，避免 `lui+addi` 物化大常数）；
7. **小型函数内联**（`inline.go`）：非递归且指令数 ≤24、块数 ≤12 的被调函数在 SSA 上克隆展开，
   参数直接替换为实参操作数，多个 return 变为到 continuation 块的边，结果用 phi 合并；
   内联后立即重新优化，常量分支/不可达调用会消失；
8. **纯常量循环编译期求值**（`loops.go`）：识别只有一个外部前驱、所有值由常量初始化的自然循环；
   循环体仅含 phi/算术/比较/分支且无内存、调用或 `ret` 时，用 32 位回绕语义具体执行（支持多个
   回边，即 `continue`/`break` 路径）；步数上限内正常退出后，把 preheader 直接改接到实际出口，
   外部使用的循环值替换为最终常量，再由优化器删除不可达循环块。该遍历在内联前后各跑一次，
   因此内联后变纯的循环也能折叠；
9. **全局标量优化**：
   - 基本块内 store→load 转发（`forwardGlobals`）；
   - 基本块内被后续同字 store 覆盖且中间无读取/调用的死存储删除（`dseGlobals`）；
   - CFG must-constant 数据流（`propagateGlobalConsts`）：所有前驱给同一标量全局同一立即数时，
     后续 `LoadGlobal` 直接替换为立即数（Call 清空所有全局知识）；
10. **尾调用识别**（`tailCallOpt`）：块以 `call f; return 结果` 结尾时改为 `OpTailCall` 终止符；
11. 重复以上循环至不动点后退出 SSA：在关键边上拆边，按并行复制语义插入 move
   （环用新临时变量打破），删除 phi；退出 SSA 后再穿过空跳转块、合并单前驱块。

### RV32IM/RV32IMC 后端（体积优先）

- 标准 RV32 ilp32 ABI 的寄存器/调用约定：`a0..a7` 传参、`a0` 返回、`s0..s11` 被调用者保存、
  栈 16 字节对齐（另加上述 `tp` 数据基址约定）；
- **叶子函数**（无普通调用）使用调用者保存寄存器池 `a0..a7, t6`（`t0..t5` 保留为代码生成 scratch），
  参数固定到各自的入参寄存器，无栈帧、无保存/恢复；非叶子函数使用 `s0..s11`，只保存实际用到的；
  零大小栈帧完全省略；
- 入参搬运和调用参数装载都按**并行复制**调度：寄存器冲突/环用 `t0` 打破，spill/立即数延后写入；
- 图着色寄存器分配：活动分析 + 干涉图 + 简化/选择；目的寄存器可与已死亡源共用寄存器；
  按 move hint 合并；spill 落栈槽（当前帧上限 2047B）；
- 分配后删除因合并变成 no-op 的 move，再做 CFG 清理；按 trace 风格重排基本块
  （`layoutBlocks`）最大化 fallthrough、减少 `j`；
- `Cmp + BrCond` 单用途融合，按布局自动选择正向/反向条件分支；比较 0 时生成
  `seqz/snez/slti/...` 短序列；
- 立即数尽量折进 `addi/andi/ori/xori/slli/srli/srai`；乘除常量用 `li t5`；
- 全局/数组访问通过 `tp + 常量偏移`（偏移在 12 位内时单条 `lw/sw`）；
- 尾调用 `OpTailCall`：装载参数后恢复栈帧/被调者保存寄存器，再 `j callee`；
  只有尾调用的函数按叶子函数分配（不保存 `ra`/`s` 寄存器）；RIR8 则展开为 `CALL + RET`；
- **RVC 压缩指令**：默认汇编目标为 `rv32imc`，由 clang 集成汇编器对 `li`/`addi`/`jal`/
  `beq/bne zero` 等可压缩指令自动生成 16 位编码；内嵌模拟器实现了 RV32C 解码（含 C.LW/SW、
  LWSP/SWSP、CIW/CI/CJ/CB 及压缩 ALU），因此压缩后的 clang 目标码和我们的输出都能直接执行对拍。
  目前还没有在寄存器分配阶段主动偏好可压缩寄存器（x8–x15），也尚未手工选择所有可能的
  `c.*` 指令；`-march rv32im` 可切换回未压缩基线。
- 未实现循环旋转/归纳变量完全化简、线性递归转循环、函数属性/内建常量求值。

### RIR8 后端

- 旧标量子集继续生成逐字节不变的 **RIR8 v1** 容器（version=1）；完整 C 模块生成
  **RIR8 v2**（version=2）：
  - v2 头部 `dsize` = 初始化数据字节数（放在镜像尾部并加载到统一 byte arena 偏移 0），
    `gsize` = 零初始化 BSS 字节数（rvm 每次运行清零），`strsize=0`，函数表格式不变；
  - v2 扩展操作码 `0x54..0x61`（84..97）：`LD8/LD8U/LD16/LD16U/LD32`、
    `ST8/ST16/ST32`（寄存器基址 + 有符号偏移，小端、非对齐安全）、
    `ENTER`（分配当前调用栈帧）、`LOCAL`（栈帧基址 + 对象偏移）、
    `CALLR`（寄存器中的一基函数 id 间接调用，0 保留为空函数指针）、
    `MEMCPY/MEMSET0/MEMSET`（聚合复制/清零直接降为单条字节码）；
  - 新指令沿用 8 字节记录和普通 12 位布局；大偏移/帧长/长度使用追加的宽布局；
    v1 旧镜像和旧操作码完全不受影响。
- `packRIR` 与 `tinyos-script/src/rir8.h` 的规则一致：普通布局四字段有符号 12 位；
  需要时使用 `CONST/ADDI/SUBI/MULI/Jxx_I/LOADA/STOREA/STOREA_I/BOUNDS` 及 v2 扩展的宽布局；
- 参数固定到 RIR 寄存器 `0..n-1`，其余值用 `0..12`（3 个 scratch 保留：13/14/15），
  spill 用 `LOADL/STOREL`（rvm 上限 32 槽）；legacy 参数/数组/全局对应 RIR8 的
  `ARG/CALL/LOADG/STOREG/LOADA/STOREA`，完整 C 的局部对象/全局数据/指针通过
  `ENTER/LOCAL` + 带类型 load/store 访问统一 byte arena；
- 每个函数内部用同样的图着色/合并分配，再做 no-op move 删除、CFG 清理和块布局；
- `Cmp + BrCond` 单用途融合为直接 `Jxx/Jxx_I`（无符号序比较用 RIR8+ 的 `LTU/LEU/...` 结果再分支）；
- 无符号运算使用 RIR8+ 追加的 `AND/OR/XOR/NOT/SHL/SHRU/SHR/LSRI/LTU/.../DIVU/MODU`；
  完整 C 额外使用 `LD*/ST*` 和 `MEMCPY/MEMSET*` 避免用多条指令模拟字节访问。

### 完整 C 路径的当前边界

- 完整 C 的 RIR8 v2 目前由 `rvm` 执行（`rcc` 明确拒绝 version=2 镜像）；`rvm` 的
  统一 byte arena 在宿主默认 64 KiB，板级保持原默认 1024 B（完整 C 可按需用
  `-DAMAX=...` 覆盖，代价是 rvm 静态 BSS 相应增加）。简单标量程序仍走 RIR8 v1，保持原来的极小镜像；
- 结构体按值传参/返回与函数指针均已支持（RV32 与 RIR8 v2），其中结构体按值采用项目内
  自定义约定（隐藏返回指针 + 参数副本指针），仅保证同编译器生成代码之间一致；
  可变参数函数定义尚未实现；64 位整数目前覆盖局部变量、转换、加减、常数乘和比较，
  尚未实现通用 64 位除法、变量乘法和移位（`csc/rcc` 当前用到的范围已够用）；
- 完整 C 路径在优化阶段已启用可达性裁剪、仿射规范化、小函数内联、分支公共表达式提升
  和地址强度削减；但聚合/栈对象访问的字节级 RIR8 体积仍有专门压缩空间；
- 模拟器的 `exec/wait/pipe/dup` 返回失败，`readdir_index` 未实现宿主目录枚举；
  `rvm` 的普通解释执行（含文件镜像读取）已可用，但通过原生调用捕获子进程输出的路径尚不可用。

## 已知限制与下一步

1. **循环与递归优化**：带内存访问循环的旋转/归纳变量强度削减与指针递增（`matmul`、`crc32`、
   `sieve`、`sort`）、线性递归转迭代（`fib`）。纯常量循环已经可以编译期求值。
2. **更积极的压缩代码生成**：在寄存器分配阶段偏好可压缩寄存器（x8–x15 = s0,s1,a0..a5）、
   重新选择 scratch 寄存器并手工选择更多 `c.*` 形式；当前 RV32IMC 合计 904B vs clang 876B。
   循环内地址强度削减/指针递增也能同时减少 RV32IM 与 RV32IMC 的体积（`matmul`/`sort`）。
3. **更多基础 C**：`switch/case`（跳转表 vs 判定树）、指针与 `char`/字符串、局部数组与栈槽、
   结构体/联合、强制类型转换、`volatile`、`long long`、全局初始化器、预处理器。
4. **RIR8 生态**：RIR8+ 无符号/位运算及 v2 字节内存模型目前由 `rvm` 实现，`rcc` 原生三后端
   尚未同步（对 version=2 明确拒绝）；后续可补齐并加 RIR8 verifier 交叉校验。
5. **RIR8 约束**：分支偏移 ±2048 条记录；legacy 路径 `rvm` 32 spill / 1024 全局字 / 1024 B arena；
   完整 C v2 的字节内存 `AMAX` 宿主默认 64 KiB、板级默认 1024 B，可编译期用 `-DAMAX=` 覆盖。
6. **ABI**：RV32 后端使用 `tp` 作为 `__rv_globals` 基址，不适用于需要 TLS 的标准用户态环境。

## 测试

```bash
go test ./...
```

- `TestPackRIR8NormalAndWide`、`TestPackRIR8V2WideLayouts`：普通/宽 RIR8 记录及 v2 内存指令编码解码往返；
- `TestRIR8FullCPointersAndAggregates`、`TestRIR8FullCDesignatedBoolAndLargeOffsets`、
  `TestRIR8FullCFunctionPointers`：自动用 gcc 构建 `tinyos-script` 的 rvm，运行完整 C 的
  RIR8 v2 镜像，覆盖指针/数组/结构体按值传参与返回/递归/全局与字符串及函数指针重定位/
  BSS/指定初始化器/`_Bool`/大偏移宽布局/重复运行重置/函数指针回调与间接调用；
- `TestFunctionPointersRV32`：函数指针、函数指针数组、结构体字段、全局初始化和函数返回
  函数指针的 RV32 端到端执行验证；
- `TestTypedSSAPipeline`：确认 VarGet/VarSet 被 SSA 构造消除、phi 出现又在退出 SSA 后消失；
- `TestInlineTailCallAndGlobalForwarding`：确认小函数内联、全局 load 转发、死全局 store 删除、
  最终常量折叠，以及递归被调函数保留真实调用且 `main` 的末调用变为尾调用；
- `TestPureLoopConstantEvaluation`：带 `continue`/多回边的纯常量循环被直接求值成常量 `ret 26`；
- `TestRIR8ReferenceInterpreter`：生成 `fib.c` 的 RIR8 镜像并交给 `rvm` 验证结果 46368
  （没有 rvm 时自动跳过）；
- `TestRV32EndToEnd`：生成 RV32 汇编（默认 `rv32imc`，覆盖 RVC 解码路径）、`clang` 汇编、
  `ld.lld` 链接、内置模拟器执行并核对结果（没有 clang/ld.lld 时自动跳过）。
- `TestRV32CoalescedPhiCopyNotClobberedByCmpFold`：phi 边 copy 被合并删除后，`x == imm`
  的原地 `addi` 折叠不能改写仍需沿边传递的原值；size 与 `-O2` 两种模式都覆盖。
- `TestTinyOSSharedStaticBaseO2`：`-O2` TinyOSPIE 中静态内部函数继承本 TU 的
  `tp`/`gp` 基址，而 `main`/导出/地址被取用函数仍自行安装并保存恢复基址。
- `TestTinyOSRVCPageFixupKeepsRVCWithRelaxation`：`-O2` `rcc` 在链接器分支
  松弛改变指令位置后仍能继续页修复并保留 RVC。
- `TestO2HoistsLoopConstants`：`-O2` 在无调用热循环前物化大常量（LCG 乘法
  常数等），循环体内不再每轮 `li`，且计算结果与 size 模式一致。
- `TestO2SignedPow2DivMod`：`-O2` 有符号除以/模 2 的幂常量强度削减为移位
  序列（覆盖负数与 INT_MIN），不再发出 `div/rem`，结果正确。
- `TestRV32ImmediateCompareValues`：物化立即数比较改用 `sltiu/slti` 或
  scratch `addi+seqz/snez`，覆盖有符号/无符号边界常量，少指令且缩体积。
- `TestO2AndSizeSemanticsCases`：9 个完整 C 用例（嵌套循环、数组排序、结构体
  按值、函数指针、有/无符号算术、大全局、switch、volatile、字节访问）在
  size 与 `-O2` 两种模式下逐例执行并核对独立期望值。
- `TestTinyOSProgramSizeBudgets`：对 `hello`/`hello_printf`/`ls`/`stk`/
  `floattest`/`rvm` 编译 size 与 `-O2` 两套 TinyOS `.tos`，约束 raw/payload/
  span 上限并检查 O2 span 不高于 size；`csc`/`rcc` 的现有集成测试也带
  payload/span 预算断言。
- `TestRV32ZbaShiftAdd`：`Zba` 开启时把 `(index << 1/2/3) + base` 选为
  `sh1add/sh2add/sh3add`，覆盖 size 与 `-O2` 两种模式、switch 跳转表地址
  计算，并在内置模拟器中执行；关闭时仍走 `slli+add`，结果一致。
- `TestTinyOSRP2350UsesZba`：RP2350 Hazard3 目标构建 `ls` 时确认汇编
  实际包含 `sh2add`。
- `TestTinyOSRP2350UsesZcb`：比较 RP2350 目标启用/关闭 Zcb 的 `ls`
  payload，确认 clang 汇编器自动生成 16 位 Zcb 指令后体积变小。
- `TestRV32EmulatorZcb`、`TestRV32ZcbCompressedExecution`：覆盖内置模拟器
  对 Zcb `c.lbu/c.lhu/c.lh/c.sb/c.sh/c.mul/c.not/c.zext.b/c.sext.b/
  c.zext.h/c.sext.h` 的解码，并用完整 C 程序验证 clang 确实发出 Zcb 编码且
  size/O2 结果正确。
- `TestWithoutRVCStripsCodeSizeExtensions`（toscc 与根 `internal/build`）：
  no-RVC 回退会从 `-march` 同时删掉 `C` 和所有 `zc*` 压缩扩展，避免
  `rv32imac_zba_zbb_zbs_zcb_zcmp` 回退后残留 Zcb/Zcmp 指令。
- `TestTinyOSRP2350ZcbPageFixup`、`TestTinyOSRP2350NoRVCStripsZcb`：验证
  Zcb 下页修复保留 RVC（含 `%pcrel_lo` 相邻行安全插入）及 NoRVC 构建的
  ELF 不再带压缩标记/跨页指令。
- `TestRV32EmulatorZcmp`、`TestRV32ZcmpWithLocalObjects`、
  `TestRV32ZcmpLargeFrameAndLeaf`、`TestRV32ZcmpPrologueAndExecution`：
  覆盖内置模拟器对 Zcmp `cm.push/cm.pop/cm.popret/cm.popretz` 的解码与保存区
  布局，验证本地对象、调用间寄存器、超过 112 B 的大帧（额外 sp 调整）和
  叶子函数帧下的 `cm.push/cm.popret` 结果。
- `TestRV32ZcmpMovePairCodegen`：相邻 `mv sX,a0/a1` 对折成 `cm.mvsa01`、
  相邻 `mv a0/a1,sX` 对折成 `cm.mva01s`，size/O2 执行结果一致且关闭 Zcmp
  时不得出现。
- `TestRV32MarchHasZcmp`、`TestTinyOSRP2350UsesZcmp`、
  `TestTinyOSRP2350ZcmpPageFixup`：解析 `_zcmp/_zce`，比较开/关 Zcmp 的
  `ls` payload，并验证 Zcmp rcc 页修复保留 RVC 与体积预算。
- `TestRV32EmulatorZbbZbs`、`TestRV32ZbbZbsCodegen`、
  `TestRV32ZbbMinMaxCodegen`、`TestRV32ZbbFullCoverage`、
  `TestRV32MarchHasZbbZbs`、`TestTinyOSRP2350UsesZbbZbs`：覆盖全部 Zbb
  （`zext.h/sext.b/sext.h/andn/orn/xnor/min/minu/max/maxu/clz/ctz/cpop/
  rev8/orc.b/rol/ror/rori`）与 Zbs
  `bseti/bclri/binvi/bexti/bext/bset/bclr/binv` 的模拟器解码、完整 C
  代码生成/执行（含 phi 消除后的 min/max 菱形折叠、常量旋转折叠、
  `__builtin_clz/ctz/popcount/bswap32/rotateleft32/rotateright32` 与
  `__builtin_orcb` 内建），以及 RP2350 目标 march 到后端的接线；控制组
  不应出现这些助记符。
