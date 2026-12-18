# toscc 当前状态与后续工作（2026-12-18 快照）

> 快照：`d00d784`（代码 HEAD `988920e`），已创建并推送标签
> **`toscc-2026-12-18`**。后续回到 toscc 工作可从该标签 / 分支开始。
> 详细优化路线见 [`TOSCC-OPT-ROADMAP.md`](TOSCC-OPT-ROADMAP.md)，每次硬件/体积
> 验收记录见 [`acceptance/README.md`](acceptance/README.md)。

## 1. 当前总结

toscc 的 RV32 日常优化链已经完整可用，且 **RV32C 基础指令 + 链接期压缩 + ELF
裁剪 + 体积档位 + 尾调用 + ARM 两处正确性修复** 均已提交并验证。

- 代码生成目标：`rv32` / `esp32c3` / `rv32nc` / `arm` / `rp2040` / `rp2350`。
- 编译选项：`-rvc` / `-no-rvc`、`-O2`（默认）、`-Os`（展开上限 4x）、`-Oz`（关闭
  RV32 循环展开）。
- RV32C：排除 FP（F/D）、RV64C 和可选 Zcb/Zcmp/Zcmt 后，基础整数 C 指令集已完整；
  前向/回边分支与跳转、`c.jal`/`c.jr`/`c.jalr`/`c.lui` 等均支持。
- 体积：默认 `fair` raw **2756 B** / `.tos` **1706 B**；`-Oz` raw **1716 B** /
  `.tos` **1538 B**。
- 速度：ESP32-C3 默认 `fair` 全部快于 clang `-O2` 参考（见下表）。
- 正确性：C3、Pico 2 Hazard3 RV32、Pico 2 Cortex-M33 ARM 的 `fair`/差分程序
  校验和一致；ARM 上 `diff_const`/`diff_misc` 的问题已修复并上板验证。
- 硬件测试完整性：Pico 2 的 `accept33` 运行时检查全过（RV32 17/17、ARM 17/17），
  但仅接 USB CDC、未捕获上电早期 boot banner，因此不作为 20/20 关门证据；T4 10/30
  分钟 soak 尚未在本轮执行。

## 2. 已完成的关键提交

### RV32 代码生成 / IR

- RV32 pointerizer 正确性（`296348a`）、使用全部 12 个 callee-saved 寄存器
  （`5453541`）、CFG 活跃性驱动的循环外提（`7a6ae62`）。
- IR 常量折叠与代数化简（`f2c2fbc`）、局部 CSE/load 去重（`e43a10c`）、全局
  常量/表达式 GVN（`c9243eb`）、DSE（`c7dca03`）、block-local mem2reg
  （`c9243eb`）。
- 常量 div/rem 商共享（`3a0dace`）、`mulhsu` magic、无符号全范围 2 的幂/
  magic 除法（`2b329d8` / `726d4d4`）。
- 循环旋转、指针化、常量/不变量外提、load-use 调度、分组循环展开及尾部标量循环
  （`105a005`、`aab3e27`、`d0e63b6`、`c05e8d2`）。
- 尾递归模结合律优化（`d9657b2`）、call 结果 a0 转发（`11cedeb`）、call-safe
  callee-saved 分配（`e40d7ab`）、小函数多调用点内联（`b914051`）。
- RV32 尾调用 + 栈逃逸分析（`547b6e8`），修复调用参数被折叠进死栈存储等 ARM
  正确性问题（`988920e`）。

### RV32C 与链接器

- RVC 起步与栈访问压缩：`c.mv/c.li/c.addi/c.add/c.lw/c.sw/c.ret/c.lwsp/c.swsp`
  （`95bea90`、`05da89b`）。
- 标签对齐 + 执行段 NOP 填充、仅对齐分支目标（`524aff7`、`d235d3b`）。
- 扩展 ALU/移位/栈地址：`c.addi16sp/c.addi4spn/c.sub/c.xor/c.or/c.and/
  c.slli/c.srli/c.srai/c.andi`（`95fbdf3`）。
- 回边分支/跳转压缩（`00cb94a`），后补齐 `c.jal/c.lui/c.jr/c.jalr/c.nop/
  c.ebreak/c.add`、前进分支/跳转 `short` 布局迭代、ELF `EF_RISCV_RVC`
  （`3eb5654`）。
