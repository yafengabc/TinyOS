# toscc RP2350（RV32 / ARM）多平台测试与 ESP32-C6 阻塞记录（2026-12-18）

```text
tested commit:      410e11e（toscc c.jal/c.j 松弛验收卡 HEAD；本次未改代码）
platforms:
  - Raspberry Pi Pico 2 / RP2350，Hazard3 RV32IMAC SMP @150 MHz，rpi-pico2-rv32-smp
  - Raspberry Pi Pico 2 / RP2350，Cortex-M33 Thumb-2 SMP @150 MHz，rpi-pico2-smp
  - ESP32-C3-MINI-1 COM4（既有 C3 验证环境，未重复刷写）
  - ESP32-C6 COM11（识别到芯片，但仓库无 esp32c6 target，NOT RUN）
ports:              Pico 2 USB CDC COM10（2e8a:000a）；C3 COM4；C6 CH343 COM11
host:               Windows 11 / PowerShell；python serial + tos deploy
logs:               build/testlogs/toscc-rp2350-*.log,
                    build/testlogs/rp2350-*-accept33.log,
                    build/testlogs/rp2350-arm-flash.log
```

## 1. RP2350 Hazard3 RV32（rpi-pico2-rv32-smp）

- 固件先在旧镜像上跑通后，用当前 `410e11e` 重新构建
  `build/tinyos-rpi-pico2-rv32-smp.uf2` 并恢复刷入；测试结束后板子保持该
  RV32 SMP 镜像运行。
- `toscc -target rv32` 编译的 `bench_fair.c`、`diff_const.c`、`diff_misc.c`
  经 `tos deploy -port COM10` 上传到 `/tests/toscc_*` 并在板执行。
- 默认 `fair` 3 轮（校验和与 C3/clang 完全一致）：fib 13、loop 118-124、
  array 210-223、div 423-424、chase 178-179、switch 212 ms。
- `-Oz` `fair` 3 轮（校验和一致）：fib 14、loop 150、array 291-308、
  div 424-449、chase 198-210、switch 212-225 ms（首轮有波动）。
- `diff_const.c` 输出 `-985298610 / 2069347489 / -390901964` + `diff ok`；
  `diff_misc.c` 输出 `7313 2368 -1043735301 124819 -1573866608 14165` + `misc ok`，
  全部与 C3/clang 一致。证明本次 RV32C / 链接松弛 / ELF trim 代码在
  Hazard3 RV32 上可正确执行。
- `accept33.py --image rpi-pico2-rv32-smp --no-flash -p COM10 --dtr`：
  **17 项运行时检查全部 PASS**（df、ps、prot×5、deep、stk、smpbench 1.91x、
  smp workers、csc/rvm/rcc cover）；3 项 boot banner 检查因 `--no-flash` 且
  仅连接 USB CDC、未捕获上电早期 UART/CDC trace 而未能通过（NOT VERIFIED，
  不把本次当作 20/20 关门证据）。

## 2. RP2350 Cortex-M33 ARM（rpi-pico2-smp）

- 用当前 HEAD 重新构建 `build/tinyos-rpi-pico2-smp.uf2` 并通过 COM10
  Ctrl-D 进入 BOOTSEL 后刷入；`flash.py --smoke` 刷写成功，shell 启动，
  但脚本在最后 `reboot` 步骤因 CDC 端口消失退出（刷写本身成功）。
- 板级 `cat /proc/cpuinfo`：Cortex-M33 (RP2350) ×2，thumbv8m.main @150 MHz。
- `accept33.py --image rpi-pico2-smp --no-flash -p COM10 --dtr`：
  **17 项运行时检查全部 PASS**（smpbench 2.00x、prot×5、deep、stk、
  csc/rvm/rcc）；boot marker 2 项未采集（NOT VERIFIED）。
- `toscc -target rp2350` 编译的 `bench_fair.c` 3 轮校验和全部一致：
  fib 15、loop 376、array 349、div 1494-1495、chase 421-422、switch 382-383 ms。
- **发现 ARM toscc 后端正确性问题（非本次 RV32 改动路径）**：
  - `toscc -target rp2350` 的 `diff_const.c` 第 1 行 buffer 输出
    `0`（期望 `-985298610`），后两行正确；
  - `diff_misc.c` 输出 `99491 2368 483767086 -492582002 -1573866608 14165`
    （期望 `7313 2368 -1043735301 124819 -1573866608 14165`）；
  - 同一块板、同一编译选项下 clang `-O2` ARM 构建的两个程序输出完全符合
    期望（clang_arm_diff / clang_arm_misc 已上板验证），说明故障在 toscc
    ARM 代码生成而非板级/加载器/ABI；
  - 额外 `arm_probe`（局部数组 + 循环 + 常量有符号除法）第一行输出正确后
    触发 MemManage 异常；基础定点有符号除/模 probe（`arm_probe2`）输出正确。
    最小复现与修复留待后续。

## 3. ESP32-C6（COM11）— NOT RUN

- `esptool --chip esp32c6 -p COM11 chip_id` 识别到
  `ESP32-C6 (QFN40) revision v0.1`（Wi-Fi 6 / BT5 / 802.15.4, 160 MHz）。
- 当前 COM11 运行的是 ESP-IDF/Arduino 示例固件（周期性打印
  `example: Turning the LED ON/OFF!`），不是 TinyOS。
- 仓库内没有 `esp32c6` target / board / driver port（`targets/`、`board/`、
  `drivers/` 均无 ESP32-C6 支持）；`esp32c3-generic` 镜像使用 C3 专用地址/时钟/
  flash 配置，不能安全当作 C6 固件刷写。
- 因此 C6 上的 TinyOS/toscc 测试为 **NOT RUN**；未改写 C6 的现有固件。

## 4. 结论

- **RP2350 Hazard3 RV32：toscc 生成的代码与 diff 校验全部通过**；这是本次
  RV32C / 链接松弛 / ELF trim 改动在非 ESP32-C3 真机上的首个验证证据。
- **RP2350 Cortex-M33 ARM：平台/内核运行时检查通过，bench 校验和通过，
  但 toscc ARM 后端在 diff_const/diff_misc 上存在独立正确性缺陷**；同一
  硬件上的 clang ARM 输出正确，后续应单独修 ARM 后端并加回归。
- **ESP32-C6：当前仓库无 port，无法执行 TinyOS 测试**；已识别芯片并保持
  原固件不变，若需要 C6 支持需新增 board/target/驱动 port 工作。
- 测试后 Pico 2 已恢复为当前构建的 `rpi-pico2-rv32-smp`（COM10）；
  ESP32-C3 COM4 未受影响；Pico 2 `accept33` 的 boot banner 项因仅接 USB CDC
  且未重抓上电早期日志为 `NOT VERIFIED`，不声称通过硬件关门门槛。
