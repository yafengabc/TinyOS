# ESP32-P4：关终端不再复位整芯片（2026-12-07）

```text
commit:            16f83b5
change:            启动时置 USB_UART_CHIP_RST_DIS(USJ+0x4c bit2) 并用
                   CONFIG_UPDATE(USJ+0x60) 提交；新增 scripts/esp32p4/flash.py
                   （FORCE_DOWNLOAD_BOOT + SYS_SW_RST 进 ROM 下载模式）
baseline:          7c52e58（P4 SMP + 既有 IN 端点假死）
target/config:     esp32p4-generic（UP）与 esp32p4-smp（cpus = 2）
board/port/image:  ESP32-P4 devkit rev v3.2；USB-Serial/JTAG COM9；
                   build/tinyos-esp32p4-generic.bin、-smp.bin
toolchain:         go 1.27.3, clang 23.1.4, qemu 11.1.3, python 3.14.9,
                   esptool 5.6.0, OpenOCD v0.12.0-esp32-20260831
host:              Windows (MSYS2 UCRT64)
T0:                PASS（go build / go vet / go test -count=1 ./...；skips 0）
T1:                PASS（20/20 targets）
T2:                PASS（QEMU rv32/rv32smp/arm smoke 3/3；arm/rv32 两条
                   -expect PASS）
T3:                PASS（P4 COM9，见下）
T4:                NOT RUN（只改控制台复位路径，没跑 soak）
logs:              本地 build/testlogs/go-test.log、build-all.log、
                   smoke-rv32.log、smoke-rv32smp.log、smoke-arm.log、
                   smoke-arm-expect.log、smoke-rv32-expect.log
```

## 根因

`USB_SERIAL_JTAG_CHIP_RST_REG`（USJ+0x4c）的 bit2 `USB_UART_CHIP_RST_DIS`
默认 0：CDC-ACM 通道上 DTR 低、RTS 高的瞬态会复位整块芯片
（`rst:0x17 CHIP_USB_UART_RESET`）。终端关闭时驱动把两根线拉低，正好
产生这个脉冲，于是会话和所有任务一起丢。

**第一次修复无效的原因**：这些控制寄存器在 APB 时钟域，48 MHz 的 USB 域
有自己的一份；只写 bit2 时 APB 读回是 `0x4`，但脉冲仍复位。必须再写
`USB_SERIAL_JTAG_CONFIG_UPDATE_REG`（USJ+0x60 bit0）提交。

falsification（OpenOCD 直写，同一固件）：

```text
置 0x4c=0x4（不提交）      -> DTR 拉低 = 复位（rst:0x17）
再置 0x60=1              -> DTR 拉低 = 不复位，uptime 连续
```

## 实测（P4 rev v3.2，COM9）

```text
启动后直读：0x500d204c = 0x00000005（bit2=1；bit0 是上一次复位记录位）

UP 镜像：
  u1 = 12.437 s
  close（DTR/RTS 仍为高）→ 等 5 s → 重开
  u2 = 15.748 s                        ← 连续，没有复位
  DTR 拉低（RTS 高）                   ← 显式复位脉冲
  无 ESP-ROM banner，u3 = 16.797 s     ← 没有复位

SMP 镜像：
  u1 = 11.999 s → close → 重开 u2 = 14.787 s
  DTR 脉冲 u3 = 15.567 s               ← 全部连续
  /proc/console: hart ticks 3815/3850，cpus 2
  smp: 41914 / 41188 blocks（cpu 1 / cpu 0，800 ms）

重刷后复测（UP）：u1 = 5.279 s → close → u2 = 8.070 s（连续）
```

## 烧写路径（esptool 的自动复位已不可用）

```text
esptool write-flash（--before default-reset）
  -> Failed to connect: Invalid head of packet (0x08)   ← 预期：ROM 没被复位

python scripts/esp32p4/flash.py -p COM9 --target esp32p4-generic --fs
  Wrote 87952 bytes at 0x00002000 ... Hash of data verified.
  Wrote 294912 bytes at 0x00080000 ... Hash of data verified.
  flash ok, shell is up
  df: littlefs 16252928 total / ls /bin | wc: 5 46 330
```

脚本用 `FORCE_DOWNLOAD_BOOT`（LP_SYS `0x50110008` bit2）+ `SYS_SW_RST`
（bit1）进 ROM 下载模式，写完后清 bit2（它在 always-on 域，跨芯片复位
仍然是 1；实测 `--after hard-reset` 后芯片仍停在 stub）、清 USJ 的
`USB_UART_CHIP_RST_DIS` 并提交，再做一次正常启动脉冲。

## 未跑 / 已知

- T4 soak：`NOT RUN`。
- `piperace` / `smp -s 2 1` 的 IN 端点假死（`OPEN-ITEMS.md` §40）与本次
  改动无关，仍未解决；本次没有把它算进 PASS。
- `esptool write-flash` 直接调用现在会失败，这是本修复的预期副作用；
  烧写必须走脚本或先手动进下载模式。
