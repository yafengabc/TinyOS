# RP2040 回归：RV32 CDC 背压提交后的两镜像 T3 accept（2026-12-03）

```text
commit:            194acfd（HEAD；代码内容与 87cbe18 相同，合并只多 docs）
change:            RP2040 回归 —— 87cbe18（RV32 CDC tx room / UART LCR_H / H3 IRQ）
                   没有改 RP2040 路径，本轮重跑 rpi-pico / rpi-pico-smp 的 T3
baseline:          none（回归，无 RP2040 代码改动）
target/config:     rpi-pico / rpi-pico-smp / defaults
board/port/image:  RP2040 Pico；COM19 UART0/CH343 115200、COM29 USB CDC（2e8a:000a）；
                   build/tinyos-rpi-pico.uf2、build/tinyos-rpi-pico-smp.uf2
toolchain:         go 1.27.1, clang 23.1.4, qemu 11.1.2, python 3.14.0
host:              Windows 10.0.17763 x64
T0:                NOT RUN 本轮（同 HEAD 的 T0/T1/T2 见 87cbe18 的验收卡）
T1:                NOT RUN 本轮（同上；两目标单独构建通过）
T2:                NOT RUN 本轮（同上；本轮只跑 RP2040 板侧）
T3:                PASS — accept.py 两镜像各 30/30，走板载 USB CDC
T4:                NOT RUN — 本轮无锁/内存/flash/窗口改动
logs:              not kept（原始串口输出不入库）
notes:             刷机走 COM19 Ctrl-D → RPI-RP2，无物理按键
```

## 执行的命令与结果

```sh
go run ./cmd/tos build -target rpi-pico          # build ok
go run ./cmd/tos build -target rpi-pico-smp      # build ok

# 刷机（COM19 发 Ctrl-D，G: 出现 RPI-RP2 后复制；随后 CDC 重新枚举为 COM29）
python scripts\rp2350\flash.py -p COM29 \
  --uf2 build\tinyos-rpi-pico.uf2 --boot-uart COM19 --no-uart-tail
python scripts\rp2040\accept.py -p COM29 --dtr
# 记录为 rpi-pico（该轮已刷入单核镜像；accept 报告行未带 --target，显示 "?"）

python scripts\rp2350\flash.py -p COM29 \
  --uf2 build\tinyos-rpi-pico-smp.uf2 --boot-uart COM19 --no-uart-tail
python scripts\rp2040\accept.py -p COM29 --dtr --target rpi-pico-smp
```

两次刷机都在 Ctrl-D 后约 1 s 出现 `RPI-RP2`，UF2 复制完成后盘符消失、CDC 重新
枚举回 COM29。

## 关键输出

```text
PASS  identity: RP2040 + board name            Cortex-M0+ (RP2040) / thumbv6m
PASS  clock advances with wall time            delta=1.051 s wall=1.051 s
PASS  long output: ls /bin complete            50 names, wc says 50
PASS  long output: cat /readme.txt complete    bytes 1439/1439 lines 37/37 words 244/244
PASS  fault isolation (skipped: dump is UART0-only) cdc console; no dump expected, prompt must return
PASS  dd/rm round 1                            write+verify+unlink
PASS  dd/rm round 2                            write+verify+unlink
PASS  cover: rvm and native agree
PASS  state: rvm and native agree
PASS  ready: rvm and native agree
PASS  no panic/fault in the transcript

ACCEPT OK 30/30
target: ?        port: COM29  console: usb-cdc      # rpi-pico

ACCEPT OK 30/30
target: rpi-pico-smp  port: COM29  console: usb-cdc
```

## 说明

- 长输出检查走的是板载 USB CDC（`console: usb-cdc`），不是 UART0，覆盖了
  `cat /readme.txt` 的 1439 B 全量输出与 `ls /bin` 的 50 个名字。
- 两块镜像的 onboard toolchain 链路（csc → rvm → rcc → native）三组用例全部一致。
- 单核那轮的 accept 输出行没有 `--target`，显示 `target: ?`；镜像确实是
  `build/tinyos-rpi-pico.uf2`（刷机命令见上），不是判据缺口。

## 没跑的

- **T0/T1/T2 本轮未重跑**：HEAD 相对 87cbe18 只多出验收卡与索引合并，不含代码；
  87cbe18 的 T0/T1/T2 结果见
  [RV32 CDC tx room](2026-12-03-rv32-cdc-tx-room-atk-dnr2350am-rv32-smp-87cbe18.md)。
- **T4**：本轮没有锁/内存/flash/窗口改动；RP2040 的 T4 soak 不在本次范围。
- **RP2350 两镜像**未在本轮重跑（上次 ATK RV32 SMP 的 CDC 证据见上一张卡）。
