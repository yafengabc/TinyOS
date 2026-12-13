# P4：UART0-only 控制台落地，真机跑到 shell

- 日期：2026-12-13
- 基线：`3490ea7`（工作树未提交：`board/esp32p4-generic/platform.c`、
  `board/esp32p4-generic/board_devs.c`、`docs/OPEN-ITEMS.md`、
  `docs/acceptance/README.md`）
- 目标：`esp32p4-generic`
- 板：WT9932P4-TINY-1V2，ESP32-P4 rev v3.2，MAC `80:f1:b2:d8:34:a4`
  - COM35 = 片内 USB-Serial/JTAG（`303A:1001`）
  - COM19 = CH343（UART0 → GPIO37/38）
- 主机：Windows；`C:\Program Files\Python314\python.exe`（esptool 5.3.1）、
  openocd `v0.12.0-esp32-20260831`

## 结果

| 级别 | 命令 | 结果 |
|---|---|---|
| T0 | `go test ./... -count=1` | **FAIL，仅 `TestPinnedToolchainSources`**：`user/csc/csc.c`、`user/rvm/rvm.c`、`user/rcc/{rcc.c,rv32.inc,thumb1.inc,thumb2.inc}` 与 `../tinyos-script/src` 不一致。工作树未改这些文件（`git status --short` 只有 P4 与 docs），属 OPEN-ITEMS §15 既存失败；`cmd/tostest`、`internal/menu` PASS |
| T1 | `go run ./cmd/tos build all` | **PASS**：`all 20 targets built` |
| T2 | — | **NOT RUN**（P4 没有 QEMU 目标） |
| T3 | 真机 UART0 控制台 | **PASS**：90544 B 写入 `0x2000`、288 KiB ramdisk 写入 `0x80000`；`accept.py` **34/34**（含 `exec`、`reboot`、复位后持久性、PMP 三档、崩溃隔离、`dd` 64 KiB） |
| T4 | — | **NOT RUN** |
| — | `scripts/esp32p4/accept.py`（端口自动识别） | **PASS**：不带 `-p` 时按 `1A86:55D3` 选中 COM19，34/34 |

## 改动要点

`board/esp32p4-generic/platform.c`

- `P4_CONSOLE_USJ 0`：USJ 不再是控制台；UART0 作 primary（有界等待后写 FIFO，
  满则丢，不再盲写）。
- **tick 与 USJ 解耦**：`plat_timer_tick()` 去掉 `usj_tx_drain()`，改为
  `syst_rearm(0)` → `SYST_INT_CLR` → `mbox_update()`；旧顺序在无主机读端点时
  永远走不到清中断，就是 §44 的电平中断风暴。
- `syst_read64()` 加失败回退（`g_syst_last` / `g_syst_bad`）；新增
  `s_tgt_floor[]` + `syst_rearm()`，target 单调前移，避免 reload 落在过去。
- USJ-only 静态物全部进 `#if P4_CONSOLE_USJ`；`plat_flash_park_poll()` 的 D+ 拉低
  救援循环随之消失。
- `USJ_CHIP_RST_DIS` 复位处理由"置位"改为**清零**（`&= ~...`），恢复官方 DTR 复位：
  否则主机失去唯一的软件复位入口，每次刷机都要人手按键。

`board/esp32p4-generic/board_devs.c`

- `ws_send_pin()` / `ws_dbg_probe()` 的 `plat_irq_disable()/enable()`（无条件开中断）
  改为 `plat_irq_save()/restore()`。
- `ws_dbg_probe()` 退出实跑路径改成 `if (0) ws_dbg_probe();`。

`scripts/esp32p4/`

- 新增 `ports.py`：按 USB 身份定位端口（`usj` = `303A:1001`，
  `uart0` = `1A86:55D3`），沿用 `scripts/rp2040/accept.py` 的做法。
  `flash.py` / `rescue.py` 的 `-p` 默认走 `usj`，`accept.py` 走 `uart0`
  （控制台自 `P4_CONSOLE_USJ 0` 起在 UART0）。硬编码的 `COM9` 是旧机器遗留，
  本板是 COM35/COM19，且 COM 号会随插拔漂移。

