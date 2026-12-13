# P4 USJ：删除整套控制台"救援"（2026-12-14）

```text
commit:            d8fc824
change:            删除 USJ 控制台救援：轮询里的自动 D+ 重连、Ctrl-\（0x1C）
                   手动救援、/proc/console 的 rescue 计数、rescue.py、
                   usj_drop_queued()
baseline:          a418cce（救援已加 DTR 门控）
target/config:     esp32p4-smp / defaults
board/port/image:  WT9932P4-TINY-1V2（ESP32-P4 v3.2）/ COM19 UART0 + COM35 USJ /
                   tinyos-esp32p4-smp.bin
toolchain:         go 1.27.x；clang 23.1.4（MSYS2 UCRT64）；esptool 5.3.1；
                   python 3.14 + pyserial
host:              Windows / PowerShell
T0:                PASS — go build/vet 干净；go test 仅既有 TestPinnedToolchainSources
                   红（OPEN-ITEMS §15）
T1:                PASS — build all 20/20
T2:                PASS — smoke rv32/rv32smp/arm 全部 "SMOKE TEST OK"
                   （procfs.c 是共享代码，所以这一轮 T2 必须跑）
T3:                PASS — 无人读 COM35 采样 75 s：0 次设备消失；
                   accept.py -p COM35 34/34；accept.py（UART0）34/34；
                   piperace 3 1 ×20 0 卡死；启动仍 320 MHz
T4:                NOT RUN — 本轮是删代码；soak 见
                   2026-12-14-p4-cpll-320-esp32p4smp-cdb5e23.md
logs:              build/p4-accept-nr2-{usj,uart}.log、build/testlogs/*-nr.log（本地）
```

## 1. 为什么删，而不是继续收紧条件

这套救援是 2026-12-07 为 `piperace 3 1` 的"USJ 假死"加的（`2c42064`
手动、`05acf8b` 自动）。后来的结论是：**停是内核侧的**——写者卡住，
重枚举只是把待发字节丢掉、换一条新连接，卡住的写者依旧卡着。所以它
从来没有真正恢复过任何东西。

`a418cce` 加了 DTR + "端点被取走过"两个条件之后，噪声没了（75 s 0 次
重连），但也没有任何一次"救援成功"的实测——一条只有开销、没有收益的
代码路径。

触发条件现在也没了：内核侧修好之后，`piperace 3 1` 在 USJ 上连跑
**20 次 0 卡死**，`/proc/console` 里 `rescue`/`recover` 都是 0
（`recover` 只在启动 `usj_unwedge()` 必要时 +1）。

## 2. 删了什么

- `board/esp32p4-generic/platform.c`：`usj_rescue_start/drop/poll`、轮询里
  的自动 D+ 块、`USJ_PAD_OVERRIDE`、`/proc/console` 的 rescue 计数、
  `getchar()` 里的 0x1C 分支。
- `drivers/serial/usj/usj.c` / `usj.h`：`usj_drop_queued()`（唯一调用者
  就是救援）。
- `kernel/procfs.c`：`rescue N` 这一行（数组从 34 缩到 33，顺手修掉
  上一版遗留的越界读）。
- `scripts/esp32p4/rescue.py`；`accept.py` 的超时提示改为
  "power-cycle the board"。

**没动**：`0xC0` 的软件下载路径（`flash.py` 依赖它）、`USJ_CHIP_RST_DIS`
的官方复位、DTR 低位检测。

## 3. 现在的行为

- 没人读端口：不再有任何重连。
- 端点若真卡死：**拔电**（§40/§45 记录过，设备侧没有寄存器能解开）。

## 4. 上板证据

```
75 s 无人读：  0 次设备消失
accept.py -p COM35: 34/34 passed
accept.py (UART0):  34/34 passed
piperace 3 1 x20:   stalls=0  (6.2 s)
/proc/console:      ... cache sync n 146 ...   （不再有 rescue 行）
启动:               p4 cpu: 320 MHz (mtime), 320 MHz (mcycle), hp=1ffffffd
```

## 5. 顺带的新证据（内核侧）

同一次上板里：`smp -s 2 120` ×2、`smpbench` ×2、`piperace 3 1` ×20 全部
正常，但 **`piperace 4 32` 直接卡死**（打印 `piperace: 4 pair(s),
32 KiB each` 后无返回，`^C` 无效，shell 死）。这是目前最稳定的一次性
复现用例，记在 OPEN-ITEMS §50。

## 6. 复跑

```sh
go run ./cmd/tos build -target esp32p4-smp
python scripts/esp32p4/flash.py --target esp32p4-smp --fs
python scripts/esp32p4/accept.py                 # 34/34
python scripts/esp32p4/accept.py -p COM35        # 34/34
# 不打开 COM35，采样 60 s：端口列表不应变化
```
