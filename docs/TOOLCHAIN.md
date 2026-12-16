# 脚本工具链：csc / rvm / rcc

TinyOS 里的 C 脚本链路是三段式：

```text
source.c --csc--> RIR2 镜像 --rvm--> 解释执行
                             \--rcc--> 原生 ELF/LZ4TOS（RV32 或 Thumb-2）
```

`csa` + `pvm` 是旧的 AMX 对照实现，暂时保留；最终的链路是 `csc` + `rvm` +
`rcc`。详细设计写在独立仓库 `yafengabc/tinyos-script`：

- [`docs/csc.md`](https://github.com/yafengabc/tinyos-script/blob/main/docs/csc.md)
  — 流式两遍编译、优化 pass、56 字节 AST、限制与诊断
- [`docs/rvm.md`](https://github.com/yafengabc/tinyos-script/blob/main/docs/rvm.md)
  — 解释器用法、汇总行、256 IR 上限、作为 golden model 的角色
- [`docs/rcc.md`](https://github.com/yafengabc/tinyos-script/blob/main/docs/rcc.md)
  — 后端选择、ELF/LZ4TOS 布局、RV32/Thumb-2 ABI、寻址技巧、限制、QEMU 流程
- [`spec/rir2.md`](https://github.com/yafengabc/tinyos-script/blob/main/spec/rir2.md)
  — RIR2 字节格式与 opcode 语义

## 本仓库里的位置

| 程序 | 路径 |
|---|---|
| `csc` | `user/csc/csc.c` |
| `rvm` | `user/rvm/rvm.c` |
| `rcc` | `user/rcc/rcc.c` + `user/rcc/rv32.inc` / `user/rcc/thumb2.inc` |

三者都在 `internal/build` 的 `defaultUserExclude` 里，只有配置打开
`[features] rir = true` 时才会进入镜像；**发布镜像的板级配置默认打开 `rir`**
（Pico 2、ATK、RP2040、C3 都是 `csc`/`rvm`/`rcc`），`csa` + `pvm` 只保留在
对照配置里。

测试/实验配置：

| 配置 | 用途 |
|---|---|
| `configs/esp32c3-rir.conf` | ESP32-C3，板上 `csc -> rvm -> rcc` |
| `configs/rv32-rir.conf` | QEMU rv32，原生 RV32 冒烟 |
| `configs/arm-rir.conf` | QEMU mps2（Cortex-M3），Thumb-2 后端 |

## 在 tosstudio 里

桌面上用 [`tosstudio`](https://github.com/yafengabc/tosstudio) 打开板上的 `.c`，
三个快捷键对应上面的命令：

| 键 | 动作 |
|---|---|
| **F5** | `csc <src.c> <src.rir>`（错误按 **F4** 跳转） |
| **F6** | `rvm <src.rir>`（解释执行） |
| **F7** | `rcc <src.rir> /bin/<name>`，然后运行原生程序 |
| **Save / Get** | `xfer put/get`，在 PC 和 littlefs 之间传文件 |

发布镜像默认带三件套和 `xfer`，所以装一个 tosstudio 就能完成“改一行 → 编译 →
解释/原生”的循环，不需要宿主编译器。下载见
[tosstudio Releases](https://github.com/yafengabc/tosstudio/releases)。

## 板级能力（`csc`/`rcc` 的静态预算）

| 项 | 值 |
|---|---|
| 函数表 | 256 |
| 单函数 AST | 256 节点 |
| 单函数 IR | 256 条 |
| `rcc` RIR2 输入 | 40 KiB（约 2000 IR），按 4 KiB 分块读 |
| `rcc` 标签 | 4096 |
| `rcc` text | 48 KiB |
| `rcc` 窗口 | 88 KiB（C3/rv32） |

`rcc` 有三个后端：`rv32.inc`、`thumb2.inc`（ARMv7-M/ARMv8-M Mainline）和
`thumb1.inc`（ARMv6-M，Cortex-M0/M0+）。**用哪个由镜像显式决定**：`targets/*.conf`
的 `rcc_arch = rv32|thumb1|thumb2`（不写则用编译器默认）。不按芯片推断——M33 也能
跑 Thumb-1（可以做代码体积/速度对照），而同类 SoC 很多；构建只拒绝"让 ARMv6-M
执行 Thumb-2"这种物理上不可能的搭配。Thumb-1 用 r0..r7 作操作数、软件除法/
乘法、`bl` 长分支；`build-config.txt` 里的 `rcc_arch` 行记录本次构建的选择。

超过单函数 AST 的程序（例如 90 条语句的 `bigbody`）在板上会报
`AST full`，需要在宿主 `csc` 生成 RIR2。`rvm` 已改成按页读取指令区（宿主 8 页、
板上 2 页，每页 256 条），不再有“整程序 256 条 IR”的上限，只剩换页开销。
两者都记录在 `OPEN-ITEMS.md` §12。

## 移植注意

> 2026-12-16：pinned 已同步到 `tinyos-script` main 的 RIR8（代码基线 `7b782c1`，
> 含 Thumb argv 与 csc/rcc 优化）：
> 8 字节 RIR8 记录、`rvm [-r reps] [-s] [-q] image [args...]`，内核 binfmt
> 把 `#!` 脚本和 `RIR8` magic 分别交给解释器（RIR8 → `/bin/rvm`）。
> 本文件下面关于 RIR2 / 20 字节记录的说明是历史版本，最新规格以
> `tinyos-script/docs/rir8.md` 为准。

TinyOS 保存的是独立仓库的**固定副本**。用 PowerShell 复制时
`Copy-Item` 会保留源文件的 mtime，而构建只会在源比目标新时重编，所以复制后
要 touch：

```powershell
Copy-Item ..\tinyos-script\src\rcc\thumb2.inc user\rcc\thumb2.inc -Force
(Get-Item user\rcc\thumb2.inc).LastWriteTime = Get-Date
```

不这么做会得到“源码已更新、镜像里还是上一版后端”的假象。当前 pin 写在
`tinyos-script/port/tinyos/README.md`。

## 测试

- 宿主：`tinyos-script/tools/test.py`（csc + rvm + rcc，40 个程序用例）
- QEMU：本仓库 `docs/TESTING.md` §4.4（RV32）与 §4.5（Thumb-2）
- 板上：`docs/TESTING.md` §5，C3 与 RP2350
