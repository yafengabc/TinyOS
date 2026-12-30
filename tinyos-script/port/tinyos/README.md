# TinyOS 移植 · TinyOS port

[中文](#中文) | [English](#english)

## 中文

这个目录是工具链唯一接触内核的地方。仓库里其它部分都刻意保持可在宿主机构建、与内核无关；这里放的是
锁定副本映射、让两侧对同一套头文件都能编译的规则，以及由这次集成产生的板级数字。

TinyOS 树目前携带本项目的锁定副本：

| TinyOS 路径 | 本仓库来源 |
|---|---|
| `user/csc/csc.c` | `src/csc.c` |
| `user/rvm/rvm.c` | `src/rvm.c` |
| `user/rcc/rcc.c` | `src/rcc/rcc.c` |
| `user/rcc/rv32.inc` | `src/rcc/rv32.inc` |
| `user/rcc/thumb2.inc` | `src/rcc/thumb2.inc` |
| `user/rcc/thumb1.inc` | `src/rcc/thumb1.inc` |
| `user/rir8.h` | `src/rir8.h` |
| `configs/esp32c3-rir.conf` | 不在本仓库；TinyOS 板级配置 |
| `internal/build/config.go` | `[features] rir` 开关 |

锁定的 TinyOS 状态：代码 `451fa4d`，验收 `451fa4d`。

### 集成规则

- `csc`、`rvm`、`rcc` 列在 `defaultUserExclude` 里，但板级 `board.conf` 的 `features` 默认带
  `rir`（`rpi-pico2`、`rpi-pico2-rv32`、`rpi-pico`、`atk-dnr2350am*`、`esp32c3-generic` 与 qemu
  目标都是如此），因此默认镜像——包括 `configs/release.conf` 发布的镜像——都带这三个程序。只有显式
  `rir = false` 的旧 PVM 配置（`esp32c3-pvm.conf`、`pvm.conf`）才把它们排除回去。
- 目标构建使用 TinyOS 的 `user/lib.h`，不是这里的 `include/lib.h`。锁定源码用到的任何东西必须在两边
  都存在且同名：宿主 shim 无法定义 `struct stat`（glibc 的 <fcntl.h> 占有它），因此两侧都提供
  `tos_stat_t`（shim：自有结构体；TinyOS：`struct stat` 的 typedef）。
  `tools/check_target_build.py --tos <TinyOS>` 会用目标头文件为 rv32 编译锁定源码；CI 会跑它。
- 镜像格式由 `RIR8` magic 检测。不要在 shell、编译器或虚拟机里增加或检查文件名后缀。
- `csc` 需要源文件与输出路径；`rvm` 只需要镜像。两者都可以没有扩展名。`rvm image [args...]` 是
  直接执行形式，只打印程序输出（无 summary）；镜像之后的参数交给 IR 程序（`argc()`/`argv(i)` 或
  `main(int argc, char **argv)`）。`rvm -r reps image` 是带 summary 行的基准形式。TinyOS 的 exec
  处理器可以把 RIR8 镜像路由到 `/bin/rvm <image> <args...>`。
- `rcc` 读 RIR8、写 ELF/LZ4TOS 镜像。驱动是 `src/rcc/rcc.c`（在 TinyOS 中锁定为
  `user/rcc/rcc.c`），只包含一个后端，由 `-DRCC_ARCH_*` 选择：RV32 用 `rv32.inc`，ARMv7/ARMv8-M
  （M33）用 `thumb2.inc`，ARMv6-M（M0+、RP2040）用 `thumb1.inc`。三个都覆盖完整 RIR8 核心，包括
  字符串与原生调用；44 个程序的语料在 RP2350 的两个核上都跑得通。TinyOS 的
  `configs/arm-rir.conf` 与 `configs/rpi-pico2-rir.conf` 是在板上携带这些后端的镜像。
- `Copy-Item` 会保留源文件时间戳。TinyOS 只在源文件比目标文件新时才重新编译用户程序，所以一次拷贝
  可能悄悄在镜像里留下旧二进制（`csc` 就发生过：构建仍用 32 项函数表，而 `user/csc/csc.c` 早已是
  256）。拷贝后触碰目标文件：

  ```powershell
  Copy-Item ..\tinyos-script\src\csc.c user\csc\csc.c -Force
  (Get-Item user\csc\csc.c).LastWriteTime = Get-Date
  ```

### 板级数字（ESP32-C3，`esp32c3-rir.conf`）

| 二进制 | /bin 体积 | 窗口 |
|---|---:|---:|
| `csc` | ~36.1 KiB | 96 KiB |
| `rvm` | ~10.8 KiB | 28 KiB |
| `rcc` | ~30.0 KiB | 124 KiB |

三个二进制、约 77 KiB flash，板子就能自己编译、解释、原生编译——装好之后不再需要宿主机参与。

`rvm` 上限：1024 个全局字、2 KiB 字符串、1 KiB arena、32 个 spill slot、44 层帧；指令从镜像分页
读入（header 上限 65,536）。`rcc` 读 RIR8，输入侧上限大于可移植虚拟机（4 KiB 字符串、2 KiB
arena、1024 个函数，宿主 65,536 IR / 板上 8192 IR）；更大的程序走 `csc -> rcc`。

### 更新锁定

1. 在这里跑 `python tools/test.py`。
2. 把 `src/csc.c`、`src/rvm.c`、`src/rcc/rcc.c`、`src/rcc/rv32.inc` 拷到 TinyOS 对应路径；把
   `src/rir8.h` 拷到 `user/csc/rir8.h`、`user/rvm/rir8.h` 与 `user/rir8.h`（rcc 包含
   `../rir8.h`）。
3. 构建 `configs/esp32c3-rir.conf`，烧录 COM4，并用 `tosput-cli` 跑板上编译/运行检查（大源码别用
   msh 的 `echo`：`MAX_ARGS 8`、`LINE_MAX 256`）。
4. 在把文档里的锁定版本号改掉之前，先跑 TinyOS T0/T1/T2 与一张 C3 T3 卡。

## English

This directory is the only place where the toolchain touches the kernel. Everything else in this
repository is deliberately host-buildable and kernel-agnostic; here live the pinned copy mapping, the
rules that keep both sides compiling against the same headers, and the board numbers that come from
that integration.

The TinyOS tree currently carries a pinned copy of this project:

| TinyOS path | source here |
|---|---|
| `user/csc/csc.c` | `src/csc.c` |
| `user/rvm/rvm.c` | `src/rvm.c` |
| `user/rcc/rcc.c` | `src/rcc/rcc.c` |
| `user/rcc/rv32.inc` | `src/rcc/rv32.inc` |
| `user/rcc/thumb2.inc` | `src/rcc/thumb2.inc` |
| `user/rcc/thumb1.inc` | `src/rcc/thumb1.inc` |
| `user/rir8.h` | `src/rir8.h` |
| `configs/esp32c3-rir.conf` | not in this repo; TinyOS board config |
| `internal/build/config.go` | `[features] rir` gate |

Pinned TinyOS state: code `451fa4d`, acceptance `451fa4d`.

### Integration rules

- `csc`, `rvm` and `rcc` sit in `defaultUserExclude`, but each board's `board.conf` carries `rir`
  in its `features` line by default (`rpi-pico2`, `rpi-pico2-rv32`, `rpi-pico`, `atk-dnr2350am*`,
  `esp32c3-generic` and the qemu targets all do), so the default images — including what
  `configs/release.conf` ships — carry all three. Only the legacy PVM configs that set `rir = false`
  (`esp32c3-pvm.conf`, `pvm.conf`) exclude them again.
- The target build uses TinyOS `user/lib.h`, not `include/lib.h` here. Anything the pinned sources use
  must exist in both, with the same name: the host shim cannot define `struct stat` (glibc's
  <fcntl.h> owns it), so both sides provide `tos_stat_t` (shim: its own struct; TinyOS: a typedef over
  `struct stat`). `tools/check_target_build.py --tos <TinyOS>` compiles the pinned sources for rv32
  against the target headers; CI runs it.
- The image format is detected by the `RIR8` magic. Do not add or check filename suffixes in the
  shell, compiler or VM.
- `csc` needs a source file and an output path; `rvm` needs only the image. Both can be extensionless.
  `rvm image [args...]` is the direct-execution form and prints only the program output (no summary);
  arguments after the image go to the IR program (`argc()`/`argv(i)` or
  `main(int argc, char **argv)`). `rvm -r reps image` is the benchmark form with the summary line. A
  TinyOS exec handler can route RIR8 images to `/bin/rvm <image> <args...>`.
- `rcc` reads RIR8 and writes an ELF/LZ4TOS image. The driver is `src/rcc/rcc.c` (pinned into TinyOS
  as `user/rcc/rcc.c`) and includes exactly one backend, selected by `-DRCC_ARCH_*`: `rv32.inc` for
  RV32, `thumb2.inc` for ARMv7/ARMv8-M (M33), and `thumb1.inc` for ARMv6-M (M0+, RP2040). All three
  cover the full RIR8 core including strings and native calls; the 44-program corpus runs on both
  RP2350 halves. TinyOS `configs/arm-rir.conf` and `configs/rpi-pico2-rir.conf` are the images that
  carry the backends on board.
- `Copy-Item` keeps the source timestamp. TinyOS rebuilds a user program only when its source is newer
  than the object, so a copy can silently leave a stale binary in the image (it happened with `csc`:
  the build kept the 32-function table while `user/csc/csc.c` already had 256). Touch the destination
  after copying:

  ```powershell
  Copy-Item ..\tinyos-script\src\csc.c user\csc\csc.c -Force
  (Get-Item user\csc\csc.c).LastWriteTime = Get-Date
  ```

### Board numbers (ESP32-C3, `esp32c3-rir.conf`)

| binary | /bin size | window |
|---|---:|---:|
| `csc` | ~36.1 KiB | 96 KiB |
| `rvm` | ~10.8 KiB | 28 KiB |
| `rcc` | ~30.0 KiB | 124 KiB |

Three binaries, ~77 KiB of flash total, and the board can compile, interpret and native-compile on its
own — no host in the loop once they are installed.

`rvm` limits: 1024 global words, 2 KiB strings, 1 KiB arena, 32 spill slots, 44 frames; instructions
are paged from the image (header cap 65,536). `rcc` reads RIR8 and keeps larger input-side limits than
the portable VM (4 KiB strings, 2 KiB arena, 1024 functions, host 65,536 IR / board 8192 IR); larger
programs use `csc -> rcc`.

### Updating the pin

1. Run `python tools/test.py` here.
2. Copy `src/csc.c`, `src/rvm.c`, `src/rcc/rcc.c` and `src/rcc/rv32.inc` into the TinyOS paths; copy
   `src/rir8.h` to `user/csc/rir8.h`, `user/rvm/rir8.h` and `user/rir8.h` (rcc includes
   `../rir8.h`).
3. Build `configs/esp32c3-rir.conf`, flash COM4, and run the on-board compile/run check with
   `tosput-cli` (do not use msh `echo` for large sources: `MAX_ARGS 8`, `LINE_MAX 256`).
4. Run TinyOS T0/T1/T2 and a C3 T3 card before changing the pin in docs.