# 预编译镜像（GitHub Actions）

`.github/workflows/images.yml` 在每次推送到 `main`、推送 `v*` 标签或手动触发时，
构建可以直接刷进板子的镜像。

## 产物

| 目标 | 文件 | 刷写方式 |
| --- | --- | --- |
| `esp32c3-generic` | `tinyos-esp32c3-generic-full.bin`（推荐，一次写完）+ `tinyos-esp32c3-generic.bin` / `tinyos-ramdisk-esp32c3-generic.bin`（分体） | `esptool write-flash 0x0 tinyos-esp32c3-generic-full.bin`；分体见下 |
| `esp32c6-generic` | `tinyos-esp32c6-generic-full.bin`（推荐，一次写完）+ `tinyos-esp32c6-generic.bin` / `tinyos-ramdisk-esp32c6-generic.bin`（分体） | `esptool --chip esp32c6 write-flash 0x0 tinyos-esp32c6-generic-full.bin`；分体见下 |
| `rpi-pico` | `tinyos-rpi-pico.uf2` | BOOTSEL 后拖到 `RPI-RP2` |
| `rpi-pico-smp` | `tinyos-rpi-pico-smp.uf2` | 同上（双核） |
| `rpi-pico2` | `tinyos-rpi-pico2.uf2` | BOOTSEL 后拖到 `RP2350`（Cortex-M33） |
| `rpi-pico2-smp` | `tinyos-rpi-pico2-smp.uf2` | 同上（双核） |
| `rpi-pico2-rv32` | `tinyos-rpi-pico2-rv32.uf2` | 同上（Hazard3 单 hart） |
| `rpi-pico2-rv32-smp` | `tinyos-rpi-pico2-rv32-smp.uf2` | 同上（Hazard3 双 hart） |
| `atk-dnr2350am` | `tinyos-atk-dnr2350am.uf2` | BOOTSEL 后拖到 `RP2350` |
| `atk-dnr2350am-smp` | `tinyos-atk-dnr2350am-smp.uf2` | 同上（双核） |
| `atk-dnr2350am-rv32` | `tinyos-atk-dnr2350am-rv32.uf2` | 同上（RISC-V 核） |
| `atk-dnr2350am-rv32-smp` | `tinyos-atk-dnr2350am-rv32-smp.uf2` | 同上（RISC-V 双核） |

每个目标还会带一个 `tinyos-<target>.flash.txt`，里面是简短的刷写说明，以及一份
**`tinyos-<target>.build-config.txt`**：这次构建用的 `heap` / `max_procs` / `kstack` / `opt` /
features 与"是否读了 `tos.conf`"。

最后一份是这次新加的，因为**发布镜像和上板验收用的构建可能不是同一份**：CI 没有
`tos.conf`（走 target 默认值），而本机验收通常有一份（`heap=12288`、`opt=-Oz` 之类）。
两者都能跑，但"验收过"这个结论不能直接搬到发布物上——现在产物里写明了它是按什么
构建的，比对一眼就够。

`tinyos-<target>.build-config.txt` 里还有三行 `check-grain` / `check-stack` / `check-guard`：那是
**构建期 `TOS_WINDOW()` 校验**用的几何，不是运行时几何（运行时看
`board/*/layout.c`，两者的差异见 OPEN-ITEMS §36）。

## 从哪里下载

### 普通构建

打开仓库的 **Actions → Build flashable images → 对应的一次运行**，页面底部
的 **Artifacts** 里有：

```text
tinyos-esp32c3-generic
tinyos-esp32c6-generic
tinyos-rpi-pico
tinyos-rpi-pico-smp
tinyos-rpi-pico2
tinyos-rpi-pico2-smp
tinyos-rpi-pico2-rv32
tinyos-rpi-pico2-rv32-smp
tinyos-atk-dnr2350am
tinyos-atk-dnr2350am-smp
tinyos-atk-dnr2350am-rv32
tinyos-atk-dnr2350am-rv32-smp
```

Artifacts 默认保留 30 天。

### 标签发布

推送一个 `v*` 标签（例如 `v0.6.0`）时，所有镜像会自动附加到对应的
GitHub Release 上，长期保存；同一个 Release 还会带 `tinyos-sdk-windows-amd64.zip` /
`tinyos-sdk-linux-amd64.tar.gz`（toscc + 头文件 + 运行时）和
`tinyos-tools-*.zip` / `.tar.gz`（tosput 等宿主工具）：