- 汇编器支持同 section 回边调用 `c.jal`、跨对象 `j/jal` 重定位。
- 链接期 `RVCall` → `jal`（`5e1e341`）、`RVCall/RVJal` → `c.jal/c.j`（`6673a90`）；
  新增 `RVCJ/RVCB` 内部重定位；按 4 字节对齐 anchor 成对缩短，避免取指对齐回退。
- ELF 裁剪：`ld.Options.Trim` 去掉 section header / shstrtab（`43a7cbb`）。
- 体积档位：`-O2`/`-Os`/`-Oz`（`aa28ef6`）。

### CLI

- `-rvc` / `-no-rvc`：覆盖 target 默认（`rv32`/`esp32c3` 开，`rv32nc` 关）；
  非 RV32 显式传入报错（`638f42e`）。
- `-O2` 默认 / `-Os` / `-Oz` 控制 RV32 循环展开（`aa28ef6`）。

## 3. 当前体积与性能基线

### `bench_fair.c`（ESP32-C3 默认 RVC）

| 配置 | raw ELF | LZ4TOS payload | `.tos` 文件 |
|---|---:|---:|---:|
| toscc 默认（`-O2`） | 2756 B | 1678 B | 1706 B |
| toscc `-Os` | 2100 B | 1640 B | 1668 B |
| toscc `-Oz` | 1716 B | 1510 B | 1538 B |
| toscc `-no-rvc` | 3540 B | 2047 B | 2075 B |
| clang `-O2` 对照 | 1926 B | 1528 B | 1556 B |
| clang `-Oz` 对照 | 1734 B | 1347 B | 1375 B |

差分默认构建：`diff_const.c` raw 3328 / payload 2322 / `.tos` 2350 B；
`diff_misc.c` raw 2496 / payload 1851 / `.tos` 1879 B。
`user/hello.c` 单文件：raw 896 / `.tos` 766 B。

### 实测耗时（校验和一致）

| 内核 | ESP32-C3 默认 | ESP32-C3 `-Oz` | Pico 2 RV32 默认 | Pico 2 ARM 默认 | clang O2 (C3) |
|---|---:|---:|---:|---:|---:|
| fib | 14 ms | 13 ms | 13 ms | 15 ms | 15 ms |
| loop | 106-107 ms | 193-194 ms | 118-124 ms | 370-371 ms | 290 ms |
| array | 241-242 ms | 429-430 ms | 210-223 ms | 344 ms | 396 ms |
| div | 656-657 ms | 657 ms | 423-424 ms | 1471-1472 ms | 734 ms |
| chase | 190 ms | 283-284 ms | 178-179 ms | 415 ms | 232 ms |
| switch | 230 ms | 230 ms | 212 ms | 376 ms | 248 ms |

- C3：COM4，ESP32-C3-MINI-1，CH343 UART0 115200。
- Pico 2 RV32：COM10，RP2350 Hazard3 RV32IMAC ×2 @150 MHz，`rpi-pico2-rv32-smp`。
- Pico 2 ARM：COM10，RP2350 Cortex-M33 ×2 @150 MHz，`rpi-pico2-smp`。
- clang 对照：`tos deploy -target esp32c3-generic -opt -O2/-Oz`，同一链接脚本。

## 4. 验证状态

### T0（`988920e` 及后续文档快照）

- `goc32`、`goc32/internal/native32`、`goc32/internal/as`、`goc32/internal/ld`
  `go test ./... -count=1`：PASS。
- TinyOS `go build ./...`、`go vet ./...`、`go run ./cmd/tos build -target rv32`：
  PASS；`user/hello.c` toscc 单文件编译 PASS。
- TinyOS 全量 `go test ./... -count=1`：PASS / 全绿（`TestPinnedToolchainSources` 两侧已同步：TinyOS 侧 `03f4880` 的 RIR8/板级窗口更新已同步回 `tinyos-script` main `2893575`，`python tools/test.py` 为 `ALL TESTS PASS`）；
- 测试日志保存在本地 `build/testlogs/`（不提交原始日志）。

### 硬件平台

