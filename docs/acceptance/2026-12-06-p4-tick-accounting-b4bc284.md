# ESP32-P4：tick 补记账（不再丢时间）+ 中断等级诊断（2026-12-06）

```text
commit:            b4bc284
change:            plat_timer_tick adds elapsed periods (cap 64) instead of +1;
                   /proc/console exposes mpil histogram and tick_dt/dt_max
baseline:          657ba29 (TX ring); 4d81f36 (docs)
target/config:     esp32p4-generic (default); T0/T1 all targets; T2 QEMU rv32 + rv32smp
board/port/image:  ESP32-P4 devkit; USB-Serial/JTAG COM9; build/tinyos-esp32p4-generic.bin
toolchain:         go 1.27.3, clang 23.1.4, qemu 11.1.3, python 3.14.9
host:              Windows (MSYS2 UCRT64)
T0:                PASS (go build, go vet, go test -count=1 ./...)
T1:                PASS (19/19 targets)
T2:                PASS (rv32, rv32smp smoke; rselftest FAIL pre-existing)
T3:                PASS (measurements + 10 min soak below)
T4:                NOT RUN (not the scheduler/kernel generation gate)
logs:              build/t0-p4-tickacct.log (local)
```

## 测量：MIL=31 不是原因

`/proc/console` 新增 tick 打断时的 `mcause[23:16]` 直方图。持续 `help` 8 s：

```text
mpil0 = 7044    mpil31 = 0    mpilmid = 0
```

对比两种负载（同一镜像）：

```text
echo x (shell 内建, 不 exec)   1002 Hz
help   (每次 exec /bin/tools)   882 Hz
tick_dt_max                     13,575,421  (~42 ms)
```

结论：exec 从 SPI flash 读程序时有一段约 42 ms 的关中断；原 tick 在延迟后
从 `now` 重新计时，每次停顿都永久丢时间。

## 修改与结果

`plat_timer_tick` 按 `mtime` 实际经过的周期数累加 `tick_count`（上限 64）。
sleep 是 deadline 语义（`wake_tick = plat_ticks() + n`），补记账安全。

```text
help 8 s loop        882 -> 1000 Hz
sleep 1000           1.001 s wall
echo x               1007 Hz
idle                 1008 Hz
10 min soak          3060 rounds, 0 failures, drop 0
                     uptime 563 s / 573 s wall  (was 419 / 573)
```

## 结论与边界

- 时间/超时不再随 exec 的 flash 停顿漂移；soak 中 uptime 与墙钟一致到 ~98%。
- exec 的 42 ms 关中断本身仍在：调度器在那段时间无法抢占，这是临界区的物理
  限制；下一步可以把 flash 读切成小块（或减小 exec 的持锁范围）。
- `/proc/console` 多出的 `mpil0/mpil31/mpilmid` 与 `tick_dt/tick_dt_max`
  是常驻诊断。
- 只跑了 P4 真机；其它板 `NOT RUN`（改动只在 P4 board 文件与 procfs 的诊断行）。
