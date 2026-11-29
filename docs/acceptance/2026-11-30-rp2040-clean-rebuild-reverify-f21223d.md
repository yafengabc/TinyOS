# RP2040：从远端拉取后干净重建复验（2026-11-30）

```text
commit:            f21223d
change:            无源码改动。拉取 origin/main（f21223d）后删除全部固件产物，全量
                   重建并重跑 T0–T3，确认远端代码可独立构建、Ctrl-D 仍正常
baseline:          f21223d（与本次同一提交，属复验）
target/config:     rpi-pico / rpi-pico-smp，defaults
board/port/image:  RP2040 Pico；板载 USB CDC 2e8a:000a（COM29）；
                   build/tinyos-rpi-pico.uf2、build/tinyos-rpi-pico-smp.uf2
toolchain:         go 1.27.1 windows/amd64；arm-none-eabi-gcc 16.2.0；python 3.14.0
host:              Windows / Git Bash
T0:                PARTIAL — go build、go vet PASS；go test 1 个 pre-existing 失败
                   （TestPinnedToolchainSources，与 267790d 卡一致，未改代码）
T1:                PASS 18/18（先删除 build/*.uf2、build/kernel-*.elf、
                   build/tinyos-*.bin、build/tinyos.img 后全量重建）
T2:                PASS — smoke rv32 / rv32smp / arm 均 `SMOKE TEST OK`
T3:                PASS — UP accept 30/30 + Ctrl-D 0.5 s 出 RPI-RP2；
                   SMP accept 30/30（`ps` 显示 cpu 1）+ Ctrl-D 0.5 s 出 RPI-RP2
T4:                NOT RUN（复验 board-only 改动，延续 267790d 的口径）
logs:              build/testlogs/go-test.log（本地，不入库）
notes:             复验性质，与 267790d 的修复卡互证；未改任何源码。
```

## 目的

`267790d` 的验收是在同一台机器上"改完即测"。这一轮换一个角度：只从远端拉代码、
清空固件产物、从零重建，确认仓库里的代码本身就能产出可用镜像，并再次验证 Ctrl-D，
排除"本地残留产物/增量构建"带来的假绿。

## 过程

1. `git pull --ff-only origin main` → Already up to date（HEAD `f21223d`）。
2. 删除 `build/*.uf2`、`build/kernel-*.elf`、`build/tinyos-*.bin`、`build/tinyos.img`，
   保留 `build/testlogs/` 与诊断文件。
3. `go run ./cmd/tos build all` → **all 18 targets built**。
4. T0：`go build ./...`、`go vet ./...` 通过；`go test ./... -count=1` 仅
   `TestPinnedToolchainSources` 失败（pre-existing）。
5. T2：rv32 / rv32smp / arm 三个 `SMOKE TEST OK`。
6. T3：
   - 板载 CDC 发 Ctrl-D 进 BOOTSEL，拖入新构建的 `tinyos-rpi-pico.uf2`；
   - `accept.py -p COM29 --dtr --target rpi-pico` → **30/30**；
   - Ctrl-D → **0.5 s 出 RPI-RP2**；
   - 从盘刷入 `tinyos-rpi-pico-smp.uf2`，`accept.py --target rpi-pico-smp` →
     **30/30**，`ps` 显示 `sh` 跑在 `cpu 1`（确认双核）；
   - Ctrl-D → **0.5 s 出 RPI-RP2**。
7. 结束时刷回 `rpi-pico`（UP），`COM29` 上 `tos>` 正常。

## 结论

远端 `f21223d` 可以独立构建出全部 18 个目标；两个 RP2040 镜像的 accept 都是 30/30，
Ctrl-D 在 CDC 上均 0.5 s 进 BOOTSEL。与 `267790d` 的验收结论一致，无新增问题。
