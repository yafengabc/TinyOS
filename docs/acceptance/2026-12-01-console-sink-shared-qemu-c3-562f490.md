# 控制台 sink 策略共享 + ESP32-C3 同一规则（2026-12-01）

```text
commit:            562f490
change:            两个控制台的“谁在打字谁当主控制台”策略收进 kernel/console_sink.c；
                   C3 也接上（UART0 + USJ），并给 USJ 环加背压
baseline:          5d93643（策略还抄在四个板级文件里）
target/config:     build all 默认镜像（18/18，config = target defaults）
board/port/image:  ESP32-C3 devkit CH343（1A86:55D3）COM4（UART0）；
                   C3 原生 USB（303a:1001）、ATK、RP2040、Pico 2 未接（`NOT RUN`）
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4；QEMU 11.1.3；python 3.14.9
host:              Windows / PowerShell
T0:                PASS — go vet 干净；go test -count=1 ./... 全绿（1 个 zig skip，
                   pre-existing）
T1:                PASS — go run ./cmd/tos build all → 18/18
T2:                PASS — smoke rv32/rv32smp/arm（七条命令）；soak 3 cycles ×3
T3:                PASS — ESP32-C3 accept 42/42 + transtest 4/4；
                   ATK / RP2040 / Pico 2 / C3 原生 USB `NOT RUN`
T4:                NOT RUN — 控制台输出路径，不涉及内存/flash/窗口队列
```

## 测试的命令与结果

```sh
go vet ./...                                        # 无输出
go test ./... -count=1                              # 全 PASS，1 SKIP（zig not found）
go run ./cmd/tos build all                          # all 18 targets built
go run ./cmd/tostest smoke -target rv32 \
  -commands "ps, ls /bin | wc, cat /proc/execfmt, piperace, prot stack, deep 3, rselftest" \
  -commandwait-ms 4000                              # SMOKE TEST OK（rv32smp / arm 同）
python scripts/soak.py --cycles 3 --targets rv32,rv32smp,arm   # 3/3 targets passed
python scripts/esp-c3/flash.py --full -p COM4       # [ok] prompt after 575 bytes
python scripts/esp-c3/accept.py -p COM4             # 42/42 passed
python scripts/esp-c3/transtest.py COM4 --sizes 1024,65536     # 4/4 verified
```

## 关键输出

```text
all 18 targets built
SMOKE TEST OK ×3
rv32 PASS / rv32smp PASS / arm PASS（soak 3 cycles，free 不漂移）

PUT      1024 bytes  3.1 KiB/s  crc32 60f491db
GET      1024 bytes  6.8 KiB/s  crc32 60f491db  round-trip
PUT     65536 bytes  7.6 KiB/s  crc32 175bc0a8
GET     65536 bytes  8.2 KiB/s  crc32 175bc0a8  round-trip
4/4 transfer check(s) verified        （UART0 路径，预期不变）
```

## 没跑的

- **ATK / RP2040 / Pico 2 的 USB CDC**：`NOT RUN`，本机没有这些板子。策略是
  共享的，但四个板级文件都换了实现，真机行为要在 `docs/OPEN-ITEMS.md` §34
  那次测量里一并确认（时钟、UART 恢复完整、fault dump）。
- **C3 原生 USB（USJ）**：`NOT RUN`，本机只接了 CH343。USJ 的 RX 中断、TX 环
  和这次新加的 `usj_tx_room()` 背压都只做了代码级对称实现；§34 已把
  “CDC-only 的 C3”列为必量项。
- **T4 压力**：`NOT RUN`，本次改动不在内存/flash/窗口路径上。
