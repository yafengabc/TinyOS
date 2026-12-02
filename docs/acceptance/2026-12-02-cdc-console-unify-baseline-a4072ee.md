# CDC 控制台后端收敛：基线（2026-12-02）

```text
commit:            a4072ee（v0.7.0 之后的 main，改动前）
change:            RP2 三个 CDC 控制台后端收敛的开始：先记基线，再动代码
baseline:          v0.7.0（576447b → a4072ee）
target/config:     build all 默认（18/18）
board/port/image:  QEMU x86/rv32/rv32smp/arm；ESP32-C3 CH343 COM4
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4；QEMU 11.1.3
host:              Windows / PowerShell
T0:                PASS — vet 无输出；go test -count=1 ./... 全绿
T1:                PASS — build all 18/18
T2:                PASS — smoke x86/rv32/rv32smp/arm；soak 3/3
T3:                基线参考 — C3 accept 42/42（0.7.0 发布前同一代码）
T4:                NOT RUN（本重构不改调度/负载）
```

## 为什么做这件事

同一条 USB CDC 控制台在三个端口上各写了一遍（`drivers/usb/rp2350`、
`rp2350rv`、`rp2040`，外加 C3 的 USJ）：ring、满了怎么丢、没有主机读时怎么办、
boot 等待、flush 顺序，全都是各写各的。0.7.0 之前的 DTR 缺陷就是这种分叉的产物：
RV32 一份加了「DTR 低就丢」的守卫，ARM 一份没有，同一个 TinyOS 在两个 ISA 上
表现不同，工具侧还得为此特判。

`fb3023c` 已经把用户可见的差异消掉（RV32 默认不再看 DTR），但代码仍是三份。
这次收敛的目标是**让策略只有一份**，新增端口不再靠复制粘贴。

## 计划

1. **TX ring 先行**（本阶段）：抽 `drivers/usb/cdc_tx_ring.h`，三个端口共用；
   host harness 钉住契约（保留 1 槽、满丢新、跨 wrap 顺序、clear、长随机交错）。
2. RX 队列按同一模式收敛（`usb_rxq_*` 在 rp2350/rp2040 已经几乎相同）。
3. 视差异再收敛 console API（putc/room/flush/getchar）与 boot 等待；
   IRQ 方式（NVIC / XH3IRQ / poll）保留在端口里，不进公共层。

## 基线尺寸（默认镜像，ELF 字节）

```text
kernel-rpi-pico.elf            248656
kernel-rpi-pico-smp.elf        257152
kernel-rpi-pico2.elf           198116
kernel-rpi-pico2-smp.elf       198516
kernel-rpi-pico2-rv32.elf      201060
kernel-rpi-pico2-rv32-smp.elf  217892
kernel-esp32c3-generic.elf      81128
```

## 判据

- T0/T1/T2 与基线逐项一致；host harness 全绿；
- 三个 RP2 端口的行为不变（除外：RV32 ring 可用容量与 ARM 统一为 1023 B，
  这在收敛提交里单独说明）；
- 板级回归（ATK M33/RV32、Pico 2 ARM/RV32、RP2040）由板侧按 T3 复跑，
  本卡不把 `NOT RUN` 写成 PASS。

## 命令

```sh
go vet ./...
go test -count=1 ./...
go run ./cmd/tos build all
go run ./cmd/tostest smoke -target x86|rv32|rv32smp|arm ...
python scripts/soak.py --cycles 3 --targets rv32,rv32smp,arm
```
