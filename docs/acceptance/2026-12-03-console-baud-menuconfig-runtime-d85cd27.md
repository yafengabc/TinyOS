# 控制台波特率：menuconfig 默认 + 运行时 ioctl（2026-12-03）

```text
commits:           013bd74 [build] uart_baud + Kernel 菜单的 Console baud
                   d85cd27 ioctl(CONSOLE_OP_BAUD) + shell `baud` + baud_switch.py
baseline:          9dc1cea（v0.7.1）
target/config:     esp32c3-generic 默认镜像；uart_baud=2000000 的配置镜像
board/port/image:  ESP32-C3 CH343 COM4；QEMU rv32（不支持路径）
host:              Windows / pyserial
T0:                PASS — vet 无输出；go test -count=1 ./... 全绿
T1:                PASS — build all 18/18
T2:                PASS — smoke x86/rv32/rv32smp/arm；soak 3/3
T3:                PASS — C3 accept 42/42；运行时 115200→2M→115200
                   ATK / Pico 2 / RP2040 板侧 `NOT RUN`
T4:                NOT RUN
```

## 1. 编译期默认（menuconfig）

- `[build] uart_baud`（默认 115200）→ `-DTOS_UART_BAUD=<rate>`；C3、RP2350 ARM/RV32
  的 UART 初始化使用它（`#ifndef TOS_UART_BAUD` 保留直接编译时的默认）。
- `tos menuconfig` 的 Kernel 页新增 **Console baud**（115200 / 230400 / 460800 /
  921600 / 1M / 2M），help 写明 RP2350/RP2040 的 RX 是 tick 轮询、>230400 可能溢出，
  C3 有 RX 中断。
- 默认值下镜像逐字节不变；C3 用 `uart_baud=2000000` 构建后启动日志在 2M
  （prompt after 958 bytes），4 KiB 块 16 KiB GET **69.4 KiB/s**。

## 2. 运行时 ioctl

- ABI：`CONSOLE_OP_BAUD`（追加的 ioctl 命令，无结构体变化，`TOS_ABI_VERSION` 仍 1）。
  `ioctl(1, CONSOLE_OP_BAUD, rate)` 在 fd 0/1/2（`FD_CONSOLE`）上走
  `plat_console_set_baud()`。
- C3：等发送 FIFO 空 + 2 ms（最后一个字符还在移位寄存器），再重新分频；
  RP2350：等 PL011 `FR.BUSY` 清除后重写 IBRD/FBRD；其它端口由 weak 默认返回 -1。
- Shell 内建 `baud <rate>`：**先在旧速率打印 `BAUD <rate>`**，宿主看到这行再切；
  复位回到 `uart_baud` 的默认值。
- `scripts/baud_switch.py` 在**同一个打开的句柄**上切换（C3 devkit 的 DTR/RTS 接
  自动下载电路，关闭再打开会复位板子），`--back` 在同一会话切回。

## 3. 板级结果（C3）

```text
python scripts/baud_switch.py COM4 --to 2000000 --back
BAUD SWITCH OK 115200 -> 2000000
BAUD SWITCH OK 2000000 -> 115200
```

每一步都拿到 `tos>`；切回后 `accept.py -p COM4` **42/42**。
QEMU rv32 上 `baud 2000000` 打印 `baud: this console cannot change rate`（weak -1），
smoke 仍 OK。

## 4. 已知边界

- **运行时速率是会话级的**：C3 devkit 上关闭/重开串口会触发 DTR/RTS 复位，板子回到
  `uart_baud` 的默认值；工具要保持句柄（`tosstudio` 这类长连接可以，`tosput` 每次
  打开会复位）。这是 devkit 的自动下载电路，不是固件缺陷。
- **RP2350/RP2040**：RX 仍是 tick 轮询（32 B FIFO），>230400 输入可能溢出；RP 的钩子
  已实现但未上板，QEMU/x86 返回 -1。
- ATK/Pico 2 的运行时切换未在板侧跑（PL011 钩子已实现），建议各跑一次
  `baud_switch.py` + 回到默认。

## 5. 命令

```sh
go vet ./... && go test -count=1 ./...
go run ./cmd/tos build all
go run ./cmd/tos build -target esp32c3-generic -config uart2m.conf   # uart_baud = 2000000
python scripts/esp-c3/flash.py --full -p COM4 --baud 2000000
python scripts/baud_switch.py COM4 --to 2000000 --back
python scripts/esp-c3/accept.py -p COM4
```
