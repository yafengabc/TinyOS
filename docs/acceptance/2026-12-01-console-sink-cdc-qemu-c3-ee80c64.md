# CDC 传输提速：控制台按输入选主 sink + 宿主块读（2026-12-01）

```text
commit:            ee80c64（板级 `2be3711`，宿主 `ee80c64`）
change:            CDC 会话不再被 115200 UART 拖住；tosput/tosstudio 按 4 KiB 读控制台
baseline:          92a3282（LCD 脏行刷新）
target/config:     build all 默认镜像（18/18，config = target defaults）
board/port/image:  ESP32-C3 devkit CH343（1A86:55D3）COM4；
                   ATK-DNRP2350AM / RP2040 / Pico 2 未接（`NOT RUN`）
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4；QEMU 11.1.3；python 3.14.9
host:              Windows / PowerShell
T0:                PASS — go vet 干净；go test -count=1 ./... 全绿（1 个 zig skip，
                   pre-existing）；改动的 .go 文件 gofmt 干净；tosput build/vet 通过
T1:                PASS — go run ./cmd/tos build all → 18/18
T2:                PASS — smoke rv32/rv32smp/arm（七条命令）；soak 3 cycles ×3
T3:                PASS — ESP32-C3 accept 42/42；ATK / RP2040 / Pico 2 `NOT RUN`
T4:                NOT RUN — 本次是控制台输出路径，不涉及内存/flash/窗口队列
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

# 宿主工具
cd tools/tosput && go build -o tosput.exe . && go vet ./...   # 通过
cd tosstudio && go test -count=1 -run "Read|Cancelled" -v ./...  # 7/7 PASS
```

## 关键输出

```text
ok  tinyos/cmd/tostest / tinyos/internal/build / tinyos/internal/menu

rv32     PASS  tasks      19988480     19520  (3 cycles)
rv32smp  PASS  tasks      19988480     19520  (3 cycles)
arm      PASS  tasks       3342336      3264  (3 cycles)

ESP32-C3 accept: 42/42 passed

tosstudio 块读单测（serial_test.go）：
PASS TestReadLineBatchesReads          # 三行一次 4 KiB 读，Read 计数 = 1
PASS TestReadLineKeepsRemainderAcrossBlocks
PASS TestReadUntilKeepsBytesAfterPattern
PASS TestReadUntilPatternSplitAcrossBlocks
PASS TestReadLineStripsCRLF / TimeoutWithPartial / TimeoutEmpty
```

## 没跑的

- **ATK 上板 `xfer get` 计时**：`NOT RUN`，没有板。要量的就是这一条：64 KiB
  `get` 的秒表，以及同一次会话里 `cat` 大文件和 `edit` 的观感。预测从
  ~11 KB/s 提到 40 KB/s 左右（USB 全速 64 KB/s ÷ base64 4/3，再减每块一次
  ACK）；预测不算证据，阻塞项记在
  [`docs/OPEN-ITEMS.md` §34](../OPEN-ITEMS.md)。
- **RP2040 / Pico 2 的 CDC 回归**：`NOT RUN`，两块板都不在本机。板级代码
  三份（`board/` 下的 rp2350-generic / rp2350rv-generic / rpi-pico）是同一
  套逻辑，`build all` 覆盖了构建；行为差异只可能在真机上出现。
- **T4 压力**：`NOT RUN`，本次改动不在内存/flash/窗口路径上。
