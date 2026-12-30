# RIR8：8 字节指令记录 · 8-byte instruction records

[中文](#中文) | [English](#english)

## 中文

状态：`main` 分支。`csc` 默认发出 8 字节记录，`rvm` 是只认 RIR8 的解释器，`rcc` 读同一批 RIR8 镜像
生成原生代码；没有编译期兼容开关。旧的 20 字节 RIR2 工具链保留在 `rir2` 分支。

```text
source.c --csc--> RIR8 image --rvm--> run
rvm image [args...]               # 直接执行：只打印程序输出
rvm -r reps image                 # 基准：打印 summary 行
python tools/test.py              # 49 个黄金用例，经 RIR8 + rvm/rcc
```

格式是这个项目里最有后果的决定，所以它单独占一页。三个需求相撞，撞出了 8 字节记录：

- **解码必须无分支**（在单片机上），所以常见情况是四个有符号 12 位字段，靠移位与符号扩展取出；
- **指令必须分页读入**，因此一条记录同时就是页缓存条目——需要自然、对齐友好的单位，而不是变长流；
- **镜像必须变小**，因为它从 flash 读，不占 RAM。

结果是镜像缩到 RIR2 的 37%–46%，而运行速度持平或略好——解码窗口缓存抵掉了 8 字节记录本会带来的
逐条解包成本。

### 已实现的路线图

1. **普通快布局 + 宽格式逃逸**：每条记录先试四个有符号 12 位字段
   （`w0 = op | a<<8 | b<<20`，`w1 = c | d<<12`）。操作码字节的 bit7 是宽逃逸标志，只在操作数超出
   普通范围时使用；`NATIVE/NATIVER/NATIVEC` 现留在普通布局（含其 `-1` 寄存器哨兵）。分支目标是相对
   下一条指令的 PC 相对偏移，范围 `[-2048, 2047]`（单个函数 `<= IR_MAX`），因此所有分支也走普通布局。
2. **只用 32 位解码**：普通记录用无分支移位/符号扩展；罕见宽格式（32 位立即数、16 位数组长度、
   `BOUNDS`）使用两字位提取（`rir8_get_bits`）而不是 64 位移位，因此 RV32 不必在解码器里引入
   long-long 辅助例程。
3. **解码 chunk 缓存 + 栈页缓存**：两个 128 指令的解码 `RIR` 槽（`2 x 129 x 20 B = 5,160 B`，每槽
   含一个 `R_REFILL` 哨兵）按需填充，其中一个在 BSS、另一个在 `main` 的 8 KiB 栈帧里；128 覆盖一个
   生成的函数，因此调用/返回扫掠复用 chunk，而不是每 32 条指令重解一次。打包的 8 字节页缓存板上为
   `2 x 128 x 8 B = 2 KiB`，也放在栈帧里；字符串池同样在栈帧里（C3 的 `main` 帧 6,800 B，仍在 8 KiB
   栈内），使 Thumb-1 镜像也保持 32 KiB 数据窗口。解码后的 `RIR` 记录保留五个
   32 位字段（20 B），因此操作数不需要每步符号扩展；初始 arena 副本在 `reps > 1` 时从镜像重读，
   而不常驻 RAM。`map_chunk()` 填满一个槽后在最后一条指令之后丢掉 refill 哨兵。热循环只保留 `ip`；
   `map_chunk()` 把每个 chunk 内分支目标的字节偏移预计算进分支字段，离开 chunk 的分支共用一条重建
   `pc` 的慢路径。解码期的融合通道还折叠常见序列（`JGE` + `ADD+INC+JMP` 循环尾、`INC+JMP`、
   `ADD+INC+JMP`、`ARG/CALL` 与小 `DEC`/`SUBI` 前缀并入 `CALL`、`ADD+RET`，以及 `JGE_I+RET`
   base case），同时保留原始记录，使指向内部指令的分支仍然可用。融合后的 `JGE` 循环尾保持比较寄存器
   原样，把 ADD/INC 操作数与目标偏移打包进其它记录字段，使热处理器无需额外读取尾部记录、解包也最少。
   同 chunk 返回把调用者 chunk 基址、字节偏移与目的寄存器打包进 `frame_ret`，恢复时无需除法；跨 chunk
   返回回退到 `retarget`。CALL/RET 不再每次调用维护 spill 指针；regs 与 spills 放在分离的帧子数组，
   因此 `CALL/RET` 用一次移位索引寄存器，`LOADL/STOREL` 用另一次移位索引 spill。C3 ELF 跨度为
   28,084 字节（取整为 **28 KiB** 任务窗口，M33 Thumb-2 为 30,004 B、Thumb-1 为 31,284 B，均在
   32 KiB 以内）；更早的 16 字节解码 `RIR` 构建是 28 KiB 窗口，20 字节字段的额外开销由把第二个解码
   窗口和字符串池移入栈帧抵消。
4. **32 字节对齐头**：头补到 32 字节，使 8 字节记录流与页读（`32 + base*8`）对 flash/DMA 都是
   8/32 字节对齐。
5. **紧凑函数表**：函数入口 PC 为 16 位（每函数 `2 B`，对 `nir` 做校验），镜像表与 rvm 的
   `func_pc[]` 各减半；`page_tag[]` 为 `int16_t`。
6. **放宽容量上限**：解释器现有 1024 个全局字、2048 字符串池字节、1024 arena 字节、512 个函数、
   32 个 spill slot、44 层调用帧（原为 512 / 1024 / 512 / 256 / 16 / 32）。`csc` 同步抬高共享的
   全局/字符串/arena 上限，并把板上 `VREG_MAX` 提到 96，使 30 个局部变量的函数仍能在 C3 上编译。
   65,536 条指令的程序上限不变：RIR8 以 u16 存函数入口 PC，何况代码本来就是分页读入的。
7. **`rcc` 支持 RIR8**：原生编译器现在读 32 字节 RIR8 头与 8 字节记录（`rir8_unpack`），把 PC 相对
   分支目标转成后端使用的绝对 PC，并读取紧凑 u16 函数表。其输入侧上限刻意大于 `rvm`（4096 B
   字符串、2048 B arena、1024 个函数、全局不设限、spill 帧动态分配；宿主 65,536 IR / 1 MiB text，
   板上 8,192 IR / 128 KiB text / 128 KiB 编译器窗口）。`tools/test.py` 把全部 49 个用例过一遍
   `rcc`，并再次校验原生 `.tos` 信封。
8. **命令行参数**：`rvm` 选项必须在镜像之前；镜像之后的所有参数属于 IR 程序（`argv[0]` 是镜像路径）。
   IR 程序既可用标准 `int main(int argc, char **argv)`（也接受 `char *argv[]`），也可用零参数 `main`
   配 `argc()` / `argv(i)`。`argv` 值是普通字符串值，因此 `strcmp`、`printf`、`strlen`、
   `strlcpy`/`strlcat`、`atoi` 以及 `open`/`isdir`/`run` 这类路径原生都能接受它们。`rvm` 按需把
   参数拷进 arena 尾部；`rcc` 在镜像使用 argv 原生时预留 320 字节 arena 尾部，并在三个后端
   （RV32、Thumb-2、Thumb-1）的启动代码里拷贝参数。`rvm` 与宿主/RV32 路径由 `tests/args.c` 与
   `tests/args2.c` 覆盖。

### 编码

头（32 字节，字段与 RIR2 相同，另加 4 字节对齐填充）：

| 偏移 | 字段 | 含义 |
|---:|---|---|
| 0 | magic | `"RIR8"` |
| 4 | nir | 指令记录总数 |
| 8 | gsize | 全局数据字数 |
| 12 | entry | 入口指令（main） |
| 16 | nfuncs | 函数表条目数 |
| 20 | strsize | 字符串池字节数 |
| 24 | dsize | 可变字符串 arena 字节数 |
| 28 | pad | 0 |

布局：32 字节头、`nir * 8` 条记录、`nfuncs * 2` 个小端 u16 入口 PC、`strsize` 字节字符串、
`dsize` 字节 arena。

宽格式（`bit7 = 1`）只存在于此：

| 操作码 | 布局 |
|---|---|
| `CONST` | `a`=32 位值（有符号），`d`=5 位目标 |
| `ADDI/SUBI/MULI` | `a`=5 位源，`b`=32 位立即数，`d`=5 位目标 |
| `JLT_I..JNE_I` | `a`=5 位源，`b`=32 位立即数，`c`=有符号 12 位相对目标 |
| `LOADA` | `a`=12 位偏移，`b`=5 位索引，`c`=16 位长度，`d`=5 位目标 |
| `STOREA` | `a`=12 位偏移，`b`=5 位索引，`c`=5 位值，`d`=16 位长度 |
| `STOREA_I` | `a`=12 位偏移，`b`=5 位索引，`c`=有符号 16 位立即数，`d`=16 位长度 |
| `BOUNDS` | `a`=5 位索引，`b`=16 位长度 |

任何操作码只要操作数都在有符号 12 位内就用普通布局，即使它有宽格式，因此常见小常量、循环自增量与
小数组都留在快路径上。`STOREA_I` 超出有符号 16 位的值由 `csc` 降级为 `CONST + STOREA`。

逃逸清单刻意很短。每多一个操作码走上快路径，解码器就少一个分支、镜像里就少一条宽记录；两字提取路径
只留给真正需要 32 位载荷的情况。

### 测量（宿主，`gcc -O2 -fwrapv`）

加上 32 字节头/u16 函数表之后的镜像尺寸：

| 用例 | RIR2（main） | RIR8 | 比例 |
|---|---:|---:|---:|
| `arith` | 532 | 218 | 41.0% |
| `fib24` | 396 | 148 | 37.4% |
| `bloop3` | 232 | 106 | 45.7% |
| `bigir` | 28,864 | 11,114 | 38.5% |
| `hugeir` | 59,112 | 23,182 | 39.2% |

运行速度在这些测试上达到或略好于 main 的 RIR2，因为解码 chunk 缓存去掉了逐条解包，而缺页读取的是
8 字节记录而不是 20 字节：

| 用例 | main RIR2 `rvm` | RIR8 `rvm` |
|---|---:|---:|
| `fib24` x50 | 120 ms | 110 ms |
| `bloop3` x20 | 155 ms | 145 ms |
| `hugeir` x5 | ~0 ms | ~0 ms |

纯 RIR8 `rvm` 的宿主目标尺寸（`gcc -O2 -fwrapv`）：`.text 10,256`、`.data 16`、`.bss 22,528`
（BSS 含 5,160 字节解码窗口与抬高后的全局/帧表；宿主页缓存在栈上）。

板上目标尺寸（`size` 作用于 TinyOS `build/user/rvm/rvm.o`，配置 `esp32c3-rir.conf`，经
`user/rvm/opt` 以 `-O2` 构建；RIR2 行来自更早的板上估算）：

| | main RIR2 `rvm` | RIR8 `rvm` |
|---|---:|---:|
| `.text` | — | 9,981 B |
| `.data` | — | 4 B |
| 板上 `.bss` | ~19.8 KB | **17,508 B（约 17.1 KiB）** |
| 栈 | 8 KiB | 8 KiB |
| 每实例 BSS + 栈 | ~28 KB | **约 25.1 KiB** |
| 任务数据窗口 | ~28 KiB | **28 KiB** |

C3 ELF 镜像跨度 28,084 字节，按 4 KiB 粒度取整为 **28 KiB** 任务窗口；栈是独立的 8 KiB 区域。
`rvm.su` 显示 `main` 帧为 6,800 字节（页缓存、字符串池和一个解码窗口在栈上），仍在声明的 8 KiB 栈之内。

`python tools/test.py` 通过全部 49 个确定性用例且输出一致（包括 600 个全局的 `bigarray`、
30 个局部变量的 `spillover`、41 层调用帧的 `deep40`），并把同样用例过 `rcc` 生成为原生 ELF/LZ4TOS
并做 `check_tos` 校验。在 C3 上，板侧 `csc -> rcc` 原生往返已验证 `/tests/cover.c`、`bigarray`、
`spillover`、`deep40`，以及宿主机构建的 2886-IR `hugeir` 镜像（15,656 B 原生 text、2979 个标签、
输出 `1536`）。命令行用例 `args`/`args2` 经 RV32 QEMU 端到端跑过（`csc -> rvm` 与
`csc -> rcc -> native` 带 `-l foo`），`argc=3`、各参数与 `-l` 结果全部匹配；两种 argv 形式的
Thumb-1 与 Thumb-2 原生输出都对同一参数向量与 `rvm` 做了比对。

### 板上测量（RP2350，150 MHz）

当前 `main` 由 `bench/bench.c` 得到的校准均值（7 次运行，四个校验和全部核对；设备时基相对宿主墙钟
校准至 0.06% 以内）：

| 内核 | M33 `rvm` | M33 Thumb-2 `rcc` | Hazard3 `rvm` | Hazard3 RV32 `rcc` |
|---|---:|---:|---:|---:|
| `fib(24)` | 167.3 | 15.0 | 166.9 | 14.6 |
| `loop`（300,000） | 187.6 | 13.0 | 188.3 | 10.7 |
| `array`（256x1000x2） | 378.7 | 16.6 | 387.0 | 16.1 |
| `div`（200,000 次 `% 7`） | 133.3 | 10.0 | 151.0 | 9.9 |

把两列读成乘积关系，而不是将就：解释器那一列是完全不编译就得到的结果，原生那一列是同一份镜像过一条
命令之后的样子。它们之间 11×/14×/23×/13× 的差距就是 `rcc` 这一遍的价值，而两列都来自同一批 8 字节
记录，这正是只需要维护一种格式的原因。

同板对照：`clang -O2` 在 M33 上测得 13.0 / 9.0 / 9.7 / 33.0 ms，RV32 上 14.6 / 15.3 / 15.3 /
20.3 ms；TinyGo 0.42 默认 `-opt=z` 在 M33 上 12.0 / 14.0 / 24.0 / 18.0 ms（`-opt=2`：
11.0 / 8.0 / 7.0 / 26.0 ms）；MicroPython 1.29.0 在 M33 上 1096.9 / 1219.9 / 2014.7 / 695.0 ms
（字节码）与 634.8 / 530.1 / 1148.5 / 367.3 ms（`@micropython.native`）。完整双语对比与校准说明
在仓库 README。

### 历史 ESP32-C3 测量（`esp32c3-rir.conf`）

这些较早的 C3 数据作为历史背景保留，本轮 RP2350 对比没有重测。它们是在板上、用 `tosput` 送宿主机构建
的镜像测得的；`rvm` 经 `user/rvm/opt` 以 `-O2` 构建。每行使用 `rvm -r <reps> <image>`（160 MHz，
`uptime()` 分辨率 1 ms）；时间是板上的 `exec_ms`，括号内为每轮值。

| 用例 | `335cb8e` 分派清理 | 较晚的 C3 构建 |
|---|---:|---:|
| 递归 `fib(24)` | 306 ms | 205 ms（快约 33%） |
| 10,000,000 次 `benchloop` | 9529 ms | 4256 ms（快约 55%） |

较晚构建的 `fib(24)` 与 `benchloop` 都报告 `page_miss=1 chunk_miss=1`。对 `335cb8e` 的同板重测得
311 ms 与 9690 ms／轮；该构建去掉了逐条指令的 `pc++` 与操作码范围分支、预计算 chunk 内分支偏移、把
热点 loop/call/return 序列折叠成单条解码记录、并从打包的 chunk 偏移返回地址恢复同 chunk 返回。递归
base case 的 `JGE_I+RET` 对也被融合，热的 `JGE + ADD+INC+JMP` 循环尾作为一条解码指令运行（操作数字段
打包、比较寄存器保持原样），CALL/RET 只有在 `LOADL/STOREL` 真正出现时才维护 spill 指针，帧数组拆成
regs/spills 使帧索引只需一次移位。板上的 `fib24`（205 ms）、`bloop3`（427 ms）、`bigir`
（9 ms，`page_miss=12 chunk_miss=27`）与 `hugeir`（14 ms，`page_miss=17 chunk_miss=35`）也与宿主
输出一致，覆盖了跨 chunk 分支、调用与 refill。解码 chunk 缓存让大型多页用例仍比主线 RIR2 快约 4 倍；
20 字节解码 `RIR` 布局的额外窗口开销后来由把第二个解码窗口和字符串池移入栈帧抵消，当前 C3 ELF 跨度为
28,084 字节（28 KiB 窗口）。板上构建还抓到一个只在目标上出现的问题：编码器的宽判定用了 64 位移位，在 RV32 上
拉进 `__ashldi3`/`__lshrdi3`；`rir8_fits` 现在是纯 32 位算术，TinyOS 链接它不需要任何 libgcc 辅助。

### 上限

| 资源 | 旧 | 当前 |
|---|---:|---:|
| 指令（整个程序） | 65,536 | 65,536（分页） |
| 全局字 | 512 | **1024** |
| 字符串池 | 1024 B | **2048 B** |
| 可变 arena | 512 B | **1024 B** |
| 函数 | 256 | **512** |
| 每帧 spill slot | 16 | **32** |
| 调用帧（main + 嵌套） | 32 | **44** |

解码/融合分派清理并完成窗口修复之后，板上 C3 `rvm.o` 的 `.bss` 为 `17,508` 字节、ELF 跨度
28,084 字节（取整到 28 KiB 窗口）；M33 Thumb-2 为 30,004 字节（32 KiB 窗口），Thumb-1 为
31,284 字节（32 KiB 窗口）。`deep40` 仍以 41 层嵌套调用帧通过，板上 `csc` 也编译并由 `rvm` 运行了新的
`bigarray`/`spillover` 用例。超限仍报告具名上限
（`rvm: global words 1100 exceeds rvm limit 1024`），而不是截断。

### 命令行与直接执行

```text
rvm image [args...]       # 直接运行：只打印程序输出，参数进 argv[]
rvm -s image [args...]    # 程序输出 + summary 行
rvm -r reps image [args...] # 重复：打印 summary，reps > 1 时静默程序输出
rvm -q image [args...]    # 静默程序输出
rvm -- image [args...]    # `--` 结束选项解析
```

只有镜像路径之后（以及任何 `--` 之后）的参数交给 IR 程序；文件名后缀仍然从不检查。例如
`rvm ls.r8 -l` 以 `argc == 2`、`argv[0] == "ls.r8"`、`argv[1] == "-l"` 运行该 IR 程序。内核/exec
处理器可以把 RIR8 镜像重定向到 `/bin/rvm <image> <original args...>`，而不改变用户的 argv。
`tools/test.py` 会检查直接运行不含 summary 标记，且 `-s` 在相同输出之后追加 summary。

IR 源码里两种签名都可以：

```c
int main(int argc, char **argv) {
    if (argc > 1 && strcmp(argv[1], "-l") == 0) {
        /* long listing */
    }
}
```

或在零参数 `main` 里使用 `argc()` 与 `argv(i)`。`char *argv[]` 可作为 `char **argv` 的别名。

### summary 行上的诊断

在 `-s`/基准模式下，`rvm` 把打包页与解码 chunk 的缺失计数追加到 summary：

```text
result=66 ir=2886 reps=1 exec_ms=0 page_miss=13 chunk_miss=34
```

- `page_miss` 统计打包 8 字节页加载进栈页缓存的次数；
- `chunk_miss` 统计 128 指令解码窗口的填充次数。

小的单 chunk 程序显示 `page_miss=1 chunk_miss=1`（`bloop3` 9 条 IR，`fib24` 14 条 IR）；`bigir`
（1378 条 IR，6 页）报告 `page_miss=6 chunk_miss=20`，`hugeir`（2886 条 IR，12 页，另有调用/返回
流量）在宿主 8 槽页缓存上报告 `page_miss=13 chunk_miss=34`。这些计数是板上判断"CPU 密集时间是被页
加载主导还是被 chunk 重解主导"的诊断依据（也用于决定 `DCHUNK`/槽数是否需要调整）。

## English

Status: `main` branch. `csc` emits 8-byte records by default, `rvm` is an RIR8-only interpreter, and
`rcc` reads the same RIR8 images for native code; there is no compile-time compatibility switch. The
previous 20-byte RIR2 toolchain is preserved on branch `rir2`.

```text
source.c --csc--> RIR8 image --rvm--> run
rvm image [args...]               # direct execution: program output only
rvm -r reps image                 # benchmark: summary line
python tools/test.py              # 49 golden cases through RIR8 + rvm/rcc
```

The format is the most consequential decision in the project, so it gets its own page. Three
requirements collided and produced the 8-byte record:

- **decode must be branch-free** on a microcontroller, so the common case is four signed 12-bit
  fields reachable with shifts and sign extension;
- **instructions must page in**, so a record has to be a page-cache entry — hence a natural,
  alignment-friendly unit rather than a variable-length stream;
- **the image must shrink**, because it is read from flash, not RAM.

The result is an image at 37%–46% of the RIR2 size, with runtime that stayed at parity or slightly
better — the decoded-window cache removes the per-instruction unpacking that 8-byte records would
otherwise cost.

### Roadmap implemented

1. **Normal fast layout + wide escape**: every record first tries four signed 12-bit fields
   (`w0 = op | a<<8 | b<<20`, `w1 = c | d<<12`). Bit 7 of the opcode byte is a wide-escape flag used
   only when an operand overflows the normal range; `NATIVE/NATIVER/NATIVEC` now stay in the normal
   layout (including their `-1` register sentinel). Branch targets are PC-relative to the next
   instruction in `[-2048, 2047]` (one function is `<= IR_MAX`), so all branches also take the normal
   layout.
2. **32-bit decode only**: normal records use branch-free shift/sign-extension; the rare wide forms
   (32-bit immediates, 16-bit array lengths, `BOUNDS`) use two-word bit extraction (`rir8_get_bits`)
   rather than 64-bit shifts, so RV32 does not pay long-long helpers in the decoder.
3. **Decoded chunk cache + stack page cache**: two 128-instruction decoded `RIR` slots
   (`2 x 129 x 20 B = 5,160 B`, including one `R_REFILL` sentinel per slot) are filled on demand; one
   lives in BSS and the other in `main`'s existing 8 KiB stack frame. 128 covers a whole generated
   function, so call/return sweeps reuse chunks instead of re-decoding every
   32 instructions. The packed 8-byte page cache is `2 x 128 x 8 B = 2 KiB` on the board and also
   lives in that stack frame; the string pool does too (C3's `main` frame is 6,800 B, still inside
   the 8 KiB stack), keeping even the Thumb-1 image within its 32 KiB data window. Decoded `RIR` records keep five 32-bit fields (20 B) so operands need no per-step sign
   extension, and the initial arena copy is re-read from the image on `reps > 1` instead of kept in
   RAM. `map_chunk()` fills a slot and drops the refill sentinel after the last instruction. The hot
   loop keeps only `ip`; `map_chunk()` precomputes each in-chunk branch target's byte offset in a
   branch field, and branches that leave the chunk share a slow path that reconstructs `pc`. A
   decode-time fusion pass also folds common sequences (`JGE` + `ADD+INC+JMP` loop tail, `INC+JMP`,
   `ADD+INC+JMP`, `ARG/CALL` and small `DEC`/`SUBI` prefixes into `CALL`, `ADD+RET`, and `JGE_I+RET`
   base cases) while leaving the original records in place so branches targeting an interior
   instruction still work. The fused `JGE` loop tail keeps the compare registers raw and packs the
   ADD/INC operands and target offset into the other record fields so the hot handler needs no extra
   tail-record loads and minimal unpacking. Same-chunk returns pack the caller chunk base, byte offset
   and destination register into `frame_ret` and resume without a division; cross-chunk returns fall
   back to `retarget`. CALL/RET no longer maintain a spill pointer per call; regs and spills live in
   separate frame subarrays so `CALL/RET` index registers with one shift and `LOADL/STOREL` index
   spills with another. The C3 ELF span is 28,084 bytes (a **28 KiB** task window after the 4 KiB
   grain; M33 Thumb-2 is 30,004 B and Thumb-1 31,284 B, both inside 32 KiB). The earlier 16-byte
   decoded `RIR` build also fit in 28 KiB; the 20-byte fields' extra cost is offset by moving the
   second decoded window and the string pool into the stack frame.
4. **32-byte aligned header**: header is padded to 32 bytes so the 8-byte record stream and page reads
   (`32 + base*8`) are 8/32-byte aligned for flash/DMA-friendly I/O.
5. **Compact function table**: function entry PCs are 16-bit (`2 B`/function, validated against
   `nir`), halving the image table and rvm's `func_pc[]`; `page_tag[]` is `int16_t`.
6. **Relaxed capacity limits**: the interpreter now keeps 1024 global words, 2048 string-pool bytes,
   1024 arena bytes, 512 functions, 32 spill slots and 44 call frames (up from 512 / 1024 / 512 / 256
   / 16 / 32). `csc` raises its shared global/string/arena ceilings to match and its board `VREG_MAX`
   to 96 so a 30-local function can still be compiled on the C3. The 65,536-instruction program cap is
   unchanged: RIR8 stores function entry PCs as u16, and code is paged from the image anyway.
7. **`rcc` on RIR8**: the native compiler now reads the 32-byte RIR8 header and 8-byte records
   (`rir8_unpack`), converts PC-relative branch targets to the absolute PCs the backends use, and
   reads the compact u16 function table. Its input-side ceilings are intentionally larger than
   `rvm`'s (4096 B strings, 2048 B arena, 1024 functions, uncapped globals and dynamically sized
   spill frames; host 65,536 IR / 1 MiB text, board 8,192 IR / 128 KiB text / 128 KiB compiler
   window). `tools/test.py` runs all 49 cases through `rcc` and validates the native `.tos` envelopes
   again.
