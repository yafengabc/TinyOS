# CDC 控制台后端收敛：TX/RX 环共用（2026-12-02）

```text
commits:           d5ff324 共享 TX ring + host harness
                   a8c0ed0 RP2350 / RP2040 改用共享 TX ring
                   d9d2ac4 RP2350 RV32 改用共享 TX ring（容量与 ARM 统一为 1023 B）
                   bf1e492 RP2350 / RP2040 改用共享 RX queue
baseline:          a4072ee（见 2026-12-02-cdc-console-unify-baseline-a4072ee.md）
target/config:     build all 默认（18/18）；host harness；C3 默认镜像
board/port/image:  QEMU x86/rv32/rv32smp/arm；ESP32-C3 CH343 COM4
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4；QEMU 11.1.3
host:              Windows / PowerShell
T0:                PASS — vet 无输出；go test -count=1 ./... 全绿（含新 cdc_ring harness）
T1:                PASS — build all 18/18
T2:                PASS — smoke x86/rv32/rv32smp/arm；soak 3/3
T3:                C3 accept 42/42（COM4）；ATK / Pico 2 / RP2040 板侧 `NOT RUN`（见 §4）
T4:                NOT RUN（不改调度/负载）
```

## 1. 改了什么

| 文件 | 变化 |
|---|---|
| `drivers/usb/cdc_tx_ring.h` | 新增：1024 字节环、预留 1 槽、满丢新、`clear()`、ARM `dmb` / 其它仅编译屏障 |
| `drivers/usb/cdc_rx_ring.h` | 新增：256 字节完成字节队列，满时把字节留在 TinyUSB，不丢 |
| `internal/build/testdata/cdc_ring_harness.c` | 新增 host 契约测试：预留槽、满丢新、跨 wrap 顺序、`clear`、20k 次 put/pop 对模型队列 |
| `internal/build/hosttests_test.go` | 把 harness 纳入 T0 |
| `internal/build/build.go` | `drivers/usb` 进 include path（只有 RP2 板会包含那两个头） |
| `drivers/usb/rp2350`、`rp2040`、`rp2350rv` | 删掉各自的 ring 实现，改用共享头 |

三个端口现在只有一份缓冲策略。**故意没有合并的部分**：pads/clock、序列号来源（OTP vs
chip id）、boot 等待、IRQ 方式（NVIC / XH3IRQ / poll）、以及 RV32 直接读 TinyUSB、
不设 RX 队列的设计。这些差异是芯片/板级的，不是为了“看起来一致”而抹平的。

## 2. 行为变化

- **RP2350 ARM、RP2040**：无变化。两边的环本来就是这一套语义，链接后镜像尺寸逐字节相同
  （`rpi-pico2-smp` 198516、`rpi-pico-smp` 257152）。
- **RP2350 RV32**：ring 可用容量从 1024 B 变成 1023 B（与 ARM 相同的预留槽规则），
  `rpi-pico2-rv32-smp` 的 ELF 小 16 B（217892 → 217876）。这是刻意的统一，单独提交说明。

## 3. 命令与结果

```sh
go vet ./...                                           # 无输出
go test -count=1 ./...                                 # 全 PASS（cdc_ring harness 在内）
go run ./cmd/tos build all                             # all 18 targets built
go run ./cmd/tostest smoke -target x86|rv32|rv32smp|arm ...   # 4/4
python scripts/soak.py --cycles 3 --targets rv32,rv32smp,arm  # 3/3
python scripts/esp-c3/flash.py --full -p COM4 && python scripts/esp-c3/accept.py -p COM4
                                                       # 42/42 passed
```

## 4. 板侧还需要什么（`NOT RUN`）

改动落在 RP2350（ARM/RV32）与 RP2040 的 CDC 控制台路径上，C3 的 USJ 不受影响。建议：

| 板 | 最小检查 |
|---|---|
| ATK `-smp` / `-rv32-smp` | `accept33 --no-flash -p <CDC>`（不带 `--dtr`）+ `xfer get` 一次 + `piperace 4 32` |
| Pico 2 `-smp` / `-rv32-smp` | 同上；RV32 顺便看 `/proc/cdcstat` 的 `dropped` 不随轮次暴涨 |
| RP2040 `rpi-pico-smp` | `accept.py --dtr`（USB CDC 路径） |
| ATK RV32 | 10 分钟 soak 可留到 #100 的 A/B 一起跑 |

这些没跑之前，本卡不把它们写成 PASS。

## 5. 下一步

1. **#100**：`/proc/cdcfix` 开/关的板上 A/B。若默认（守卫关）不劣，直接删掉
   `cdc_has_reader()`、`g_cdc_fix` 和 `/proc/cdcfix`，收敛收尾；
2. 若 A/B 显示 FIFO 停住时确有代价，按计划把丢弃下沉到 ring（仍然不依赖 DTR）。

## 6. 追记：T3 已由 #102 批次补齐（2026-12-02）

板侧按 §4 跑了 A 组（`docs/acceptance/2026-12-02-issue102-board-batch-cb11e57-7401a4d.md`）：
ATK/Pico 2 的 CDC accept 都是 M33 18/20、RV32 18/21（只缺 `--no-flash` 抓不到的启动轨迹），
UART0 `--uf2` 那份 21/21 与 22/22；RP2040 板载 CDC 30/30；`tosput` 8960 B 逐字节一致
（15.7–19.9 KiB/s）；`piperace 4×32 KiB` 全过。RV32 在 `DTR=False` 下收发正常，
共享环的收敛点成立。上面 §4 的 `NOT RUN` 以此条为准。
