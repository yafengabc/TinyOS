# Toolchain notes · 工具链说明

[中文](#中文) | [English](#english)

## 中文

三个程序，一条流水线：

```text
source.c --csc--> RIR8 image --rvm--> run
                              \--rcc--> native ELF/LZ4TOS
```

每个箭头都是一个能直接对着文件运行的独立二进制：`csc` 是前端，从不接触机器码；`rvm` 是小解释器，
直接读镜像执行；`rcc` 是真正的代码生成器，把同一份镜像变成 RV32 或 Thumb-2 机器码。

中间那份镜像是契约：一种与目标无关的 8 字节记录格式，三个消费者，没有编译期兼容开关。这个切分
就是整套设计论点——因为 IR 本身就是接口，解释执行与原生编译是**结构上**保持一致，而不是靠纪律维持；
`rvm` 也因此可以充当每个原生后端的对照实现（oracle）。

这三个二进制和板上自带的 `edit` 组成完整闭环：终端里写代码、`^S` 存盘、`csc`、`rvm` 直接跑，
`rcc` 落成原生——全部在板子上完成，串口只当终端用。

### 从这里读起

| 你想…… | 读这篇 |
|---|---|
| 了解语言子集、优化器，或编译器为什么要流式读取 | [`csc.md`](csc.md) |
| 跑一个程序、看懂 summary 行、查内存上限 | [`rvm.md`](rvm.md) |
| 看生成的代码长什么样，或 RV32 与 Thumb-2 的差别 | [`rcc.md`](rcc.md) |
| 看记录编码、宽格式逃逸，或体积/速度实测 | [`rir8.md`](rir8.md) |
| 对比 clang / TinyGo / MicroPython 的真机数据 | [`../README.md`](../README.md) |
| 把工具链接进内核，或更新锁定副本 | [`../port/tinyos/README.md`](../port/tinyos/README.md) |

### 三个二进制一览

| | `csc` | `rvm` | `rcc` |
|---|---|---|---|
| 输入 | 类 C 源码 | RIR8 镜像 | RIR8 镜像 |
| 输出 | RIR8 镜像 | 程序输出 | ELF32 `ET_DYN` + LZ4TOS 信封 |
| 运行位置 | 宿主、TinyOS | 宿主、TinyOS | 宿主、TinyOS |
| `/bin` 体积（ESP32-C3） | ~31.2 KiB | ~10.6 KiB | ~18.4 KiB |
| 角色 | 前端 + 优化器 | 黄金模型、即时执行 | 原生性能 |

这三个都不是需要链接的运行时。`rvm` 和 `rcc` 吃一个文件、吐输出；内核唯一要做的事是识别 `RIR8`
magic，然后调用 `/bin/rvm`。

### 三条贯穿全局的约定

- **格式靠检测，不靠声明。** 一切由 `RIR8` magic 决定；shell、编译器和虚拟机都不要求也不检查
  `.rir` / `.bin` 后缀。
- **上限失败要出声。** 触顶时报出自己的名字，而不是悄悄截断输出。
- **输出必须确定。** 每个黄金用例在 `rvm` 和每个原生后端下都要打印完全相同的行；`tools/test.py`
  强制执行这一点，随后再用 `tools/check_tos.py` 复核 ELF/LZ4TOS 信封。

## English

Three programs, one pipeline:

```text
source.c --csc--> RIR8 image --rvm--> run
                              \--rcc--> native ELF/LZ4TOS
```

Each arrow is a separate binary you can point at a file and watch work: `csc` is a frontend that
never touches machine code, `rvm` is a small interpreter that reads the image directly, `rcc` is a
real code generator that turns the same image into RV32 or Thumb-2 machine code.

The image in the middle is the contract: one target-independent 8-byte record format, three
consumers, no build-time compatibility switch. That split is the whole design argument — because
the IR *is* the interface, interpretation and native compilation stay in sync by construction
rather than by discipline, and `rvm` can serve as the oracle every native backend is tested
against.

Those three binaries plus the on-board `edit` close the loop: write the file in the terminal, `^S` to
save, `csc` it, run it with `rvm`, then `rcc` the same image to native — all on the board, with the
serial port acting only as a terminal.

### Where to start

| If you want to… | Read |
|---|---|
| understand the language subset, the optimizer, or why the compiler streams | [`csc.md`](csc.md) |
| run a program, read the summary line, or learn the memory ceilings | [`rvm.md`](rvm.md) |
| know what the generated code looks like, or how RV32 and Thumb-2 differ | [`rcc.md`](rcc.md) |
| see the record encoding, the wide escape, or the size/speed measurements | [`rir8.md`](rir8.md) |
| compare against clang / TinyGo / MicroPython on real hardware | [`../README.md`](../README.md) |
| wire the toolchain into the kernel, or update the pinned copy | [`../port/tinyos/README.md`](../port/tinyos/README.md) |

### The three binaries at a glance

| | `csc` | `rvm` | `rcc` |
|---|---|---|---|
| Input | C-like source | RIR8 image | RIR8 image |
| Output | RIR8 image | program output | ELF32 `ET_DYN` + LZ4TOS envelope |
| Runs on | host, TinyOS | host, TinyOS | host, TinyOS |
| `/bin` size (ESP32-C3) | ~31.2 KiB | ~10.6 KiB | ~18.4 KiB |
| Role | frontend + optimizer | golden model, instant execution | native performance |

None of these is a runtime you link against. `rvm` and `rcc` consume a file and produce output;
the kernel's only involvement is recognising the `RIR8` magic and invoking `/bin/rvm`.

### Conventions that hold across all three

- **Format is detected, never declared.** The `RIR8` magic decides everything; no `.rir` / `.bin`
  suffix is required or checked in the shell, the compiler or the VM.
- **Limits fail loudly.** A ceiling that is hit names itself in the diagnostic instead of truncating
  output silently.
- **Output is deterministic.** Every golden case must print identical lines through `rvm` and
  through each native backend; `tools/test.py` enforces exactly that, then re-validates the
  ELF/LZ4TOS envelope with `tools/check_tos.py`.