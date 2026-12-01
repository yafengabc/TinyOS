# xfer get：宿主读超时 50 ms → 4 ms（2026-12-01）

```text
commit:            5278461（TinyOS：tools/tosput）；tosstudio `1d45a66` / v0.1.3
change:            宿主控制台读从“每次最多等 50 ms”改成 4 ms；跨行余量拼行不变
baseline:          ee80c64（块读）；ATK CDC 实测 27 KB/s
target/config:     宿主工具；镜像不需要重刷
board/port/image:  ESP32-C3 CH343 COM4（回归用）；ATK CDC 由板主复测
toolchain:         go 1.27.3 windows/amd64；python 3.14.9
host:              Windows / PowerShell
T0:                PASS — tosstudio `go test`（含 7 个块读单测）、tosput `go build`/`go vet`
T1/T2:             `NOT RUN` — 没有改固件
T3:                PARTIAL — C3 UART 64 KiB `get` 8.94 s（7.3 KB/s，线速上限），
                   CRC32 一致；ATK CDC 复测 `NOT RUN`（无板）
T4:                NOT RUN
```

## 为什么

`go.bug.st/serial` 在 Windows 上把 `ReadIntervalTimeout` 设成 `MAXDWORD`，
所以 `Read()` 只在**缓冲填满**或**本次调用超时到**时返回，“有数据了”不会提前
返回。宿主原来每次读等 50 ms；停等协议里这 50 ms 正好夹在板子的 D 行和宿主的
ACK 之间，每个 1 KiB 块付一次。ATK 首测 27 KB/s（64 KiB 38 ms/块）与这个
量级相符。

## 命令与结果

```sh
cd tosstudio && go test -count=1 ./...          # ok
cd tools/tosput && go build -o tosput.exe .     # ok；gui 同
tosstudio -cli COM4 run "dd bs=4096 count=16 of=/big.bin"
tosstudio -cli COM4 get /big.bin big2.bin       # 65536 B，crc32 66960494，8.94 s
tosstudio -cli COM4 run "rm /big.bin"
```

## 关键输出

```text
downloaded /big.bin -> big2.bin (65536 bytes, crc32 66960494)
elapsed_ms=8937          # UART 115200 的线速上限，读超时不是瓶颈也不会拖慢
```

## 没跑的

- **ATK 复测**：`NOT RUN`（板不在本机）。要量的是同一条 64 KiB `get`，用
  `tosstudio v0.1.3` 或新 `tosput`；预计从 27 KB/s 再上一截，具体值写进 §34。
- **C3 原生 USB**：`NOT RUN`（本机只有 CH343）。
