# ESP32-P4 控制台：放大 USJ IN 等待，消除丢字节（2026-12-06）

```text
commit:            66ecc4e
change:            board/esp32p4-generic: USJ_WAIT_SPINS 2000 -> 8000 (~8 full-speed frames)
baseline:          040edca (console alive; occasional dropped byte)
target/config:     esp32p4-generic (default); T0/T1 all targets; T2 QEMU rv32 + rv32smp
board/port/image:  ESP32-P4 devkit; USB-Serial/JTAG COM9; build/tinyos-esp32p4-generic.bin
toolchain:         go 1.27.3, clang 23.1.4, qemu 11.1.3, python 3.14.9
host:              Windows (MSYS2 UCRT64)
T0:                PASS (go build, go vet, go test -count=1 ./...)
T1:                PASS (19/19 targets)
T2:                PASS (rv32, rv32smp smoke, both "SMOKE TEST OK")
T3:                PASS (accounting below)
T4:                NOT RUN (board console timing change, no soak)
logs:              build/t0-console-wait.log (local)
```

## 测量方法

`/proc/console` 在命令前后各读一次：

```text
offered = wr(after) - wr(before) - (读取自身已到达主机的字节数)
received = 命令实际收到的字节数
```

## 结果

基线（`USJ_WAIT_SPINS=2000`），3 次 `ls /`：

```text
run0 offered=109 received=109 lost=0 drop_delta=0
run1 offered=109 received=109 lost=0 drop_delta=0
run2 offered=109 received=108 lost=1 drop_delta=1 busy_delta=1
     text: "de/  proc/  bin/ ..."      <- dev/ 丢了 v
```

修改后（8000，约 8 个 1 ms 帧），10 次 `ls /` + 5 次 `help`：

```text
ls   total_lost over 10 runs: 0
help run0..4: offered=1962 received=1962 lost=0 drop_delta=0
END: drop 0, tick 73662 (started at 75)
```

P4 功能回归（同一镜像）：`echo hi`、`sleep 500`、`cat /proc/uptime`、
`cat /p5.txt`、`dd if=/p5.bin bs=4096 count=32`（pattern verified）全部通过。

## 结论与边界

- 丢字节确实发生在 `usj_putc` 的有界等待：`drop`/`busy` 与丢失字节数一一对应。
- 8000 次等待覆盖 8 个全速帧，本轮所有对账 offered == received。
- 代价：端点真正卡死时每字节最多等 8 ms 再 `usj_unwedge`/drop，2 KB 写
  仍会结束。长期方案是 C3 的 TX ring + `SERIAL_IN_EMPTY` 中断，任务上下文
  完全不碰 FIFO（见 `docs/OPEN-ITEMS.md` §40 补充）。
- 只跑了 P4 真机；RP2350/RP2040/C3 真机本次 `NOT RUN`（改动只在
  `board/esp32p4-generic/platform.c`，T1/T2 覆盖其它目标）。
