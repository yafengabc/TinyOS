# RP2350 Hazard3：4 KiB 窗口、16 KiB SNAP、32 KiB buddy 阈值（2026-11-29）

```text
commit:            5b27f21  win: default RP2350 Hazard3 to 4K windows with
                            a 16K SNAP grain
change:            变量收敛为三个默认值：
                     PLAT_APP_GRAIN      = 4 KiB
                     PLAT_PMP_SNAP_GRAIN = 16 KiB
                     PLAT_WIN_GRAIN_MAX  = 32 KiB
                   4K 程序占 4K；>32K 回 buddy；SNAP 仍按 16K 取整；
                   stack_align = 0，栈区给 NAPOT 16K 块，mklfs 不再用
                   窗口 grain 卡 16K 栈提示。
target/board:      rpi-pico2-rv32 / -smp、atk-dnr2350am-rv32 / -smp
                   （构建）；C3 COM4 回归；本机无 Pico 2/ATK 板
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4；LLD 23.1.4
T0:                PASS（go test ./...、go vet）
T1:                PASS 18/18
T2:                NOT RUN（本轮没有改 QEMU 路径）
T3:                Pico 2 RV32 / ATK **NOT RUN**（等上板）
T4:                NOT RUN
logs:              build/t-p15*.log（本地，不入库）
```

## 三个默认值分别管什么

```text
PLAT_APP_GRAIN = 4K
  窗口大小和 base 的最小对齐。4K 程序 = 4K 窗口，不再是 16K。

PLAT_PMP_SNAP_GRAIN = 16K
  只给 pmp_map() 的 SNAP 用。rcc 的 96 KiB 窗口在 4K SNAP 下会从
  SNAP 掉到 IMAGE（代码 RWX）；16K 保持和之前完全一样的 map。

PLAT_WIN_GRAIN_MAX = 32K
  <=32K 用 4K 紧密排列；>32K 用 buddy（36K 用 32K，csc 108K 用 64K）。
  32K 来自 6 个动态 NAPOT 条目（7 个留 1 个备用）的 host sweep：
  <=32K 的任意 page-granular wx 都保持 SPLIT，36K 开始失败。
```

栈区已经把栈分成独立的 16 KiB NAPOT 块，所以 `stack_align = 0`：
`stack_request_ok()` 走栈区分支，`mklfs` 不再收到 `--grain 4K` 去拒绝
16 KiB 的 `TOS_STACK`。`rcc`/`csc` 的栈提示不用改。

## 验证

```text
PMP harness（4K app / 16K SNAP）:
  rcc: SPLIT does not fit, SNAP chosen
  csc: SPLIT kept
  area: SPLIT kept
  sweep split=3068 snap=1032 image=80     <- 与旧 16K grain 完全一致

small-window harness（6 动态条目）:
  small: 0 failures / 1904

T0: go test ./...、go vet PASS
T1: 18/18 target 构建
C3 COM4: accept 42/42
RP2350 RIR: configs/rpi-pico2-rv32-rir.conf 构建通过
```

## 上板要跑什么

```text
python scripts/rp2350/accept33.py -p COMxx --image rpi-pico2-rv32
python scripts/rp2350/accept33.py -p COMxx --image rpi-pico2-rv32-smp
```

重点：

- `ps` 的 4 KiB 小程序 `wink` 应为 4；
- `csc`/`rcc` 仍加载，`prot rodata/heap/stack` 仍 PASS；
- `free`/`stk` 的 16384 → 32768 → 16384 不变；
- `kthreadtest`/`deep 3` 不回归。

## 没验证什么

- Pico 2 RV32 / ATK 实机 T3/T4 未跑（本机只有 C3 COM4）。
- `stack_align = 0` 是新配置；栈区分支和 `stack_request_ok()` 在 host 上
  已检查，但 NAPOT 栈块仍要板上 `prot stack` 证明。
- ARM M33 不受影响：`PLAT_APP_GRAIN` 本来就是 4K。
