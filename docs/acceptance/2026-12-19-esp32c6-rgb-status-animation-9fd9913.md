# ESP32-C6 RGB LED 状态动画：空闲呼吸、串口传输闪红灯（2026-12-19）

```text
commit:            9fd9913
change:            默认状态动画：空闲时蓝色/青色呼吸（3 s 周期）；UART0/USJ
                   TX/RX 有字节时约 5 Hz 红色闪烁，最后一字节后保持 200 ms；
                   1 kHz tick 内分频到约 30 Hz 刷新且仅颜色变化时发帧。
                   手动 rgb / 写 /dev/rgb0 暂停动画；新增 LED write "auto" 与
                   `rgb auto` 恢复动画。共享 kernel 增加弱 plat_led_auto()。
baseline:          68b92dc
target/config:     esp32c6-generic 默认（XIP，160 MHz，heap 15k，max_procs 16）
board/port/image:  ESP32-C6 QFN40 rev0.1，8 MiB flash，COM11 CH343 UART0
                   build/tinyos-esp32c6-generic.bin         SHA256 977238F413038FDF3758F23B82A6780A34AD149E7FEA44E26430DD511C833BCC
                   build/tinyos-ramdisk-esp32c6-generic.bin SHA256 D1F23259FC07094C156E0C56933D9F553223D2280BB6F336268B464D90AA6D98
                   build/tinyos-esp32c6-generic-full.bin    SHA256 6E0FDFA4D34FA016438FE77E60549F72ADCB23B89FF1A8EEC8FCF88805C8318D
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4；python 3.14.9；esptool 5.6.0
host:              Windows 11 / PowerShell
T0:                PASS：go build ./...、go vet ./...、go test ./... -count=1
                   全绿（skip=5 与基线一致）；toscc hello / rgb 样例编译通过；
                   既有 gofmt 漂移 24 个 Go 文件（本次未改 .go）
T1:                PASS：go run ./cmd/tos build all -> all 21 targets built
T2:                PASS：QEMU smoke rv32/rv32smp/arm SMOKE TEST OK；
                   prot stack -expect arm/rv32 2/2；soak --cycles 3 -> 3/3
T3:                PASS（ESP32-C6 COM11 实测）：
                   - 空闲时目视蓝色/青色缓慢呼吸（3 s 周期）；
                   - 后台持续 45 s 发送 156 条 echo 命令期间目视约 5 Hz
                     红灯闪烁；停止后 200 ms 再回到呼吸；
                   - rgb red -> /dev/rgb0 读 1；rgb auto 恢复动画；
                     rgb off -> 0；人工覆盖与恢复命令均无错误；
                   - 刷最终镜像后 accept.py -p COM11 -> 48/48
T4:                NOT RUN（单核 C6 不在 T4 SMP 策略内）；额外 2 分钟 C6 soak：
                   PASS 52 cycles / 122 s，0 errors / 0 resets，heap peak 3640，
                   tasks max 1
logs:              build/testlogs/ledfx-go-test.log、
                   ledfx-t1-build-all.log、ledfx-t2-smoke-*.log、
                   ledfx-t2-expect-*.log、ledfx-t2-soak.log、
                   ledfx-c6-final-build.log、ledfx-c6-final-flash.log、
                   ledfx-c6-final-accept.log、ledfx-c6-soak-2min.log、
                   ledfx-toscc-*.log（原始日志仅本机）
```

## 本提交内容

- `board/esp32c6-generic/board_devs.c`：
  - 状态机：`c6_led_tick()` 每 tick 运行，33 tick 刷新一帧；空闲算
    smoothstep 呼吸曲线（R=0，G=level/2，B=level，3 s 周期）；
    收到 `led_activity` 后 200 ms 内以 `led_ms / 99 ms` 奇偶闪 `0xFF0000`
    / 0；颜色未变不重发 WS2812 帧；
  - `ws_send(pixel)` 改为参数传像素，避免 tick 与手动写入竞争全局变量；
  - `plat_led_rgb()` 置 `led_manual` 暂停动画，新增 `plat_led_auto()`
    清零状态恢复动画；导出 `c6_led_activity()` / `c6_led_tick()`。
- `board/esp32c6-generic/platform.c`：
  - UART0 TX、UART0 RX drain、USJ TX、USJ RX 调用 `c6_led_activity()`；
  - `plat_timer_tick()` 末调用 `c6_led_tick()`（在清 SYSTIMER pending 后）。
- `kernel/hwdev.c` / `hwdev.h`：新增弱符号 `plat_led_auto()`，LED 设备
  `write()` 接受精确单词 `auto`（仅同时实现该 hook 的板生效）。
- `user/rgb.c`：支持 `rgb auto`（写 4 字节 "auto"）；其他颜色仍写 6 位
  十六进制；帮助/用法更新。
- `board/esp32c6-generic/README.md`：记录动画行为、手动覆盖与 `rgb auto`。

## 执行命令

```sh
go build ./...
go vet ./...
go run ./cmd/tos build -target rv32
go test ./... -count=1 -v
cd goc32 && go run . ../user/hello.c -o ../build/toscc-hello.tos
cd goc32 && go run . ../user/rgb.c -o ../build/toscc-rgb.tos
go run ./cmd/tos build all
go run ./cmd/tos build -target esp32c6-generic
python scripts/esp-c6/flash.py -p COM11 --full
python scripts/esp-c6/accept.py -p COM11
python scripts/esp-c6/soak.py -p COM11 --minutes 2
go run ./cmd/tostest smoke -target rv32 -commands "ps, ls /bin | wc, cat /proc/execfmt, piperace, prot stack, deep 3, rselftest" -commandwait-ms 15000
go run ./cmd/tostest smoke -target rv32smp -commands "ps, ls /bin | wc, cat /proc/execfmt, piperace, prot stack, deep 3, rselftest" -commandwait-ms 15000
go run ./cmd/tostest smoke -target arm -commands "ps, ls /bin | wc, cat /proc/execfmt, piperace, prot stack, deep 3, rselftest" -commandwait-ms 15000
go run ./cmd/tostest smoke -target arm -commands "prot stack, echo after" -commandwait-ms 4000 -expect MemManage
go run ./cmd/tostest smoke -target rv32 -commands "prot stack, echo after" -commandwait-ms 4000 -expect "store access fault"
python scripts/soak.py --cycles 3 --targets rv32,rv32smp,arm
```

## 未测 / 说明

- 呼吸/闪红颜色与节奏为人工目视确认；脚本只能验证命令、设备节点、
  accept 回归和 soak，无法自动测光色。
- 动画刷新在 tick ISR 中执行，每帧约 350 us、约 30 Hz 更新；手动/关闭
  半周期不重发帧。本轮 2 分钟 soak 与 accept 48/48 未观察到 UART/USB
  异常，但未重跑原生 USB CDC COM12 的 `xfer`（COM12 当前未枚举，见 §58）。
- C3/P4 的 `plat_led_auto()` 是弱默认返回值 -1（无动画）；其它板本轮只做
  T1 编译验证，硬件 **NOT RUN**，见 `docs/OPEN-ITEMS.md` §61。
