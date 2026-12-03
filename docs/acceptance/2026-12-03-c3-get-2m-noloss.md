# C3 `xfer get` 丢字节复测：2 Mbaud、4 KiB 块（2026-12-03）

```text
commit:           9657081（功能代码 7d6c7f7 / 09130ec）
change:           复核 get 方向在 2 Mbaud + 4 KiB 块下是否丢字节
baseline:         f5404ae
target/config:    esp32c3-generic，[build] uart_baud=2000000（临时 config，未提交）
board/port/image: ESP32-C3（CH343 COM4，UART0）
host:             Windows / pyserial（transtest）
T0:               PASS — go vet 无输出；go test -count=1 ./... 无 FAIL
T1:               PASS — 本次只构建 esp32c3；18/18 全量在 f5404ae（仅 help 字符串不同）
T2:               PASS — smoke/soak 在 f5404ae 已过，本次未改内核
T3:               PASS — 115200 accept 42/42；2M get 复测见下
T4:               NOT RUN
```

## 1. 为什么补这一轮

`get` 是板子 → 宿主方向：C3 的 UART0 RX 中断只影响 put 的输入，get 只取决于
板子 TX 与宿主读循环。之前的 4 KiB 卡里 2M GET 只有一次 64 KiB 的 CRC
（`09130ec`，§2），样本偏少；这次专门用**新机制**（`[build] uart_baud`）做一个
2M 镜像，重复跑 get，确认没有偶发丢字节。

## 2. 命令

```powershell
# uart2m.conf: [build] / uart_baud = 2000000
go run ./cmd/tos build -target esp32c3-generic -config <tmp>\uart2m.conf
python scripts/esp-c3/flash.py --full -p COM4 --baud 2000000

# 3 × 64 KiB（put+get 成对，get 后 CRC 对 round-trip）
python scripts/esp-c3/transtest.py COM4 --baud 2000000 --no-reset --chunk 4096 --sizes 65536
# 2 × 256 KiB
python scripts/esp-c3/transtest.py COM4 --baud 2000000 --no-reset --chunk 4096 --sizes 262144

# 恢复默认镜像
go run ./cmd/tos build -target esp32c3-generic
python scripts/esp-c3/flash.py --full -p COM4
python scripts/esp-c3/accept.py -p COM4
```

## 3. 结果

| 轮次 | 文件 | GET 速率 | CRC |
|---|---|---|---|
| 1 | 64 KiB | 80.8 KiB/s | 一致（round-trip） |
| 2 | 64 KiB | 81.3 KiB/s | 一致 |
| 3 | 64 KiB | 81.2 KiB/s | 一致 |
| 4 | 256 KiB | 84.8 KiB/s | 一致 |
| 5 | 256 KiB | 85.1 KiB/s | 一致 |

- 5/5 GET 全部 CRC32 一致，**没有丢字节**；PUT 22.2–22.9 KiB/s，同样一致。
- 256 KiB 比 64 KiB 略快（84.8–85.1 对 80.8–81.3）：停等往返被更大的文件摊薄，
  与 4 KiB 卡的结论一致。
- 恢复默认镜像后 115200 `accept` 42/42，`tos>` 正常。

## 4. 115200 对照（同一晚、恢复默认镜像后）

```text
PUT      4096 bytes  5.4 KiB/s  crc32 9c9f1168, 4096 bytes
GET      4096 bytes  7.4 KiB/s  crc32 9c9f1168, 4096 bytes round-trip
PUT     65536 bytes  7.6 KiB/s  crc32 a5c06fc7, 65536 bytes
GET     65536 bytes  8.0 KiB/s  crc32 a5c06fc7, 65536 bytes round-trip
4/4 transfer check(s) verified
```

## 5. 注意 / 没做

- `get` 丢字节的已知前提是宿主行缓冲小于一帧（4 KiB 块 ≈ 5461 字符 + 换行）。
  `tosstudio` 是 8192，`tosput`/`transtest` 也按 READY 调整；老宿主硬编码 1024
  会直接报错而不是静默截断。
- 本轮只测 C3；ATK / Pico 2 / RP2040 的 2M get 仍在 #104。
- 2M 镜像是**临时 config** 构建，未提交；板子已恢复默认 115200。
