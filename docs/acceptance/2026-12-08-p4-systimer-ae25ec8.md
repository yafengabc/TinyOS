# ESP32-P4：tick 换到 SYSTIMER（2026-12-08）

```text
commit:            ae25ec8
change:            tick 从 machine timer 换到 SYSTIMER（40 MHz，target0/1，
                   line 22；SMP 用 target1/源 54）
baseline:          7e1d9e0（machine timer；34/34）
target/config:     esp32p4-generic 与 esp32p4-smp（默认构建）
board/port/image:  ESP32-P4 devkit rev v3.2；USB-Serial/JTAG COM9；
                   build/tinyos-esp32p4-generic.bin / -smp.bin
toolchain:         go 1.27.3, clang 23.1.4, qemu 11.1.3, python 3.14.9
host:              Windows (MSYS2 UCRT64)
T0:                PASS（go build / go vet / go test -count=1；skips 0）
T1:                PASS（20/20）
T2:                PASS（smoke 3/3 + 两条 -expect + soak 3/3）
T3:                PASS（P4 COM9：单核 34/34；SMP 34/34 + smp）
T4:                NOT RUN
logs:              本地 build/testlogs/go-test-syst2.log、build-all-syst2.log、
                   smoke-syst-*.log、soak-syst.log、p4-accept-syst2.log
```

## 改动

- `SYST_BASE=0x500E2000`：unit0 52 位、target0/1、`INT_ENA/RAW/CLR`。
- `SYST_CONF` 打开 CLK_EN / UNIT0 / TARGET0；SMP 再开 TARGET1。
- 三个必需细节：
  1. `UNIT0_VALUE` 是快照：读前写 `UNIT0_OP.UPDATE` 并等 `VALUE_VALID`，
     否则永远读 0；
  2. 写完 target 必须写 `COMP0_LOAD`/`COMP1_LOAD`，否则比较器不触发；
  3. 外部源映射到 line 7 在本 CLIC 上不投递 → tick 用 **line 22**，
     `plat_irq_is_tick()` 接受它。
- 时钟用 mtime（400 MHz）校准 1 ms 内的 systimer 增量：实测 **40 MHz**，
  `tick_reload = 40000`。
- machine timer 停掉（`mtimecmp` 全 1），避免 cause 7 双源；mtime 只留作
  延时/诊断。
- `p4_timer_reready()` 重写 line 22 + USB line 21 + 重装 target。
- SMP：hart0 target0/源 53，hart1 target1/源 54 + core1 INTMTX（0x500D6800）。

## 实测

```text
sleep 1000           1.021 s 墙钟
accept.py（单核）    34/34
accept.py（SMP）     34/34
smp                  两 worker 各 ~53k blocks / 800 ms
reboot 之后          core1 正常，tick 1 kHz
```

## `piperace 3 1` 停顿的新证据

换 SYSTIMER 后仍停顿，但状态可定性：

```text
PC = plat_cpu_idle, mstatus.MIE = 1
SYSTIMER INT_RAW = 1（pending）, INT_ENA = 1
INTMTX 源 53 -> line 22 = 22
```

即**定时源、计数、比较都正常且 pending，丢的是 CLIC 的投递**。在 idle 里
重写 line（`plat_flash_park_poll`）无效、只失效 ICACHE_0 无效，两者已回退。
下一步查 CLIC line 使能在 exec 负载下为何丢失，而不是继续换定时源。

## 未跑 / 已知

- T4 soak：`NOT RUN`。
- ESP32-C3 硬件：T3 `NOT RUN`（无 COM4）。
- `piperace` ≥3 对仍不进验收；现场恢复仍以 JTAG `reset` + `resume` 为准。
