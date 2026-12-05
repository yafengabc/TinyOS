# 贡献指南

> 规范性规则以 [`../AGENTS.md`](../AGENTS.md) 为准（对所有 agent 强制）。
> 本文件是给人看的入口：改什么、跑什么、交什么。

## 提交前必读

1. [`AGENTS.md`](../AGENTS.md) — 规范性规则（测试纪律、安全、硬件）
2. [`TESTING.md`](TESTING.md) — T0–T4 分级、命令、证据模板
3. [`CONCURRENCY.md`](CONCURRENCY.md) — **改锁前必读**，全局锁总表与锁序
4. [`PLATFORM-CONTRACT.md`](PLATFORM-CONTRACT.md) — **加 `plat_*` 前必读**

## 按改动类型决定要跑什么

| 改动 | 必须跑 |
|---|---|
| 只改文档 | T0（build + tests） |
| 构建系统 / target / config | T0 + T1（全部可构建目标）+ T2 smoke |
| 内核、调度、进程、锁、tty/console | T0 + T1 + T2（smoke + soak）+ T3 ATK SMP，共享路径还要 C3 |
| arch / board / 移植 | T0 + T1 + 该架构的 T2 + 该板子的 T3 |
| 驱动 | T0 + T1 + 可模拟则 T2 + 带该设备的板子 T3 |
| 用户态 / libc / shell | T0 + T1 + T2 smoke + 涉及控制台则 T3 |
| LZ4TOS / ELF / ABI / 协议 | T0 + T1 + T2 full + 兼容向量 + T3 |
| 共享头 / `user/lib.h` | T0 **含 toscc 样例编译**，加上触及的其它行 |
| toscc（`goc32/`） | toscc 与 native32 的 `go test`、一次样例编译、QEMU 单文件循环 |

T0–T4 的定义与确切命令在 [`TESTING.md`](TESTING.md)。

## 常用命令

```sh
# T0
go build ./... && go vet ./... && go test ./... -count=1

# T1：全部 18 个目标
go run ./cmd/tos build all

# T2：QEMU smoke + soak
go run ./cmd/tostest smoke -target rv32
go run ./cmd/tostest smoke -target rv32smp
go run ./cmd/tostest smoke -target arm
python scripts/soak.py --cycles 3 --targets rv32,rv32smp,arm

# T3：真机（板子插上之后）
python scripts/esp-c3/flash.py --build -p COM4
python scripts/esp-c3/accept.py -p COM4          # 42 项
python scripts/rp2350/accept33.py --image <img> --uf2 build/tinyos-<img>.uf2
python scripts/rp2040/accept.py                  # 必须走板载 USB CDC
```

## 硬件验收政策

- **RP2350 Pico 2（`rpi-pico2-smp` / `rpi-pico2-rv32-smp`）是 issue 关闭的门槛。**
  需要硬件的 issue 在这两张镜像上关闭。ATK 仍受支持、仍构建，但不是门槛。
- **ESP32-C3 由实现方自己测**，记录在 `docs/acceptance/`，不需要单独 issue。
- **RP2040 回到 T3 矩阵**（2026-11-23）：改 `arch/arm`、board、驱动、内核、
  控制台或共享头，必须跑 `scripts/rp2040/accept.py`，且**走板载 USB CDC**
  （2e8a:000a）——UART0 路径不覆盖 USB 路径。BOOTSEL 仍是物理按键，
  这是唯一手动步骤，不是跳过理由。
- **镜像板级专属**：不要拿 ATK 的运行当 Pico 2 的证据，反之亦然。
  同一块硅片不是同一块板（LED / 引脚 / flash）。
  唯一例外：负载不碰板级外设的 soak（调度、窗口、pipe、堆），
  两块 RP2350 板可互相顶替，但卡片必须写明跑的是哪块。
- **T4 soak 预算**：只在每个 ISA 的 SMP 镜像上跑。每个 release 10 分钟，
  调度/内核代际门槛一次 30 分钟。10 分钟跑挂或失败就升到 30。

## 不可协商项

1. **没有日志的测试等于没跑。** 报告确切命令、目标、构建配置、宿主工具链、结果。
   "看起来没问题"不是证据。
2. **绝不为变绿而削弱测试。** 不删、不注释、不加 `t.Skip`、不重新生成 golden
   来匹配新输出。行为真的变了就**单独一个 commit** 改测试并说明原因。
3. **重构从基线开始。** 第一个改动前记录 commit 与完整 T0/T1/T2 结果，
   之后跟基线比，不跟记忆比。
4. **说清什么没跑。** 没做的硬件测试是 `NOT RUN`，不是 `PASS`。
   只构建 / 只 QEMU 是有效结果，只要标注。
5. **不动本地状态。** 不提交 `tos.conf`、`scripts/tmp-*.py`、`build/`、`tmp/`。
   不刷不是本次改动目标的板子。

## 提交规范

**职责分离**：性能/codegen 优化与重构/清理**拆成独立 commit**。

commit message 要包含：
- 改了什么、为什么
- 实测尺寸变化（`.text` / `.rodata` / `.bss` / `__kernel_end` / `__app_base`）
- 跑了哪些级别、结果
- 验收卡路径（`docs/acceptance/YYYY-MM-DD-<slug>-<sha>.md`）

提交前 checklist（`AGENTS.md`）：

- [ ] T0 绿，skip 列表没变长
- [ ] 按上表跑够了级别
- [ ] 结果写进 `docs/acceptance/` 并挂进其 README 索引；原始日志不进 git
- [ ] 变更描述里有日志与确切命令
- [ ] 没有削弱/跳过/golden 更新（除非单独 commit 并解释）
- [ ] 需要硬件但没有 → 写 `NOT RUN` 并在 `OPEN-ITEMS.md` 记下阻塞原因

## 文档改动

- 数字必须可复现：写"实测"就附命令或验收卡链接，**不写估算值**。
- 文档与源码冲突时**改文档**，并在 commit 里说明；不要为了文档好看去改代码。
- 术语统一见 [`FAQ.md`](FAQ.md) 末尾的术语对照表。
- 新增文档先挂到 [`docs/README.md`](README.md) 的对应受众下，否则等于没写。
- 发现源码里的注释过期（例：`heap.c:23` 仍写 C3 堆 8 KiB）→ 记进
  `OPEN-ITEMS.md` 或直接修，不要在新文档里重复错误数字。

## 已知的"看起来像 bug 其实不是"

- `priotest` 1 hog 判据约 **20% 偶发 FAIL**（同镜像 A/B 各 20 次：16 / 17 PASS）。
  **判断回归必须连跑 ≥3 次、样本 ≥10**，单次 FAIL 不作数。
- `sched_pick()` 的线性扫描**不是**待优化项：实测"跳过切到自己的空转只回收 0.03%"，
  代价是取 tick 路径的代码不是里面的记账。
- FS 读缓存 512→4096 **实测无收益**（175 vs 177 ms），已否决。
- 传输丢字节**先查内核计数器**（`in`/`drop`/`take`/`ovf`）证明字节有没有进内核，
  再怀疑上层。
