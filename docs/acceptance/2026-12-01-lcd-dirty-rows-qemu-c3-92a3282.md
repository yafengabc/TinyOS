# LCD 文本绘制改为脏行延迟刷新（2026-12-01）

```text
commit:            92a3282（`f751ef5` 之上的 LCD 两项：raw 模式跳过镜像 + 脏行刷新）
change:            控制台逐字符画 LCD → 影子网格 + 脏行位，tick 每 5 拍按行 DMA
baseline:          f751ef5（raw 跳过镜像已提交）与 84f883e（0.6.0 固件实现）
target/config:     build all 默认镜像（18/18，config = target defaults）；
                   C3 用 build/tinyos-esp32c3-generic-full.bin
board/port/image:  ESP32-C3 devkit CH343（1A86:55D3）COM4；
                   ATK-DNRP2350AM 未接（`NOT RUN`，见 OPEN-ITEMS §33）
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4；QEMU 11.1.3；python 3.14.9
host:              Windows / PowerShell
T0:                PASS — go vet 干净；go test -count=1 ./... 全绿，1 个 skip
                   （zig 不在机，pre-existing）；改动的 .go 文件 gofmt 干净
T1:                PASS — go run ./cmd/tos build all → 18/18
T2:                PASS — smoke rv32/rv32smp/arm（七条命令）；soak 3 cycles ×3
T3:                PASS — ESP32-C3 accept 42/42；ATK 四镜像 `NOT RUN`
T4:                NOT RUN — 本次是控制台/绘制路径，不涉及内存/flash/窗口队列
```

## 测试的命令与结果

```sh
go vet ./...                                        # 无输出
go test ./... -count=1 -v > build/testlogs/go-test.log   # 全 PASS，1 SKIP
#   --- SKIP: TestLittlefsImageRoundTrip  (zig not found, pre-existing)
git ls-files '*.go' | xargs gofmt -l                # 改动的文件不在列表里
go run ./cmd/tos build all                          # all 18 targets built
go run ./cmd/tostest smoke -target rv32 \
  -commands "ps, ls /bin | wc, cat /proc/execfmt, piperace, prot stack, deep 3, rselftest" \
  -commandwait-ms 4000                              # SMOKE TEST OK（rv32smp / arm 同）
python scripts/soak.py --cycles 3 --targets rv32,rv32smp,arm
                                                    # 3/3 targets passed
python scripts/esp-c3/flash.py --full -p COM4       # [ok] prompt after 575 bytes
python scripts/esp-c3/accept.py -p COM4             # 42/42 passed
```

## 关键输出

```text
# host screen harness（internal/build, TestHostHarnesses/screen）
PASS  tab at 0 flushes the one row it touched
PASS  tab at 37 flushes the row it wrote, not the new one
PASS  tab at the last column flushes one row
PASS  scroll flushes every row once
PASS  one character flushes one row
PASS  backspace flushes one row / blanks the cell it left
PASS  the fifth tick flushes the dirty row once
PASS  a clean screen is not repainted

# soak（3 cycles，free 不漂移）
rv32     PASS  tasks      19988480     19520  (3 cycles)
rv32smp  PASS  tasks      19988480     19520  (3 cycles)
arm      PASS  tasks       3342336      3264  (3 cycles)

# C3
42/42 passed   (含 rvm/native 一致、^C、reboot、文件系统持久化)
```

## 没跑的

- **ATK 上板 T3**：`NOT RUN`。ATK 不在本机（只有 C3 的 CH343 在 COM4），
  `xfer get` 的 64 KiB 计时和面板观感需要板主复测；阻塞项记在
  [`docs/OPEN-ITEMS.md` §33](../OPEN-ITEMS.md)。
- **T4 压力**：`NOT RUN`，本次改动不在内存/flash/窗口路径上。
- **Pico 2 / RP2040 T3**：`NOT RUN`（无板）；面板代码只在 ATK 镜像上编译进
  内核，`build all` 已覆盖其它目标的构建。
