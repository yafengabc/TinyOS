# tinyos-script

**内置在 TinyOS 里的 C Script 工具链 —— 编译、解释、原生编译，全在板子上完成。**

`csc` → **RIR8** → `rvm` 解释执行 ／ `rcc` 原生编译（RV32・Thumb-2・Thumb-1）

[中文](#中文) | [English](#english)

## 中文

一份类 C 源码，两种运行形态：

```
source.c --csc--> RIR8 image --rvm--> 解释执行（小、可移植的虚拟机）
                              \--rcc--> 原生 ELF/LZ4TOS（RV32 / Thumb-2 / Thumb-1）
```

RIR8 是三个程序共用的寄存器型中间表示（IR），每条指令 8 字节定长。定长是个体积与速度的折中：记录
够小，`hello world` 的镜像只有 70 字节，一般程序也只有旧版 20 字节 RIR2 的 37%–46%；够整齐，解释器
解码不用分支、能按 8 字节分页读，RAM 只花在解码窗口上——`rvm` 的窗口 28–32 KiB，`csc` 96–108 KiB，
`rcc` 120–124 KiB，各板差别也来自这里。格式细节见 [docs/rir8.md](docs/rir8.md)。

TinyOS 现在能**直接跑 RIR8 程序**：内核会自动调 `/bin/rvm` 解释执行，不用额外部署。要原生速度时，
`rcc` 把同一份镜像编成 ELF——体积大一些，但快一到两个数量级。

本仓库故意不绑 TinyOS 的构建矩阵：语言、IR、寄存器分配器和原生后端都能在宿主机上快速迭代，
TinyOS 树里只留一份锁定同步的副本和板级配置。

### 为什么需要它

嵌入式脚本长期卡在三选一：

| 路线                     | 得到          | 付出                       |
| ---------------------- | ----------- | ------------------------ |
| 字节码解释器（MicroPython 一类） | 上手最快，交互式体验好 | 热点代码慢两个数量级，内存模型不透明       |
| 托管运行时（TinyGo 一类）       | 性能尚可        | 运行时体积、GC / 调度语义、交叉工具链都很重 |
| 直接写 C                  | 极致性能        | 改一行就要重建、烧写、复位            |

`tinyos-script` 走的是第四条：**脚本的开发节奏，编译器的产物质量**。

* **改一行就能跑**：只要 `csc` 一条命令，镜像马上能执行，不用重编原生代码。
* **镜像小**：`hello world` 编成 RIR8 只有 70 字节，一个 256 字节的闪存页能放下三个；换成 `.tos` 也才
  479 字节。
* **clang 级的速度**：`rcc` 和 `clang -O2` 的差距在 1–2 倍之内，同一个数量级；比 MicroPython
  字节码快 70–120 倍，比 `@native` 快 40–70 倍。
* **内存占用可算**：`rvm` 的每项上限都是常量，开机就知道峰值，不用看运气。
* **不给内核添负担**：产物就是 TinyOS 自己的 ELF/LZ4TOS 信封，没有外挂运行时，也没有 GC。

### 快速上手

```
/tests/helloworld tos> ls
hello.c

/tests/helloworld tos> cat hello.c
int main(){
    puts("hello world");
}

/tests/helloworld tos> csc hello.c hello.ir
csc: hello.c -> hello.ir

/tests/helloworld tos> rcc hello.ir hello
rcc: 168 text, 448 elf, 479 tos, 32 labels

/tests/helloworld tos> ls -l
-  hello.c                   38 bytes
-  hello.ir                  70 bytes
-  hello                     479 bytes

/tests/helloworld tos> ./hello.ir
hello world
/tests/helloworld tos> ./hello
hello world
```

38 字节源码 → 70 字节镜像 → 479 字节可执行文件。两个产物都直接可跑：`rvm` 按 `RIR8` magic 识别镜像，文件名和后缀都不参与判断。

### 在板子上写代码

板子上自带一个全屏编辑器 `edit`，nano 式操作：`^S` 保存、`^X` 退出（有未保存改动时按两次
`^X` 放弃）、`^K` 删整行、`^A`/`^E` 跳到行首行尾。所以板上可以完全脱离宿主机走完整条链路——
写、存、编译、运行，串口只当终端用。

以下是在 RP2350 真机（COM27）上实测的一段：

```
/tests/helloworld tos> edit w.c
  TinyOS edit: w.c  line 1/1  col 1  ^S save  ^X exit  ^K cut line  ^A/^E line ends
int main(){ puts("made on board"); }
  TinyOS edit: w.c  line 3/3  col 1  saved

/tests/helloworld tos> cat w.c
int main(){ puts("made on board"); }

/tests/helloworld tos> csc w.c w.ir
csc: w.c -> w.ir

/tests/helloworld tos> rvm w.ir
made on board

/tests/helloworld tos> rcc w.ir w
rcc: 168 text, 448 elf, 479 tos, 32 labels

/tests/helloworld tos> ./w
made on board
```

同一条源码，先 `rvm` 解释出结果，再 `rcc` 落成原生二进制——不用重新上电，也不用宿主机插手。
所说的"工具链内置在 TinyOS 里"，落到操作上就是这个意思：板子既是执行目标，也是开发机。

### 语言子集

`int` · `float`（Q16.16 定点）・结构体（嵌套字段、参数传递与返回）・结构体数组・数组・
UFCS・函数与递归・`if`/`while`/`for` · `printf`/`puts` · GPIO/ADC/PWM/sleep/uptime

运算符：`+ - * / %`、`< > == != <= >=`、短路 `&&`/`||`、一元 `!` 和 `-`；整数常量折叠覆盖
算术、比较和逻辑形式。

字符串：`char[]` 字节数组与 `string` 变量位于 1 KiB 可变 arena，支持 `strlen`、`strcmp`、
`strlcpy`、`strlcat`、`atoi`、`print` 和 `printf("%s")`；字符串可作为参数和返回值。

这是一个取舍过的子集：够写控制逻辑、标定脚本、产线自检、bring-up 程序，不试图替代 C。

### 工具链内部做了什么

**编译是流式的。** 源码不整个读进内存，而是一块一块读进来编译（refill buffer + `lseek`），所以源码
多大都不受固定缓冲区的限制。AST 和 IR 都按函数处理，跨函数只需要函数签名和全局变量布局。调用走
显式函数表里的 function id，前向调用不用回头补调用点——这是它能在一块 MCU 上就地编译的前提。

**优化器。** 整数与 Q16.16 常量折叠・直线代码复制传播・不可达尾部与 fallthrough 分支清理・无用纯
定义删除・NOP 压缩与分支重映射・`while`/`for` 整数边界外提・仿射循环归纳变量强度削减・循环不变量
常量/立即数提升・无出口且常量边界为偶数的规范循环 2x/4x 展开（内部循环体分支会被重定向）。

**原生后端。** `rcc` 把 RIR8 编成 TinyOS 能加载的原生 ELF，外面套一层可存储的 LZ4TOS 信封，支持
RV32、Thumb-2、Thumb-1。板上跑得动（`user/rcc.c`），宿主机也跑得动，`tools/test.py` 会把每个黄金
用例原生汇编一遍再验证。

* 调用参数只有在 `csc` 生成一整段连续 `ARG` 时才走寄存器（RV32 `a0..a7`，最多 8 个；Thumb
  `r0..r3`，最多 4 个）；参数更多或镜像不规范时退回 `data_argbuf`。
* RV32：单参数设置和最终返回直接折进 `a0..a7`/`a0`，临时值用完就走时结果留在 `a0`；`tp` 固定
  指着 `data_g`，数据地址一条指令算出来；常量乘除和零值分支有窥孔优化；规范数组边界检查消除；
  带结束指针条件的规范索引循环把 `tp + i*4` 钉在 `t4`；循环里的常量除法把倒数 magic 提到循环外；
  栈帧压到最小；简单参数检查在 prologue 之前返回；双返回函数在提前返回处内联 epilogue。
* Thumb-2：直接用 `r4..r10`/`r12`，`r11` 当固定数据基址；规范数组的边界检查消除；热点循环做旋转
  和对齐；把调用参数、返回、调用结果与取值串成一条；循环常量除法用倒数 `umull` magic（循环体
  scratch 安全时把 magic 和除数提到 `r0`/`r1`）；送入 `ADD` 的常量取模折成 `add + mls`。

细节见 [docs/csc.md](docs/csc.md)、[docs/rcc.md](docs/rcc.md)、[docs/rir8.md](docs/rir8.md)。

### 内存画像

`rvm` 的空间是算出来的，不是估出来的——每个上限都写死在代码里：

| 资源            | 上限                        |
| ------------- | ------------------------- |
| 全局字           | 1024                      |
| 字符串池          | 2 KiB                     |
| 可变 arena      | 1 KiB                     |
| 每帧 spill slot | 32                        |
| 函数            | 512                       |
| 调用帧           | 44                        |
| 指令            | 从镜像分页读入（header 上限 65,536） |

指令数组**不驻留 RAM**：解释器留两个 128 条指令的解码窗口（一个在 BSS，另一个和紧凑页缓存、
字符串池一起放在 8 KiB 栈帧里），每个窗口多带一个 refill 哨兵槽，顺序执行时不用逐条做边界检查。
要原生速度就交给 `rcc`。

**体积和内存是反着走的。** RIR8 镜像是两者里最小的（hello 70 字节），代价是运行时得带一整个解释器：
板上 `ps` 里，解释执行同一个循环的 `rvm` 任务占 32 KiB 窗口、8 KiB 栈。`.tos` 反过来，体积大七倍
左右（hello 479 字节），但 `exec()` 只按镜像 span 预留窗口、把代码解压进去——hello 的 span 是 448
字节，一页就够；同一个循环实测窗口 4 KiB、栈 4 KiB。一句话：镜像小省的是 flash，解释执行花的是 RAM。

各板的实测数据窗口（栈是独立区域，不在这几个数里）：

| 目标 / 配置                        | `rcc`     | `rvm`     | `csc`     |
| ------------------------------ | --------- | --------- | --------- |
| ESP32-C3 `esp32c3-rir`         | 124 KiB   | 28 KiB    | 96 KiB    |
| RP2350 Thumb-2 `rpi-pico2-rir` | 120 KiB   | 32 KiB    | 96 KiB    |
| RP2350 RV32 `rpi-pico2-rv32-rir` | 124 KiB | 28 KiB    | 108 KiB   |
| RP2040 Thumb-1 `rpi-pico-rir`  | 120 KiB   | 32 KiB    | 96 KiB    |

三个工具不会同时跑，所以峰值是其中最大的那一个（`rcc` 的 120–124 KiB），不是三者相加。

### 性能对比（Raspberry Pi Pico 2 / RP2350，150 MHz）

基准使用 TinyOS 的 `bench/bench.c` 四个整数内核，同样逻辑分别写在 `bench/bench.py` 和
`bench/bench_native.py` 中（MicroPython 一侧）。四个校验和必须逐次完全一致才会进入比较：

`fib=46368`、`loop=999850000`、`array=225792000`、`div=599994`。

* 测量对象：当前 `main`（提交 `2fd284f`，2026-12-17）构建的 `csc/rvm/rcc`；`clang 23.1.4`
  （TinyOS 用户程序默认 `-O2`，另测 `-Oz`）；TinyGo `0.42.0`（`-target=pico2`，默认 `-opt=z`，
  另测 `-opt=2`）；MicroPython `v1.29.0` 官方 `RPI_PICO2` 固件（2026-08-24）。

* 同一块 Pico 2 上，通过重新刷写 Cortex-M33（Thumb-2）与 Hazard3（RV32）镜像完成两组测量；

  每个配置重复 7 次（MicroPython 各 5 次），取校准后均值，单位 ms。

* **时基校准**：设备时间源均相对于宿主机单调墙钟实测校准（各用 2–3 个 5 秒忙等区间，记录
  设备时间增量 / 宿主墙钟增量 `R`）：

| 平台 / 时间源                                    | 实测 `R = 设备时间 / 宿主墙钟` |
| ------------------------------------------- | -------------------- |
| TinyOS M33 `uptime()`（`clang`/`rcc`/`rvm`）  | 0.9999               |
| TinyOS RV32 `uptime()`（`clang`/`rcc`/`rvm`） | 0.9998               |
| MicroPython M33 `time.ticks_ms()`           | 1.0003               |
| TinyGo M33 `time.Now()`                     | 1.0003               |

所有比值和 1.0 的偏差都不超过 0.06%，因此下表的毫秒值都按「设备原始毫秒 / `R`」折算成宿主时间。
设备端毫秒 API 只有 1 ms 分辨率，所以用多次重复取均值压掉量化误差。TinyGo 的基准参数用 volatile
读，免得优化器把 `fib` 常量折叠掉、或把工作负载提到计时区之外；每次运行都核对校验和；`-opt=2` 用
同样的封装测，工作量一致。

#### Cortex-M33（Thumb-2，150 MHz）

| 内核                     | `rcc` Thumb-2 | `clang -O2` | TinyGo `-opt=z`（默认） | MicroPython | MicroPython `@native` | `rvm` Thumb-2 |
| ---------------------- | ------------- | ----------- | ------------------- | ----------- | --------------------- | ------------- |
| `fib(24)`              | 15.0          | 13.0        | **12.0**            | 1096.9      | 634.8                 | 167.3         |
| `loop`（300,000 次）      | 13.0          | **9.0**     | 14.0                | 1219.9      | 530.1                 | 187.6         |
| `array`（256×1000×2）    | 16.6          | **9.7**     | 24.0                | 2014.7      | 1148.5                | 378.7         |
| `div`（200,000 次 `% 7`） | **10.0**      | 33.0        | 18.0                | 695.0       | 367.3                 | 133.3         |

替代优化级别（同样校准后的 ms 均值，顺序为 `fib / loop / array / div`）：

* `clang -Oz`：14.0 / 14.0 / 27.0 / 20.0

* TinyGo `-opt=2`：11.0 / 8.0 / 7.0 / 26.0

速度关系：

* 相对 `clang -O2`，`rcc` 在 `fib`/`loop`/`array` 上分别慢约 1.15×/1.44×/1.71×，在 `div` 上快 3.3×。

* 相对 TinyGo 默认 `-opt=z`，`rcc` 在 `fib` 上慢约 1.25×，在 `loop`/`array`/`div` 上快
  1.08×/1.45×/1.80×；若 TinyGo 用 `-opt=2`，TinyGo 在 `fib`/`loop`/`array` 上更快
  （`rcc` 慢约 1.36×/1.63×/2.37×），但 `rcc` 在 `div` 上快 2.6×。

* 相对 MicroPython 字节码，`rcc` 在四个内核上快 73×/94×/122×/70×；相对 `@micropython.native`
  快 42×/41×/69×/37×。

* 相对 RIR8 解释器 `rvm`，`rcc` 快 11.2×/14.4×/22.9×/13.3×。

一句话：`rcc` 的产物就是 clang 级的机器码，和 `clang -O2` 差 1–2 倍——同一个数量级；而和脚本运行时
差的是两个数量级。`rvm` 的价值是另一头：不编译也能马上跑，改一行看一眼结果。

#### Hazard3（RV32IMAC，150 MHz）

| 内核                     | `rcc` RV32 | `clang -O2` | `rvm` RV32 |
| ---------------------- | ---------- | ----------- | ---------- |
| `fib(24)`              | 14.6       | 14.6        | 166.9      |
| `loop`（300,000 次）      | **10.7**   | 15.3        | 188.3      |
| `array`（256×1000×2）    | 16.1       | **15.3**    | 387.0      |
| `div`（200,000 次 `% 7`） | **9.9**    | 20.3        | 151.0      |

`clang -Oz` 的 RV32 数值为 15.0 / 15.1 / 19.0 / 33.2 ms。相对 `clang -O2`，`rcc` 在 `fib` 上
基本持平，`loop` 快 1.43×，`array` 慢约 1.05×，`div` 快 2.06×；相对 `rvm` 快 11.5×/17.6×/
24.0×/15.3×。

> **为什么这块只有两列**：MicroPython 和 TinyGo 的官方 RP2350 / Pico 2 目标都是 Cortex-M33
> （Thumb-2），Hazard3 RV32 上没有对应的固件或目标，所以不给推测数字。

#### 历史 ESP32-C3 基线（非本轮复测）

以下是更早提交在 ESP32-C3（160 MHz）上的历史结果，本轮 RP2350 对比没有重新测量：

| 工作负载           | `csc + rvm` | 原生 `rcc` |
| -------------- | ----------- | -------- |
| 递归 `fib(24)`   | 205 ms      | 18 ms    |
| 10,000,000 次循环 | 4256 ms     | 327 ms   |

`tests/benchfib.c` 和 `tests/benchloop.c` 是这些手动基准的源码。当时原生 `rcc` 在递归上快约 11×，
紧凑循环快约 13×：循环版本把整数边界提到循环外，每轮只剩一个真正执行的分支（±4 KiB 内的目标会
从反向分支越过 `JAL` 松弛成直接 `Bcc`）；递归版本把参数放进 `a0`，折叠参数与返回值的生产者，
第二次递归调用的结果留在 `a0`，并省掉 `main` 的 argc 读取和叶子函数的 `ra` 保存。同一块板 A/B
测得 `benchloop` 458 → 327 ms、`fib(24)` 49 → 18 ms（镜像在宿主机上构建）。

TinyOS `bench/bench.c` 在同一块 C3 上当时测得 `fib` 18、`loop` 15–16、`array` 32、`div` 17 ms
（循环展开之前）。历史 `rvm` 数据是在 `user/rvm/opt` 下以 `-O2` 构建的，里面有 lazy-PC 与
chunk 内派发、解码期预计算分支目标、单遍融合热点 loop/call/return 序列（含字段打包的
`JGE + ADD+INC+JMP` 循环尾和 `JGE_I+RET` base case）、拆开的 reg/spill 帧数组、打包的 chunk 偏移
返回地址。再往前的 lazy-PC 提交是 309/8576 ms，远端 `335cb8e` 的派发清理版是 306/9529 ms，更早
同一块板是 390/15647 ms。

### 边界与取舍

数字要站得住，短板也得一起写：

* `rcc` 在短递归和简单数组遍历上比 `clang -O2` 慢 15%–70%——仍在同一数量级；它赢在常量除法、
  循环控制，以及不用再拖一套外部工具链。
* 数值是 Q16.16 定点，不是 IEEE 754；需要宽动态范围浮点的场合不适合。
* `rvm` 的上限是硬边界，超了就上 `rcc`；原生代码超出任务窗口，要靠路线图里的 XIP / 分页。
* RP2350 的官方固件生态主要面向 Cortex-M33；Hazard3 这一侧，本项目的参照物是 clang，不是
  MicroPython。

### 目录结构

```
../user/csc/csc.c            AST -> RIR8 编译器（流式读取，按函数编译）
../user/rvm/rvm.c            可移植 RIR8 解释器
../user/rcc/             RIR8 -> 原生后端：rcc.c、rv32.inc、thumb2.inc、thumb1.inc
../user/rir8.h           RIR8 记录打包/解包公共辅助函数
include/lib.h        宿主机构建用的 TinyOS 用户 API 兼容层（仅桌面端）
docs/                csc.md、rvm.md、rcc.md、rir8.md（工具链与格式说明）
tests/               C 测试程序和黄金结果
tools/               test.py、check_docs.py、check_target_build.py、check_tos.py
port/tinyos/         TinyOS 集成说明和锁定配置
```

### 构建与测试

在 Windows 或任意带 Python 3 和 C 编译器的宿主机上：

```
python tools/test.py
```

或使用 make：

```
make
make test
```

C 测试会写出无扩展名的镜像，由 `rvm` 根据 `RIR8` magic 自动识别；不要求也不检查
`.rir` / `.bin` 后缀。每个黄金用例会先过 `rvm`，再原生汇编一遍并校验 ELF/LZ4TOS 信封。

`tests/benchfib.c` / `tests/benchloop.c` 是手动上板速度基准（基于 `uptime()`），
不属于黄金测试运行器。

### 路线图

1. `rcc`：RIR8 -> 原生 ELF/LZ4TOS，覆盖 RV32、Thumb-2、Thumb-1；继续打磨调用约定和窥孔规则。
   `rvm` 长期保留，作为差分测试的参考实现（oracle）。
2. 可选的 XIP / 分页：只在原生代码必须超过任务窗口时才需要。

### 适合谁

* 想给 bring-up、标定、产线自检、控制环路加一层脚本能力，又不想背运行时包袱的人；
* 在 SRAM 紧张的 MCU 上，要求内存占用能算得出、能复现的人；
* 自己维护 RTOS（SMP、PMP 隔离、XIP、LZ4 可执行信封），希望工具链跟着内核走的人；
* 需要「一份源码、两种运行形态」，而且两种都经得起比较的人。

说到底就三个程序：`csc + rvm + rcc`。

***

## English

**A C Script toolchain built into TinyOS: compile, interpret, native-compile, all on the board.**

`csc` → **RIR8** → `rvm` (interpreted) ／ `rcc` (native: RV32 · Thumb-2 · Thumb-1)
One C-like source, two runnable forms:

```
source.c --csc--> RIR8 image --rvm--> run (small, portable VM)
                              \--rcc--> native ELF/LZ4TOS (RV32 / Thumb-2 / Thumb-1)
```

RIR8 is the register-based intermediate representation (IR) the three programs share: 8 bytes per
instruction, fixed length. The fixed length is a size/speed trade — small enough that `hello world`
compiles to a 70-byte image and ordinary programs land at 37%–46% of the old 20-byte RIR2, regular
enough that decoding needs no branches and pages can be read 8 bytes at a time. It is also why the
windows differ so much between the three programs — `rvm` 28–32 KiB, `csc` 96–108 KiB, `rcc`
120–124 KiB. Format details: [docs/rir8.md](docs/rir8.md).

TinyOS can now **run RIR8 programs directly**: the kernel automatically invokes `/bin/rvm` for
interpretation, with nothing extra to deploy. When native speed is required, `rcc` compiles the
same image into an ELF executable — larger, but one to two orders of magnitude faster.

The project is deliberately independent of the TinyOS build matrix so the language, IR,
register allocator and native backends can iterate quickly on the host. The TinyOS tree carries
only a pinned copy/port and the board configs.

### Why it exists

Embedded scripting has long been a three-way trade:

| Route                                        | You get                             | You pay                                                          |
| -------------------------------------------- | ----------------------------------- | ---------------------------------------------------------------- |
| Bytecode interpreter (the MicroPython class) | Fastest onboarding, great REPL feel | Hot code two orders of magnitude slower; opaque memory model     |
| Managed runtime (the TinyGo class)           | Decent performance                  | Runtime footprint, GC/scheduler semantics, heavy cross toolchain |
| Plain C                                      | Peak performance                    | Every edit means rebuild, flash, reset                           |

`tinyos-script` is the fourth path: **a script's iteration speed with a compiler's output quality**.

* **Edit and run**: one `csc` invocation and the image executes — no native rebuild in the loop.
* **Small images**: `hello world` compiles to a 70-byte RIR8 image — three of them fit in a single
  256-byte flash page — and the `.tos` executable is only 479 bytes.
* **clang-class speed**: `rcc` lands within 1–2x of `clang -O2` — the same order of magnitude —
  and 70–120x ahead of MicroPython bytecode (40–70x ahead of `@native`).
* **Memory you can budget**: every limit in `rvm` is a constant, so peak usage is known before
  boot instead of being an "it depends".
* **No burden on the kernel**: the output is TinyOS's own ELF/LZ4TOS envelope. No runtime, no GC.

### Quick start

```
/tests/helloworld tos> ls
hello.c

/tests/helloworld tos> cat hello.c
int main(){
    puts("hello world");
}

/tests/helloworld tos> csc hello.c hello.ir
csc: hello.c -> hello.ir

/tests/helloworld tos> rcc hello.ir hello
rcc: 168 text, 448 elf, 479 tos, 32 labels

/tests/helloworld tos> ls -l
-  hello.c                   38 bytes
-  hello.ir                  70 bytes
-  hello                     479 bytes

/tests/helloworld tos> ./hello.ir
hello world
/tests/helloworld tos> ./hello
hello world
```

38 bytes of source → a 70-byte image → a 479-byte executable. Both artifacts run as-is; no suffix convention is required or checked — `rvm` identifies images by the `RIR8` magic.

### Writing code on the board

The image carries a full-screen editor, `edit`, with nano-style keys: `^S` saves, `^X` exits (press it
twice to abandon unsaved changes), `^K` cuts a line, `^A`/`^E` jump to the line ends. So the whole loop
— write, save, compile, run — happens on the board, with the serial port acting only as a terminal.

Measured on an RP2350 board (COM27):

```
/tests/helloworld tos> edit w.c
  TinyOS edit: w.c  line 1/1  col 1  ^S save  ^X exit  ^K cut line  ^A/^E line ends
int main(){ puts("made on board"); }
  TinyOS edit: w.c  line 3/3  col 1  saved

/tests/helloworld tos> cat w.c
int main(){ puts("made on board"); }

/tests/helloworld tos> csc w.c w.ir
csc: w.c -> w.ir

/tests/helloworld tos> rvm w.ir
made on board

/tests/helloworld tos> rcc w.ir w
rcc: 168 text, 448 elf, 479 tos, 32 labels

/tests/helloworld tos> ./w
made on board
```

One source file: `rvm` answers immediately, then `rcc` turns the same image into a native binary — no
reboot, no host in the loop. That is the concrete meaning of "the toolchain is built into TinyOS": the
board is both the target and the development machine.

### Language subset

`int` · `float` (Q16.16 fixed point) · structs (nested fields, parameters and returns) · struct
arrays · arrays · UFCS · functions/recursion · `if`/`while`/`for` · `printf`/`puts` ·
GPIO/ADC/PWM/sleep/uptime

Operators: `+ - * / %`, `< > == != <= >=`, short-circuit `&&`/`||`, unary `!` and `-`; integer
constant folding covers the arithmetic, comparison and logical forms.

Strings: `char[]` byte arrays and `string` variables live in a 1 KiB mutable arena, with
`strlen`, `strcmp`, `strlcpy`, `strlcat`, `atoi`, `print` and `printf("%s")`. String parameters
and string returns are supported.

It is a deliberate subset: enough for control logic, calibration scripts, production self-tests
and bring-up programs — not an attempt to replace C.

### What the toolchain actually does

**Streaming compilation.** Source is read through a refill buffer, so source size is not capped
by a fixed input array; AST and IR are per function, and only function signatures and global
layout survive across the program. Calls use function ids from an explicit function table, so
**forward calls need no call-site backpatching** — the precondition for compiling on an MCU.

**Optimizer.** Integer and Q16.16 constant folding · straight-line copy propagation ·
unreachable-tail and fallthrough-branch cleanup · dead pure definitions · NOP compaction with
branch remap · while/for integer-bound hoisting · affine loop-induction strength reduction ·
loop-invariant constant/immediate hoisting · 2x/4x unrolling of canonical loops with even
constant bounds and no exits (internal body branches are retargeted).

**Native backends.** `rcc` compiles RIR8 to a TinyOS-loadable native ELF wrapped in a
stored-LZ4TOS envelope, for RV32, Thumb-2 and Thumb-1. It runs on the board (`user/rcc.c`) and
on the host; `tools/test.py` also assembles every golden test natively.

* Calls use register arguments when `csc` emits one contiguous `ARG` group (up to 8 in RV32
  `a0..a7`, 4 in Thumb `r0..r3`); larger lists and non-canonical images use `data_argbuf`.

* RV32: single-argument setup and final return producers fold directly into `a0..a7`/`a0`; tail
  call results stay in `a0` when the temp is dead; `tp` holds `data_g` with one-instruction
  tp-relative data addresses; constant-multiply/divide/zero-branch peepholes; array bounds
  checks elided; `tp + i*4` kept in `t4` for canonical indexed loops; loop-constant reciprocal
  magic hoisted; minimal stack frames; argument guards return before the prologue; epilogue
  inlined at the early return of two-return functions.

* Thumb-2: `r4..r10`/`r12` used directly with `r11` as a fixed data base; canonical array bounds
  checks elided; hot loops rotated/aligned; call-argument/return/call-result/load-consumer
  sequences fused; reciprocal `umull` magic for loop constant division (magic and divisor hoisted
  to `r0`/`r1` when the loop body is scratch-safe); a modulo feeding an `ADD` folded into
  `add + mls`.

Details: [docs/csc.md](docs/csc.md), [docs/rcc.md](docs/rcc.md), [docs/rir8.md](docs/rir8.md).

### Memory profile

`rvm`'s footprint is calculated, not estimated — every ceiling is written into the code:

| Resource              | Limit                                       |
| --------------------- | ------------------------------------------- |
| Global words          | 1024                                        |
| String pool           | 2 KiB                                       |
| Mutable arena         | 1 KiB                                       |
| Spill slots per frame | 32                                          |
| Functions             | 512                                         |
| Call frames           | 44                                          |
| Instructions          | paged in from the image (header cap 65,536) |

The instruction array is **not** held in RAM: the interpreter keeps two 128-instruction decoded
windows (one in BSS, one with the packed page cache and string pool in the 8 KiB stack frame), and
each window carries a refill sentinel slot so sequential execution does not test a bounds check per
instruction. Programs that need native code go through `rcc`.

**Size and memory trade against each other.** The RIR8 image is the smaller artifact (70 bytes for
hello), and the price is carrying the whole interpreter at run time: in `ps`, the `rvm` task running
that same loop holds a 32 KiB window and an 8 KiB stack. The `.tos` goes the other way — about seven
times larger (479 bytes for hello) — but `exec()` reserves a window sized by the image span and
decompresses into it: hello's span is 448 bytes, one page. The same loop measures a 4 KiB window and
a 4 KiB stack as native code. The small image saves flash; interpretation spends RAM.

Measured data windows per board (the stack is a separate region and is not part of these numbers):

| Target / config                | `rcc`   | `rvm`   | `csc`   |
| ------------------------------ | ------- | ------- | ------- |
| ESP32-C3 `esp32c3-rir`         | 124 KiB | 28 KiB  | 96 KiB  |
| RP2350 Thumb-2 `rpi-pico2-rir` | 120 KiB | 32 KiB  | 96 KiB  |
| RP2350 RV32 `rpi-pico2-rv32-rir` | 124 KiB | 28 KiB | 108 KiB |
| RP2040 Thumb-1 `rpi-pico-rir`  | 120 KiB | 32 KiB  | 96 KiB  |

The three programs never run at the same time, so the peak is the largest of them — `rcc` at
120–124 KiB — not their sum.

### Performance comparison (Raspberry Pi Pico 2 / RP2350, 150 MHz)

The benchmark uses the four integer kernels in TinyOS `bench/bench.c`; the same logic is also
written in `bench/bench.py` and `bench/bench_native.py` for MicroPython. Every run must produce
identical checksums before it is eligible for comparison: `fib=46368`, `loop=999850000`,
`array=225792000`, `div=599994`.

* Measured code: current `main` (`2fd284f`, 2026-12-17) `csc`/`rvm`/`rcc`; `clang 23.1.4`
  (TinyOS user-program default `-O2`, plus `-Oz`); TinyGo `0.42.0` (`-target=pico2`, default
  `-opt=z`, plus `-opt=2`); MicroPython `v1.29.0` official `RPI_PICO2` firmware (2026-08-24).

* The same Pico 2 board was reflashed between the Cortex-M33 (Thumb-2) and Hazard3 (RV32) images.
  Each configuration was run 7 times (5 for each MicroPython engine); values are calibrated means
  in milliseconds.

* **Time-base calibration**: every device time source was calibrated against the host's monotonic
  wall clock using 2–3 five-second busy-wait intervals, measuring
  `R = device elapsed / host wall elapsed`:

| Platform / time source                       | Measured `R = device / host` |
| -------------------------------------------- | ---------------------------- |
| TinyOS M33 `uptime()` (`clang`/`rcc`/`rvm`)  | 0.9999                       |
| TinyOS RV32 `uptime()` (`clang`/`rcc`/`rvm`) | 0.9998                       |
| MicroPython M33 `time.ticks_ms()`            | 1.0003                       |
| TinyGo M33 `time.Now()`                      | 1.0003                       |

All ratios are within 0.06% of 1.0; the millisecond values below are corrected as
`raw device milliseconds / R`. Device millisecond APIs have 1 ms resolution, so repeated means are
used to reduce quantization. The TinyGo benchmark reads its runtime argument through volatile so
the optimizer cannot constant-fold `fib` or hoist the workload out of the timed region; checksums
are verified on every run. TinyGo `-opt=2` was measured with the same anti-hoisting harness.

#### Cortex-M33 (Thumb-2, 150 MHz)

| Kernel                 | `rcc` Thumb-2 | `clang -O2` | TinyGo `-opt=z` (default) | MicroPython | MicroPython `@native` | `rvm` Thumb-2 |
| ---------------------- | ------------- | ----------- | ------------------------- | ----------- | --------------------- | ------------- |
| `fib(24)`              | 15.0          | 13.0        | **12.0**                  | 1096.9      | 634.8                 | 167.3         |
| `loop` (300,000 iters) | 13.0          | **9.0**     | 14.0                      | 1219.9      | 530.1                 | 187.6         |
| `array` (256x1000x2)   | 16.6          | **9.7**     | 24.0                      | 2014.7      | 1148.5                | 378.7         |
| `div` (200,000 `% 7`)  | **10.0**      | 33.0        | 18.0                      | 695.0       | 367.3                 | 133.3         |

Alternative optimization levels (calibrated mean ms in `fib / loop / array / div` order):

* `clang -Oz`: 14.0 / 14.0 / 27.0 / 20.0

* TinyGo `-opt=2`: 11.0 / 8.0 / 7.0 / 26.0

Speed relationships:

* Against `clang -O2`, `rcc` is about 1.15x/1.44x/1.71x slower on `fib`/`loop`/`array` and 3.3x
  faster on `div`.

* Against TinyGo default `-opt=z`, `rcc` is about 1.25x slower on `fib` and 1.08x/1.45x/1.80x
  faster on `loop`/`array`/`div`. With TinyGo `-opt=2`, TinyGo is faster on `fib`/`loop`/`array`
  (`rcc` is about 1.36x/1.63x/2.37x slower), while `rcc` is 2.6x faster on `div`.

* Against MicroPython bytecode, `rcc` is 73x/94x/122x/70x faster on the four kernels; against
  `@micropython.native` it is 42x/41x/69x/37x faster.

* Against the RIR8 interpreter `rvm`, `rcc` is 11.2x/14.4x/22.9x/13.3x faster.

In one line: `rcc` emits clang-class machine code — within 1–2x of `clang -O2`, the same order of
magnitude — while script runtimes are two orders of magnitude behind. `rvm` covers the other end:
same source, no compile step, instant answer.

#### Hazard3 (RV32IMAC, 150 MHz)

| Kernel                 | `rcc` RV32 | `clang -O2` | `rvm` RV32 |
| ---------------------- | ---------- | ----------- | ---------- |
| `fib(24)`              | 14.6       | 14.6        | 166.9      |
| `loop` (300,000 iters) | **10.7**   | 15.3        | 188.3      |
| `array` (256x1000x2)   | 16.1       | **15.3**    | 387.0      |
| `div` (200,000 `% 7`)  | **9.9**    | 20.3        | 151.0      |

With `clang -Oz` the RV32 values are 15.0 / 15.1 / 19.0 / 33.2 ms. Against `clang -O2`, `rcc` is
essentially tied on `fib`, 1.43x faster on `loop`, about 1.05x slower on `array`, and 2.06x faster
on `div`; against `rvm` it is 11.5x/17.6x/24.0x/15.3x faster.

> **Why this table has only two columns**: the official MicroPython and TinyGo RP2350 / Pico 2
> targets are Cortex-M33 (Thumb-2). There is no Hazard3 RV32 firmware or target to compare against,
> so no speculative numbers are shown.

#### Historical ESP32-C3 baseline (not re-measured in this round)

These are historical results from earlier commits on an ESP32-C3 (160 MHz); they were not re-run
for the current RP2350 comparison:

| Workload                  | `csc + rvm` | native `rcc` |
| ------------------------- | ----------- | ------------ |
| recursive `fib(24)`       | 205 ms      | 18 ms        |
| 10,000,000-iteration loop | 4256 ms     | 327 ms       |

`tests/benchfib.c` and `tests/benchloop.c` are the manual benchmark sources. At that time native
`rcc` was about 11x faster on recursion and 13x faster on the tight loop. The tight-loop case
hoisted its integer loop bound outside the loop and used a single taken RV32 branch per iteration
(targets within ±4 KiB relax from an inverted branch over `JAL` to one direct `Bcc`). The
recursive case passed its argument in `a0`, folded argument/return producers, kept the second
recursive call's result in `a0`, and omitted the dead `main` argc load and leaf `ra` saves. A
same-board A/B measured `benchloop` 458 -> 327 ms and `fib(24)` 49 -> 18 ms (host-built images);
TinyOS `bench/bench.c` on the same C3 measured `fib` 18, `loop` 15-16, `array` 32 and `div` 17 ms
before the loop-unroll pass. The historical `rvm` figures included lazy-PC/chunk-local dispatch,
decode-time branch-target precompute, single-pass fusion of hot loop/call/return sequences
(including the field-packed full `JGE + ADD+INC+JMP` loop tail and `JGE_I+RET` base cases), split
reg/spill frame arrays and packed chunk-offset return addresses, with TinyOS building `rvm` at
`-O2` via `user/rvm/opt`. The previous lazy-PC commit measured 309/8576 ms, the remote `335cb8e`
cleanup measured 306/9529 ms, and before that the same board measured 390/15647 ms.

### Trade-offs, stated plainly

Numbers are only worth quoting when the weak spots are on the same page:

* `rcc` still trails `clang -O2` by roughly 15%–70% on short recursion and simple array walks —
  the same order of magnitude nonetheless. It wins on constant division and loop control, and on
  carrying no external toolchain.
* The numeric model is Q16.16 fixed point, not IEEE 754; anything needing wide dynamic range is out
  of scope.
* `rvm`'s limits are hard ones. Past them, the answer is `rcc`; native code past the task window is
  what the XIP/paging item on the roadmap is for.
* The official RP2350 firmware ecosystem targets Cortex-M33; on Hazard3 the peer comparison for this
  project is clang, not MicroPython.

### Layout

```
../user/csc/csc.c            AST -> RIR8 compiler (streaming, per function)
../user/rvm/rvm.c            portable RIR8 interpreter
../user/rcc/             RIR8 -> native backends: rcc.c, rv32.inc, thumb2.inc, thumb1.inc
../user/rir8.h           shared RIR8 record pack/unpack helpers
include/lib.h        host shim for the TinyOS user API (desktop only)
docs/                csc.md, rvm.md, rcc.md, rir8.md (toolchain and format notes)
tests/               C programs and golden results
tools/               test.py, check_docs.py, check_target_build.py, check_tos.py
port/tinyos/         TinyOS integration notes and pinned configuration
```

### Build and test

On Windows or any host with Python 3 and a C compiler:

```
python tools/test.py
```

or with make:

```
make
make test
```

The C tests write extensionless images and let `rvm` detect them by the `RIR8` magic; no
`.rir`/`.bin` suffix is required or checked. Every golden case goes through `rvm` first, then is
assembled natively and its ELF/LZ4TOS envelope validated.

`tests/benchfib.c` / `tests/benchloop.c` are manual on-board speed benchmarks (uptime-based), not
part of the golden runner.

### Roadmap

1. `rcc`: RIR8 -> native ELF/LZ4TOS across RV32, Thumb-2 and Thumb-1; continuing work on calling
   conventions and peephole rules. `rvm` stays the differential-test oracle.

2. Optional XIP/paging if native code must exceed the task window.

### Who it is for

* Anyone adding a scripting layer to bring-up, calibration, production self-test or control loops,
  without a runtime payload;
* Anyone on a tight-SRAM MCU who needs memory use to be computable and reproducible;
* Anyone maintaining their own RTOS (SMP, PMP isolation, XIP, LZ4 executable envelopes) who wants
  the toolchain to live with the kernel;
* Anyone who needs one source in two runnable forms, where both forms have to hold up.

The whole thing is three programs: `csc + rvm + rcc`.