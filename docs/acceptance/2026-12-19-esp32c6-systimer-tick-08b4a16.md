# ESP32-C6 内核 tick 改用 SYSTIMER target0（2026-12-19）

```text
commit:            08b4a16
change:            board/esp32c6-generic/platform.c：tick 从 TIMG0 T0 报警
                   改为 SYSTIMER target0 周期模式（unit0，16 MHz，period=16000
                   = 1 kHz，source 57 经 INTMTX/PLIC 送 CPU line 2）；ISR 只清
                   target0 pending；同步更新 board README 与 accept.py 说明
baseline:          21f7228
target/config:     esp32c6-generic 默认（XIP，160 MHz，heap 15k，max_procs 16）
board/port/image:  ESP32-C6 QFN40 rev0.1，8 MiB flash，COM11 CH343 UART0
                   build/tinyos-esp32c6-generic.bin SHA256
                   9FCC2C99AAD2BAA07C25AF1AB25A60C47128632E52B663CEA073F825C976D92F
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4；python 3.14.9；esptool 5.6.0
host:              Windows 11 / PowerShell
T0:                PASS：go build ./...、go vet ./...、go test ./... -count=1
                   全绿（skip=5 与基线一致）；toscc hello 样例编译通过；
                   既有 gofmt 漂移 24 个 Go 文件（本次未改 .go）
T1:                PASS：go run ./cmd/tos build all -> all 21 targets built
T2:                PASS：QEMU smoke rv32/rv32smp/arm SMOKE TEST OK；
                   prot stack -expect arm/rv32 2/2；soak --cycles 3 -> 3/3
T3:                PASS（ESP32-C6 COM11 实测）：
                   - 启动 `tick self-check: 1 tick(s) after boot`；
                   - `uptime`/`cat /proc/uptime` 正常推进，tick=1000 Hz；
                   - 主机计时 `sleep 1000` 约 1.05 s（含 ~50 ms 命令开销）、
                     `sleep 5000` 约 5.06 s；
                   - accept.py -p COM11 -> 48/48
T4:                PASS（补充证据，非 SMP 策略必需）：C6 10 分钟 soak ->
                   262 cycles / 601 s，0 errors / 0 resets，heap used 全 0，
                   peak 3640，tasks max 1
logs:              build/testlogs/systick-go-test.log、
                   systick-t1-build-all.log、systick-t2-smoke-*.log、
                   systick-t2-expect-*.log、systick-t2-soak.log、
                   systick-c6-final-build.log、systick-c6-final-flash.log、
                   systick-c6-final-accept.log、systick-c6-soak-10min.log、
                   systick-toscc-hello.log（原始日志仅本机）
```

## 本提交内容

- `board/esp32c6-generic/platform.c`：
  - 去掉 TIMG0 T0 报警装载与 ISR 重装；保留 TIMG0 WDT 清除代码；
  - SYSTIMER 单元0（固定 16 MHz = 40 MHz XTAL / 2.5）兼作
    `plat_now_ns()` 时基与 tick 周期源，target0 周期模式自动重载；
  - 目标周期 `16000000 / hz`（1000 Hz → 16000），`TARGET0` 中断源 57
    经 INTMTX 路由到 CPU line 2，PLIC 使能该 line；
  - 初始化顺序与 ESP-IDF HAL 一致：先使能计数器 → 写 target0 周期配置 →
    `COMP0_LOAD` → 清 pending/开 target 中断 → 最后置
    `TARGET0_WORK_EN`；此前先开 target0 再写周期导致 tick 不触发、shell
    无响应，调换顺序后正常。
- `board/esp32c6-generic/README.md`、`scripts/esp-c6/accept.py`：
  文档与检查说明同步为 SYSTIMER tick。
- CLINT 备用路径本轮未实现（本次按“systimer 或 clint”选择已有时基
  SYSTIMER 的 target0，避免再引入一套计数器时钟假设）。

## 执行命令

```sh
go build ./...
go vet ./...
go run ./cmd/tos build -target rv32
go test ./... -count=1 -v
cd goc32 && go run . ../user/hello.c -o ../build/toscc-hello.tos
go run ./cmd/tos build all
go run ./cmd/tos build -target esp32c6-generic
python scripts/esp-c6/flash.py -p COM11 --keep-fs
python scripts/esp-c6/accept.py -p COM11
python scripts/esp-c6/soak.py -p COM11 --minutes 10
go run ./cmd/tostest smoke -target rv32 -commands "ps, ls /bin | wc, cat /proc/execfmt, piperace, prot stack, deep 3, rselftest" -commandwait-ms 15000
go run ./cmd/tostest smoke -target rv32smp -commands "ps, ls /bin | wc, cat /proc/execfmt, piperace, prot stack, deep 3, rselftest" -commandwait-ms 15000
go run ./cmd/tostest smoke -target arm -commands "ps, ls /bin | wc, cat /proc/execfmt, piperace, prot stack, deep 3, rselftest" -commandwait-ms 15000
go run ./cmd/tostest smoke -target arm -commands "prot stack, echo after" -commandwait-ms 4000 -expect MemManage
go run ./cmd/tostest smoke -target rv32 -commands "prot stack, echo after" -commandwait-ms 4000 -expect "store access fault"
python scripts/soak.py --cycles 3 --targets rv32,rv32smp,arm
```

## 未测 / 说明

- CLINT 计时路径未改、未测（本轮选择了 SYSTIMER；两者不是同时验证）。
- 其它硬件板（C3/P4/RP2040/RP2350/ATK/Pico 2）未刷写；本次只改 C6 board
  的 SYSTIMER/TIMG0 实现，其余目标只做 T1 编译验证。阻塞/说明见
  `docs/OPEN-ITEMS.md` §60。
