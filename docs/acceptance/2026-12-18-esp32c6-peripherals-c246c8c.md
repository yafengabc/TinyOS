# ESP32-C6 ADC/SPI/I2C/PWM/USB 移植与 ESP32 公共驱动抽取（2026-12-18）

```text
commit:            c246c8c
baseline:          1f72161
target/config:     esp32c6-generic（RV32IMAC，XIP，kernel SRAM 48 KiB，tasks 432 KiB）
board/port:        ESP32-C6 QFN40 rev0.1，8 MiB flash，CH343 UART0（COM11）
T0:                PASS：go build/vet、tos build -target rv32、goc32/native32 测试通过；
                   完整 go test ./... 仍只有既有 TestPinnedToolchainSources 失败
T1:                PASS：go run ./cmd/tos build all -> all 21 targets built
T2:                PASS：QEMU smoke rv32/rv32smp/arm -> SMOKE TEST OK；
                   smoke --expect arm/rv32 -> SMOKE TEST OK；
                   scripts/soak.py --cycles 3 -> 3/3 targets passed
T3:                PASS：ESP32-C6 COM11 accept.py 44/44；ESP32-C3 COM4 回归 43/43
                   + C3 手工 SPI loopback / I2C scan / PWM / ADC；P4 仅构建（无板）
T4:                PASS：ESP32-C6 COM11 10 分钟 soak，165 cycles / 602 s，
                   heap used 0，peak 3376，tasks max 1 (sh)，resets 0，errors 0；
                   30 分钟 gate NOT RUN
NOT RUN 硬件:      USJ 主机侧回环（本机只枚举 CH343 COM11，未见原生 USB VID 303A）；
                   P4/RP2040/ATK/Pico 2 未刷写；WiFi/BLE 未移植
```

## 本提交内容

- **C6 外设**：ADC1（GPIO0..6，7 通道，12 bit，12 dB 衰减）、SPI2（GPIO4/5/2，
  模式 0..3，mode 4 内部 loopback）、I2C（GPIO6/7 位翻转 master）、LEDC PWM
  （6 通道 / 4 定时器，GPIO0..23 除去 USB 12/13 与 UART0 16/17）、
  USB-Serial/JTAG 副控制台接线（`0x6000F000`，中断源 48 -> CPU line 4，
  通过 `console_sink` 与 UART0 并存）。
- **驱动分层**：协议核心与芯片后端分离：
  - `drivers/i2c/bitbang/i2c.c`：C3/C6/P4 共用位翻转 I2C；
  - `drivers/spi/gpspi/spi.c` + `drivers/spi/esp32c3|c6|p4/gpspi_hw.c`：
    共用 GP-SPI 分块收发/CS/矩阵路由，后端只给基址、时钟、字序；
  - `drivers/pwm/ledc/pwm.c` + `drivers/pwm/esp32c3|c6|p4/ledc_hw.c`：
    共用 LEDC 分频/分辨率/占空比/通道逻辑，后端只给寄存器布局和时钟复位；
  - ADC 三条路径硬件差异大，保留芯片驱动
    `drivers/adc/esp32c3|c6|p4/adc.c`，共用 `plat_adc_*`、`/dev/adcN`、`adc` 命令。
  - 板级只在 `board/<board>/board_internal.h` 定义引脚/矩阵宏
    （`TOS_I2C_*`、`TOS_SPI_*`、`TOS_GPIO_FUNC_*`、`TOS_PWM_PIN_OK`、
    `TOS_ADC_FIRST_GPIO`）并在 `board_devs.c` 描述设备表。
- **C6 ADC 关键修复**（均在本板实测确认）：
  - 复位后 modem APB/I2C/LP-APB 时钟 gate 关闭：先写 PMU ICG code/map 并
    IMM 触发，再开 FE_APB/FE_80M；
  - SAR 模拟前端需 PLL_F80M：通过内部 regI2C 启动 480 MHz BBPLL；
    同时打开 `PMU_HP_ACTIVE_BIAS.XPD_BIAS` 并按 `pmu_init` 默认值接管
    `HP_REGULATOR0`；
  - SAR 电源必须用软件 `XPD_SAR_FORCE=3` 强制且 `saradc2_pwdet_drv`
    （CTRL bit29）保持 0；经 PWDET 强制时转换恒定饱和在 4081；
  - 自校准用 channel 0xF + `ENCAL_GND=1` 扫描 12-bit `INITIAL_CODE`，
    写入 regI2C slave `0x69` 的 HIGH/LOW 寄存器；校准后 `GPIO4` 输出 0 时
    raw=0，输出 1 时 raw≈3329，浮空≈1024。
- **C6 外设实测**：
  - `/proc/dev` 列出 `adc0..adc6`、`spi0`、`i2c0`、`pwm0`、`usb0`；
  - `spi loopback 0 1000000` -> sent/recv `55 aa 00 ff`，`internal loopback ok`；
  - `spi send 0 -1 1000000 hello` -> sent 5 bytes；
  - `i2c scan 0` -> 扫描完成，0 device；
  - `pwm 10 1000 50` / `pwm 10 off` 成功，`pwm 12 1000 50` 被拒；
  - `cat /dev/adc0` 返回数字 raw code。
- **C3 公共驱动回归实测（COM4）**：
  - `accept.py` 43/43；
  - `spi loopback 0 1000000` -> sent/recv `55 aa 00 ff`（C3 原先无内部回环）；
  - `i2c scan 0` 完成；`pwm 10 1000 50`/`off` 成功、`pwm 11` 被拒；
  - `adc` -> 5 channels，12 bits，GPIO0..4 有读数。
- **USJ 未验证项**：驱动已按 C3/P4 同一共享 USJ 与 `console_sink` 接线，
  UART0 控制台正常；但测试主机未枚举到 ESP32-C6 原生 USB（仅 CH343 COM11），
  因此 `usb0` 主机侧读写回环 **NOT RUN**，不是通过。

## 证据（本机日志，不入 git）

```text
build/testlogs/t0-build-shared.log / t0-vet-shared.log / t0-test-shared.log
build/testlogs/t1-all-final.log          -> all 21 targets built
build/testlogs/t2-smoke-*-shared.log     -> SMOKE TEST OK
build/testlogs/t2-soak-shared.log        -> 3/3 targets passed
build/testlogs/accept-c6-shared.log      -> 44/44 passed
build/testlogs/accept-c3-drivers.log     -> 43/43 passed
build/testlogs/t4-soak-shared.log        -> 165 cycles in 602s, resets 0, errors 0
build/soak-esp32c6-generic-20261218-215144.log / .csv
```

```bash
go run ./cmd/tos build all
python scripts/esp-c6/flash.py -p COM11
python scripts/esp-c6/accept.py -p COM11
python scripts/esp-c6/soak.py -p COM11 --minutes 10
python scripts/esp-c3/flash.py -p COM4
python scripts/esp-c3/accept.py -p COM4
```
