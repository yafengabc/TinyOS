# RP2040 两镜像 CDC 与 UART0 PUT/GET 吞吐（2026-12-03）

```text
commit:            0ea3b71（HEAD；代码同 194acfd，只多上一张验收卡）
change:            RP2040 回归测量：rpi-pico / rpi-pico-smp 的 xfer PUT/GET 吞吐，
                   USB CDC 与 UART0 115200 各一组（无代码改动）
baseline:          none（测量，无行为变更）
target/config:     rpi-pico / rpi-pico-smp / defaults
board/port/image:  RP2040 Pico；COM29 USB CDC（2e8a:000a）、COM19 UART0/CH343 115200；
                   build/tinyos-rpi-pico.uf2、build/tinyos-rpi-pico-smp.uf2
toolchain:         go 1.27.1, clang 23.1.4, qemu 11.1.2, python 3.14.0
host:              Windows 10.0.17763 x64
T0:                NOT RUN 本轮（同 HEAD 的结果见 194acfd / 87cbe18 的验收卡）
T1:                NOT RUN 本轮（两目标单独构建通过）
T2:                NOT RUN 本轮（本轮只跑 RP2040 板侧）
T3:                PASS — 两镜像 × 两种控制台 PUT/GET 全部 CRC 一致；吞吐见下表
T4:                NOT RUN — 本轮无锁/内存/flash/窗口改动
logs:              not kept（原始串口输出不入库）
notes:             64 KiB 载荷；CDC GET 另测 1024 块；UART0 固定 115200；测完恢复 rpi-pico-smp
```

## 方法

- 载荷：`%TEMP%\tos64k.bin`，65536 B，crc32 `7de5feef`；GET 后逐字节比对。
- PUT：`tosput -chunk 4096`；GET：临时宿主脚本（未入库），按 `user/xfer.c`
  的 `D`/`ACK`/`E`/`OK` 协议，块大小 4096（CDC 另测 1024）。
- UART0：同一组命令改走 COM19（115200 8N1），GET 脚本打开时把 DTR/RTS 拉低，
  避免适配器的 RUN 绑带触发复位。
- 每次切镜像都走 COM19 Ctrl-D → `RPI-RP2`，刷完等 CDC 重新枚举为 COM29。

## 结果

| 镜像 | CDC PUT | CDC GET 4096 | CDC GET 1024 | UART PUT | UART GET |
|---|---|---|---|---|---|
| `rpi-pico`（单核） | 24.0 KiB/s | 73.2 / 69.0 | 67.0 | 7.4 | 8.3 |
| `rpi-pico-smp` | 24.2 KiB/s | 40.1 | 40.1 | 7.4 | 8.3 |

（单位 KiB/s；所有传输 crc32 `7de5feef` 一致。）

对照 RP2350 ATK RV32 SMP（同 CDC、同 64 KiB）：PUT 19.4 KiB/s，GET 47.0 / 43.5 KiB/s。

- CDC PUT 两镜像都在 ~24 KiB/s：瓶颈在主机 → 板的 CDC OUT 路径，与核数无关。
- CDC GET：单核 ~67–73 KiB/s，SMP ~40 KiB/s；CRC 均一致，是吞吐差异而非丢数据。
- UART0：115200 8N1 的线速上限是 11.25 KiB/s，base64 后有效载荷上限约
  8.4 KiB/s；GET 8.3 已到线速，PUT 7.4 略低。单核与 SMP 完全相同，说明 UART
  路径由线速决定，与核数无关。

## 执行的命令

```sh
go run ./cmd/tos build -target rpi-pico
go run ./cmd/tos build -target rpi-pico-smp

# 单核
python scripts\rp2350\flash.py -p COM29 \
  --uf2 build\tinyos-rpi-pico.uf2 --boot-uart COM19 --no-uart-tail
.\tools\tosput\tosput.exe -chunk 4096 COM29 %TEMP%\tos64k.bin /t.bin
python %TEMP%\tosget_cdc.py COM29 /t.bin %TEMP%\tos64k.bin 4096
python %TEMP%\tosget_cdc.py COM29 /t.bin %TEMP%\tos64k.bin 1024

# SMP
python scripts\rp2350\flash.py -p COM29 \
  --uf2 build\tinyos-rpi-pico-smp.uf2 --boot-uart COM19 --no-uart-tail
.\tools\tosput\tosput.exe -chunk 4096 COM29 %TEMP%\tos64k.bin /t.bin
python %TEMP%\tosget_cdc.py COM29 /t.bin %TEMP%\tos64k.bin 4096
python %TEMP%\tosget_cdc.py COM29 /t.bin %TEMP%\tos64k.bin 1024

# UART0（单核与 SMP 各一遍，115200）
.\tools\tosput\tosput.exe -baud 115200 -chunk 4096 COM19 %TEMP%\tos64k.bin /u.bin
python %TEMP%\tosget_uart.py COM19 /u.bin %TEMP%\tos64k.bin 4096
```

## 关键输出

```text
# rpi-pico（uptime: cpus=1）
verified: 65536 bytes, crc32 7de5feef
throughput: 24.0 KiB/s
<< READY 4096 65536
recv 65536 bytes in 0.87 s -> 73.2 KiB/s; board_crc=7de5feef host_crc=7de5feef MATCH
recv 65536 bytes in 0.93 s -> 69.0 KiB/s; board_crc=7de5feef host_crc=7de5feef MATCH
recv 65536 bytes in 0.96 s -> 67.0 KiB/s; board_crc=7de5feef host_crc=7de5feef MATCH

# rpi-pico-smp（uptime: cpus=2）
verified: 65536 bytes, crc32 7de5feef
throughput: 24.2 KiB/s
<< READY 4096 65536
recv 65536 bytes in 1.60 s -> 40.1 KiB/s; board_crc=7de5feef host_crc=7de5feef MATCH
<< READY 1024 65536
recv 65536 bytes in 1.60 s -> 40.1 KiB/s; board_crc=7de5feef host_crc=7de5feef MATCH

# UART0 COM19, 115200（单核与 SMP 数值相同）
verified: 65536 bytes, crc32 7de5feef
throughput: 7.4 KiB/s
<< READY 4096 65536
recv 65536 bytes in 7.7 s -> 8.3 KiB/s; board_crc=7de5feef host_crc=7de5feef MATCH
```

## 没跑的

- **T0/T1/T2 本轮未重跑**：本卡只记录 RP2040 板侧吞吐，构建/单测结果沿用
  [RP2040 accept](2026-12-03-rp2040-accept-rpi-pico-194acfd.md) 与
  [RV32 CDC tx room](2026-12-03-rv32-cdc-tx-room-atk-dnr2350am-rv32-smp-87cbe18.md)。
- **T4**：本轮没有锁/内存/flash/窗口改动。
- **UART0 只测了 115200**：没有跑 2 Mbaud（RP2040 的 UART 时钟/分频与速率上限
  另属 `uart_baud` 的运行路径，不在本次吞吐对照内）。
- **SMP GET 偏低的原因未定位**：两镜像 CRC 都正确，单核 ~70 KiB/s、SMP ~40 KiB/s，
  若需要可在后续单独排查（不属于本次驱动改动）。
