# P4 USJ：止住没人读端口时每 15 s 的假重连（2026-12-14）

```text
commit:            a418cce
change:            USJ 轮询救援加两个条件（DTR 有效 + 端点自上次救援后被取走
                   过），没人读端口时不再拉低 D+ 重连
baseline:          cdb5e23（同镜像 320 MHz，救援只判 !usj_free()）
target/config:     esp32p4-smp / defaults
board/port/image:  WT9932P4-TINY-1V2（ESP32-P4 v3.2）/ COM19 UART0 + COM35 USJ /
                   tinyos-esp32p4-smp.bin
toolchain:         go 1.27.x；clang 23.1.4（MSYS2 UCRT64）；esptool 5.3.1；
                   python 3.14 + pyserial
host:              Windows / PowerShell
T0:                PASS — go build/vet 干净；go test 仅既有 TestPinnedToolchainSources
                   红（OPEN-ITEMS §15）
T1:                PASS — build all 20/20（本轮最终提交上重跑）
T2:                不适用 — 改动只在 board/esp32p4-generic/platform.c，QEMU 目标
                   不编译这个文件（上一张卡已用 rv32smp ELF 的 SHA256 相同证明）
T3:                PASS — 无人读 COM35 采样 75 s：**0 次设备消失**（修复前每 15 s
                   一次）；accept.py -p COM35 34/34；accept.py（UART0）34/34
T4:                NOT RUN — 本轮是控制台行为修复；soak 见
                   2026-12-14-p4-cpll-320-esp32p4smp-cdb5e23.md
logs:              build/p4-accept-dtr-usj.log、build/p4-accept-dtr-uart.log（本地）
```

## 1. 改了什么

`board/esp32p4-generic/platform.c` 的轮询救援（`plat_flash_park_poll()`）：

```c
/* 旧：只要 IN fifo busy 满 15 s 就拉低 D+ */
if (!usj_free() && syst_reload) { ... }

/* 新：还需要"端口被打开"和"端点确实被取走过" */
if (!usj_free() && syst_reload && g_usj_in_taken &&
    (*reg(USJ_BASE + USJ_CHIP_RST) & USJ_DTR_LEVEL)) { ... }
```

- `USJ_DTR_LEVEL` = `USJ_CHIP_RST` bit1，主机打开端口时会拉高。
- `g_usj_in_taken` 在 `usj_free()` 为真时置 1，救援后清 0。
- 救援动作（拉低 D+ 50 ms、恢复、清 latch）**一行没改**。

没人读时：IN 从第一次 flush 起永远 busy，DTR 为 0 → 条件不成立；
主机在读时：两条都成立 → 真 §40 卡死仍会在 15 s 后恢复。

## 2. 上板验证

**没有读端口的 75 秒**（每 200 ms 采样一次 `303a:1001` 的端口列表）：

```
  0.00s (('COM35', 4097),)
changes= 0
```

修复前同一采样在 15 s 内就能看到 COM35 消失约 0.5 s（用户手动掐表也是
15 s），现在 75 s 一次都没有。

**有人在读时行为不变**：

```sh
python scripts/esp32p4/accept.py -p COM35   # 34/34 passed
python scripts/esp32p4/accept.py            # 34/34 passed（UART0）
```

两次都包含 reboot、littlefs 跨复位、`^C` 等用例，没有出现额外的
重连/disconnect。

## 3. 遗留

- 真正的 §40 卡死没法按需制造，所以"卡死时救援仍生效"是代码路径论证
  加上救援体未改，不是实测。
- 主机打开端口但一直不读：`g_usj_in_taken` 会在第一次救援后清 0，之后
  不再满足条件，所以最多重连一次。

## 4. 复跑

```sh
go run ./cmd/tos build -target esp32p4-smp
python scripts/esp32p4/flash.py --target esp32p4-smp --fs
# 不打开 COM35，连续采样 60 s：端口列表不应变化
python scripts/esp32p4/accept.py -p COM35
```
