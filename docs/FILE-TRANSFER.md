# 通过控制台传文件：tosput / tosstudio + xfer

一台只有一根 USB 线的板子怎么把文件放进 littlefs？答案是走控制台：宿主的
GUI 工具（`tools/tosput`、`tosstudio`）和板上的程序（`user/xfer.c`，镜像里叫
`bin/xfer`）说同一种行协议。零内核改动——raw 模式（`ttyraw()`，`edit` 已经在
用）就是全部的内核依赖。

`xfer` 是双向的：

```
xfer put /path       宿主 -> 板
xfer get /path       板 -> 宿主
xfer /path           等同于 put（旧命令行兼容）
```

## 用法

```
tosput-gui.exe         GUI：选串口、选文件、Send
tosput COM13 a.bin /a.bin         同一协议的命令行版（测试/脚本用）

tosstudio 工具栏 "Get"               把板上文件存到 PC（另存对话框选本地名）
tosstudio -cli COM13 get /a.bin a.bin
tosstudio -cli COM13 put a.bin /a.bin
```

tosstudio 下载：<https://github.com/yafengabc/tosstudio/releases>。

板子必须运行 `xfer`。如果回 `exec: 'xfer' not found`，说明文件系统镜像过旧
（常见于 `flash.py --keep-fs` 只更新了内核）；`tosput` 与 `tos deploy` 会直接
报 “no xfer command / stale filesystem image” 并提示重新烧写 fs，不再退回早已
移除的旧 `rx` 命令。反向的 `get` 同样只在带 `xfer` 的镜像上提供。

## 协议

ASCII 行帧 + 停等流控，base64（raw，无填充）编码。

### put（宿主是发送方）

```
宿主                              板（xfer put /path）
 "xfer put /path\n"      ->  shell exec xfer；ttyraw(1)；create（TRUNC）
                         <-  "READY <chunk>\n"
 "D <seq> <len> <b64>\n" ->  解码、写文件
                         <-  "ACK <seq>\n"   /  "NAK <seq> r<原因>\n"
 ...                     （seq 重复 = ACK 丢了，重答不重写）
 "E <crc32hex>\n"        ->  校验
                         <-  "DONE <crc32hex> <total>\n"
```

### get（板是发送方）

```
宿主                              板（xfer get /path）
 "xfer get /path\n"      ->  open；fstat（大小只用于进度条）
                         <-  "READY <chunk> <size>\n"
                         <-  "D <seq> <len> <b64>\n"
 "ACK <seq>\n"           ->  下一块（"NAK <seq>" 重发当前块）
 ...                          （宿主收到重复 seq 也重答 ACK，不写两遍）
                         <-  "E <crc32hex> <total>\n"
 "OK <crc32hex> <total>\n"->  校验通过
                         <-  "DONE <crc32hex> <total>\n"
```

- **停等是协议的必要部分，不是保守选择**：内核在 trap 里跑、**中断是关的**
  （rv32 的 `mret` 才从 MPIE 恢复），`xfer` 在 `write()` 里编程 flash 的那几
  毫秒板子完全听不见；接收中断只在用户态执行期间才有机会跑。宿主必须闭嘴等
  ACK——这是没有硬件流控的 UART 唯一可用的流控。`get` 方向同理：宿主写本地
  文件时不发 ACK，板子也不会继续推下一行。
- **CRC32（IEEE）在发送端对实际传输的字节计算**，所以它校验的是文件内容
  而不只是线路。put 时板端对写进 flash 的字节计算；get 时板端对读出的字节
  计算，宿主再对收到的字节算一遍并回 `OK`/`FAIL`。宿主的
  `hash/crc32.ChecksumIEEE` 与之同多项式。
- get 失败（CRC 不符、取消、超时）时宿主写的是 `<本地名>.part`，只有校验
  通过才改名覆盖目标文件；板子收到 `ABORT` 或任何不是 `OK` 的行就打印
  `ERR` 退出，文件本身不动。
- ^C（0x03）在任何时刻杀掉 xfer——tty 在读任务死亡时自动恢复行律；半截
  文件留在盘上，但结束时的 CRC 让"传坏了"是可检出的，而不是被默认。

**当前块大小**：板子默认 **4096**（`user/xfer.c` 的 `CHUNK_DEFAULT`），
`tosput` / `tosstudio` / `transtest` 也默认请求 4096，并以 `READY` 回的值为准。
新宿主对旧镜像（回 `READY 1024`）自动回落；旧宿主（硬编码 1024）对新板会报
`board speaks 4096-byte chunks`——0.8 起需要同步更新宿主工具。

