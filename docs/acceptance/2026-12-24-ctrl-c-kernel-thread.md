# Ctrl+C 会杀掉内核线程 `usbpump`（ATP：^C 只对用户任务生效）

- 日期：2026-12-24
- 改动：`kernel/process.c`（`process_ctrl_target` + `process_signal`）
- 板子：ATK-DNRP2350AM，Cortex-M33×2，ARM SMP 镜像（`configs/atk-dnr2350am-smp-kthreads.conf`）

## 症状

在 shell 提示符下按 ^C，控制台的 USB CDC 立刻死掉，之后主机侧对 COM26 的任何
`Open()` 都返回 `Access denied`，设备状态仍显示 OK；只有断电重插才恢复。板上
`/proc/ktask` 里 `usbpump` 那一行消失。

这个症状在本轮之前被误判成"主机侧 kill 掉持有串口的进程导致 CDC 拖挂"，实际是板子自己
把泵杀了：`runline.py` 超时收尾时会发一个 `0x03`，正好命中同一个 bug。

## 根因

`process_ctrl_target()` 的第三级回退是"挑出在 CPU 上压过 shell 的那个任务"：

```c
for (i...) {
    if (p == init_proc || (p->state != ST_READY && p->state != ST_RUNNING)) continue;
    if (!best || p->prio < best->prio || ...) best = p;
}
```

`usbpump` 是内核线程（`process_ktask_create("usbpump", usb_pump_task, ...)`，在
`board/rp2350-generic/platform.c` 里创建），优先级高于 shell，因此提示符下按 ^C 时它
就是"最该被杀的那个"。而 `process_signal()` 当时对内核线程只拒绝 `SIGSTOP`/`SIGCONT`，
`SIGKILL` 是放行的（注释写着"only SIGKILL applies to it"，本意是给内核自己留的出口，
但这条路径上来的调用者是用户）。

## 修法

两层，互相独立：

1. `process_ctrl_target()` 新增 `ctrl_user_target(pid)`：只有 `proc != NULL` 且不是
   `init_proc` 的线程才是 ^C 的候选。控制台读者、前台 job、优先级回退三条来源全部经过它，
   回退循环本身也加了 `!p->proc` 过滤。
2. `process_signal()` 在解析出 victim 之后立刻拒绝 `!victim->proc`：内核线程没有进程、
   没有窗口、没有用户帧可以退，任何信号都不得让它退休。这一层是纵深防御——`kill(2)`
   走的是同一个入口。

`kernel` 里没有任何代码通过 `process_signal()` 停内核线程（只有 `tty.c` 的 ^C/^Z 和
`syscall.c` 的 kill 两个调用点），所以拒绝内核线程不会堵住内核自己的收尾路径。

## 真板验证（ATK-DNRP2350AM，ARM SMP，COM26）

| 步骤 | 输出 | 判定 |
|---|---|---|
| 刷机后 `cat /proc/ktask` | `0 4096 240 240 usbpump` | 基线 |
| 提示符下发 `0x03` | 回显 `^C`，无 `[pid N] killed` | 泵不再是目标 |
| 再 `cat /proc/ktask` | `0 4096 240 240 usbpump` | **PASS**（改前此步串口已死） |
| `sleep 3000` 后发 `0x03` | `[pid 5] killed`，提示符立即回来 | 前台任务仍可被 ^C 杀 |
| 再 `cat /proc/ktask` | `0 4096 240 240 usbpump` | 泵存活 |
| `kill 1` | `kill: 1: no such task` | kill 路径拒绝非用户 pid |

## 回归矩阵

| 级别 | 命令 | 结果 |
|---|---|---|
| T0 build | `go build ./...`（仓库根） | PASS |
| T0 vet | `go vet ./...` | PASS |
| T0 test | `go test -count=1 ./...` | 仅既有 `TestPinnedToolchainSources` 失败（与 baseline 相同） |
| T1 build | `tos build -target rv32` / `-target arm` / `-config configs/atk-dnr2350am-smp-kthreads.conf` | PASS |
| T2 QEMU | `tostest smoke -target arm -commands hello` / `-target rv32 -commands hello` | 两者 `SMOKE TEST OK` |
| T3 真板 | ATK-DNRP2350AM ARM SMP，上表 | PASS |
| T3 RP2040 | `scripts/rp2040/accept.py` | **NOT RUN**：本轮没有接 RP2040 板子 |
| T4 soak | 10 min SMP soak | **NOT RUN**：本轮改动只碰信号目标选择，未做长时间 soak（见 `docs/OPEN-ITEMS.md` §98） |

## 已知遗留

`process_ctrl_target()` 的第三级回退仍然"按优先级挑一个活着的用户任务"，语义上是
"谁是压住 shell 的那个"。这次只排除了内核线程；如果将来有第二个内核态长期占用 CPU 的
工作（比如另一个 ktask），同样必须靠 `!p->proc` 过滤，不能再加白名单。