8. **Command-line arguments**: `rvm` options must precede the image; all arguments after the image
   belong to the IR program (`argv[0]` is the image path). IR programs can use either standard
   `int main(int argc, char **argv)` (`char *argv[]` also accepted) or the `argc()` / `argv(i)`
   natives from a zero-argument `main`. `argv` values are ordinary string values, so `strcmp`,
   `printf`, `strlen`, `strlcpy`/`strlcat`, `atoi` and path natives such as `open`/`isdir`/`run`
   accept them. `rvm` copies an argument into the arena tail on demand; `rcc` reserves a 320-byte
   arena tail when the image uses the argv natives and copies arguments at startup on all three
   backends (RV32, Thumb-2 and Thumb-1). `rvm` and the host/RV32 paths are covered by `tests/args.c`
   and `tests/args2.c`.

### Encoding

Header (32 bytes, same fields as RIR2 plus 4-byte alignment padding):

| offset | field | meaning |
|---:|---|---|
| 0 | magic | `"RIR8"` |
| 4 | nir | total instruction records |
| 8 | gsize | global data words |
| 12 | entry | entry instruction (main) |
| 16 | nfuncs | function table entries |
| 20 | strsize | string pool bytes |
| 24 | dsize | mutable string-arena bytes |
| 28 | pad | zero |

