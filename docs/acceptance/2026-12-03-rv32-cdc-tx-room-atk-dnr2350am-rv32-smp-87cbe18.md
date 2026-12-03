# RV32 USB CDC TX 环背压：xfer get 大帧不再丢 tail（ATK-DNR2350AM RV32 SMP，2026-12-03）

```text
commit:            87cbe18（被测提交；镜像 build/tinyos-atk-dnr2350am-rv32-smp.uf2）
change:            usb_cdc_tx_room() 报告 TX 环余量，不再报告 TinyUSB FIFO 余量；
                   写满环时 write() 返回短计数，write_all() yield 让 1 ms 泵排水
baseline:          9657081（父提交；修复前后同一驱动路径）
target/config:     atk-dnr2350am-rv32-smp / defaults
board/port/image:  ATK-DNR2350AM；COM14 UART0 115200 / COM26 USB CDC（2e8a:000a, DTR=1）；
                   build/tinyos-atk-dnr2350am-rv32-smp.uf2
toolchain:         go 1.27.1, clang 23.1.4, qemu 11.1.2, python 3.14.0
host:              Windows 10.0.17763 x64
T0:                FAIL — 仅 TestPinnedToolchainSources（本地 ../tinyos-script 副本不同步；
                   本次未改 user/{csc,rvm,rcc}，见 OPEN-ITEMS §15）
T1:                PASS — build all 18/18
T2:                PASS — smoke rv32/rv32smp/arm；soak 3/3
T3:                PASS — ATK RV32 SMP CDC，4096/2048/1024 块 GET 全部 CRC 一致
T4:                NOT RUN — 驱动/控制台改动，不属于 T4 必跑类型
logs:              not kept（串口原始输出不入库）
notes:             /proc/cdcstat dropped=0；UART 保持 115200，UART 路径未改
```

## 根因

`usb_cdc_putc()` 把字节追加到 `g_tx_ring`（1023 B 可用），但 RV32 的
`usb_cdc_tx_room()` 返回的是 `tud_cdc_write_available()`（TinyUSB FIFO 余量）。
putc 不消耗 FIFO，所以这个余量在整行输出期间几乎不变：

- `console_write_some()` 经 `plat_console_can_take()` 查询到的始终“有空间”，从不
  返回短计数，`write_all()` 也就不 yield；
- 一帧 4096 块 = 5462 字符 base64 行，先填满 1 KiB 环，其余被
  `cdc_tx_ring_put()` 静默丢弃（只增加 `g_cdc_diag[2]`）；
- ARM 端口的 `usb_cdc_tx_room()` 一直返回环余量，所以 ARM SMP 同一测试干净。

修复：`usb_cdc_tx_room()` 返回 `cdc_tx_ring_room(&g_tx_ring)`。环满时
`write()` 返回 0，`write_all()` `yield()`，tick 的 `usb_cdc_tx_kick()`（以及
tick 返回用户态时的 deferred poll）把环灌进 FIFO。

## 修复前症状（同一板、同一脚本）

- 4096 块：某一帧的 base64 行从 5462 字符掉到 ~2649（约 2 KB），随后仍收到
  `E`/`DONE`，主机比对失败。
- 1024 块：`timeout mid-transfer at 0`，需要在 COM26 发 `ABORT\n` 才能恢复。

## 执行的命令与结果

```sh
# T0（go build/vet/test）
git ls-files '*.go' | ForEach-Object { gofmt -l $_ }   # 13 个既有未格式化文件，本次无 .go 改动
go build ./...                                         # PASS
go vet ./...                                           # PASS
go run ./cmd/tos build -target rv32                    # PASS
go test ./... -count=1                                 # FAIL：仅 TestPinnedToolchainSources
                                                       #（../tinyos-script 本地副本不同步）

# T1
go run ./cmd/tos build all                             # PASS：all 18 targets built

# T2
go run ./cmd/tostest smoke -target rv32 \
  -commands "ps, ls /bin | wc, cat /proc/execfmt, piperace, prot stack, deep 3, rselftest" \
  -commandwait-ms 4000                                 # SMOKE TEST OK（rv32smp / arm 同）
python scripts/soak.py --cycles 3 --targets rv32,rv32smp,arm   # 3/3 targets passed
```

冒烟三条都打出 `SMOKE TEST OK`；`rv32` 另报 `piperace`/`deep 3` 未回显提示符
（4 s 窗口，退出码仍是 0），`rv32smp` 只有 `deep 3`，属既有时序表现。

```sh
# T3（构建、刷机、上传、取回）
go run ./cmd/tos build -target atk-dnr2350am-rv32-smp
python scripts\rp2350\flash.py -p COM26 \
  --uf2 build\tinyos-atk-dnr2350am-rv32-smp.uf2 --boot-uart COM14 --no-uart-tail
.\tools\tosput\tosput.exe -chunk 4096 COM26 %TEMP%\tos64k.bin /t.bin
python %TEMP%\tosget_cdc.py COM26 /t.bin %TEMP%\tos64k.bin 4096   # 1024 / 2048 同
python %TEMP%\p2cmdcdc.py COM26 "cat /proc/cdcstat"
```

`tosget_cdc.py` 是本次的临时宿主脚本（未入库），按 `user/xfer.c` 的协议工作：
`xfer get <path> <chunk>` → `READY <chunk> <size>`；每帧 `D <seq> <n> <b64>` 回
`ACK <seq>`；结束后 `E <crc> <size>` 回 `OK <crc> <size>`，最后收 `DONE`。

## 关键输出

```text
<< READY 4096 65536
recv 65536 bytes in 1.36 s -> 47.0 KiB/s; board_crc=7de5feef host_crc=7de5feef MATCH
<< READY 4096 65536
recv 65536 bytes in 1.36 s -> 47.0 KiB/s; board_crc=7de5feef host_crc=7de5feef MATCH
<< READY 2048 65536
recv 65536 bytes in 1.40 s -> 45.7 KiB/s; board_crc=7de5feef host_crc=7de5feef MATCH
<< READY 1024 65536
recv 65536 bytes in 1.47 s -> 43.5 KiB/s; board_crc=7de5feef host_crc=7de5feef MATCH
pending 2 dropped 0
```

上传侧 `tosput -chunk 4096`：`verified: 65536 bytes, crc32 7de5feef`（19.4 KiB/s）。
四轮 GET 合计 256 KiB CDC 输出，`/proc/cdcstat` 的 dropped 仍为 0。

## 没跑的

- **T4**：本次是驱动/控制台背压修复，不在锁/内存/flash/窗口的 T4 必跑类型内。
- **Pico 2 `rpi-pico2-rv32-smp`**：板不在场；它使用同一个 `drivers/usb/rp2350rv`
  路径，建议板主按同一 `tosget` 流程补跑 4096/1024 块。
- **同提交的另外两处改动**：PL011 `LCR_H` 锁存（运行时 `baud`）与 XH3IRQ 索引
  使能不在本次 CDC GET 路径上，只有 T0/T1/T2 覆盖；UART 2 Mbaud 的板侧回归见
  `docs/acceptance/` 的 #104 相关卡片。
- **T0 的 `TestPinnedToolchainSources`**：本地 `../tinyos-script` 与仓库副本不同步，
  属既有的本地镜像状态（[OPEN-ITEMS §15](../OPEN-ITEMS.md)）；本次没有改动
  `user/{csc,rvm,rcc}`。