顺带核实（上一轮误判为缺口）：`arch/rv32/platform.c` 的 `plat_cpu_idle()` 已经
通过 `plat_idle_spin()` 让端口声明"轮询空闲"；P4 侧
`int plat_idle_spin(void) { return 1; }`，**该核从不执行 `wfi`**，所以
"丢 tick 后进 wfi 不醒"这个风险已经被更强的形式覆盖，不需要再补
`plat_idle_can_sleep`。T3 的 `exec` 项（21/22）即为该路径的实证。

## 证据

烧写：

```
esptool -p COM35 --before no-reset --after no-reset --no-stub \
        write-flash 0x2000 build/tinyos-esp32p4-generic.bin \
                    0x80000 build/tinyos-ramdisk-esp32p4-generic.bin
→ Detecting chip type... ESP32-P4 / Chip type: ESP32-P4 (revision v3.2)
→ MAC: 80:f1:b2:d8:34:a4 → Writing at 0x00002000 … 0/90544 bytes …
```

启动日志（COM19，115200，934 B，`printable=1.00`）：

```
ESP-ROM:esp32p4-eco7-20260109
Build:Jan  9 2026
rst:0x17 (CHIP_USB_UART_RESET),boot:0xb (SPI_FAST_FLASH_BOOT)
SPI mode:DIO, clock div:1
load:0x4ff90000,len:0x138ac
load:0x4ffa38b0,len:0x2898
...
tos>
```

交互（`build/diag/ping19.py COM19`）：

```
[1] OK | tos> echo p4 | p4 | tos>
...
[5] OK | tos> echo p4 | p4 | tos>
rounds_ok=5/5
```

`rst:0x17 (CHIP_USB_UART_RESET)` 同时证明 `CHIP_RST_DIS` 清零后 DTR 复位可用。

## 复测（2026-12-13，官方复位 + UART0 提示符）

`flash.py` 现在走官方 DTR 复位（`--before default-reset --after no-reset`，
写完清 `FORCE_DOWNLOAD_BOOT` 后 `hard-reset`），不再需要内核的 0xC0 握手；
刷机口是 USJ（COM35），**提示符等待改到 UART0（COM19）**，否则会误报
“刷完没回来”。实测：

```
python scripts/esp32p4/flash.py --fs
  -> flash ok, shell is up on COM19
python scripts/esp32p4/accept.py
  -> 34/34 passed
```

端口自动识别：刷机 = USJ `303A:1001`，accept = UART0 `1A86:55D3`；`-p` /
`--console-port` 仍可覆盖。

### `max_procs` 8 → 16（16 进程 / 32 线程）

`piperace 4 64` 之前报 `exec: process or thread table full`：4 对需要 8 个子
进程 + shell，第 9 个 exec 失败。P4 任务区 448 KiB，16 进程/32 线程只多占约
16 KiB。改后：

```
piperace 4 64  ->  piperace: ok（2/2）
accept.py      ->  34/34 passed
```

`piperace 8 64` 需要 17 个进程，仍超过 16；这是表大小而不是 UART0/pipe 的问题。

## 刷机路径（不按键）

1. openocd（**必须** `-c "set _ONLYCPU 0x1"`）：读 `0x50110008` = `0x1ffbc7f8`，
   写 `|FORCE_DOWNLOAD_BOOT`，`resume`
2. 第二次会话：写 `|FORCE|SYS_SW_RST`，`shutdown`
3. esptool `--no-stub --before no-reset write-flash …`
4. esptool `--before default-reset --no-stub read-mac` 送回应用
5. 写完把 `0x50110008` 清回 `0x1ffbc7f8`

脚本：`build/diag/p4_force_download.ps1`、`build/diag/p4_probe_state.ps1`。

## 未跑 / 未解释

- `accept.py`、`soak`、多镜像矩阵：NOT RUN。
- **BOOT(GPIO35) 从未把芯片带进下载模式**（2 次 BOOT+RST、1 次 BOOT+上电），
  见 OPEN-ITEMS §45.5；`board_devs.c` 里对应注释待实证。
- `TestPinnedToolchainSources` 的修复属兄弟仓库 `tinyos-script` 同步，不在本次范围。