| 平台 | 状态 | 说明 |
|---|---|---|
| ESP32-C3 COM4 | PASS（板测基线；本轮 COM4 未接） | 多轮 fair + diff 一致；上次刷写/回归已清 `/tests` 临时文件；`eb5f0dd` 最小 ESP-NOW-only **仅构建**：kernel 363,344 B / RAM end `0x403ad730`（相对 WiFi nonet +1.53 KiB flash / -416 B static RAM），硬件 NOT RUN |
| Pico 2 Hazard3 RV32 SMP | PASS（运行时） | `toscc -target rv32` fair/diff/misc 全部校验一致；`accept33` 运行时 17/17；boot banner 未采集（仅 USB CDC） |
| Pico 2 Cortex-M33 ARM SMP | PASS（修复后） | `diff_const`/`diff_misc`/probe 与 clang 一致；`accept33` 运行时 17/17；boot banner 未采集 |
| ESP32-C6 COM11 | PASS（port + XIP + GPIO + ADC/SPI/I2C/PWM + 160 MHz，10 min T4） | `a862d4c` 全 SRAM 初版；`859525b` XIP（.text/.rodata 在 flash 0x42004000，kernel SRAM 48 KiB / tasks 432 KiB）；`b58971e` GPIO 驱动（31 脚）；`c246c8c` ADC1/SPI2/I2C/PWM/USB-Serial/JTAG 驱动，并把 I2C/SPI/PWM 公共核心抽到 `drivers/`（C3/C6/P4 共用，板级只定义引脚）；`1355457` 系统时钟切到 160 MHz（SPLL 480/3，AHB/APB 40 MHz，MSPI 80 MHz，ADC 复用 BBPLL）；UART0 shell、PLIC tick、ROM flash littlefs 读写、PMP/异常、reboot 均在 COM11 实测；`accept.py` 45/45（`--usb-port COM12` 47/47）；T4 10 分钟 soak 283 cycles 0 错误 0 泄漏；USJ 原生 USB 主机命令/双控制台/`xfer` 6/6 已实测（`e37398a`）；WiFi/BLE 未移植 |
| ESP32-P4 / ATK / RP2040 | NOT RUN | 当前未接板或未纳入本轮实测 |
| T4 soak（10/30 min） | C6 PASS 10 min；其他 NOT RUN | ESP32-C6 COM11 10 分钟 soak 283 cycles（0 errors/resets/泄漏）；SMP 10/30 min 代际 soak 本轮未跑 |

## 5. 以后要做（按优先级）

### 5.1 ESP32-C6 移植（现在开始）

> 初版 port 已完成（`a862d4c`），并已实现内核 XIP（`859525b`，验收见
> `docs/acceptance/2026-12-18-esp32c6-xip-esp32c6-generic-859525b.md`）：
> .text/.rodata 在 flash 0x42004000 原地执行，kernel SRAM 从 ~117 KiB 降到 48 KiB，任务区 432 KiB；
> UART0 shell、TIMG0+PLIC 1 kHz tick、ROM flash littlefs 读写、PMP/异常、reboot 均在 COM11 实测；
> C3 COM4 accept 43/43 回归通过。GPIO 驱动已移植（`b58971e`，验收见 `docs/acceptance/2026-12-18-esp32c6-gpio-b58971e.md`）：GPIO0..30，`accept.py` 32/32；ADC/SPI/I2C/PWM 及 C3/C6/P4 公共驱动已移植（`c246c8c`，验收见 `docs/acceptance/2026-12-18-esp32c6-peripherals-c246c8c.md`）：`accept.py` 44/44；
> 10 分钟 T4 soak 283 cycles、0 errors/resets/泄漏。USJ 原生 USB 主机命令/双控制台/`xfer` 6/6 已实测；WiFi/BLE 仍 NOT RUN/待做。


当前只有芯片识别证据（COM11，ESP32-C6 QFN40 rev0.1，160 MHz），仓库中
`targets/`、`board/`、`drivers/` 均无 `esp32c6` 支持；不能把 C3 镜像直接当
C6 固件刷写。移植至少需要：

1. **芯片/板级配置**：新增 `board/esp32c6-generic`（`chip = esp32c6`、
   `march = rv32imac`、SRAM/flash 参数、窗口 grain/stack/guard、`drivers`、
   `features`）；在 `internal/build` 的 `Chips`/ISA 表登记 `esp32c6`；新增
   `targets/esp32c6-generic.conf`。
