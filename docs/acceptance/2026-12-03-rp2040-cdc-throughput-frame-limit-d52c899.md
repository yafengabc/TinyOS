# RP2040 CDC 吞吐上限：每 1 ms 帧约一个 64 B 包（2026-12-03）

```text
commit:            d52c899
change:            诊断性验证，无代码改动：定位 RP2040 CDC 板→主机吞吐为何
                   低于 UART0 2M，并试了 EP_BUFSIZE / 泵节拍两个方向
baseline:          d9e19b0（CDC TX 只由泵线程搬）
target/config:     rpi-pico-smp（默认）；rpi-pico 单核对照
board/port/image:  RP2040 Pico；COM29 USB CDC（2e8a:000a）、COM19 UART0/CH343 115200
host:              Windows（同一台主机、同一套脚本）
T0:                NOT RUN — 本轮无代码改动（实验改动已全部回退）
T1:                NOT RUN — 同上
T2:                NOT RUN — 同上
T3:                PASS — 吞吐与计数测量完成；CRC 全部一致，dropped 0，lockfail 0
T4:                NOT RUN
```

## 1. 结论

RP2040 的 CDC bulk IN 实际只走到 **约 1.2–1.3 个 64 B 包 / 1 ms 帧**，
约 80 KiB/s。USB 全速 bulk 的理论值是 19 × 64 B / 帧 ≈ 1.21 MB/s，所以问题
不是“设备没数据”，而是事务被按帧量化了。

- 裸 `cat`（不走 xfer 的 D/ACK 协议）79.5 KiB/s；
- 同一镜像 UART0 2M 的 GET 是 117.7–119.0 KiB/s（线速 195.3，base64 后 ~146）；
- 主机侧事务数不足时，换更大的端点缓冲或更快的泵都没有用（见 §4）。

## 2. 实测（64 KiB 载荷，4 KiB 块，CRC `7de5feef`）

| 路径 | 吞吐 |
|---|---|
| CDC 裸 `cat /t.bin`（SMP） | 79.5 KiB/s |
| CDC GET 4096（SMP） | 62.1 KiB/s |
| CDC GET 4096（单核） | 73.5 KiB/s |
| CDC GET 1024（SMP） | 58.2 KiB/s |
| UART0 2M GET（对照） | 117.7–119.0 KiB/s |
| USB FS bulk 理论上限 | 1.21 MB/s |

GET 比裸 `cat` 低的那部分，是每 4 KiB 一帧的 D → ACK 往返；UART 2M 走同一
协议仍能到 118，说明协议本身不是这个量级的瓶颈。

## 3. 计数证据

裸 `cat` 前后 `/proc/cdcstat`：

```text
pending 0 dropped 0 tx 66426 pump 825589 isr 3547 lockfail 0
pending 0 dropped 0 tx 132356 pump 827444 isr 5500 lockfail 0

tx   +65930
isr  +1953   (EP2 IN 完成次数)
```

- 65,930 / 1,953 = **33.8 B / 包**（远小于 64 B：装包时 FIFO 里往往不到一包）；
- 0.80 s 的传输期间 ≈ 2.4k 次完成/s ≈ **1.2–1.3 包/帧**；
- `dropped 0`、`lockfail 0`：不是丢字节、也不是跨核锁超时。

## 4. 排除项（都做了板侧实测）

| 实验 | 结果 | 说明 |
|---|---|---|
| 泵线程 `sleep(0)` 忙轮询 | 79.5 / 62.4 | 泵节拍不是限制 |
| `CFG_TUD_CDC_EP_BUFSIZE` 64 → 128 | 79.6 / 62.3 | 双缓冲预装两包，主机仍然只取一包/帧 |
| `EP_BUFSIZE` 64 → 256 | **CDC 无响应**（UART 正常） | 超过一对一缓冲后需 `hw_endpoint_xfer_continue()` 续传，本仓库这版 TinyUSB 的该路径不工作 |
| `EP_BUFSIZE` 64 → 512 | **CDC 无响应**（UART 正常） | 同上 |
| `cat /t.bin \| wc -c`（管道，不经 USB） | 往返 0.66 s，其中传输约 0.1 s | 文件系统/控制台生产者 >600 KiB/s，不是瓶颈 |
| UART0 2M 同一 GET 路径 | 118 KiB/s | 没有按帧量化 |

128 能工作而 256/512 不能，是因为 128 恰好由 buffer0+buffer1 两个 64 B 缓冲
装完、无需续传；256/512 必须在中断里再装下一对缓冲，而这一步会让 CDC 发送
停住。128 的“下一包已预装”也没带来任何吞吐提升——进一步说明设备装包不是
限制。

## 5. 判读与后续

当前证据只能把范围缩到“主机每帧只给这个 CDC 设备约一次 bulk IN”：

- 设备侧能调的都试完了（泵节拍、FIFO/端点大小、环、生产者），没有一项改变 80 KiB/s；
- 若要区分“主机调度”与“设备 NAK 后主机等下一帧”，需要 USB 总线抓包；
- 另一条对照是用 WinUSB/libusb 主机侧驱动（绕过 usbser.sys）重测；
- C3 的对比需要把同一脚本在 C3 上再跑一次并确认其驱动，本轮无 C3 在手。

实用结论：批量传输走 UART0 2M（118 KiB/s），CDC 继续作为控制台。

## 6. 状态

- 所有实验改动（`tusb_config.h` 的 EP_BUFSIZE、`platform.c` 的泵 `sleep(0)`）已回退；
- 工作区干净，板子已恢复 `rpi-pico-smp`（`cpus=2`，CDC `tos>` 正常）。
