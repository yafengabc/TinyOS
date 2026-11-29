# RP2040 栈区：先分配栈 + 平坦端口按 grain 对齐（2026-11-29）

```text
commit:            80e7e29  exec: claim the stack before the window; flat
                            ports place by grain
                   （soak 判定修正见 7a41337）
change:            RP2040 保持 16 KiB 初始栈区，16 KiB 栈运行时临时长到
                   32 KiB、退出后缩回；exec 先分配栈、再分配数据窗；
                   平坦端口 PLAT_WIN_ALIGN_BUDDY = 0，只按 grain 对齐；
                   proc->main 在 win_alloc 之前认领，失败不再泄漏窗口。
target/board:      rpi-pico / rpi-pico-smp（构建）；x86 QEMU（临时打开
                   16 KiB 栈区 + 4 KiB grain，验证同一套路径，测完已 revert）；
                   ESP32-C3 COM4、QEMU arm/rv32smp 回归
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4；LLD 23.1.4
T0:                PASS（go test ./...、go vet）
T1:                PASS 18/18（含 C3 默认、pc 等非 kthreads 镜像）
T2:                PASS smoke rv32/rv32smp/arm；soak 3/3
T3:                RP2040 **NOT RUN**（等上板）；C3 accept 42/42 +
                   kthreadtest/leave/prodcons；QEMU arm/rv32smp
                   kthreadtest/leave/prodcons
T4:                RP2040 NOT RUN
logs:              build/t-p10*.log（本地，不入库）
```

## 为什么不是 32 KiB 默认

32 KiB 是**永久占用**：`PLAT_STACK_AREA` 是初始保留，`stack_area_min_blocks`
让栈区缩不回 16 KiB。RP2040 只有 264 KiB SRAM，32 KiB 默认会一直少 16 KiB
数据窗地址空间，`free` 里 `live` 可能只有 8 KiB，但 `reserved` 是 32 KiB。

真正的失败是“16 KiB 长不上去”，不是“16 KiB 本身不够”：

- `sh` 占 4 KiB block，16 KiB 栈需要 4 个连续对齐 block；
- csc 的 108 KiB 数据窗先分配，64 KiB buddy 对齐把它放到
  `0x20020000..0x2003b000`，正好顶到数据上界；
- 栈区要长到 32 KiB 时，新下沿 `0x20038000` 落在数据窗里，
  `stack_area_grow_locked()` 拒绝；
- 失败后 `proc->main` 仍是 NULL，窗口和进程项都不回收，重试时数据窗
  最大连续块降到 44 KiB，`kthreadtest` 112 KiB 也失败。

## 改了什么

- **先分配栈**：`exec` 在 `win_alloc()` 之前认领栈块，增长只看到已有窗口；
  新窗口随后在**新的**数据上界以下分配。窗口分配失败时 `proc_retire()`
  归还已认领的栈块。
- **`proc->main` 提前认领**：任何 `win_alloc()` 之后的失败都能释放窗口和
  进程表项，不再泄漏。
- **平坦端口 grain 对齐**：`PLAT_WIN_ALIGN_BUDDY` 弱默认 1，PMP/MPU 端口
  （C3/RP2350）保持 buddy 优先；`rpi-pico`、`pc` 设为 0，`win_alloc()` 走
  `win_place_grain()`。RP2040 上 108 KiB 的 csc 窗口落在
  `0x20011000..0x2002c000`，不再产生 60 KiB 空洞，也不会贴到数据上界。
- **16 KiB 初值**：`board/rpi-pico/layout.c` 和 `board.conf` 都是 16 KiB；
  16 KiB 栈临时长到 32 KiB，退出缩回。

## 本机实测

```text
win_layout harness:
  grain-only 在 gap_start=0x20011000、108 KiB、gap_end=0x2003b000 时
  返回 gap_start；buddy 规则返回 0x20020000（旧行为，作为对照）
  win layout: ok (C3 fallback + Hazard3 buddy + flat grain + sweep)

T0: go test ./... PASS；go vet PASS
T1: 18/18 target 构建
T2: rv32/rv32smp/arm soak 3/3 PASS

C3 COM4:
  accept 42/42
  kthreadtest all ok；kthreadtest leave -> [pid ..] killed、ps 只剩 sh
  prodcons 32768 B 全量送达

QEMU:
  arm / rv32smp kthreadtest + leave + prodcons 全过
  arm 默认镜像 smoke OK

x86 临时栈区（16 KiB + 4 KiB grain + flat 对齐，测完 revert）:
  free 初始 stack area 16384 16 (live 8192, peak 16384)
  stk 4 3000 &（TOS_HEAP 96 KiB 的临时大窗口 + 16 KiB 栈）
    -> [3]；ps 显示 wink 100、stk/sz 8.3/16
    -> free stack area 32768 32 (live 24576, peak 32768)
  证明“大窗口 + 16 KiB 栈”在 16 KiB 初值下能靠先分配栈长到 32 KiB

构建:
  rpi-pico、rpi-pico-smp 通过，check-stack-area 16384
  build/tinyos-rpi-pico.uf2、build/tinyos-rpi-pico-smp.uf2
```

## 上板要跑什么（RP2040，T3/T4）

```text
go run ./cmd/tos build -target rpi-pico
go run ./cmd/tos build -target rpi-pico-smp

python scripts/rp2040/accept.py --uf2 build/tinyos-rpi-pico.uf2 -p COMxx
python scripts/rp2040/accept.py --uf2 build/tinyos-rpi-pico-smp.uf2 -p COMxx
```

重点：

- `free` 初始 `stack area 16384 16`；
- `csc`/`stk` 运行期间 `reserved` 到 `32768`，退出后回到 `16384`；
- `ps` 里 `wink` 是数据窗，`stk/sz` 是独立栈块（如 `8.3/16`）；
- `deep 3` 被杀，输出 `declare TOS_STACK` + `killing`（软件 canary，尽力而为）；
- `kthreadtest` all ok（溢出只杀 worker、1000 mixed 回基线）、`prodcons` 32768 B；
- T4：`python scripts/rp2350/soak_board.py -p COMxx -m 10 --image rpi-pico-smp`。

## 没验证什么

- RP2040 实机 T3/T4 未跑（板子不在本机）。
- x86 的临时 16 KiB/4 KiB 测试只覆盖通用路径，M0+ 的异常/栈行为仍需上板。
- 32 KiB 默认已撤回；如果上板仍出现增长失败，再按实测窗口调整，不先加大默认。
