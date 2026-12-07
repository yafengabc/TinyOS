# ESP32-P4：关终端不复位，但内核自己认 esptool 下载请求（2026-12-07）

```text
commit:            a9678a2
change:            USJ DTR 下降 + 0xC0（esptool SYNC 首字节）识别为下载请求，
                   置 FORCE_DOWNLOAD_BOOT + SYS_SW_RST；flash.py 改为纯宿主
                   握手（--openocd 只作卡死应用的退路）
baseline:          16f83b5（关终端不复位；esptool 自动复位失效）
target/config:     esp32p4-generic（UP）与 esp32p4-smp（cpus = 2）
board/port/image:  ESP32-P4 devkit rev v3.2；USB-Serial/JTAG COM9；
                   build/tinyos-esp32p4-generic.bin、-smp.bin
toolchain:         go 1.27.3, clang 23.1.4, qemu 11.1.3, python 3.14.9,
                   esptool 5.6.0
host:              Windows (MSYS2 UCRT64)
T0:                PASS（go build / go vet / go test -count=1 ./...；skips 0）
T1:                PASS（20/20 targets）
T2:                PASS（QEMU rv32/rv32smp/arm smoke 3/3；arm/rv32 两条
                   -expect PASS）
T3:                PASS（P4 COM9，见下）
T4:                NOT RUN（只改控制台/USB 请求路径，没跑 soak）
logs:              本地 build/testlogs/go-test-2.log、build-all-2.log、
                   smoke2-*.log
```

## 识别逻辑

1. `USB_UART_CHIP_RST_DIS` 在 `plat_board_early` 里置上并 `CONFIG_UPDATE`
   提交（16f83b5），硬件复位路径关闭：关终端不再复位。
2. USJ 的 `DTR_CHG`（`INT_RAW` bit13）中断记下 DTR 下降的时刻；5 s 内在
   `plat_console_getchar` 收到 `0xC0`（esptool SYNC 帧的第一个线上字节）
   就置 `LP_SYS+0x08` 的 bit2（`FORCE_DOWNLOAD_BOOT`）再置 bit1
   （`SYS_SW_RST`），芯片复位进 ROM 下载模式。
3. 终端关闭只有前半段（DTR 下降），不会发 `0xC0`；实测连打 `U`（SYNC
   载荷就是 32 个 `0x55`）也不触发。

## 实测（P4 rev v3.2，COM9）

```text
关终端（DTR/RTS 仍为高，UP）:   u1 9.226 -> u2 11.965 s（连续）
关终端（最终固件，UP）:         u1 0.866 -> u2 3.604 s（连续）
关终端（SMP）:                  u1 5.224 -> u2 7.967 s（连续）
打 32 个 U 之后:                u3 12.442 s（未触发）

脚本（无 OpenOCD，UP + --fs）:
  Wrote 87952 bytes at 0x00002000 ... Hash of data verified.
  Wrote 294912 bytes at 0x00080000 ... Hash of data verified.
  flash ok, shell is up
  df: littlefs 16252928 total；ls /bin | wc: 5 46 330

脚本（--openocd 退路，UP）:
  flash ok, shell is up

普通 esptool（应用在跑）:
  esptool --before default-reset --after hard-reset flash-id
    -> Detected flash size: 16MB（进了 ROM，说明握手生效）
    -> 之后应用不响应（FORCE_DOWNLOAD_BOOT 跨复位存活，停在 stub）
  esptool --before no-reset --after no-reset write-mem 0x50110008 0x0 0x4
    -> 应用回来，uptime 1.262 s
  esptool --before default-reset --after hard-reset write-flash 0x2000 ...
    -> Hash of data verified.
```

## 未跑 / 已知

- T4 soak：`NOT RUN`。
- 普通 `esptool write-flash` 写完后必须补一条 `write-mem` 清
  `FORCE_DOWNLOAD_BOOT`，否则停在下载模式；仓库脚本已经把这一步做掉。
- `piperace` / `smp -s 2 1` 的 IN 端点假死（`OPEN-ITEMS.md` §40）与本次
  改动无关，仍未解决。