## `READY` 里为什么要带块大小（陈旧镜像的教训）

内核（`0x0`）和文件系统镜像（`0x80000`）是**分开烧**的，`flash.py --keep-fs`
只写内核。于是板子很容易跑着一个**旧构建的 `xfer`**（当时还叫 `rx`），而宿主
用的是新协议。这个组合没有任何显式错误，只有一串看不懂的 NAK：

- 旧 `rx`（`8310a29`）是 `CHUNK 512 / LINE_MAX 768`，新协议发的是 1024 字节块
  的 **1377 字符**行。
- `read_line()` 在 `len >= LINE_MAX - 1` 时返回 -1，于是**前 768 个字符被丢掉**；
  而 `expected_seq == 0` 时该分支**静默不回复**。
- 剩下的 609 字符（从 base64 中间开始）被当成下一条行 → `NAK 0 r1[H3bx...]`。

现场测量（`RAW_Q` 是 1 KiB 还是 2 KiB 毫无影响）：

```
[raw] in=1377 drop=0 take=1377 | uart bytes=1378 irq=38 ovf=0
```

**内核一个字节都没丢**：1378 字节进了 38 次接收中断，raw 环 `in=1377 /
drop=0`，全部交给读者，硬件 FIFO 溢出计数 `ovf=0`。丢字节的是那个旧 `rx`
自己的行缓冲——按"中断没收到/环不够大"去修只会白改一遍。

所以 `READY` 现在带上块大小（= 协议版本），两个宿主工具都在握手时就比对：

```
no READY from xfer: board's xfer speaks 512-byte chunks, this tool 1024
(stale filesystem image): flash without --keep-fs
```

`NAK` 的 `r1` 也补了 `n=<行长>`，下次再看到“片段从中间开始”能立刻判断是
截断（`n` 正好等于某个上限）还是真丢字节。

## 两个控制台：谁在打字，谁就是控制台

三块板子都有两个控制台：UART0（115200）加 USB——RP2040 / RP2350 是 TinyUSB
CDC，ESP32-C3 是片内 USB-Serial/JTAG。输出默认两边都写。问题在于 UART 那
一路是**同步等 FIFO** 的：每个字符先写 UART，满了就自旋。于是 USB 会话也被
钉在 115200 ≈ 11.5 KB/s——`xfer get` 看起来“和 UART 一样快”，64 KiB 要六秒，
跟 USB 全速的能力没有关系。

规则只有一份：`kernel/console_sink.c`（`kernel/console_sink.h`）。板子只实现
硬件原语（`plat_console_primary_putc` 正常路径、`plat_console_primary_tryc`
满就丢、`plat_console_secondary_putc/ready/room`），策略——时间戳、10 s 回落、
fault/panic 规则、`can_take` 的背压——全部共享，不再每个平台抄一份。

- 最近一个输入字节来自 USB（`plat_console_getchar()` 调
  `console_sink_note()`），USB 就是主控制台：UART 降级为 best-effort，满了
  就丢，**不再等**；
- 收到 UART 输入立即切回 UART 优先，行为与以前逐字节一致；
- 开机默认 UART；`plat_console_init()` 调 `console_sink_reset()`，热复位不
  继承上一次会话；
- 10 s 没有 USB 输入就自动回落。`xfer get` 每块都回 ACK，几十毫秒一次，所以
  真正的传输期间不会掉档；而一个之后才跑的 UART 脚本能拿到完整的提示符；
- 背压也跟着主控制台走：`console_sink_can_take()` 只在 USB 是主控制台、且其
  发送环不够时让 `write()` 返回短计数，`write_all()` 让出 CPU 给泵去排空。
  USB 不是主控制台时，另一个方向的镜像只是 best-effort。

fault / panic 报告（`plat_console_mirror(0)`）强制走 UART 的**阻塞**路径：报告
是在关中断的上下文里打印的，USB 环排不出去；板子仍会把能装下的字节放进 USB
环，只有原生线缆的板子也看得到 dump（`console_shutdown()` 会把它推出去）。

预期（待上板实测）：USB `get` 从 ~11 KB/s 提到 40 KB/s 左右 = USB 全速
64 KB/s ÷ base64 4/3，再减去每块一次 ACK 往返。UART0 的 7.7 KiB/s 不变。

## 宿主侧：按块读，不按字节读