```bash
git tag v0.6.0
git push origin v0.6.0
```

## ESP32-C3 刷写

**一次写完**（内核 + 文件系统在同一个文件里，和 MicroPython 的发布形态一样）：

```bash
esptool --chip esp32c3 write-flash 0x0 tinyos-esp32c3-generic-full.bin
```

**分体**（保留：只换内核时可以不动文件系统）：

```bash
esptool.py --chip esp32c3 write-flash 0x0     tinyos-esp32c3-generic.bin
esptool.py --chip esp32c3 write-flash 0x80000 tinyos-ramdisk-esp32c3-generic.bin
```

或新语法一次写完：

```bash
esptool --chip esp32c3 write-flash \
  0x0 tinyos-esp32c3-generic.bin \
  0x80000 tinyos-ramdisk-esp32c3-generic.bin
```

刷之前让板子进入下载模式（按住 BOOT，点一下 RESET）。

## ESP32-C6 刷写

与 C3 相同，文件系统同样在 `0x80000`：

```bash
# 一次写完（内核 + 文件系统）
esptool --chip esp32c6 write-flash 0x0 tinyos-esp32c6-generic-full.bin

# 分体：只换内核时不动文件系统
esptool.py --chip esp32c6 write-flash 0x0     tinyos-esp32c6-generic.bin
esptool.py --chip esp32c6 write-flash 0x80000 tinyos-ramdisk-esp32c6-generic.bin
```

## RP2040 / RP2350 刷写

按住 BOOTSEL 插入 USB，电脑上会出现 `RPI-RP2`（RP2040）或 `RP2350`
（RP2350）U 盘，把对应的 `.uf2` 拖进去即可。复制完成后板子自动重启进入
TinyOS。

## 构建细节

- 运行环境：`ubuntu-24.04` + **`apt.llvm.org` 上最新的 clang/ld.lld**（优先 23，往下
  到 19）+ Go stable。**编译器版本是有意义的**：老编译器生成的代码更大，跨过 span
  边界就整个任务窗口换档（C3 和两个 RP2350 ISA 都是 4 KiB span 类别）。`msh` 以前
  是这条线的哨兵（clang 23 的 `-Oz` 下离 8 KiB 预算 60 B，clang 18 编出 12 KiB）；
  它已冻结、不再进镜像，现在的哨兵是 `sh`（`-Oz` 16 KiB span / 24 KiB 窗口）。
  镜像要是"硬件上量过的那一份"，就得用同一档编译器；装不上时 workflow 会
  打 `::warning::` 并退回流发行版 clang，失败点会落在体积检查上。
- 每个 job 结束前会打印 `wc -c build/user/bin/sh`（以及 `help`、`tools`），编译器
  漂移在日志里就看得见。
- 每个目标在独立的 matrix job 里执行 `go run ./cmd/tos build -target <target>`。
- 另有 **`qemu smoke` job**：`rv32smp` / `arm` / `x86` 各自构建 + 起机 + `tostest smoke`
  （`ps`、`ls`、管道、`piperace`、`prot stack`、`deep 3`、`rselftest`），外加
  `configs/rv32-fsro.conf` 的只读镜像构建（只编译、不起机）。
  **rv32 UP 不在 CI 里**：hosted runner 的 TCG 饥饿会让 `piperace` 偶发卡死
  （`#107`），重跑也不一定过；本地 T2 仍按 `docs/TESTING.md` §4.1 跑
  `tostest smoke -target rv32`。`rv32smp` 那一条另外跑 `python3 scripts/rvm-cover.py`
  （脚本工具链三条链，宿主执行）。**打 tag 时 `release` 依赖它**——内核起不来的提交
  不会发出镜像。`rv32smp` 也会受宿主负载影响：2026-12-05 出现过 `ps` / `piperace`
  之后提示符超时、重跑即过的两次；只有同一命令连续失败才按回归处理。
- `mklfs` 是构建期 host 工具，由同一个 clang 编译。
- 官方镜像里的用户程序使用 clang 构建；`toscc`（goc32） 是独立的用户态 C 编译器（自带汇
  编器和链接器，不依赖 clang），不在这个默认构建链路里。
- RP2040 的 littlefs 分区是 300 KiB。如果一个新增程序把文件系统撑爆，
  mklfs 会报 `No more free space`；这时需要精简该目标的用户程序或扩大分区
  配置，而不是忽略 CI 失败。
