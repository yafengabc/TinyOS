# ESP32-P4：轮询 idle + 控制台自动重枚举（2026-12-08）

```text
commit:            05acf8b
change:            plat_idle_spin()（P4 不睡、轮询）；idle 钩子排 TX/清 latch/
                   唤醒读者；IN fifo 卡 2 s 自动 D+ 重枚举
baseline:          c069634（SYSTIMER tick，34/34）
target/config:     esp32p4-generic（默认构建）
board/port/image:  ESP32-P4 devkit rev v3.2；USB-Serial/JTAG COM9；
                   build/tinyos-esp32p4-generic.bin
toolchain:         go 1.27.3, clang 23.1.4, qemu 11.1.3, python 3.14.9
host:              Windows (MSYS2 UCRT64)
T0:                PASS（go build / go vet / go test -count=1；skips 0）
T1:                PASS（20/20）
T2:                smoke 3/3 PASS；两条 -expect PASS；soak rv32smp/arm PASS，
                   rv32 报 0/1（见下，基线同样失败）
T3:                PASS（P4 COM9：accept.py 34/34 + 自动重枚举实测）
T4:                NOT RUN
logs:              本地 build/testlogs/go-test-autorescue.log、
                   build-all-autorescue.log、smoke-autorescue-*.log、
                   p4-accept-autorescue2.log、soak-rv32-baseline.log
```

## 依据

停顿后连续 6 次 PC 采样都在 `plat_cpu_idle` 的 `wfi` 之后，系统永远睡在
wfi 里（SYSTIMER raw 仍 pending）。之前的“idle 轮询兜底”每次进 idle 只跑
一次，被 wfi 挡在后面，所以无效。

## 改动

- `plat_idle_spin()`：弱默认 0（继续 `wfi`）；P4 返回 1（持续轮询）。
- P4 `plat_flash_park_poll()`：排空 USB TX 环、清 USB latch（否则主机下
  一个包被 NAK）、`process_console_kick()`。
- 同一钩子里：IN fifo 连续 2 s 不 free → 拉低 D+ 50 ms 再恢复（自动重枚举，
  不依赖 tick）。

## 实测

```text
piperace 3 1 停顿后: g_usj_rescue_n = 1, EP1_CONF = 0x2
accept.py: 34/34
```

设备侧自己恢复了（不再需要 JTAG/rescue.py）。Windows usbser 在设备主动
重枚举后仍可能需要重启“USB 串行设备”或拔插一次，这是既有已知限制；内核
和文件系统不受影响。

## 代价 / 已知

- P4 的 idle 变成自旋（功耗更高）；后续可改成“target 过期才自旋”。
- 主机暂停读数 >2 s 且有输出挂着会触发一次重枚举（端口断一下）。
- T4 soak：`NOT RUN`。
- ESP32-C3 硬件：T3 `NOT RUN`（无 COM4）。
- 本机 `soak.py --targets rv32` 报 `0/1`：smoke 本身打印
  `SMOKE TEST OK`，失败在“命令没回提示符/free 报告解析”。把本改动 stash
  后用基线重跑 rv32 soak，结果完全相同，与本改动无关；已记入
  `docs/OPEN-ITEMS.md`。
