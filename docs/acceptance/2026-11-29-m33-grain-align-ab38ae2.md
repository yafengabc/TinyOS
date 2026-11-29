# M33 / PMSAv8：窗口只按 grain 对齐（2026-11-29）

```text
commit:            ab38ae2  arm: PMSAv8 ports place windows by grain too
change:            RP2350 ARM baseline（PMSAv8）设
                   PLAT_WIN_ALIGN_BUDDY = 0，窗口只按 4 KiB grain 对齐；
                   Hazard3 overlay 保持 1（NAPOT），qemu-mps2 / ARMv7-M
                   保持 1（RASR 的 2 的幂尺寸）。
target/board:      rpi-pico2 / -smp / -rv32 / -rv32-smp、
                   atk-dnr2350am / -smp / -rv32 / -rv32-smp（仅构建）
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4；LLD 23.1.4
T0:                PASS（go test ./...、go vet）
T1:                PASS 18/18
T2:                NOT RUN（本轮没有改 QEMU 路径；T0/T1 覆盖构建）
T3:                **NOT RUN**（本机没有 Pico 2 / ATK 板；需要四个
                   RP2350 镜像的 accept33 + kthreadtest）
T4:                NOT RUN
logs:              build/t-p12*.log（本地，不入库）
```

## 为什么 M33 可以

ARM 的两代 MPU 不是同一种形状：

- **ARMv7-M（Cortex-M3，qemu-mps2）**：`RASR` 存的是尺寸的 log2，区域必须是
  **自然对齐的 2 的幂**；一个 48 KiB 窗口要拆成多个块，基址低位直接影响
  区域数。这里必须保留 buddy 优先。
- **ARMv8-M PMSAv8（Cortex-M33，RP2350 ARM）**：`RBAR/RLAR` 是 **base + 包含
  式 limit**，32 字节粒度，**没有 2 的幂尺寸规则**。code/data/stack/guard
  四个区域已经足够，基址低 16 位不会改变区域数或 W^X。因此只按 grain
  对齐即可，省掉 buddy 造成的空洞。
- **Hazard3（RP2350 RV32）**：NAPOT PMP，仍然是自然对齐的 2 的幂，保留
  buddy。

所以 `PLAT_WIN_ALIGN_BUDDY` 的判据不是“ARM 就是 buddy”，而是“区域是否
必须自然对齐的 2 的幂”：

```text
flat / TOR PMP / PMSAv8 : 0
NAPOT PMP / ARMv7-M MPU : 1
```

## 验证

```text
T0: go test ./... PASS；go vet PASS
T1: 18/18 target 构建
RP2350 八个镜像（四个 Pico 2 + 四个 ATK）全部构建通过
```

M33 的 PMSAv8 writer 在 `arch/arm/platform.c` 里没有对齐/尺寸规则；本轮
只改窗口放置，不改 writer。Pico 2 的 T3 仍是关闭证据，需在板上跑：

```text
python scripts/rp2350/accept33.py -p COMxx --image rpi-pico2
python scripts/rp2350/accept33.py -p COMxx --image rpi-pico2-smp
python scripts/rp2350/accept33.py -p COMxx --image rpi-pico2-rv32
python scripts/rp2350/accept33.py -p COMxx --image rpi-pico2-rv32-smp
```

重点看 `free`/`stk` 的 16384 → 32768 → 16384、`deep 3` 的 kill、以及
`kthreadtest` 的 overflow/1000 mixed；M33 的 `D prot` 四项仍需全 PASS。

## 没验证什么

- Pico 2 / ATK 实机 T3/T4 未跑（本机只有 ESP32-C3 COM4）。
- 没有改 Hazard3 / ARMv7-M 的 writer 或对齐规则；它们仍走 buddy。
- 如果 accept33 出现窗口/区域异常，先回到 `PLAT_WIN_ALIGN_BUDDY=1` 对比，
  再查 PMSAv8 的 base/limit 计算。