Layout: 32-byte header, `nir * 8` records, `nfuncs * 2` little-endian u16 entry PCs, `strsize`
string bytes, `dsize` arena bytes.

Wide forms (`bit7 = 1`) exist only for:

| op | layout |
|---|---|
| `CONST` | `a`=32-bit value (signed), `d`=5-bit dst |
| `ADDI/SUBI/MULI` | `a`=5-bit src, `b`=32-bit imm, `d`=5-bit dst |
| `JLT_I..JNE_I` | `a`=5-bit src, `b`=32-bit imm, `c`=signed 12-bit rel target |
| `LOADA` | `a`=12-bit offset, `b`=5-bit index, `c`=16-bit len, `d`=5-bit dst |
| `STOREA` | `a`=12-bit offset, `b`=5-bit index, `c`=5-bit value, `d`=16-bit len |
| `STOREA_I` | `a`=12-bit offset, `b`=5-bit index, `c`=signed 16-bit imm, `d`=16-bit len |
| `BOUNDS` | `a`=5-bit index, `b`=16-bit len |

Any opcode whose operands all fit signed 12 bits uses the normal layout even if it has a wide form,
so common small constants, loop increments and small arrays stay on the fast path. `STOREA_I` values
outside signed 16 bits are lowered by `csc` to `CONST + STOREA`.