2. **启动与内存**：C6 的 SRAM/IRAM 映射、linker script（先全 SRAM 或 C6 XIP）、
   `arch/rv32/start.S`/`arch/rv32/platform.c` 的 C6 适配（PMP/trap/时钟/控制台）。
3. **UART/控制台**：UART0 时钟、波特率、RX/TX FIFO 与中断；先用 CH343 UART0
   做 shell 控制台。
4. **定时器/中断**：TIMG0、系统定时器或 C6 对应 timer/interrupt matrix 映射、
   tick 中断、watchdog 关闭策略。
5. **Flash/littlefs**：C6 的 SPI flash 读/写/擦除（ROM API 或 SPI 寄存器驱动）、
   分区偏移、flash 大小检测、`plat_block_*`。
6. **镜像打包**：`internal/build/espimage.go` 增加 ESP32-C6 的 chip ID/loadable
   地址范围/镜像头格式校验；核对 esptool C6 烧写流程和 SHA/checksum。
7. **调试与回归**：先做 UART echo / banner 探针，再做 shell/exec/littlefs，
   最后补 `scripts/esp-c6/flash.py`、accept 测试与验收卡；移植期间保留 C3 固件
   不覆盖原 C6 示例直到新镜像验证可回滚。

### 5.2 编译器 / 代码生成

- **P1-1 全局跨基本块寄存器分配**：目前只有 block-local 分配 + call-safe
  callee-saved 分配；主函数仍有大栈帧（848 B 级）和大量 `sw/lw sp`。
- **P1-2 phi 版跨基本块 mem2reg / SSA**：目前只做无环 block 内 promotion；
  `if/loop/switch` 中的局部变量仍反复落栈。
- **P1-3 通用 IR 优化**：通用 LICM（不依赖 RV32/ARM 汇编层 hoist）、更多
  IR 化简/GVN/load 消除；可同时减小 `main`/`putint` 等函数体积。
- **默认体积策略 / 展开预算**：默认展开贡献约 1 KB raw（但 LZ4 压缩后只增加
  约 160 B）；可在保持速度的前提下引入函数级/热循环预算，或进一步降低
  `-Os` 档位成本。
- **ARM 后端补齐**：
  - 通用 ARM tail-call/shrink-wrap 尚未实现（RV32 已有 tail-call pass）；
  - Thumb-1/RP2040 的 P0-3 循环优化与硬件回归因无板仍待办；
  - 增加更多 ARM 代码体积优化与必要回归（本次已修 `srem` MLS 双相减和调用参数
    活跃性问题，新增单测）。
- **RVC 扩展面**：基础 RV32C 已完成；FP/RV64C/Zcb/Zcmp/Zcmt 目前平台不需要。
  可在未来补齐显式 `jr`/`jalr rd, 0(rs)` 等汇编语法别名（非编码缺失）。

### 5.3 硬件与测试补齐

- Pico 2 接 UART0 转接器后重抓 `[A]..[E]` boot banner，补完整 `accept33`
  20/20 关门证据；再跑 T4 SMP 10 分钟（release 1 次，kernel/scheduler gate 30 分钟）。
- RP2040 (`rpi-pico-smp`) 接板后跑 USB CDC `scripts/rp2040/accept.py` 与 T4。
- ESP32-P4 / ATK 当前未接或非本轮目标，标记 `NOT RUN`。
- TinyOS `TestPinnedToolchainSources` 的 pinned 源码漂移需要单独修复/更新；
  当前运行全量测试会报已知失败。
- ESP32-C6 port 完成后再把 C6 加入 `docs/TESTING.md`、多平台矩阵与验收卡；
  在此之前 C6 上所有 TinyOS/toscc 测试明确标记 `NOT RUN`。

### 5.4 工程清理

- 当前工作区存在本地 untracked 文件（`configs/p4-kthreads.conf`、`scripts/tmp-*.py`、
  `rv32emu-c/`、`.agent/`、旧验收卡等），不要误提交；需要时单独整理。
- 原始 benchmark/diff 源在临时目录，未提交；如需长期保留可移到仓库外基准目录。
- 协议/命令说明见 `docs/TESTING.md`；每次新验收继续在
  `docs/acceptance/` 新增卡片并加入 `acceptance/README.md`。