`tosput` / `tosstudio` 以前 `readLine()` 用 1 字节缓冲：Windows 上每次
`Read()` 都要 `CreateEvent + ReadFile + CloseHandle`，一条 1377 字符的 D 行
就是 1377 次内核往返，和 USB 传输本身同量级。现在两边都按 4 KiB 读、
保留跨行的余量（`tosstudio` 的 `serial_test.go` 有跨块断行、pattern 跨块、
CRLF、超时四类用例）。

读的**超时**也要短：Windows 驱动只在“缓冲填满”或“本次调用的超时到”时结束
`Read()`（go.bug.st 把 `ReadIntervalTimeout` 设成 `MAXDWORD`，“有数据了”不会
提前返回）。原来每次读等 50 ms，而停等协议里这 50 ms 正好夹在板子的 D 行和
宿主的 ACK 之间，每个 1 KiB 块都要付一次。现在读超时 4 ms，半行数据留在
缓冲里跨调用拼（实测 C3 UART 64 KiB `get` 8.94 s，仍是线速上限）。

`scripts/esp-c3/transtest.py` 也有同一课：它的 `read_line()` 原来
`self.s.read(1)`，一条 1377 字符的 D 行就是 1377 次 pyserial/驱动往返——用它
量 ATK 的 `get`，量到的是宿主按字节读的速度，不是板子的。现在同样是块读
（`read(4096)` + 2 ms 超时 + 跨行缓冲），C3 UART 上 64 KiB `get` 7.4 KiB/s
（线速）。**测吞吐请用这个脚本或 v0.1.3 之后的 tosstudio。**

## 尺寸的来历：曾经的瓶颈在内核的**输出**路径

第一版把吞吐钉在 1.0 KiB/s，归因是"内核 100 Hz tick 轮询收 FIFO"。这个判断
**是错的**，两轮真机排查后（见下）才找到真凶：

- UART0 的接收从 commit `94b8c6a` 起就**已经是中断驱动**的（RXFIFO_FULL 30 B
  + RXFIFO_TOUT 10 bit 时间），COM13 上的 CH343 走的正是这一路。
- 真凶是 **`usj_putc()`**：原生 USB-Serial/JTAG 那一路在没有 USB 主机时，
  `SERIAL_IN_EP_DATA_FREE` 永远是 0，于是每个字节都空转 40000 次超时才放弃。
  内核打印是在 trap 里、**关中断**执行的，于是每个字符都让 UART0 的接收
  FIFO 哑火几十微秒；一行 692 字符传进来，尾部（含 `\n`）正好掉在聋期里——
  症状是"宿主收不到 ACK，下一块与前一块粘连，NAK r1 里的片段从第 128 个
  字符开始"。把 USJ 输出临时改成直接丢弃，10/10 块立刻全通，实测钉死了因果。

修完之后：

| 改动 | 位置 | 作用 |
|---|---|---|
| USJ 发送环形缓冲 1 KiB + `SERIAL_IN_EMPTY` 中断 | `drivers/serial/esp32c3/usj_console.c` | 控制台**永不**阻塞在 USB 上；没有主机就填满即丢（和 UART 满发送器同性质） |
| USJ 接收中断（`SERIAL_OUT_RECV_PKT` = bit 2，INTMTX source 26 → CPU line 4） | 同上 + `board/esp32c3-generic/platform.c` | 原生 USB 那路的输入也即时排空 |
| raw 环 256 B → 512 B（当时定 1 KiB，后按实测缩回，见下），cooked 队列 → 1 KiB 字节池 | `kernel/tty.c` | 一次突发整段落进队列，不必按 tick 切片（两个队列的来历见下） |
| `process_console_kick()`，接收中断里直接交数据给阻塞的读者 | `kernel/process.c`、`arch/rv32/platform.c` | 读者不再等下一个 tick 才被唤醒（原来每 tick 一次 = 吞吐天花板） |
| 单次交接上限 128 → 1024 B | `kernel/process.c` | 配合大环，批量读的程序一次拿到更多 |

现在的参数：

- **块 1024 B，D 行 ~1366 字符**，一次发完（`writePaced` 按 256 字符一段、
  1 ms 间隔，纯属保险；USB-UART 桥自己会按 115200 节流）。