The escape list is short on purpose. Every opcode moved onto the fast path is one fewer branch in the
decoder and one fewer wide record in the image; the two-word extraction path is reserved for the
cases that genuinely need 32-bit payloads.

### Measurements (host, `gcc -O2 -fwrapv`)

Image sizes after the 32-byte header/u16 function table:

| case | RIR2 (main) | RIR8 | ratio |
|---|---:|---:|---:|
| `arith` | 532 | 218 | 41.0% |
| `fib24` | 396 | 148 | 37.4% |
| `bloop3` | 232 | 106 | 45.7% |
| `bigir` | 28,864 | 11,114 | 38.5% |
| `hugeir` | 59,112 | 23,182 | 39.2% |

Runtime speed is now at or slightly better than main RIR2 on these tests because the decoded chunk
cache removes per-instruction unpacking, while page faults read 8B records instead of 20B:

| case | main RIR2 `rvm` | RIR8 `rvm` |
|---|---:|---:|
| `fib24` x50 | 120 ms | 110 ms |
| `bloop3` x20 | 155 ms | 145 ms |
| `hugeir` x5 | ~0 ms | ~0 ms |

Host object size of the pure RIR8 `rvm` (`gcc -O2 -fwrapv`): `.text 10,256`, `.data 16`,
`.bss 22,528` (the BSS includes the 5,160-byte decoded windows and the raised global/frame tables; the
host page cache is on the stack).

