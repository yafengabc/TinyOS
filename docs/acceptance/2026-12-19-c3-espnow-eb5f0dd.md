# ESP32-C3 最小 ESP-NOW 裁剪与资源增量（2026-12-19）

```text
commit:            eb5f0dd
baseline:          7dc11bd
target/config:     esp32c3-generic，configs/esp32c3-espnow.conf
board/port:        ESP32-C3 generic；本轮 COM4 未接入，仅构建/链接实测
T0:                PASS：go build ./...、go vet ./...、
                   go test ./... -count=1 全绿（含 featureNames schema 测试）
T1:                PASS：go run ./cmd/tos build all -> all 21 targets built；
                   esp32c3-wifi.conf 与 esp32c3-wifi-nonet.conf 重建正常
T2:                PASS：QEMU smoke rv32/rv32smp/arm -> SMOKE TEST OK
T3:                NOT RUN（C3 COM4 未枚举；未能上板验证 WiFi/ESP-NOW 初始化）
T4:                NOT RUN
```

## 本提交内容

- 新增 Espressif `release/v5.4` 的 `libespnow.a` 到
  `drivers/wifi/esp32c3/lib/`（archive 60,166 B，只链接实际引用的对象）。
- 新增 `drivers/wifi/esp32c3/wifi_espnow.c`：最小探针，启动后初始化 ESP-NOW，
  固定 channel 1，注册广播 peer，发送一条 `tinyos-espnow`，并在
  send/recv 回调里打印 `[espnow]` 日志。
- `wifi_drv.c` 在 `TOS_ESP_NOW` 下跳过 WPA2 supplicant/crypto 回调注册，
  只保留 WiFi STA/PHY 核心初始化；普通 WiFi 配置不受影响。
- 新增 `configs/esp32c3-espnow.conf`：`wifi=true`、`net=false`、`esp_now=true`，
  `[sources]` 排除 `wifi_crypto.c`/`wifi_wpa.c`，并排除 WiFi 用户命令。
- `internal/build` 增加 `esp_now` feature 的 feature 白名单与
  `libespnow.a` 链接；无该 feature 时链接列表不变。

## 构建/资源测量（同一 `-Oz`，heap=80 KiB，kstack=16 KiB）

no-WiFi 基线使用相同 heap/kstack 的临时配置，避免把 15K/8K 的默认堆栈差
误算进 WiFi 开销：

| 镜像 | kernel .bin | code end (flash) | RAM end | 相对无 WiFi .bin | 相对无 WiFi RAM |
| --- | ---: | ---: | ---: | ---: | ---: |
| 无 WiFi（80K heap + 16K kstack） | 91,600 B | `0x420165d0` | `0x4039e940` | — | — |
| 最小 ESP-NOW（本提交） | 363,344 B | `0x42058b50` | `0x403ad730` | **+271,744 B (+265.38 KiB)** | **+60,912 B (+59.48 KiB)** |
| 已有 WiFi nonet（`wifi-nonet.conf`） | 361,776 B | `0x42058530` | `0x403ad8d0` | +270,176 B (+263.84 KiB) | +61,328 B (+59.89 KiB) |
| 已有 WiFi + net（`wifi.conf`） | 372,968 B | `0x4205b0e8` | `0x403b0120` | +281,368 B (+274.77 KiB) | +71,648 B (+69.97 KiB) |

结论：

- **ESP-NOW 本体的增量很小**：相对已有 WiFi nonet，最小 ESP-NOW 镜像
  **+1,568 B flash（1.53 KiB）**，静态 RAM **-416 B**（因为同时裁掉了
  WPA2/crypto 回调表）；若不裁 WPA2/crypto，实测为 +8,496 B flash、+80 B
  RAM。
- **大头仍是 WiFi 底层 blob**：相对无 WiFi，最少仍要付出约 **265 KiB flash
  + 59.5 KiB 静态 RAM**；此外 heap=80 KiB 目前沿用已有 WiFi 验证值，ESP-NOW
  运行期实际堆峰值因 COM4 未接入尚未测量。
- 与完整 `wifi.conf`（带 net）相比，ESP-NOW 最小配置省 **9,624 B flash**
  （372,968 - 363,344）和 **10,736 B 静态 RAM**（0x403b0120 - 0x403ad730）。

## 证据（本机日志，不入 git）

```text
build/testlogs/t0-test-espnow.log
build/testlogs/t1-all-espnow.log       -> all 21 targets built
build/testlogs/t2-smoke-espnow-*.log   -> SMOKE TEST OK
build/testlogs/build-c3-base80.log      -> no-WiFi 80K/16K baseline
build/testlogs/build-c3-espnow-trim.log -> 363,344 B / 0x403ad730
build/testlogs/rebuild-esp32c3-wifi-nonet.log -> 361,776 B / 0x403ad8d0
build/testlogs/rebuild-esp32c3-wifi.log -> 372,968 B / 0x403b0120
```

```bash
go run ./cmd/tos build -config configs/esp32c3-espnow.conf
go run ./cmd/tos build -config configs/esp32c3-wifi-nonet.conf
go run ./cmd/tos build -config configs/esp32c3-wifi.conf
go run ./cmd/tos build all
```

硬件下一步：把 C3 接到 COM4 后刷
`build/tinyos-esp32c3-generic.bin`，观察 `[espnow] mac/channel/init/add_peer/send/tx`
日志；若初始化通过，再测 ESP-NOW 运行期 heap 峰值并把 80 KiB heap 往下压。
