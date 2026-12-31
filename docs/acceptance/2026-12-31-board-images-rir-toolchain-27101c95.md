# 所有板级镜像包含 csc / rvm / rcc（2026-12-31）

```text
commit:            27101c95（board: ship csc/rvm/rcc in every board image）
change:            把 rir 接入所有带 rcc 后端的板级配置：ESP32-C6、ESP32-P4、RP2350 generic、RP2350 RV32 generic；新增测试禁止板级 board.conf 再漏掉 rir
baseline:          7e27fb79（v0.9.1；C6/P4/rp2350 generic 之前未带三件套）
target/config:     全部 21 个目标（默认配置）；全部 14 个 release 目标（configs/release.conf）
board/port/image:  ESP32-C6 CH343 COM11：build/tinyos-esp32c6-generic-full.bin（默认配置重新构建并刷写）
                   C3/RP2040/RP2350/P4 本轮仅验证构建产物与文件系统内容；P4/RP2040 实板待测
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4；python 3.14.9；esptool v5.6.0
host:              Windows 11 / PowerShell
T0:                PASS：go build ./...；go vet ./...；go test ./... -count=1（含新测试 TestBoardImagesIncludeRirToolchain）
T1:                PASS：go run ./cmd/tos build all 21/21；14/14 release 目标构建成功；mklfs -v 检查 20 个非 x86 目标默认镜像与全部 14 个 release 镜像均含 csc/rvm/rcc
T2:                NOT RUN（仅板级配置与镜像打包变化；内核未改）
T3:                PASS（C6 可用硬件）：C6 默认镜像 accept 48/48；板上 `ls /bin` 含 csc/rvm/rcc；csc cover.c -> rvm/rcc -> native 输出 9/9 与 cover.expected 一致；rir8plus 22/22、rir8v2 1/1、rir8v2mem 9/9 的 rvm 与 rcc 原生逐行一致。P4/RP2040 未接板，实板项 NOT RUN
T4:                NOT RUN（本轮配置/打包改动；10 分钟 soak 待 P4/2040 板测一并补）
logs:              %TEMP%：alltools_build_all.log、alltools_release_build.log、alltools_go_test.log、alltools_c6_build.log、alltools_c6_flash.log、alltools_c6_accept.log、alltools_c6_cover.log、v2board_c6_rv32*.log（本地，不入库）
notes:             - PC/x86 镜像例外：rcc 没有 x86 后端；它是 QEMU 测试目标，不在 14 个 release 目标内。
                   - configs/pvm.conf 与 configs/esp32c3-pvm.conf 显式 rir=false，仅用于旧 csa+pvm 对照基准。
                   - v0.9.1 的已发布 C6/P4 资产不含三件套；修正版待 RP2040/P4 实板复验后另发 v0.9.2。
```

## 执行的命令与结果

```sh
go build ./...
go vet ./...
go test ./... -count=1
go run ./cmd/tos build all
# 逐目标 release 构建，并用 mklfs -v 检查 csc/rvm/rcc
for t in esp32c3-generic esp32c6-generic rpi-pico rpi-pico-smp \
         atk-dnr2350am atk-dnr2350am-smp atk-dnr2350am-rv32 atk-dnr2350am-rv32-smp \
         rpi-pico2 rpi-pico2-smp rpi-pico2-rv32 rpi-pico2-rv32-smp \
         esp32p4-generic esp32p4-smp; do
  go run ./cmd/tos build -target "$t" -config configs/release.conf || exit 1
  build/mklfs.exe -v "build/tinyos-ramdisk-$t.bin" | grep -E 'csc|rvm|rcc'
done
go run ./cmd/tos build -target esp32c6-generic
python scripts/esp-c6/flash.py --full -p COM11
python scripts/esp-c6/accept.py -p COM11
# C6 板上：ls /bin; csc /tests/cover.c /tests/cover.rir; rvm; rcc; cover
# C6 板上：xfer 上传 rir8plus/rir8v2/rir8v2mem，再跑 rvm / rcc / native
```

## 关键输出

```text
build all: all 21 targets built
release builds: 14/14 rc=0, csc/rvm/rcc=True
default images: 20/20 non-x86 targets csc/rvm/rcc=True; only x86=False
ESP32-C6 COM11:
  C6 accept: 48/48 passed
  has tools: True
  cover rvm PASS
  cover native PASS
  rir8plus rvm/native PASS 22/22
  rir8v2 rvm/native PASS 1/1
  rir8v2mem rvm/native PASS 9/9
```

## 没跑的

- ESP32-P4 与 RP2040 实板验收：未连接，`T3/T4 NOT RUN`，待接板后补测。
- 10 分钟 T4 soak：本轮未重跑，待 P4/2040 板测补。
- PC/x86：有意例外，`rcc` 无 x86 后端。