Board target size (`size` on TinyOS `build/user/rvm/rvm.o` for `esp32c3-rir.conf`, `-O2` via
`user/rvm/opt`; RIR2 row from the earlier board estimate):

| | main RIR2 `rvm` | RIR8 `rvm` |
|---|---:|---:|
| `.text` | — | 9,981 B |
| `.data` | — | 4 B |
| board `.bss` | ~19.8 KB | **17,508 B (~17.1 KiB)** |
| stack | 8 KiB | 8 KiB |
| BSS + stack / instance | ~28 KB | **~25.1 KiB** |
| task data window | ~28 KiB | **28 KiB** |

The C3 ELF image span is 28,084 bytes, rounded by the 4 KiB grain to a **28 KiB** task window; the
stack is a separate 8 KiB region. `rvm.su` puts the `main` frame at 6,800 bytes (page cache, string
pool and one decoded window live on the stack), still inside the declared 8 KiB stack.

`python tools/test.py` passes all 49 deterministic cases with matching output (including `bigarray`
with 600 globals, `spillover` with 30 locals, and `deep40` with 41 call frames), and runs the same
cases through `rcc` to native ELF/LZ4TOS with `check_tos` validation. On the C3, board
`csc -> rcc` native round-trips were verified for `/tests/cover.c`, `bigarray`, `spillover` and
`deep40`, plus the host-built 2886-IR `hugeir` image (15,656 B native text, 2979 labels, output
`1536`). The command-line tests `args`/`args2` were run end-to-end through RV32 QEMU (`csc -> rvm`
and `csc -> rcc -> native` with `-l foo`), matching `argc=3`, each argument and the `-l` result; the
Thumb-1 and Thumb-2 native outputs for both argv forms were checked against `rvm` for the same
argument vector.

