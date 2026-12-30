# rvm — RIR8 解释器 · the RIR8 interpreter

[中文](#中文) | [English](#english)

## 中文

`rvm` 执行 `csc` 产出的 RIR8 镜像：

```text
rvm [options] image [args...]
```

它刻意是工具链里"无聊"的那一半，而这正是重点：一个体积小、开销固定的解释器，指令数组不驻留 RAM，
没有运行时库，没有隐藏分配。你可以把它装进每一个镜像，并在它运行之前就知道代价。它同时是
**黄金模型**——每个原生后端都被要求逐行复现它的输出。

直接执行（`rvm image [args...]`）只打印程序自己的输出。镜像之前的选项：

```text
-s                    在程序输出之后追加 summary 行
-r reps               重复 reps 次并打印 summary
-q                    静默程序输出
--                    结束选项解析
```

镜像路径之后的一切都属于 IR 程序（`argv[0]` 是镜像路径；`rvm -- image -x` 会把 `-x` 透传下去）。
正是这个切分让内核可以把 RIR8 文件直接交给 `/bin/rvm`，而不必改写调用者的参数向量。

### summary 行

使用 `-s` 或 `-r` 时，解释器追加：

```text
result=17 ir=10 reps=1 exec_ms=0
```

- `result` —— `main` 的返回值；
- `ir` —— 镜像中的指令数；
- `reps` —— 请求的重复次数；
- `exec_ms` —— 本次运行的宿主毫秒数；
- summary 模式下，非零时会跟上 `page_miss` / `chunk_miss` 计数。

`rcc` 产出的原生镜像只打印程序自己的输出。

### 上限

| 资源 | 上限 |
|---|---:|
| 指令（整个程序） | 从镜像分页读入；header 上限 65,536 |
| 全局字 | 1024 |
| 字符串池 | 2048 B |
| 可变 arena | 1024 B |
| 函数 | 512 |
| 每帧 spill slot | 32 |
| 调用帧 | 44 |

指令数组**不驻留 RAM**：解释器保留两个 128 指令的解码窗口（一个在 BSS，另一个在已有的 8 KiB 栈帧
里）和一个紧凑页缓存，页缓存也在栈帧里（板上 `2 x 128 x 8 B`，宿主 8 个槽）。字符串池同样放在栈帧
里，使 Thumb-1 镜像也留在 32 KiB 数据窗口内；C3 的 `main` 帧为 6,800 B，离 8 KiB 上限还有余量。每个
解码窗口多带一个 refill 哨兵槽，因此
顺序执行时不必逐条做边界检查；相对分支在目标仍处于窗口内时直接推进指令指针。热循环只保留 `ip`；
`map_chunk()` 预计算 chunk 内分支目标的字节偏移、把热点序列融合成单条解码记录，同 chunk 返回用打包的
chunk 偏移返回地址直接恢复。只有跨 chunk 分支/返回或 refill 哨兵时才重建 `pc`。RIR 字段是 32 位，
因此分派器不必每步对 16 位操作数做符号扩展。TinyOS 通过 `user/rvm/opt` 以 `-O2` 构建 `rvm`。
超出上限的镜像会带着具名诊断停止，并指向 `csc -> rcc` 原生路径。

### 执行模型

- 支持 `main(int argc, char **argv)`，也支持零参数 `main` 配合 `argc()` / `argv(i)`；参数字符串按需
  复制到 arena 尾部。
- `print`/`printf` 写 stdout；`puts` 追加换行。
- 字符串是 arena 偏移；越界会打印 `bounds` 并以 1 退出。
- 原生 id（GPIO/ADC/PWM/sleep/uptime）在宿主返回 0；它们的存在是为了让同一份镜像能链接并运行，
  真实的peripheral 行为在 `rcc` / TinyOS 里。
- `/` 与 `%` 的除零结果为 0；除法遵循 C 截断。`INT_MIN / -1` 得 `INT_MIN`，`INT_MIN % -1` 得 0，
  与 RV32/Thumb-2 除法指令一致。`csc` 折叠常量时使用同样的规则。
- 退出码：成功 0，加载错误或越界 1，用法错误 2。

除零规则值得单独一句：解释器、常量折叠器和硬件三方必须一致，否则同一个程序解释执行与原生执行会给出
不同答案。当硬件是那个"例外"时，以硬件为准。

### 在测试中的角色

`rvm` 是 `csc` 与原生后端的黄金模型：对每个解释器兼容的程序，RV32/Thumb 镜像必须打印相同的行
（去掉 summary）。`tools/test.py` 先检查 `rvm`，然后构建并校验原生镜像。

这是工具链里最便宜的保险。给 `rcc` 加一条窥孔不可能悄悄改变程序语义，因为 49 个用例会与一个和后端
不共享任何代码的实现分叉。

## English

`rvm` executes a RIR8 image produced by `csc`:

```text
rvm [options] image [args...]
```

It is deliberately the boring half of the toolchain, and that is the point: a small, fixed-cost
interpreter with no RAM-resident instruction array, no runtime library and no hidden allocation.
You can ship it in every image and know exactly what it costs before it ever runs. It is also the
**golden model** — every native backend is required to reproduce its output line for line.

Direct execution (`rvm image [args...]`) prints only the program's own output. Options before the
image are:

```text
-s                    append the summary line after program output
-r reps               run reps times, print the summary
-q                    quiet program output
--                    end option parsing
```

Everything after the image path belongs to the IR program (`argv[0]` is the image path;
`rvm -- image -x` passes `-x` through). That split is what lets the kernel hand a RIR8 file straight
to `/bin/rvm` without rewriting the caller's argument vector.

### Summary line

With `-s` or `-r` the interpreter appends:

```text
result=17 ir=10 reps=1 exec_ms=0
```

- `result` — `main`'s return value;
- `ir` — instructions in the image;
- `reps` — repetitions requested;
- `exec_ms` — host milliseconds for the run;
- in summary mode, `page_miss` / `chunk_miss` counters follow when nonzero.

Native images from `rcc` print only the program's own output.

### Limits

| Resource | Limit |
|---|---:|
| Instructions (whole program) | paged from the image; header cap 65,536 |
| Global words | 1024 |
| String pool | 2048 B |
| Mutable arena | 1024 B |
| Functions | 512 |
| Spill slots per frame | 32 |
| Call frames | 44 |

The instruction array is **not** held in RAM: the interpreter keeps two 128-instruction decoded
windows (one in BSS, one in the existing 8 KiB stack frame) and a packed page cache in that stack
frame (2 x 128 x 8 B on the board, 8 slots on the host). The string pool also lives in the stack
frame so even the Thumb-1 image stays inside its 32 KiB data window; C3's `main` frame is 6,800 B,
leaving headroom under 8 KiB. Each decoded window carries one extra slot with a refill
sentinel, so sequential execution does not test a bounds check on every instruction; relative
branches advance the instruction pointer directly when the target stays in the window. The hot loop
keeps only `ip`; `map_chunk()` precomputes in-chunk branch target byte offsets, fuses hot sequences
into single decoded records, and same-chunk returns resume from packed chunk-offset return
addresses. `pc` is reconstructed only for cross-chunk branches/returns or refill sentinels. RIR
fields are 32-bit so the dispatcher does not sign-extend 16-bit operands per step. TinyOS builds
`rvm` at `-O2` (`user/rvm/opt`) for on-board speed. An image that exceeds a limit stops with the
named diagnostic and points at the native `csc -> rcc` path.

### Execution model

- `main(int argc, char **argv)` and zero-argument `main` with `argc()` / `argv(i)` are supported;
  argument strings are copied into the arena tail on demand.
- `print`/`printf` write to stdout; `puts` adds a newline.
- Strings are arena offsets; a bounds violation prints `bounds` and exits 1.
- Native ids (GPIO/ADC/PWM/sleep/uptime) return 0 on the host; they exist so the same image links
  and runs — real peripheral behaviour is in `rcc` / TinyOS.
- Divide by zero in `/` and `%` yields 0; division follows C truncation. `INT_MIN / -1` yields
  `INT_MIN` and `INT_MIN % -1` yields 0, matching the RV32/Thumb-2 divide instructions. `csc`
  applies the same rules when folding constants.
- Exit status is 0 on success, 1 for a load error or bounds failure, 2 for a usage error.

The division rules are worth a sentence of justification: the interpreter, the constant folder and
the hardware all have to agree, or a program would print one answer interpreted and another natively.
Where hardware is the odd one out, the model follows the hardware.

### Role in testing

`rvm` is the golden model for `csc` and the native backends: for every interpreter-compatible
program the RV32/Thumb image must print the same lines (minus the summary). `tools/test.py` checks
`rvm` first and then builds and validates the native images.

This is the toolchain's cheapest insurance policy. Adding a peephole to `rcc` cannot silently change
program semantics, because 49 cases would diverge against an implementation that shares no code with
the backend.