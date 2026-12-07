# ESP32-P4：flash 复位后的 0.5x 时钟修复（2026-12-07）

```text
commit:            8bbfc55
change:            p4_cpu_to_320() 把分频值和 reg_soc_clk_div_update 分成
                   两次 store（先分频，再单独 pulse）
baseline:          2c42064（控制台救援；flash 后启动 0.5x）
target/config:     esp32p4-generic
board/port/image:  ESP32-P4 devkit rev v3.2；USB-Serial/JTAG COM9；
                   build/tinyos-esp32p4-generic.bin
toolchain:         go 1.27.3, clang 23.1.4, qemu 11.1.3, python 3.14.9
host:              Windows (MSYS2 UCRT64)
T0:                PASS（go build / go vet / go test -count=1 ./...；skips 0）
T1:                PASS（20/20 targets）
T2:                PASS（smoke 3/3 + 两条 -expect + soak 3/3）
T3:                PASS（P4 COM9，见下）
T4:                NOT RUN
logs:              本地 build/testlogs/go-test-4.log、build-all-4.log、
                   smoke4-*.log、soak-4.log
```

## 根因

`p4_cpu_to_320()` 原来这样写：

```c
c0 = (c0 & ~(0xFFu << 5)) | (0u << 5);   /* cpu divider 1 */
c0 |= (1u << 4);                         /* apply dividers */
*reg(HP_SYS_CLKRST_BASE + 0x04u) = c0;
```

`SYS_SW_RST` 之后启动时，分频字段已经是 0（上一个应用设过），这次 store
不生效：回读 `c0 = 0`（CPU/1），实际仍是 CPLL/2 = 160 MHz。
`P4_TIMER_HZ = 320 MHz` 的换算于是变成 0.5x——所有 uptime/sleep 语义都慢
一倍。

## falsification（OpenOCD，同一启动）

```text
读 0x500e6004 = 0x0（字段本来就是 CPU/1）
写 0x500e6004 = 0x0（分频，无变化）
写 0x500e6004 = 0x10（只写更新位）
  -> uptime 立刻从 0.50x 变 1.00x
```

字段值不是问题，是“更新位必须晚于分频值”的时序。

## 修复

分频值先写一次，再单独写一次 `c0 | bit4`。

## 实测（P4 rev v3.2，COM9）

```text
修复前（2c42064，flash 后启动）: rate 0.50x（10.3 s 墙钟 +5.15 s）
修复后（flash 后启动）:
  rate 1.00x（u1 4.99 -> u2 15.29，10.3 s 墙钟）
  sleep 1000 = 1.095 s 墙钟
  /proc/console tick_dt 320250（reload 320000，1 kHz）
```

之前卡片上的 1x 读数是 POR 启动（分频字段是 2，字段变化 + 同一次 store
恰好生效）；flash 复位（`SYS_SW_RST`）之后的启动是 0.5x。两条路径现在都
走两步写。

## 未跑 / 已知

- T4 soak：`NOT RUN`。
- 360/400 MHz 仍需要 CPLL 模拟校准（`regi2c`），不在本次范围。
- 持续输出时 tick 会降到约 591 Hz（MIL=31 抢占），与本次无关。