### Board measurements (RP2350, 150 MHz)

Current `main` calibrated means from `bench/bench.c` (7 runs, all four checksums verified; device
timebases calibrated against the host wall clock to within 0.06%):

| kernel | M33 `rvm` | M33 Thumb-2 `rcc` | Hazard3 `rvm` | Hazard3 RV32 `rcc` |
|---|---:|---:|---:|---:|
| `fib(24)` | 167.3 | 15.0 | 166.9 | 14.6 |
| `loop` (300,000) | 187.6 | 13.0 | 188.3 | 10.7 |
| `array` (256x1000x2) | 378.7 | 16.6 | 387.0 | 16.1 |
| `div` (200,000 `% 7`) | 133.3 | 10.0 | 151.0 | 9.9 |

Read the two columns as the product, not as a workaround: the interpreter column is what you get with
no compile step at all, the native column is what the same image becomes one command later. The
11×/14×/23×/13× gap between them is the value of the `rcc` pass, and the fact that both columns come
from the same 8-byte records is why there is only one format to maintain.

For context on the same board, `clang -O2` measured 13.0 / 9.0 / 9.7 / 33.0 ms on M33 and
14.6 / 15.3 / 15.3 / 20.3 ms on RV32; TinyGo 0.42 default `-opt=z` measured 12.0 / 14.0 / 24.0 /
18.0 ms on M33 (`-opt=2`: 11.0 / 8.0 / 7.0 / 26.0 ms); MicroPython 1.29.0 measured 1096.9 / 1219.9 /
2014.7 / 695.0 ms bytecode and 634.8 / 530.1 / 1148.5 / 367.3 ms with `@micropython.native` on M33.
The full bilingual comparison and calibration notes are in the repository README.