- **raw 环 512 B，实测容量 511 B（44 ms 线速）**：接收中断把字节直接交给阻塞
  的读者，环只在读者不在 `read()` 上时积压。`QUANTUM` 改成 1 ms 之后，被抢占
  一次的代价只有 12 B，真正要覆盖的是读者**正在跑、不读**的那段时间。
  原来按"5 tick = 50 ms、115200 走 576 B"定的 1 KiB 因此超配了一个数量级。
  缩之前先量（`user/rawsink.c` + `scripts/esp-c3/rawstorm.py`）：读者睡过一整
  个 4 KiB 突发再排空，能捞回来多少就是多少——`RAW_Q 512` 捞回 511、
  `1024` 捞回 1023，差值恰好 512。**128 B 硬件 FIFO 一点都不额外算**，因为接收
  中断一直在把 FIFO 搬进环里；环满即丢，`head == tail` 的空/满判据再吃掉 1 字节。
  512 够用的理由是协议本身：`xfer` 先把块 `write()` 进 flash、**然后**才回 ACK，
  而主机在等 ACK，正好是写 flash 期间线上没有新数据——唯一无界的那段停顿被
  stop-and-wait 挡住了。64 KiB 传输在 512 下 3/3 verified，**7.7 KiB/s 与
  1024 时完全一致**。**cooked 行队列**是另一回事——它管粘贴时的
  预输入深度，现在是 1 KiB 的字节池（每条 2 字节长度 + 内容），实测粘 100 行
  短命令全部执行；
  `\r\n` 也只算一个换行，否则每行会多塞一个空行、把命令挤出队列。
- **粘贴的行数不再受"接收 FIFO 溢出"限制**：内核在 trap 里关着中断读 flash，
  128 B 的 FIFO 只存 11 ms 的输入，而 C3 的 UART 溢出后会装聋。现在溢出会
  复位 FIFO，块设备每次读写前先排空控制台，盲窗从"整个 exec"降到"一个扇区"。
- 吞吐：**UART0 路径 7.0 KiB/s**（64 KiB 实测 ~9.4 s，CRC 通过；原 1.0 KiB/s，
  **7 倍**）。理论上限：115200 → 11.52 KB/s，base64 4/3 膨胀后有效载荷
  ≈ 8.6 KiB/s，所以已经跑到 **81%**。CDC 不再受这条线限制，见下面“两个控制台”。
- 块尺寸是**发送端的选择**（`len` 字段自描述），接收端只受 `CHUNK`（1024）/
  `LINE_MAX`（1536）限制；再大要同步改 `user/xfer.c` 并重烧镜像。
- **面板镜像在 raw 模式下自动跳过**：`xfer`（以及 `edit`）把控制台当字节流，
  不是 teletype。以前 ATK 上 `lcdconsole` 开着时，每个 base64 字符都要画一个
  LCD cell，1 KiB 的 `get` 块会慢到秒级；现在 cooked/交互输出仍然镜像，
  raw 传输不再付这个代价。

**未验证**：本机没有插原生 USB 口（只插了 CH343），所以 USJ 的两条中断路径
（RX 中断、TX 环 + IN_EMPTY 中断）只做了代码级的对称实现，没在真机上跑到
主机侧；C3 的“USB 主控制台 + USJ 环背压”因此也没有真机数字。插上原生 USB
后应当：`tosput`/`tosstudio` 用新出现的 COM 口传一遍，确认控制台输出完整
（`cat` 一个大文件不该缺字），并记下 `xfer get` 的秒表。已记在 `OPEN-ITEMS`
§34。

## 调过的坑（都是实测出来的）

1. **Go 的 StdEncoding 带 `=` 填充**，xfer 的解码器只收 raw——随机数据 512 B
   是 683 字符（尾组 3 字符），换成 RawStdEncoding 即可。
2. **解码器的尺寸上界**曾把"全组×3 + 尾组也按 3"算成 513 > 512 拒掉合法
   的 683 字符行；尾组是 2 字节不是 3。
3. **提示符 `tos> ` 后面没有换行**，按行等永远等不到；要按字节找。
4. **打开串口的 DTR/RTS 脉冲会复位 C3**（auto-download 电路），开机自检
   含擦块要 2–5 s——open 后先 settle 1 s，提示符等待给足 8 s。
5. 停等 + `ACK <seq>` 去重：ACK 丢失时宿主重发，xfer 按重复 seq 重答不重写。
6. **RP2350 RV32 的 CDC 曾经依赖 DTR**（DTR 低 = 主机不在，生产者直接丢输出）。
   0.7 起这条守卫默认关闭，随后已删除（issue #100）：DTR 低也能收发，和 ARM
   端口一致。旧镜像仍需要 DTR，`tosput`/`tosstudio` 对 `2e8a` 会自动拉高，
   所以工具侧不用改；`/proc/cdcstat` 现在输出 `pending`/`dropped`，以及 `tx`/`pump`/`isr`/`lockfail` 四个计数（`tx` = 交给 TinyUSB 的字节，`pump`/`isr` = 任务从轮询/中断进入的次数）。
