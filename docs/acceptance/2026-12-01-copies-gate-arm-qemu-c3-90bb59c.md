# 手写展开拷贝的止血：memmove 方向修正 + M33 暂不展开（2026-12-01）

```text
commit:            90bb59c
change:            memmove 反向块改成降序存储；四字块只编译在 RISC-V 上
                   （ARM/i386 回到单字循环）；新增 copies_harness.c 穷举测试
baseline:          bf85a67（板侧复测：基准变快，M33 soak 复位）
target/config:     build all 默认镜像（18/18）；C3 默认镜像
board/port/image:  ESP32-C3 CH343 COM4（回归）；ATK M33 复测 `NOT RUN`（issue #96）
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4；QEMU 11.1.3；python 3.14.9
host:              Windows / PowerShell
T0:                PASS — vet 干净；go test 全绿（1 个 zig skip）；
                   copies harness 先在升序实现上 FAIL（gap=8, 3 例），改降序后 PASS
T1:                PASS — build all 18/18（x86 用 204 扇区启动预算）
T2:                PASS — smoke x86/rv32/rv32smp/arm + soak 3/3
T3:                PARTIAL — C3 accept 42/42 + mbench；ATK M33 `NOT RUN`
T4:                NOT RUN
```

## 两个问题

1. **`memmove` 反向块内升序是真 bug**（我的错）：`dst` 只比 `src` 高 4/8/12 字节时，
   先写 `dw[0]` 会覆盖同一块里还没读的 `sw[1..3]`。主机穷举（gap -40..+40 × n 0..96）
   旧顺序 555 例失败，降序 0 例。
2. **M33 soak 复位**：板侧结论是 SMP 竞态被更快的 churn 暴露，不是展开本身；
   证据看 `bf85a67`，复测计划见 issue #96。18–20 轮的“单个变体通过”对 2–10 轮的
   MTBF 没有统计力度。

## 改动

- `kernel/string.c` / `user/lib.c`：memmove 的 16 字节块从最高字开始写。
- 同一个块用 `#if !defined(__arm__) && !defined(__i386__)` 包起来：M33/M0+/i386
  回到 3a3916c 之前的单字循环，RISC-V 保留四字展开。**这是止血，不是判决**——
  竞态修好、M33 40+ 轮干净后再打开。
- `internal/build/testdata/copies_harness.c` + `hosttests_test.go`：对齐 × 长度 ×
  重叠（-40..+40）穷举，参考实现用 volatile 字节循环，不会被编译器换成被测函数。

## 命令与结果

```sh
# 先证明 harness 能抓住旧实现
python toggle_memmove.py break && go test -run 'TestHostHarnesses/copies' ./internal/build
#   FAIL memmove so=128 dof=136 n=32 gap=8 byte=144 got=a2 want=da
go test -count=1 ./...                              # 全 PASS
go run ./cmd/tos build all                          # all 18 targets built
go run ./cmd/tostest smoke -target x86 ...          # SMOKE TEST OK（rv32/rv32smp/arm 同）
python scripts/soak.py --cycles 3 --targets rv32,rv32smp,arm   # 3/3
python scripts/esp-c3/flash.py --full -p COM4 && python scripts/esp-c3/accept.py -p COM4
```

C3（RV32，块保留）：

```text
memcpy:  2048 KiB in 21 ms   97523 KiB/s
memset:  2048 KiB in 11 ms  186181 KiB/s
memmove: 2044 KiB in 24 ms   85166 KiB/s
pipe:    1024 KiB in 30 ms   34133 KiB/s
```

## 没跑的

- **ATK M33 上的止血复测**：`NOT RUN`，需要板侧跑 issue #96 的 40 轮矩阵
  （当前默认镜像 = 不展开的 M33，应当回到 40 轮干净）。
- **ATK RV32**：`NOT RUN`；块在 RV32 上保留，预期仍是 bf85a67 的数字
  （mem 13 ms、pipe 23 ms）。
- **T4**：`NOT RUN`。