### Historical ESP32-C3 measurements (`esp32c3-rir.conf`)

These earlier C3 measurements are retained as historical context; they were not re-run for the
current RP2350 comparison. They were taken on the board with host-compiled images sent by `tosput`;
`rvm` is built at `-O2` (`user/rvm/opt`). Each row uses `rvm -r <reps> <image>` (160 MHz, 1 ms
`uptime()` resolution); times are the board's `exec_ms`, with per-rep in parentheses.

| case | `335cb8e` dispatch cleanup | later C3 build |
|---|---:|---:|
| recursive `fib(24)` | 306 ms | 205 ms (~33% faster) |
| 10,000,000-iteration `benchloop` | 9529 ms | 4256 ms (~55% faster) |

The later build's `fib(24)` and `benchloop` runs both report `page_miss=1 chunk_miss=1`. A same-board
re-measure of `335cb8e` gave 311 ms and 9690 ms per rep; that build removes the per-instruction
`pc++` and opcode-range branch, precomputes in-chunk branch offsets, folds hot loop/call/return
sequences into single decoded records, and resumes same-chunk returns from packed chunk-offset return
addresses. The recursive base-case `JGE_I+RET` pair is also fused, the hot `JGE + ADD+INC+JMP` loop
tail runs as one decoded instruction with field-packed operands and raw compare registers, CALL/RET no
longer maintain a spill pointer unless `LOADL/STOREL` actually appears, and the frame arrays split
regs/spills so frame indexing is a single shift. The board also matched host output on `fib24`
(205 ms), `bloop3` (427 ms), `bigir` (9 ms, `page_miss=12 chunk_miss=27`) and `hugeir` (14 ms,
`page_miss=17 chunk_miss=35`), covering cross-chunk branches, calls and refills. The decoded-chunk
cache still kept large multi-page cases about 4x faster than mainline RIR2; the 20-byte decoded
`RIR` layout's extra window cost was later offset by moving the second decoded window and the
string pool onto the stack, leaving the current C3 ELF span at 28,084 bytes (28 KiB window). A board build also caught a target-only issue: the
encoder's wide width check used 64-bit shifts, which pulled in `__ashldi3`/`__lshrdi3` on RV32;
`rir8_fits` is now pure 32-bit arithmetic so TinyOS links it with no libgcc helpers.

