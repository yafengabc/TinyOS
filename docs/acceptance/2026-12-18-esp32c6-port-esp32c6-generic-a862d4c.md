# ESP32-C6 初版 TinyOS port（2026-12-18）

```text
commit:            a862d4c
baseline:          7c54e2b
target/config:     esp32c6-generic（board/esp32c6-generic，RV32IMAC，全 SRAM 0x40800000）
board/port:        ESP32-C6 QFN40 rev0.1，8 MiB flash，CH343 UART0，COM11
T0:                PASS（goc32/native32 测试全过；go build/vet、tos build -target rv32、toscc hello 通过；
                   全量 go test ./... 仅既有 TestPinnedToolchainSources 失败，与本改动无关）
T1:                PASS（go run ./cmd/tos build all：21/21；rv32-fsro、esp32c6 release 配置通过）
T2:                PASS（QEMU smoke rv32 / rv32smp / arm：SMOKE TEST OK）
T3:                PASS（ESP32-C6 COM11 accept.py 27/27；ESP32-C3 COM4 accept.py 43/43）
T4:                NOT RUN（未跑 10/30 分钟 soak；C6 无 SMP 镜像）
NOT RUN 硬件:      RP2040、ESP32-P4、ATK、Pico 2 本次未刷写（只做 T1 构建）
```

## ESP32-C6 初版 port 内容

- 构建/镜像：`chip.go` 登记 `esp32c6`；`espimage.go` 增加 `ESPChipC6=13`、
  `ESPFlash8MB40MHz=0x30`、C6 可加载区 `0x40800000..0x40880000` / RTC；
  `build.go` 输出 `tinyos-esp32c6-generic.bin`、`tinyos-ramdisk-esp32c6-generic.bin`
  和 `tinyos-esp32c6-generic-full.bin`；`toscc -target esp32c6` 可用。
- Board：`board/esp32c6-generic`（`board.conf`、`layout.c`、`kernel.ld`、
  `platform.c`、`board_devs.c`、`README.md`）与 `targets/esp32c6-generic.conf`。
- 启动/内存：ROM 从 flash 0 加载 flat 镜像到 `0x40800000`；`layout.c` 用户区上限
  `0x4087c000`，4 KiB grain / 4 KiB stack / 4 KiB guard / 16 KiB stack area。
- 控制台：UART0 `0x60000000`，沿用 ROM 的 115200 8N1（XTAL 40 MHz），轮询/中断 RX
  ring 与 FIFO overrun 恢复。
- 中断/tick：TIMG0 T0 `0x60008000`（XTAL 分频到 1 MHz）经 INTMTX source 51 路由到
  CPU line 2，C6 PLIC `0x20001000` 使能 line 2；UART0 source 43 -> line 3。
  关键点：C6 把路由 line 号作为 `mcause` 低值，`mtvec` 需 vectored mode
  （`trap_vectors | 1`），`mideleg=0`，并在 `mie` 中置 line 位（bit2/bit3）；
  否则 PLIC EIP 挂起但 CPU 不进入 trap。
- Watchdog/flash：关闭 TIMG0 WDT、LP_WDT 并开启 LP super-watchdog auto-feed；
  C6 ROM `esp_rom_spiflash_read/write/erase_sector/config_param` 可用，
  其中 `erase_sector` 参数是 4 KiB 扇区号且确实擦除（与 C3 不同，已用硬件探针
  验证写-擦-读回）；littlefs 位于 flash `0x80000`。
- 时间/复位：SYSTIMER 16 MHz 提供 `plat_now_ns()`（`sleep 5000` 实测 5.30 s 含命令
  开销，对应主机 5.12 s）；`reboot` 写 `LP_AON_SYS_CFG` bit31，
  ROM 日志 `rst:0x3 (LP_SW_HPSYS)`。
- 测试脚本：`scripts/esp-c6/flash.py`、`scripts/esp-c6/accept.py`。

## 实机验证摘要

ESP32-C6 COM11：

```text
python scripts/esp-c6/flash.py -p COM11
-> [ok] prompt after 470 bytes; uptime: 0.290 s (290 ms) tick=1000 Hz cpus=1 cpu=0
python scripts/esp-c6/accept.py -p COM11
-> 27/27 passed
   boot banner/filesystem/prompt, ls, hello, hello_printf, mem, uptime, ps,
   prot rodata/heap/stack/null -> store/load access fault,
   crash -> illegal instruction only kills task, shell survives,
   wfile/cat SPI flash, exec cwd/bare/rm, source script/missing,
   boot script parses, ^C kills cat, reset persists file,
   reboot resets chip (LP_SW_HPSYS), filesystem survives reboot
```

ESP32-C3 COM4 回归（确认新 target/构建分支未影响既有镜像）：

```text
python scripts/esp-c3/flash.py --build -p COM4
-> [ok] prompt after 575 bytes
python scripts/esp-c3/accept.py -p COM4
-> 43/43 passed
```

## T0/T1/T2 结果

- `goc32`、`goc32/internal/native32`、`goc32/internal/as`、`goc32/internal/ld`：
  全部 `go test ./... -count=1` PASS。
- `go build ./...`、`go vet ./...`、`go run ./cmd/tos build -target rv32`、
  `goc32: go run . ../user/hello.c`：PASS。
- `go test ./... -count=1`：仅既有 `TestPinnedToolchainSources` 失败（
  `user/csc|cvm/rcc` 与兄弟目录 `tinyos-script/src` 漂移），本改动未涉及。
  改动的 Go 文件 `gofmt -l` 为空（全树仍存在历史未格式化文件）。
- `go run ./cmd/tos build all`：`all 21 targets built`（新增 `esp32c6-generic`）。
- `go run ./cmd/tos build -config configs/rv32-fsro.conf`：
  `build ok -> build/kernel-rv32.elf`。
- `go run ./cmd/tos build -target esp32c6-generic -config configs/release.conf`：
  build ok。
- QEMU smoke：`rv32`、`rv32smp`、`arm` 均输出 `SMOKE TEST OK`。

## 尚未完成（NOT RUN / 后续）

- C6 板级外设驱动：GPIO/ADC/SPI/I2C/PWM、USB-Serial/JTAG 副控制台、WiFi/BLE。
- C6 XIP（目前全 SRAM 镜像）、flash JEDEC 运行时容量探测
  （`plat_flash_detected_bytes()` 目前返回 0，使用 board.conf 8 MiB）。
- 本次未刷写 Pico 2 / RP2040 / ESP32-P4 / ATK，相关硬件结果为 `NOT RUN`。
- 未跑 T4 soak；C6 初版无 SMP 镜像。