### Limits

| Resource | Old | Current |
|---|---:|---:|
| Instructions (whole program) | 65,536 | 65,536 (paged) |
| Global words | 512 | **1024** |
| String pool | 1024 B | **2048 B** |
| Mutable arena | 512 B | **1024 B** |
| Functions | 256 | **512** |
| Spill slots per frame | 16 | **32** |
| Call frames (main + nested calls) | 32 | **44** |

After the decode/fusion dispatch cleanup and window fix the board C3 `rvm.o` has `17,508` bytes of
`.bss` and a 28,084-byte ELF span (rounding to the 28 KiB window); M33 Thumb-2 is 30,004 bytes
(32 KiB window) and Thumb-1 is 31,284 bytes (32 KiB window). `deep40` still passes
with 41 nested call frames, and on-board `csc` compiled and `rvm` ran the new `bigarray`/`spillover`
cases. Exceeding a ceiling still reports the named limit
(`rvm: global words 1100 exceeds rvm limit 1024`) instead of truncating.

### CLI and direct execution

```text
rvm image [args...]       # direct run: program output only, args go to argv[]
rvm -s image [args...]    # program output + summary line
rvm -r reps image [args...] # repetitions: summary line, output quiet for reps > 1
rvm -q image [args...]    # quiet program output
rvm -- image [args...]    # `--` ends option parsing
```

Only arguments after the image path (and after any `--`) are handed to the IR program; filename
suffixes are still never checked. For example `rvm ls.r8 -l` runs the IR program with `argc == 2`,
`argv[0] == "ls.r8"` and `argv[1] == "-l"`. A kernel/exec handler can redirect RIR8 images to
`/bin/rvm <image> <original args...>` without changing the user's argv. `tools/test.py` checks that
direct runs contain no summary markers and that `-s` appends the summary after identical output.

In IR source, either standard signature works:

```c
int main(int argc, char **argv) {
    if (argc > 1 && strcmp(argv[1], "-l") == 0) {
        /* long listing */
    }
}
```

or from a zero-argument `main`: `argc()` and `argv(i)`. `char *argv[]` is accepted as an alias for
`char **argv`.

### Diagnostics on the summary line

In `-s`/benchmark mode, `rvm` appends packed-page and decoded-chunk miss counters to its summary:

```text
result=66 ir=2886 reps=1 exec_ms=0 page_miss=13 chunk_miss=34
```

- `page_miss` counts packed 8-byte page loads into the stack page cache;
- `chunk_miss` counts 128-instruction decoded-window fills.

Small single-chunk programs show `page_miss=1 chunk_miss=1` (`bloop3` 9 IR, `fib24` 14 IR); `bigir`
(1378 IR, 6 pages) reports `page_miss=6 chunk_miss=20`, and `hugeir` (2886 IR, 12 pages, plus
call/return traffic) reports `page_miss=13 chunk_miss=34` on the host 8-slot page cache. These
counters are the board-side diagnostic for deciding whether CPU-bound time is dominated by page loads
or chunk re-decodes (and whether `DCHUNK`/slot count needs tuning).