# ????????????

> ?? TinyOS ?**????**??????"???????????????????"?
> `docs/OPEN-ITEMS.md` ????????????
>
> **??????**??????? `OPEN-ITEMS ?23.3`?`?33.4` ?????????
> ????????2026-11-16 ??????????????????????? issue
> ??????

# 待决清单

每次评估完把结论钉在这里：**已落地的写进「已合并」，被否的写清理由**（省得下次重提）。
体积数字都是 `-Oz`、与 `tos build` 逐字节一致的构建测出来的。

逐项结论见下表；§12 / §13 是两次脚本引擎评估的完整实测（Berry 与 MicroPython
都没换，但 §12 指出的那条架构短板当天就补上了）。

| # | 事项 | 结论 | 代价 | 状态 |
| --- | --- | --- | --- | --- |
| 1 | `reboot` 真复位 | 做，五端口全实现 | 未单独计量 | 已合并 `fc08eb2`（C3 20/20） |
| 2 | QEMU memcpy 慢 / RV32EMU 复现 | 不是 bug，是 TCG 每迭代重译 | 无（只影响写法） | 已记录 `b31e854` + §8 |
| 3 | 调度器加优先级 | 值得做，三级 + 可抢占 | x86 `-O2` `.text` +512、rv32 `-Oz` `.text` ±0 | **已合并** `97b07c4` |
| 4 | 大程序 XIP | 用户程序 **不该做**；**内核已做并上板** | 内核省 66.8 KiB RAM | **已完成** 2026-11-06 |
| 5 | 极简 shell 脚本 | 值得做，`source` + 启动脚本 | rv32 sh +576 B 原始 / +703 B 压缩 | **已合并** `7d949a3` |
| 6 | 单文件多入口 vs 共享库 | 多入口 **−55%**，SO **+18%** | 内核 +~50 B | 只评估，已写进 §7.1（`d681089`） |
| 7 | 每程序栈（默认 8 KiB + `TOS_STACK`） | 做，ELF note 通道，PMP 规则数不变 | 内核 +~60 行；小工具窗口 32→16 KiB | **已合并**（`PLATFORM-DESIGN.md` §8.9.1） |
| 8 | 每程序堆（`TOS_HEAP`，note type=2） | 做，与栈同一个通道，无 2 的幂约束（TOR） | 窗口公式 + 堆一项；脚本引擎直接受益 | **已合并**（`PLATFORM-DESIGN.md` §8.9.3） |
| 9 | 控制台传文件（`tosput` + `xfer`，双向 `put`/`get`） | 做，行协议 + 停等 + CRC32，零内核改动 | `tools/tosput` + `user/xfer.c` | **已合并**（`docs/FILE-TRANSFER.md`；原名 `rx`，只做接收） |
| 10 | 串口 RX 突发上限 ~128 B/tick | **原诊断错了**：UART0 接收早已中断驱动；真凶是 `usj_putc` 无 USB 主机时每字节空转超时，而内核打印关中断，把 UART0 排空一起饿死 | 已改成 USJ 发送环 4 KiB + IN_EMPTY 中断、USJ 接收中断、raw 环 1 KiB（按实测缩回 512，见下）、中断里唤醒读者 | **已合并**；吞吐 1.0 → 7.0 KiB/s（理论 8.6）。原生 USB 两路中断未上真机（本机只插 CH343），见 §10 |
| 11 | 传文件窗口化（不等 ACK 连发 N 块） | 未评估：当前 7.0 KiB/s 已是 115200+base64 的 81%，窗口化只能再挤 ~19% | 协议 + 板端乱序/重排逻辑 | 待评估（优先级低） |
| 12 | Python 解释器改字节码 VM | **做**：AST 整体退役，单遍编译 + 栈式 VM | flash +3 KiB，RAM −27%，速度持平 | **已合并**（§13） |
| 13 | 移植 MicroPython，只留 runtime | **不换**：core 76.8 / 54.0 KiB，是我们的 2.17× / 1.53× | 10 个 libc shim + 软浮点 + GC 改造 | 只评估（§13） |
| 14 | boot 阶段实测 flash 容量（JEDEC RDID） | **做**：RP2350 走 QMI direct、RP2040 走 PL022 SSI；`board.conf` 从「硬上界」降级为「兜底假定」 | 双端各 ~120 行，无 RAM 代价 | **已完成**，四板六镜像实测（§82） |
| 15 | RV32 SMP `reboot` 偶发 34 s 静默 | **不是启动慢，是没复位**：`usb_cdc_flush()` 持 USB 锁调 `usb_tx_drain()`，而 drain 先取 `g_tx_lock` 再取 USB 锁，两核锁序相反互等 | 改加锁顺序 + reboot 时不走 USB flush | **已修**，46/46 次 0.50–0.58 s，闸门 10/10（§85） |

---

## 1. `reboot`（已合并）

`RTC_CNTL_OPTIONS0(0x60008000) bit31` 就是软件复位，只写位不用解锁，ROM 报
`rst:0x3 (RTC_SW_SYS_RST)`——这个字符串进了 `accept.py` 的断言，因为它是「真复位」
和「主机拉 EN」唯一可区分的指纹。复位前必须 `console_shutdown()` 排空控制台：
115200 下最后一个字符还在移位寄存器里（87 µs）。

其余四端口各有各的写法：x86 `outb(0x64, 0xFE)` 走键盘控制器复位线，qemu-virt 写测试设备
`0x7777`，mps2 与 rp2040 写 `AIRCR = 0x05FA0004`（`SYSRESETREQ`，新增 `arch/arm/scs.h`）。
smoke 加了 `-AllowReboot`（默认带 `-no-reboot`），中途出现 `init process exited` 即判 FAIL。

**剩余**：rp2040 那条是照 ARMv6-M 抄的、真机没验（Pico 没接控制台）；复位后 FS 里
`wfile` 写的文件仍在（C3 已验证）。

## 2. QEMU 的 memcpy / RV32EMU 的对照（已记录）

同一份 `user/bench.c`（4 KiB × 64 趟 = 256 KiB 载荷）在两个模拟器上跑：

| 循环 | 每趟 | RV32EMU | QEMU rv32 | 比值 |
| --- | --- | --- | --- | --- |
| 逐字节 `lbu/sb` | 5 条 / 1 B | 39.5 ns | 12 278 ns | 311× |
| 逐字 `c.lw/c.sw` | 4 条 / 4 B | 37.4 ns | 12 075 ns | 323× |

结论：QEMU 的代价按**迭代**算（1 B 和 4 B 都是 12 µs），是 TB 每次迭代被重译的指纹；
RV32EMU 是纯解释器，代价随指令数走、±2% 确定。所以这是「写代码的指导」而不是 bug：
热路径按字拷贝。顺带量到 RV32EMU 上 U-mode 8–9 ns/指令 vs M-mode 3.6（每条访存退回
`Step()` 做 PMP 检查）。

**RV32EMU-C 只模拟 ESP32-C3 那一台机器**（2026-11-15 实测，别再试）：喂
`build/kernel-rp2350rv.elf` 时 ELF 能装载、入口 `0x10000020` 也执行了，但
`0x20000000` 的 `.data/.bss` 写全部是 `[bus] unmapped write`（它的内建区间是
`0x40000000..0x4007FFFF`、`0x3FC80000`、IROM/DROM），PC 停 `clocks_init()` 里
`x10=0x40048000`（XOSC）的空转，因为那个地址落在 C3 外设窗口里、读回 0。
`-ramdisk` 也印证：它把文件系统放在 `0x3F080000`。要跑 RP2350 得补 SRAM/XIP 和
XOSC/CLOCKS/PLL/FC0/TICKS/RESETS 一组外设桩——那是另一台机器。

**ESP32-C3 这边能跑**（同一轮实测）：`-elf build/kernel-esp32c3.elf -ramdisk
build/ramdisk-esp32c3.bin` 直接起到 `tos>`；`tostest emu test` 报
`boot: 0.040 s / filesystem: ok / SMOKE TEST OK`。两个注意：

- 上面这些都是 **RV32EMU-C**（`build/rv32emu-c.exe`）的结果。**Go 版的 RV32EMU**
  （`yafengabc/RV32EMU`）同样能起这个固件；它的 `RunHot` 块缓存曾经有一个 bug：
  同一窗口先后跑两个用户程序时，第二个会执行到前一个解码出的旧块（`uptime` →
  `ls /` 必现 `illegal instruction at 0x40390092`）。根因是**慢路径 `CPU.store()`
  直写平铺区时没有让该页的块失效**（RunHot 的快速写路径有 `touchCode()`，慢路径
  漏了），内核用 memcpy 装载下一个程序正好走慢路径。已修（`RV32EMU 8943bc5`，
  附带 `TestBlockCacheSeesStoreSlowPath`），issue #1 可关。

**两台模拟器现在都能直接跑"刷机一体固件"**（`build/esp32c3-full.bin`）：

```sh
build\rv32emu-c.exe -flashimg build\esp32c3-full.bin      # RV32EMU-C
tmp\RV32EMU\rv32emu.exe -flashimg build\esp32c3-full.bin  # RV32EMU（Go）
```

两者的 flash 镜像加载器原来只认 0x8000 处的分区表（IDF/MicroPython）；现在
**没有分区表、但 0x0 处是合法的 ESP 镜像头（0xE9）时，按"直接启动 app"处理**
——这正是 C3 ROM 对这种布局的行为，也是我们一次 `esptool write-flash 0x0`
刷进去的那个文件。分区表镜像的路径不变。改动分别在
`RV32EMU 8943bc5`（Go）与 `RV32EMU-C c9248df`（C）。

- **手工起模拟器要带 `-rxdelay 5000000 -rxrate 64 -rxperiod 20000`**（`startEmulator()`
  就是这么传的）。不带这三个参数时，内核每 tick 轮询控制台的代价会被放大，同一次启动
  的墙钟时间从 0.3 s 变成 15–20 s，看起来像"卡在 tick self-check"；带上是 0.04 s 到
  提示符；
- **合体 `esp32c3-full.bin` 不能喂 `-flashimg`**：那条路要的是 ESP-IDF/MicroPython
  的分区表（`[image] no app partition found (partition table @0x8000)`），而我们是
  0x0 直接放 app。模拟器只认 ELF + ramdisk；合体镜像是给真机一次刷写用的。

## 3. 调度器优先级（已合并 `97b07c4`）

三级（0/1/2）、同级轮转、唤醒即 `need_resched`、`nice <n> <prog>` 与 `prio <pid> <n>`。
`ps` 多一列 prio。冒烟测试 x86/rv32 全过。

**代价**（合并后复测）：x86 `-O2` `.text` +512 B / `.rodata` +12 / `.bss` +64；
rv32 `-Oz` 下 `.text` 恰好持平（28,936 B，代码不同但总量相抵——新增的
`make_ready`/`preempt_if_higher`/`proc_by_pid` 出线被简化掉的 tick 路径抵掉），
`.rodata` +12、`.bss` +128；sh 3,688→4,264 原始 / 2,656→3,064 进镜像。

**测法上的坑**：第一次测「优先级是否生效」时前台任务继承了 shell 的级别 0，秒杀后台，
看起来像没实现；改成同级对比才测出 50/50。饿死是**有意行为**，不是 bug。

**合并时的坑**：`.o` 不分目标共享——构建 x86 会覆盖 rv32 的 `build/kernel/*.o`，
量完 x86 再量 rv32 前必须重新构建，否则你是在拿 x86 的中间产物给 rv32 报数
（本次就撞上了：REL vs RELA 重定位直接暴露了架构不对）。

## 4. 大程序 XIP（用户程序：不该做；内核：已做，见本节末）

想解决的问题：程序一旦大于窗口放不下，就不能跑。XIP 让代码留在 flash 上执行。
四条硬约束，每条都和现有模型冲突：

1. **与 PIE 互斥**：medany 用 `auipc+addi` 访问全局量，链接期就把「数据在代码后 D 字节」
   写死了、不产生重定位，loader 改不了。代码进 flash、数据留 RAM 只有固定地址零重定位
   一条路 → 每程序一份固定 data 区、同程序不能双实例、每任务窗口作废。
2. **littlefs 给不了连续 64 KiB 页**，得另开一个连续代码分区（且只能不压缩）。
3. **擦写期间不能取 flash**：写盘现在安全只因为「写盘只在内核态、向量表和内核都在
   SRAM」，XIP 后这条要变成硬约束。
4. 前置条件本身就没验：C3 的 flash cache/MMU 是二级引导建立的，我们绕过了二级引导，
   `drom.S` 在真机上读 `0x3C000000` 不回应 → cache 是关的。要自己拉 SPI_MEM 的
   MMU item + `CACHE_SCTRL`，寄存器偏移不在本仓库里。

**便宜的中间态**：只把大常量表（字库/查找表）放 flash，代码仍在 RAM——表链接到绝对地址
符号、程序只经内核给的地址访问，不改 PIE 不改窗口模型。同样卡在「cache 能不能拉起」。

**内核 XIP 是另一个命题，已经做完并上板（2026-11-06）。** 上面四条里前两条只对
*用户程序* 成立：内核是固定地址、非 PIE，镜像本来就在 flash offset 0，连续性问题
不存在。剩下的两条都解决了，过程如下，都是真机实测。

### 怎么拉起来的（`board/esp32c3/kernel-xip.ld` + `arch/rv32/start.S` 的启动桩）

1. **cache/MMU 得自己拉，但 ROM 的 helper 全是假的。**
   `Cache_Ibus_MMU_Set`、`Cache_Dbus_MMU_Set`、`spi_flash_enable_cache`、
   `Cache_MMU_Init` + `Cache_Owner_Init` + `Cache_Set_IDROM_MMU_Size` 全部返回 0，
   窗口内容一个字节不变——之前读到的「app 分区数据」其实是 ROM 留下的陈旧 cache 行。
   **正解是直接写 MMU 表**：基址 `0x600C5000`，4 字节一项，64 KiB 一页，
   **项值 = 物理地址 / 64 KiB**（不是字节地址！写成 `0x40000` 会让窗口指向页号
   0x40000，取指永远不完成），`0x100` = 未映射。写完 `Cache_Invalidate_ICache_All`
   (0x400004d8)。
2. **两个门控位复位值都是「关」**：`EXTMEM_ICACHE_CTRL`(0x600C4000) bit0 使能、
   复位 0；`EXTMEM_ICACHE_CTRL1`(0x600C4004) bit0/1 = SHUT_IBUS/DBUS、复位 1。
   只写表不置这两位，第一个取指就挂死（数据读却能过，所以探针看起来是「成功」的）。
3. **`mtvec` 必须在任何可能 trap 之前交还给真表**：C3 硬性 vectored 模式，
   base + 4*cause，桩里若还留着调试处理器，第一个 tick 就跳到指令中间。
4. **`0x42000000` 的段不能当 ROM 加载段**（那是 flash 的只读别名）。代码作为裸字节
   `XipBlob` 追加在镜像 `XipOffset`（64 KiB 对齐）处，由启动桩映射。
   `internal/build/espimage.go` 的 `XipBlob`/`XipOffset` + `xipBlob()` 负责按
   `vaddr - 0x42000000` 排布，含单测（`TestESPImageXipBlob*`、`TestXipBlobLayout`）。
5. **擦写期间不能取指**：程序/擦除路径现在在 `plat_block_write/erase` 入口关中断
   （`flash_irq_off()` 保存 mstatus.MIE 并精确恢复）。erase 的忙等循环体在 icache 里
   已经热了，所以能跑完；真正的风险是 ROM 驱动 SPI 控制器时被打断。
   实测 800 KiB 写入 + 读回 `pattern verified` 通过。

### 实测数字（ATK 板之外的这块 C3 核心板，COM18）

| | 之前（全 RAM） | 现在（XIP） |
|---|---|---|
| 内核 RAM 结束地址 | `0x403aae60` | `0x4039b4e0` |
| 176 KiB 窗口余量 | 4,512 B | **66.8 KiB** |
| 内核占用（`free`） | 175.6 KiB | **109 KiB** |
| 代码位置 | SRAM | flash `0x40000` 起，止于 `0x42010248` |

开机第一行自检：`[xip] mmu[0]=4 want 4, window: 41 11 6 c6`（4 = 0x40000/64 KiB，
后四个字节是 `.text` 的头 4 字节）。`df` / `ls` / `cat` / 写文件 / `dd` 800 KiB
读回校验 / `uptime` 全部正常。

**收益兑现**：省下的 63.7 KiB 正是当初想给脚本引擎的地方；窗口暂时仍留在 176 KiB，
余量先记在账上，需要时再缩到 128 KiB。

## 5. 极简 shell 脚本（已合并 `7d949a3`）

`src_t {fd,pos,len}` + `src_line()`（`-1`=EOF / `0`=空行）+ 进程内递归的 `run_script()`
+ `source` 命令（深度上限 4）+ `files/etc/rc` 启动脚本（只有 init 即 pid 1 执行）。

**真实约束**：C3 只有 3 个任务窗口（shell / 前台 / 备用），所以嵌套 `run sh` 必爆
`exec: out of task windows`——这就是为什么用 `source`（进程内递归）而不是「脚本就是
一串 exec」。这条在 QEMU 上完全看不到。

**踩过的坑**：`src_line` 一开始用同一个 `0` 同时表示 EOF 和空行，于是每个脚本在第一个
空行结束（`etc/rc` 第 7 行）；量体积时误用了 ARM 的 `build/user/bin/sh` 做跨架构对比，
得出假结论「+193 B」，重测才是 rv32 sh 2,680→3,688 原始 / 1,953→2,656 压缩（+703 B）。

**合并时收的尾**：`etc/rc` 改成纯注释（开机自己说话的机器没法做差分测试）；
`source`/`run sh` 打不开文件时点名报错（原先两条路径都静默）；README 新增「脚本」一节、
PLATFORM-DESIGN 新增 §6.5；`accept.py` 加了 4 条用例（wfile 写脚本 → source 跑通、
点名报错、`run sh etc/rc`）。rv32 + x86 smoke 全过。

> **2026-11-04 扩展成脚本语言**：`$(prog)` 经 pipe 取回 stdout、`$var`/`$?`、
> `if/else/fi` + `while/done/break` + `incr`、`true/false`，脚本内 `sleep`/`echo`
> 内建。为此把整份脚本读进 4 KiB 静态池（`source` 追加、返回时退回池指针），
> 按行号跳转，不再用 `src_line()` 的流式文件读——因为内核没有 lseek，
> `while` 没有别的办法回到开头。`bin/sh` 从 7.0 → 17.7 KiB ELF
> （LZ4TOS 后 14.5 KiB，x86 实测），窗口仍 32 KiB，跑完 demo.sh 的栈高水位
> 1.6/8 KiB。**新踩的坑**：内建 sleep 会停住 init，而 `process_signal()` 明确
> 拒绝 init，所以 `^C` 收不回来；最终把内建严格限制在脚本内，控制台仍走
> `bin/sleep`，实测 0x03 立刻 `[pid N] killed`。回归夹具 `files/etc/demo.sh`
> 由 `tostest emutest` 的 `script` 检查覆盖。详见 `SHELL-GUIDE.md` §1。

## 6. 单文件多入口 vs 共享库（只评估，见 PLATFORM-DESIGN §7.1）

> **2026-11-02 复测并补测**：数字已更新（树变了：sh 从 2,680 长到 4,264 B），
> 并且补了三个之前没做的实验 —— **SO 在真内核上跑不起来**、**分组打包比全塞一个更省**、
> **exec 的解压缓冲永不释放**。详见下面的「复测」小节。

### 第一轮（合并前）

| 形态 | 原始 | LZ4TOS 后 |
| --- | --- | --- |
| 14 个独立 ELF | 20,756 | 14,572 |
| 单文件多入口 | 8,776 | **6,548（−55%）** |
| 共享库（4,400 B 库 + 14 个动态程序） | 27,012 | 17,152（**+18%**） |

关键：空程序 716 B 里 `.text` 只有 22 B，逐字节重复的代码只有 2,946 B —— 省下的是**包装**，
不是共享代码。所以 SO 必输（判据 `N·u > L + N·g`：现在 2,946 对 6,256）。已在 rv32 QEMU
上真跑通（`busybox hello alpha beta` 等，SMOKE OK），dispatch ≈ 440 B。

### 复测（2026-11-02，当前树，rv32imc -Oz，同 `tos build` 命令行）

| 形态 | 原始 | LZ4TOS 后 | 相对独立版 |
| --- | --- | --- | --- |
| 14 个独立 ELF | 21,332 | 14,994 | — |
| 14 个独立，去掉段头表 | 17,692 | 13,180 | −12.1% |
| **单文件多入口（14 applet）** | 9,352 | 6,953 | **−53.6%** |
| **分组打包（2 组：core 6 个 + tools 7 个）** | 7,648 | **5,879** | **−60.8%** |
| 共享库（4,436 B 库 + 14 个动态程序） | 27,672 | 17,610 | **+17.5%** |

**分组打包为什么比全塞一个更省**：组内 applet 共享度高，压缩率反而更高（76% vs 74%）；
全塞一个时，不同 applet 的重复字节互相掩盖，LZ4 找不到更长的匹配。

**分组打包已真跑通**（rv32 QEMU）：`run core ls` / `run core echo hi` / `run core cat readme.txt`
/ `run core uptime` / `run core mem` / `run tools hello alpha beta` / `run tools hello_printf x y`
全部正确，`argv[0]` 被改写成 applet 名（`hello` 而不是 `tools`）。

### 三个新发现

1. **SO 在当前内核上根本跑不起来**（第一轮只测了体积，没试过能不能跑）。
   实测把 SO 版 `hello` 放进 FS 执行 → `[pid 2] instruction access fault at 0x000000c0`。
   根因：SO 用 `R_RISCV_JUMP_SLOT` + `.dynsym` 做绑定，而 `kernel/elf.c` **不解析动态符号表**
   —— 它把 JUMP_SLOT 当成「本地函数」（S=0），算出 `addend + bias` 写进 GOT。
   SO 的 JUMP_SLOT addend 是 0，于是 GOT 里塞的是加载基址，跳过去是垃圾。
   `0xc0` 正是 `.plt` 段起始 vaddr（PLT0 解析桩）。
   → 结论从「SO 体积亏 18%」升级为「SO 要先给内核写一个动态链接器」。

2. **`exec` 的解压缓冲不泄漏**（上一版此处写的是"从不释放"，已订正为相反的结论）。
   `kernel/process.c` 第 582 行 `data = raw` 之后，第 630 行的 `ramdisk_release(data)`
   释放的就是 `raw`（`ramdisk_release()` = `kfree()`）；失败路径也各自配平。
   实测：临时加 `heap_used_bytes()` 探针，在解压后 / 释放前 / 释放后 / proc_create
   末尾四个点各打一次，**每次 exec 结束后 used 都回到 0**：

   ```
   HP decompress 'bin/sh':     raw=4456 used=4456
   HP before release 'bin/sh': used=4456
   HP after  release 'bin/sh': used=0
   HP proc_create done 'bin/sh': used=0 peak=7664
   ```

   独立程序与分组包各跑一遍都是如此。上一版的错误在于探针只打一个点（`raw` 刚分配
   还没释放），把**瞬时占用**当成了**累计占用**。量泄漏必须看事件前后的差值。

3. **多入口的另一个隐性成本**：每次 exec 都要解压**整块**，哪怕只想跑 `ls`。
   分组打包把这个代价从「全部 14 个」降到「6–7 个」，比全塞一个更划算。

### 结论

- **共享库**：否决。体积 +17.5%，而且当前内核不支持 —— 要先写动态链接器、
  处理无 MMU 下的固定地址共享、库 `.bss` 跨任务共享（`printf` 的 512 B outbuf 会互踩）。
- **多入口**：值得做，**分组比全塞一个更好**（−60.8% vs −53.6%）。代价是 exec 峰值
  内存，分组把它从 9,352 B 压到 2,888–4,760 B。

**待定**：上不上？如果上，推荐**分组打包**而不是全塞一个。
另外那条正交的零架构改动**已做**（2026-11-06，见 §16）：段头表 + `.shstrtab`
一起裁掉，实测 36 个程序省 12 088 B 原始 / 7 149 B LZ4TOS。

---

## 还没结的尾巴

- **~~littlefs 在 SMP 下没有互斥~~**（2026-11-03 已做）：`kernel/ramdisk.c` 加了一把
  `fs_lock`，粒度是“一次 API 调用”（`cfg` 缓存 + bounce 缓冲 + 句柄表 + readdir
  快照都是全局的，按块加锁不够）。单核上它编译成空操作，因为 tick 不会在内核态
  切换任务；`readdir` 的名字改成拷进调用者缓冲，否则指针在锁外就失效了。
  见 `PLATFORM-DESIGN.md` §13.5。
- **~~`/dev` 和 `/proc` 只能 open，不能 `ls`~~**（2026-11-03 已做）：目录改成从
  设备表算出来的（`devfs_dir_count/_dir_name`），`SYS_READDIR` 按前缀路由，
  `stat` 新增 `TOS_FTYPE_CHR`，`cd /dev` 也通了。见 `PLATFORM-DESIGN.md` §14.7。
  剩下的小缺口：`ls /dev` 在没注册任何设备的板子（qemu-virt、pc）上是空目录，
  这是对的；但设备节点没有 size 概念，`ls` 显示 `<dev>` 而不是字节数——够用。
- **~~arm(qemu-mps2) 首次 exec 就 HardFault~~**（2026-11-05 已修/不再复现）：
  `tostest compat -targets x86,rv32,arm` 全绿，含 `hello`/`hello_printf`（exec 用户
  ELF）、`cat readme.txt`（littlefs）、`run prot *` 全组；`smoke -target arm` 默认
  14 条命令序列也过。当时的两个症状都不在了。
  附带修复了 mps2 的串口交错假象：mps2 QEMU 的 PL011 只有 16 字节 RX FIFO 且无
  流控，整行命令一次写入会溢出、回显丢字符——`runSmoke` 现在逐字节节流发送
  （3 ms/字节）并在每条命令后等下一个 `tos> `，`compat` 对残余的顺序抖动用
  「字符多重集相同则记 ok*」的可见回退兜底。
- **~~arm(qemu-mps2) 又回到“首次 exec 就 fault”~~**（2026-11-06 修）：这次不是 ELF，
  是 **MPU 区域预算**。ARMv7-M 的区域必须是自然对齐的 2 的幂，`wx` 不对齐时切块数
  ≈ 起点/终点各自的零散位数；`sh` 涨到 21 KiB 之后要 **4+9=13 块**，而预算只有 7，
  旧代码在 `mpu_area()` 里静默截断，窗口上半（栈）没区域覆盖 → 任务在入口
  `win_base+1` IACCVIOL。现在先数块（`mpu_blocks()`），装不下就退化成整窗 RWX 并
  打印 `[mpu] window needs 4+9 blocks (budget 7)`；`smoke -target arm` 恢复全绿。
  根因与取舍见 `PLATFORM-DESIGN.md` §5.2。要恢复 M3 的 w^X 得让 `wx` 落在 2 的幂
  偏移上（`user.ld` 的 `.data` 前加 `. = ALIGN(2^k)`，构建器探针链接后回填），
  代价是镜像最多翻倍——M33 的 PMSAv8 没有这个限制，所以暂时不做。
- **~~RP2350 上 `reboot` 之后板子挂住~~**（2026-11-06 修）：`AIRCR.SYSRESETREQ`
  只复位内核和部分外设，USB 控制器/时钟树保持原样，结果主机能枚举 CDC 但打不开
  （`PermissionError 13`）、UART0 全静默。改成走 ROM 的 `reboot`
  （flags `0x100` = NORMAL|NO_RETURN_ON_SUCCESS），现在整条启动日志都在、CDC
  重开即 `tos>`。见 `BOARD-ATK-DNRP2350AM.md` §4。
- **~~一条 fault dump 里第二条任务报第一个任务的地址~~**（2026-11-06 修）：CFSR/
  HFSR/SFSR 是写 1 清零，内核从来不清，`MMARVALID` 一直挂着，于是连着跑四条
  `prot` 都打印第一条的 `mmfar`。现在 fault dump 先快照、再清零、再打印。
  另外 dump 尾部会被 CDC 环形缓冲丢掉（`usb_cdc_putc()` 满了就丢），所以关键
  信息都排在前面。
- **RP2040 / RP2350 的 core1 还没起**：`board/rp2040` 仍是 `PLAT_MAX_CPUS = 1`，
  内核里 SMP 那一整套（per-CPU 栈、第二张向量表、自旋锁）已经就位，缺的是
  板级三件事：SIO 自旋锁（`SIO_SPINLOCK0` 替掉 `plat_spin_acquire`）、
  把 core1 从 bootrom 的 `wfe` 循环里拉起来（`SIO_FIFO` 或 PSM）、
  `plat_timer_start_cpu()` 给 core1 装 SysTick。见 `PLATFORM-DESIGN.md` §13.9。
- **SMP 没有任务亲和性**：一条共享队列，任务会在核之间迁移（`smp` 程序会报
  `cpu 1 then 0`）。要绑核就加 `proc_t.affinity` + `sched_pick()` 过滤，
  属于策略，先没做。
- **C3 的原生 USB（USJ）控制台**：RX 中断和 TX 环都已实现，但本机只插了
  CH343，主机侧没验过（见 §10 尾巴）。
- **SPI1 硬件页编程（PP）没通**：写走 ROM，不阻塞。
- **README 说「默认 `-Oz`」是错的**：`internal/build/build.go` 的 `TOS_OPT` 默认 `-O2`
  （真机才建议 `-Oz`）。改哪一边等你定。
  （2026-11-04 补：全局默认值仍不动，但**按程序**可以单独指定 —— `user/<name>/opt`
  文件里写一个优化级别，只对这个程序生效。Python 解释器用它 `-Oz`：镜像从 35 KB
  降到 27 KB，而 RV32 的 `-Oz` 在 QEMU TCG 下慢 100 倍这件事只跟**代码形状**有关，
  内核保持 `-O2` 就不会踩到。）
- **解释器的 arena 为什么不是 TLSF**（已决，2026-11-04）：TLSF 回答的是"这一块
  内存从哪来"，解释器缺的是另一半"这一块什么时候该还"——那是引用计数。
  引进 TLSF 约 1000 行 / 4-6 KiB flash，会改掉全系统 malloc 的语义（波及
  `bench`/`mem`/`wheap`），而且仍然不解决循环引用。实际做法：解释器自带一个
  arena（一级 size class + bump），配合引用计数；树和 token 用**无块头的永久分配**
  （`py_alloc_perm`），省掉每块 16 字节的块头。详见 README「Python 子集解释器」。
- `0x40380C00 / 0x3FC80C00 / 0x3FC8F000 / sp-256` 处 store→load 读回 `0x60000000`，
  疑似 flash cache 保留区，未解。

## 10. 控制台 RX/TX 与传文件吞吐（已合并，原生 USB 待验）

真机排查过程（2026-11-03，C3/COM13）：

1. 现象：`tosput` 传文件停在 chunk 0；板子回 `NAK 0 r1[...]`，片段从 base64
   第 120 字符开始 = **行首 128 字符丢失**；python 探针同样的字节却全通。
2. 一度怀疑 USJ 中断没使能——回读 `INT_ENA=4`（bit 2 已开）、`INT_RAW=8`
   （`SERIAL_IN_EMPTY` 上电默认置位，未使能），使能是对的。**顺带发现
   `third_party/esp32c3-soc/interrupts.h` 不是 C3 的表**：它少掉蓝牙那 6 个
   源，整体偏移（UART0 读出来是 15，真机是 21）。真值：UART0=21、USJ=26、
   TG0_T0=32，后两个与真机验证过的 21/32 同间距。
3. 决定性实验：把 `usj_putc()` 临时改成直接 return，10/10 块连续全通。
   所以真凶是**无 USB 主机时 `usj_putc` 每字节空转 40000 次超时**；内核打印
   在 trap 里执行、中断关着，UART0 的接收 FIFO 就这样被饿到溢出。
4. 修复：USJ 发送改成环形缓冲 + `SERIAL_IN_EMPTY` 中断（永不阻塞，
   没有主机就填满即丢）；USJ 接收中断（`SERIAL_OUT_RECV_PKT`）；raw 环
   256 B → 1 KiB、cooked 1 KiB 字节池；`process_console_kick()` 让接收中断
   直接唤醒阻塞的读者，而不是等下一个 tick。
5. 结果：64 KiB 传输 64 s → 9.4 s，**1.0 → 7.0 KiB/s**；`accept.py` 24/24。
6. 收尾：各队列按实测约束收缩。raw 环按"最坏调度延迟 = 一个 QUANTUM，
   当时是 5 tick = 50 ms，115200 只走 576 B"定到 1 KiB；`QUANTUM` 改到 1 ms 后
   这个理由只剩 12 B，2026-11-04 直接量了一次（`user/rawsink.c` +
   `scripts/esp-c3/rawstorm.py`：读者睡过一个 4 KiB 突发再排空，捞回多少就是
   多少），512 → 511 B、1024 → 1023 B，差值恰好 512，**硬件 FIFO 不叠加**
   （中断一直在把 FIFO 搬进环）。缩到 **512 B**：stop-and-wait 下 `rx` 是
   `write()` 完才回 ACK，写 flash 期间线上没有数据，44 ms 的窗口足够；
   64 KiB 传输在 512 下 3/3 verified，7.7 KiB/s 不变。USJ 发送环 4 KiB 是按"没人插 USB"
   设的，缩到 1 KiB 无影响；cooked 行队列改成 1 KiB 字节池（2 字节长度 +
   内容），短命令只占 9 字节，实测粘 100 行全跑完。顺带修了三个真 bug：
   环形判满用"空槽当满"白丢一个槽位；`\r\n` 被当成两个换行（粘 12 行 CRLF
   只跑 5 行，修后与 `\n` 一致）。
7. **粘贴 200 B 以上就丢行、甚至整块控制台装聋**（本轮最大的发现）：内核在
   trap 里关着中断，`exec` 读 littlefs 是几十毫秒的盲窗，而 128 B 的接收
   FIFO 只存 11 ms 的输入。溢出之后 C3 的 UART **不再交付也不再报中断**——
   症状是粘贴跑到第 20 行然后控制台彻底没反应（tick 和任务都还在跑，所以很
   容易误判成队列问题）。修法两层：溢出中断使能 + ISR/tick 里查 `INT_RAW`
   的 OVF 位并复位接收 FIFO（止血）；`bd_read`/`bd_prog`/`bd_erase` 每次
   调用前 `tty_poll()`，把盲窗从"整个 exec"降到"一个扇区"（除根）。
   实测 24 行 4/24 → **24/24**、40 行 → **40/40**、100 行 → **100/100**，
   控制台全程存活。C3 `.bss` 105 984 → 96 720 B。

8. **`NAK r1` 又出现，但这次不是内核（2026-11-04，C3/COM4）**：1 KiB 块重新
   开始在 chunk 0 卡住，症状依旧是"片段从 base64 中间开始"。为了排除内核，
   临时在 `tty.c`/`platform.c` 加了计数并在 raw 模式结束时打印一行：

   ```
   [raw] in=1377 drop=0 take=1377 | uart bytes=1378 irq=38 ovf=0
   ```

   1378 字节经 38 次接收中断全部排空，raw 环进 1377 全部交出、`drop=0`，
   硬件 FIFO 溢出计数 `ovf=0` —— **内核一字节都没丢**。把 `RAW_Q` 从 1 KiB
   改到 2 KiB 也没有任何变化（2048 仍丢同样的位置），说明和环深无关。
   真因是 `flash.py --keep-fs` 保住了**旧的文件系统镜像**：板上的 `rx` 还是
   `8310a29` 的 `CHUNK 512 / LINE_MAX 768`，`read_line()` 在第 768 个字符处
   返回 −1 且 `expected_seq==0` 时**静默不回复**，剩下的 609 字符从 base64
   中间被当成新的一行 → `NAK 0 r1`。**768 就是旧 `LINE_MAX`，一字节不差。**
   修法：`READY` 带上块大小当协议版本，两个宿主工具握手时比对，不一致直接
   报"stale filesystem image: flash without --keep-fs"；`NAK r1` 补 `n=<行长>`。
   两个方向都在真机验过（旧 `rx` 上确实一行报错就停）。



**2026-11-14 复测（UART0 侧，本轮所有改动之后）**：`scripts/esp-c3/accept.py`
**24/24**。第一次跑是 22/24，两条都不是内核问题：

1. `source runs the command file` 报 `/bin/hello` 不存在 —— 板上的 littlefs 是**旧
   镜像**（`/bin` 少了 9 个程序），完整重刷内核 + 文件系统后恢复。这和上面第 8 条
   `NAK r1` 是同一类事故：内核与文件系统不是同一次构建出来的；
2. `reboot resets the chip` 仍在等旧字符串 `rebooting...`，而 `user/reboot.c`
   早已打印 `reboot: resetting the machine`；已改测试。

**尾巴**：本机只插了 CH343（COM4 = UART0），原生 USB 口没线，所以 USJ 的
RX 中断和 TX 环只在代码层对称实现，没在真机跑到主机侧。插线后要验：用新出现
的 COM 口传一遍文件；`cat` 一个大文件确认输出不缺字；`INT_RAW` 里
`SERIAL_IN_EMPTY` 是否按包触发（若 TX 环不排空，症状是**只在该口静默**，
UART0 不受影响）。

~~**顺带发现、尚未处理**：C3 的 tick 实测约 **30 Hz**~~ → **已修（2026-11-04）**：
不是丢 tick，是时钟假设错。本移植从不配置 PLL，芯片停在硬件复位的
**APB = 40 MHz 晶振 ÷ 2 = 20 MHz**（ESP-IDF 的 160 MHz 是二级 bootloader 切的），
而代码按 80 MHz 算分频。顺带发现 `T0_DIVIDER` 字段存的是**除数本身**（不是除数−1），
两处一起改：`APB_CLK_HZ=20 MHz`、`TIMG_DIVIDER=20`、字段写 `20`。实测 tick
**100.1 Hz**（15 s 窗口比值 0.9989）。推导与三个独立仪器的读数见
PLATFORM-DESIGN §8.6「时钟：这颗芯片只跑 20 MHz」。

## 11. `tostest bench` 在 esp32c3 上跑不了（2026-11-04 发现，待定）

现象：`bench` 和 `bench 4 1` 都打印 `bench: out of memory`。

原因不是模拟器，是窗口：C3 的任务窗口按 16 KiB 步进，镜像向上对齐到 4 KiB 页，
8 KiB 默认栈 + 4 KiB guard 之后只剩 4 KiB，而 2.1 KiB 的 `bench` 镜像对齐后正好
占满 → sbrk 堆为 0，`malloc(4)` 就失败。`bench` 是少数真的 `malloc` 的用户程序，
别的（`ls`/`cat`/`hello`/`hold`）都不用堆，所以没暴露。`-clk wall` 与否无关。

而且修不了太大的：`tostest bench` 的默认负载是 4 KiB × 64 = 256 KiB，两缓冲区
512 KiB，而 C3 的用户区总共只有 192 KiB（`APP_MAX - APP_BASE`），`TOS_HEAP` 也
救不回来。选项：(a) `tostest bench` 只用于窗口更大的目标（qemu-virt 64 KiB /
rp2040），C3 上直接报错说明原因而不是撞 OOM；(b) 给 `bench` 换一套小负载的
参数并在 C3 上声明 `TOS_HEAP`。

性能基准目前用 rv32emu-c 自带的 `rv32emu-bench.exe`（`check` / `tinyos`），
它在宿主侧计量，不受这个限制。

## 12. Berry 评估：要不要换成现成的嵌入式脚本语言（2026-11-04，实测）

问的是「评估一下 berry 脚本」。Berry（`berry-lang/berry`，MIT，1103 次提交，
最后提交 2026-10-10）是真实存在的嵌入式脚本语言：**单遍编译器 + 寄存器式 VM**，
ANSI C99 写的，语法像 Python（Lua 血统，`end` 收尾、`map` 不是 `dict`、
`for x : list`），有类（单继承 + 运算符重载）、闭包（upvalue）、lambda、
异常（raise/try/catch）、模块系统、**标记-清除 GC**、字节码文件（可固化进
flash）、C FFI。生态上 Tasmota32（ESP32）每月 20 万次下载，M5Stack 在用。

### 不引用它的数字，自己按 C3 的目标编一遍

它 README 说「解释器核心 < 40 KiB」，那是 ARMCC + Cortex-M4 + Thumb 的测量。
按我们的目标（rv32imc、clang、`-Oz`、freestanding）实测：

| | Berry（实测） | 我们的 `py`（实测） |
| --- | --- | --- |
| 源码行数 | 24,416 | ~5,500 |
| 核心 `.text` + `.rodata` | **95.7 KiB**（`-O2` 反而 116.7 KiB） | **24.9 KiB** |
| 依赖的 hosted libc 头 | 11 个（assert/ctype/limits/math/setjmp/stdarg/stdio/stdlib/string/inttypes/time） | 0 |
| 软浮点 | 需要 compiler-rt 的 `__addsf3` 等约 20 个 | 不需要（整数 32 位） |
| 垃圾回收 | 标记-清除（能收循环引用） | 引用计数（循环引用泄漏，有意） |
| 22 行脚本的程序体积 | **605 B 字节码**（可固化进 flash → 0 RAM） | **~8 KiB** AST+token（常驻 RAM） |
| 类 / 闭包 / 模块 / 异常 | 有 | 无 |

移植代价比「写个 port」大：为它编出一份 freestanding libc shim 要补 11 个标准头
和一堆符号（memchr/abort/isnan/LLONG_MAX/inttypes.h/time.h…），异常机制要
`setjmp`/`longjmp`，文件 API 要 `be_fopen` 一族，浮点要 compiler-rt 的软浮点 ——
**而 TinyOS 连内核都没有软浮点**（`kernel/libgcc.c` 只有 329 行整数辅助），
用户态连 `assert.h` 都没有。Berry 默认 `BE_INTGER_TYPE=2`（long long）和
`BE_USE_SINGLE_FLOAT=0`（double），这两个默认值在我们三个目标上都得改；
即使把 `BE_USE_FLOATS` 关掉，`be_code.c` 的 `exp2const` 仍会拉进 `__eqdf2`。

### 结论：不换，但有一条该抄

**不换的理由**：
1. **体积**：核心 95.7 KiB 是我们的 3.8 倍。C3 用户区一共 192 KiB，Berry 光镜像
   就吃掉一半（96 KiB），加上 8 KiB 栈 + 4 KiB 洞，堆只剩约 4 KiB —— 正好是它
   宣传的「< 4 KiB heap」，但那样只够跑很小的脚本，而且和 shell（32 KiB）、
   其他任务挤在一起。我们的 27.6 KiB 镜像 + 96 KiB arena 是能共存的设计。
2. **语法不是 Python**：`end` 收尾、`map`、`for x : list`、没有缩进块。用户要的是
   Python 子集，换过去等于换一门语言。
3. **它的强项（类、闭包、模块、GC、浮点）恰是这个尺寸下最不需要的**；而它的
   软浮点和 hosted libc 依赖是这个尺寸下最负担不起的。

**该抄的一条**：**单遍编译器直接产字节码，根本不建 AST**。这是我们最大的短板，
而且是架构级的、不是优化细节：我们 100 行脚本的 AST+token 常驻 45 KiB RAM，
Berry 是 605 B 字节码（固化进 flash 后 RAM 占用为 0）。其次是寄存器式 VM
（算术不反复 push/pop，我们的树遍历每个节点都是一次函数调用），再次是常量
在编译期构造好放只读段（我们的字符串字面量每个都是一次堆分配且永不释放）。

**不抄的**：标记-清除 GC（引用计数够用，循环引用泄漏是有意的：脚本进程退出时
窗口整个收回）、浮点（C3 无 FPU）。

**如果一定要用**：只能当用户程序（`bin/berry`），需要写一个 TinyOS port
（`be_os_malloc` → 我们的 arena、`be_writebuffer` → `write(1,…)`、
`be_fopen` 一族 → `open/read`、`be_readstring` → 读控制台、异常 → `setjmp`），
浮点必须关掉并补软浮点或改 `exp2const`，窗口按 96 KiB 镜像算，脚本要在主机上
先编成 `.bc` 放进 `files/`（正好契合「ramdisk 里放脚本」这个已有模式）。

**给下一步的启示**：想把解释器在 C3 上跑更长的脚本，第一个动作不是把
`py_node` 从 48 字节压到 36，而是**改成编译到字节码**（树只活在编译期，
跑的时候只有字节码）。这是 Berry 唯一值得抄的地方。

## 13. Python 解释器改字节码 VM + MicroPython 评估（2026-11-04，实测，已落地）

§12 里「该抄的一条」当天就抄了：`py_ast.h` / `py_parse.c` / `py_eval.c` 整体
退役，换成单遍编译器 `py_compile.c` + 栈式 VM `py_vm.c`。源码 → token 数组 →
4 字节定长指令（`op:u8 | a:u8 | b:u16`）→ 执行，**AST 根本不存在**；每个 `def`
是独立 code object，跳转在函数体编译完统一回填。词法器也改成一次分配 token
数组，不再每个 token 一块。

有一条语义约束是抄不来的：这个子集是**动态作用域**（名字在哪绑定就改哪），
编译期无法静态解析成槽号，所以字节码带的是**名称索引**，查找在 VM 运行时沿
作用域链做。内建名也必须 intern 进同一张名字表（作用域按指针比较），否则
脚本里的 `print` 和内建表的静态字符串不是同一个指针 → `NameError`。

同时按同样的 target（rv32imc、clang、`-Oz`、freestanding）实测了 MicroPython
（报告 `/tmp/mp-eval/SIZE-REPORT.md`）：

| 档 | `.text` + `.rodata` | 相对我们的 core |
| --- | --- | --- |
| A：带编译器，设备端跑 `.py` | 78 637 B（76.8 KiB） | 2.17× |
| B：只跑字节码，`.mpy` 从 flash 加载 | 55 277 B（54.0 KiB） | 1.53× |
| 等价脚本 `.mpy` | 279 B | 我们的 4 字节定长指令更胖 |

B 档还要补 10 个 hosted libc shim 头、约 20 个软浮点辅助（`__addsf3` 等），
以及 GC 对「堆可扫描」的要求。**结论：不移植 MicroPython**，自研 VM 是更便宜
的那条路；Berry（§12）同理。

### A/B（ESP32-C3，`rv32emu-c`，`py -v demo.py`；旧版 = 改造前的树遍历版）

| | 树遍历（旧） | 字节码 VM（新） | 变化 |
| --- | --- | --- | --- |
| `demo.py` arena 逻辑峰值 | 59 515 B | 38 667 B | **−35%** |
| `demo.py` arena 物理占用 | 82 568 B | 60 712 B | **−27%** |
| `demo.py` 存活块 | 933 | 158 | **−83%** |
| `demo.py` 程序表示 | AST + token 常驻数十 KiB | 509 条 / 2036 B / 5 个 code object | — |
| `bin/py` ELF `.text` | 26 024 B | 29 944 B | +3 920 B |
| `bin/py` LZ4TOS 压缩后 | 20 510 B | 23 485 B | +2 975 B |
| 宿主 `-O2` 3 万次循环 | 19.4 ms | 20.1 ms | 基本持平 |
| C3 内核堆 | 48 KiB | 56 KiB | +8 KiB |

**省的是 RAM，付的是 flash**。速度没赢：名称查找（动态作用域）是两版共同的
大头，栈式 VM 的 switch 循环没把它变便宜。内核堆涨 8 KiB 是因为 `exec` 要把
解压后的整份镜像装进内核堆再拷进任务窗口，镜像 27.6 → 31.5 KiB；那 8 KiB
落在 `.bss` 末尾到第一个任务窗口之间本来就空着的 SRAM 里。

### 过程中修掉的真 bug（都留了代码注释）

1. `emit()` 的容量单位混了字节和指令条数，每写满 16 条就往缓冲区外溢出
   3/4，把后面块的内存头写坏 —— 名字表被「覆盖」成空串只是它的一次显形。
2. 标签从 0 编号，`label 0` 被当成「无效」哨兵丢掉，第一个 `for` 的循环头
   没落位，回跳距离算成 0。
3. `py_comp` 内嵌 5 KiB 的 label/jump 表，`py_compile()` 和 `compile_def()`
   各在栈上放一份，加上表达式递归压爆 C3 的 16 KiB 栈 → 改 arena 分配
   （`py_alloc` 的 oversize 列表让每个 `def` 复用同一块）。
4. `claim_heap()` 贪心把 brk 顶到堆顶，`process_stack_grow()` 的
   `brk + GUARD > low` 永远成立，栈自动增长对 py 失效 → 32 KiB 起步 +
   arena 按需 4 KiB 增长。
5. 下标赋值 / `del a[i]` 漏压容器、增广赋值求值顺序反了、关键字参数名字
   取自错误的表、函数实参被释放两次（作用域已接管一份引用）。

### 回归

三份脚本（`demo.py` / `pytest.py` 54 条 / `pytest2.py` 21 条）输出与改造前的
黄金基线**逐字节一致**；`tostest emutest` 在 esp32c3 上 `EMU TEST OK`；
7 个目标全部 `build ok`。

## 14. RP2040：这个目标从未在真机上跑过（2026-11-06 记录）

> **2026-11-16 更新：已过时。** RP2040 单核/SMP 已上板，USB CDC、littlefs、
> PWM/UART1/SPI/I2C/DMA 均已验证；双核 `dd`/`rm` 的最终问题见 §35。

`go run ./cmd/tos build -target rp2040` 能出 `build/kernel-rp2040.elf`、
`build/ramdisk-rp2040.bin`、`build/rp2040.uf2`（1.66 MB），但**这些产物一次都没
烧进过 Pico**。板子那边是空的（"Pico 没接控制台"），所以从 ROM 校验 boot2 到
最后一行 shell 提示符，整条链路都是纸面推演。文档里所有 rp2040 的数字
（窗口/镜像预算、`prot` 四条全 `survived`、`reboot` 走 AIRCR）都按 ARMv6-M
推算，不是实测。

第一次上板要按这个顺序验，前面的不过就别往下走：

1. **boot2**（`board/rp2040/boot2.bin`，256 B）：ROM 会对前 252 字节算
   CRC-32/MPEG-2 并要求等于末 4 字节，不符就**静默不启动**（USB 不枚举、UART 无
   输出，看起来像"板子坏了"）。先单独验这一段：在 boot2 之后立刻打印一个字符，
   确认 `0x10000100` 被跳到。
2. **UF2 family**：`0xe48bff56`。拖拽后盘符消失 ≠ 启动成功（RP2350 那次就吃过
   这个亏：盘符消失了但固件没跑）。
3. **时钟**：现在是"XOSC 12 MHz，UART 分频和 SysTick 都按这个算"，没有像
   RP2350 那样用 FC0 实测。第一件事就是把实测值打出来——不然波特率错了会表现为
   **乱码而不是无输出**，很容易误判成驱动问题。
4. **控制台**：`drivers/usb/rp2040/usb_cdc.c` 是手写 CDC（RP2350 后来换成 TinyUSB 了），
   这段代码从没跑过。先用 UART0（GPIO0/1 + USB-TTL，115200）接通，再接 USB。
5. **XIP vs SRAM**：`kernel.ld` 把内核链在 `0x10000100` 就地执行，`.data/.bss`
   在 SRAM；文档 §RP2040 里"或拷到 SRAM 运行"那句只是选项，**没有实现**。
6. **ARMv6-M 的三条硬限制**：无 MPU（`prot` 四条都会 `survived`，与 x86 同）、
   无硬件除法（`-Os` + 软件除法）、非对齐访问直接 fault（结构体解析要按字节读）。
7. 跑通之后再回收这张清单，把 `PLATFORM-DESIGN.md` §2 验证程度表里那一行从
   "只有编译通过"改成实测结果。

### 已修（离线查出来的，不需要硬件）

**镜像首部曾经是 ELF 头——boot2 跳过去必死。** `board/rp2040/kernel.ld` 把
`FLASH ORIGIN` 设在 `0x10000100`，而 lld 会为「ELF 头 + 程序头表」另起一个
PT_LOAD，并且把它对齐到 64 KiB 页边界的 `0x10000000`。于是：

```
flash 0x10000000  boot2 (256 B)            ← 正确，ROM 校验通过
flash 0x10000100  7f 45 4c 46 ...          ← 不是向量表，是 "\x7fELF"
flash 0x10000200  MSP=0x20016a78 reset=0x100001c1   ← 向量表被推到这儿
```

boot2 的最后一步是 `ldr sp,[0x10000100]; ldr pc,[0x10000104]`，读到的 MSP 是
0x464c457f，第一条指令就落在未定义地址——**板子连一个字节都不会输出**，看起来
和"UF2 没烧进去""boot2 CRC 不对"完全一样。

`internal/build/uf2.go` 的 `elfToFlashRaw()` 现在做两件事：丢掉「偏移 0 且长度
不超过头部表」的纯元数据段，并把返回值的落点从"flash 基址"改成"段的最小 paddr"，
`emitRP2040UF2()` 按这个偏移摆放（`boot2` 仍然占 0..0x100）。

修完的离线校验（不需要板子，`build/rp2040.uf2` 直接解析）：

| 检查 | 结果 |
|---|---|
| UF2 每个块的三段 magic / family | 全对，`0xe48bff56`，3248 块 |
| `0x10000000..0x100000FF` = boot2，CRC-32/MPEG-2 自校验 | 通过（`d58f0b07`） |
| `0x10000100` 字 0 = 初始 MSP | `0x20016a78`（在 264 KiB SRAM 内） |
| 字 1 = reset（Thumb 位） | `0x100001c1`，落在 `.text` 里，指令是 `movs r0,#0 / msr …` |
| `.data` 的 LMA 在 flash 里、内容非零 | 在 `0x100116a4` |
| littlefs 分区 @ `0x10080000` | 有超级块 |

**这仍然不等于"能启动"**：boot2 内部有没有正确配置 QSPI（拿的到底是 W25Q080 的
序列还是别的 flash 型号）、12 MHz 时钟假设成不成立、USB CDC 枚举——都只有真机能回答。

## 15. C3 真机：回显队列排空时机（2026-11-06，已修）

远端 `9dd076e`（XIP + tty 行编辑 + 双核板级）整片烧到 C3 之后，QEMU 与
`go test` 全过，但真机暴露两个 QEMU/emutest 都抓不到的回归。两者**同一个根因**。

### 回显落在提示符之后（整行粘贴才触发）

`echo first` 回显 `echo` → 输出 `first` → `tos> ` 后才补 ` first`；`history`
回显 `hist` → 列表 → `tos> ory`；`lfs` 甚至 `exec: 'bin/lfs' not found` 先于
命令回显；200 字符长行结尾 `tos> XXXX`。字节不丢（长行 400 个 X = 200 回显
+ 200 输出），是顺序错。量化：整行突发输入 3/9 错乱，逐字符 5 ms 输入 0/6；
人手打字不触发，粘贴和协议输入会。

根因：`arch/rv32/platform.c` 的 UART RX 中断路径是 `tty_poll()` →
`plat_irq_service()` → `process_console_kick()` → 直接抢占，**没有
`console_echo_tick()`**；只有 tick（`process.c`）和 idle 排空 `echo_q`。
C3 的 `plat_console_tx_room()` 一 tick 最多放行 100 字节，shell 被中断立刻
唤醒并直接 `console_write` 提示符，队列里剩下的行尾要等下一个 1 ms tick。

修法：`console.c` 把排空抽成 `echo_drain_locked(max)`，tick 传发送器空闲量
（不阻塞），**每个同步输出入口**（`console_write` / `console_putc` /
`kprintf`）在写自己第一个字节前传 `-1` 抽干；RX 中断路径也补一次
`console_echo_tick()` 让回显尽早发。逐字节输出逻辑保持原样（不走 `out_char`，
否则「任务输出 → 回显」的所有权切换会插入 `\r\n`，把输入挤到下一行）。
顺手删掉从未被赋值的死变量 `in_echo`，并改正自相矛盾的顶部注释。
实测：突发 3/9 → **0/9**，行编辑（backspace / ^U / Tab / 方向键 / history）
逐字节正确。

### `priotest` 1 hog 判据稳定 FAIL —— 同一个根因

| 配置 | 基线 11-04 | 9dd076e | 修复后 |
| --- | --- | --- | --- |
| 1 hog NORMAL | 976 | 983~986 | 982~999 |
| 1 hog nice 0 | 990 | **948~952** | **1000** |
| 2/3 hogs nice 0 | 988 / 986 | 987~989 | **1000 / 1000** |

`priotest.py` 修前 3/3 复跑稳定 FAIL（`rt_bad > normal_bad`），修后 3/3 PASS，
且 0 级最差间隔从 2 ms 降到 1 ms。原因是积压的回显在 tick 里排空会占掉
1 ms 唤醒的相位，不是调度器改坏了 —— 调度器一行没动。

### 同时清掉的

- `process_exit()` 的 `[exit pid=N code=C cpu=0]` 调试打印删除，并把
  `if (!p) panic(...)` 移回解引用之前。
- `board/esp32c3/platform.c` 的 `#ifdef TOS_XIP_FLASH_BASE` 改成
  `#if TOS_XIP_FLASH_BASE`：兜底 `#define ... 0u` 让 `#ifdef` 恒真，
  全 RAM 构建也会跑 `xip_report()` 去读未映射的 `0x42000000`。改后重新构建，
  `esp32c3.bin` 与 ELF 的 SHA256 逐字节不变，XIP 路径行为未动。

### 真机验证（COM4，整片烧录）

5 次冷启动逐字节一致（593 B、无 panic）；`demo.sh` 全标记；
`py demo.py` sum:13 / fib(10):55；`pytest.py` 54/0、`pytest2.py` 21/0；
^C 三级目标全 `[pid N] killed`；crash/prot/deep/dd 写读校验/管道/重定向；
`transtest.py` 1024/16384/65536 三档 CRC 全过；`tosput-cli` 32 KiB CRC 过；
`rawstorm` 511 B / lost 0；`clocktest` b=996.65；9 目标 build、Go test/vet、
QEMU 三目标 smoke 与 compat 全过。**XIP 下擦写 flash 会自毁的担心撤回**：
`flash_irq_off()` 的 icache 热行 + 关 MIE + ROM 函数 + `.text.trap` 在 SRAM
是自洽设计，64 KiB 持续编程实测通过。

### 模拟器另开任务（不属本次改动）

`9dd076e` 的 XIP 启动桩调 ROM `0x400004d8`，rv32emu-c 只建模 `0x400004d4`，
`emutest` 因此挂掉。补 stub 后内核已能跑进 XIP 代码（`exceptions=0`），但仍
卡在启动早期（`mstatus MIE=0`、`cpu interrupts=0`、UART 零输出、无 prompt），
模拟器还缺一层建模；主仓 gitlink 也被该提交从 `6909215` 退回 `4e8cf59`。
这两件事独立推进，本次不提交 gitlink、不推子模块。

## 16. 用户 ELF 段头表裁剪（2026-11-06，已落地）与输出锁暂缓

### 输出锁：改动带回真实时间回归，本轮不落地

Review `9dd076e` 时发现 `console.c` 五处 `spin_trylock` 失败就整行/整次丢弃，
`process.c` 的 `FD_CONSOLE` 仍无条件返回 `len`。单核上 `spin_trylock()` 恒成功，
丢输出只在双核发生；而 ARM 的 `plat_spin_acquire()` 带 `SPIN_LIMIT`，无界自旋
确实挂过板（关中断等锁 / 持有者等本核的设备中断）。试图按「中断侧 trylock、
任务侧有界等待 + 返回真实字节数」分类修复，最小实现只 +48 B 内核代码，
**却在 C3 真机上让 `priotest` 1 hog 稳定 FAIL**：

| 镜像（同一块板，逐次整片烧） | 内核代码地址 | 1 hog normal / nice 0 | priotest |
| --- | --- | --- | --- |
| HEAD 原版 | `0x42010528` | 999~1000 / 1000 | PASS 2/2 |
| HEAD + **仅段头裁剪** | `0x42010528` | 999~1000 / 1000 | PASS 2/2 |
| 新 console + 未裁剪 ELF | `0x420105b0` | 989 / 986 | FAIL 2/2 |
| 新 console（最小版）+ 裁剪 | `0x42010558` | 988~989 / 986 | FAIL 2/2 |
| 新 console（完整版）+ 裁剪 | `0x420105b0` | 989~990 / 985~987 | FAIL 4/4 |

0/2/3 hogs 各档在新镜像里仍正常（3 hogs 的 nice 0 是 1000/1000），
`clocktest` b=996.59（console 实验镜像）与基线 996.65 一致，时钟没变；坏的只有 1 hog 那约 1% 的采样窗口。
`user/samp.c` 顶部注释本来就写着：「a tick landing between the read and the
call quietly costs a whole millisecond, about 1% of samples」。结论是
**XIP 内核代码布局一变，0 级采样器的相位窗口就翻面**，与段头裁剪无关
（表中第二行 PASS 是直接证据）。

本轮按「不带着回归上线」把 console / process 改动全部回退，只交付裁剪。
要落地这条得先解决布局敏感性：把新增代码放进排在热路径之后的独立 section，
或让 `samp` / `priotest` 的测量不再依赖启动相位，或用
`#if PLAT_MAX_CPUS > 1` 让单核产物与 HEAD 逐字节相同。另开任务跟进。

**2026-11-06 晚修正归因（§17 的反例）**：上面的 A/B 表是实测事实，但
「**只要 XIP 内核代码地址一变，相位窗口就翻面**」这个因果说过头了。§17 的
`process.c` 改动把内核代码从 `0x42010528` 搬到 `0x42010800`（**+728 B**，比表里
任何一版 console 改动都大），`priotest` 1/2/3 hogs 仍全部 PASS，1 hog nice 0
依旧 1000/1000。所以地址搬动本身不是充分条件；更合理的解释是 console 输出锁
动到了 tick / 中断收尾的**热路径时序**，而 §17 只改了 `exec` 这条冷路径。
结论仍然成立 —— 改内核后必须 HEAD vs 新镜像各整片烧做真机 A/B —— 但不能
拿「代码变大」预判结果，也不能用它替一个真实回归开脱。

### 段头表：程序头能触达之外的字节全部不要

`kernel/elf.c` 的一切都走程序头表：`header_ok()` 只校验 `e_phoff/e_phnum`，
`elf_probe()` 找 `PT_LOAD`，`elf_tos_note()` 找 `PT_NOTE`，
`apply_relocations()` 走 `PT_DYNAMIC` + `vaddr_to_off()`；**`e_shoff` 从未被读**。
`-s` 能去掉符号表，去不掉段头表本身，而它后面还挂着只为它存在的 `.shstrtab`。

`internal/build/TrimELFSections()` 接在 `linkPIE()` 之后：只处理「ELF32 小端、
段头表正好在文件尾、且没有任何程序头指向尾部」这一种形状，把
`e_shoff` / `e_shentsize` / `e_shnum` / `e_shstrndx` 四个字段清零，
文件截到「所有程序头 `p_offset+p_filesz` 的最大值」——`.shstrtab` 和填充
一起消失，产物仍是合法 ELF32（`debug/elf` 能打开、程序头完好）。
布局不符就原样保留：省几百字节不值得一个加载不了的程序。

实测（esp32c3 目标，36 个真正进镜像的程序，`TestL2Sizes` 同一口径）：

| | 原始 ELF | LZ4TOS 后 |
| --- | --- | --- |
| 裁剪前 | 123 404 B | 91 678 B |
| 裁剪后 | 111 316 B | 84 529 B |
| **省** | **12 088 B** | **7 149 B** |

`bin/py` 31 500 → 31 014 B，也就是 `exec` 的 `raw_size` 解压缓冲同步变小
（C3 内核堆只有 56 KiB）。真机 `df`：littlefs Used **233 472 → 221 184 B**，
可用多出 12 KiB。FS 镜像本身仍是固定 300 KiB，省下的是块空间而不是镜像文件体积。

代价：`build/user/bin/*` 不能再 `readelf` / `objdump -d`（`-s` 早已去掉符号，
实用价值有限）；内核 `build/kernel-*.elf` 完全不受影响，反汇编照旧。
新增 Go 测试 `TestTrimELFSections`（合成 ELF、幂等、三种「不该动」的布局）
与 `TestStagedProgramsHaveNoSections`（校验上次构建真正进镜像的产物）。

验证：9 目标 build、`go test -count=1 ./...` / `go vet` / `go build`、
QEMU `x86` / `rv32` / `arm` / `rv32smp` smoke 全 OK，`compat` COMPAT OK。
一个测试顺序陷阱：`smoke` 默认命令里有 `wfile demo.txt ...`，x86 的
`build/tinyos.img` 是持久磁盘镜像，跑完会留下 `demo.txt`；紧接着跑
`compat -no-build` 就会拿带这个文件的 x86 当基准，`ls` 假 FAIL。
让 compat 自己重建三目标（或先重建 x86）即可。

### 真机（COM4，整片重烧；镜像与构建产物 SHA256 逐字节一致）

3 次冷启动逐字节一致（各 593 B、无 panic、无 `[exit pid=]`）；
`df` 数字如上；`source etc/demo.sh` 全标记；`py demo.py` sum:13 / fib(10):55；
`pytest.py` 54/0、`pytest2.py` 21/0；`sleep 3000` + ^C `[pid 19] killed`；
crash / deep / `dd pattern verified` / 管道；回显突发 0/9、200 字符长行
400 个 X；**`priotest` PASS 2/2**（1/2/3 hogs 的 nice 0 全 1000/1000）；
`transtest` 3/3 CRC、`rawstorm` 511 B / lost 0、`clocktest` b=995.75
（交付态实测，与 A/B 阶段的 996.59 / 基线 996.65 同一水平）、`tosput` 32 KiB CRC 过。

## 17. LZ4TOS 信封预存窗口三量（2026-11-06 晚，已落地；B 路线第一步）

### 为什么需要它

「解压直接写进任务窗口」（§4 的 B 路线）要求窗口**先**分配、**再**解压，
于是窗口大小必须在解压之前已知。信封里本来就有 `original_size`（`mklfs.c`
的 `put_u32(hdr+8, flen)`，`kmalloc(raw_size)` 读的就是它），但它只是**文件字节数**，
而 `kernel/process.c` 算的是：

```
win = align_up(span + stack + heap_ask + HEAP_GUARD, PLAT_APP_GRAIN)
span = align_up(max(PT_LOAD.vaddr+memsz) - min(PT_LOAD.vaddr), PAGE)   /* 含 .bss */
stack / heap_ask = .note.tos 的 TOS_STACK() / TOS_HEAP()
```

实测 C3/RV32 的 36 个进镜像程序，**36/36 都是 window > raw**：
`py` 31 014 → 131 072 B（4.2×）、`mem` 1 318 → 81 920 B（**62.2×**）、
`dd` 2 486 → 32 768 B；raw 合计 110 184 B，window 合计 950 272 B。
拿 `original_size` 当窗口大小，`mem` 会被分到 1.3 KiB 而不是 80 KiB，加载时直接写越界。

不预存就得两阶段，而两阶段有两个硬伤：LZ4 的 match 回溯要求**输出连续**，
阶段 1「解出 ELF 头」也得有一块连续内存，可窗口还没分配 —— 又退回内核堆缓冲；
而且 `.note.tos` 在 `user.ld` 里排在 `.rodata` 之后，`py` 的 note 落在文件
**29 284 B** 处（31 014 B 的 94%），阶段 1 几乎解完整文件，再从头重解 ≈ 解两遍。
（§4 / 上一轮对话里「先流式解出头部」的说法低估了这个成本，此处更正。）

### 落地内容

`flags` bit0 标记扩展头，16 → **28 B**：`span` / `stack_ask` / `heap_ask` 三个 u32。
`tools/mklfs.c` 的 `elf_window_hint()` 按 `kernel/elf.c` 的同一套规则从 ELF 算出它们；
`kernel/lz4.c` 的 `lz4_wrap_info()` 改为返回 LZ4 块的偏移（0 = 不是信封）并填 hint；
`kernel/process.c` 把 `proc_alloc()` 提前，有 hint 时用本板常量现场算 `win` 并
`win_alloc()` **在解压之前**分配，解压后再用 `elf_probe()` / `elf_tos_note()` 复核
span / asked_stack / heap_ask / win 四项，不一致拒绝加载（`elf_load` 的窗口边界检查
是第二道防线）。`flags=0` 的旧 16 B 信封走原路径。栈请求校验抽成
`stack_request_ok()`，hint 与 note 共用同一套规则。

**为什么不直接存 `win_size`**：grain（C3 16 KiB / x86 64 KiB）和默认栈（8 / 32 KiB）
是目标相关的，存结果会把镜像绑死到一块板 —— 而选 ELF32 PIE 的初衷正是「同一份
二进制跨板分发」。存三个 ELF 派生量、由内核补上自己的常量，两头都保住。
`mklfs -v` 现在会打印 `hint=span/stack/heap`，便于只读诊断。

### 验证（全部实测）

| 项 | 结果 |
| --- | --- |
| 离线 | 9 目标 build 全 rc=0；`go test -count=1 ./...` / `go vet` / `go build` rc=0；QEMU x86/rv32/arm/rv32smp smoke 全 `SMOKE TEST OK`；`compat` 自带 rebuild 后 `COMPAT OK` |
| 新测试 | `lz4hint_test.go`：用 `debug/elf` 独立算参考值，经 `mklfs` 打包 + `-v` 读回，**36 个 hint 逐一一致**；不可解析的假 ELF 正确退回旧 16 B 头 |
| 真机 A（板上原 HEAD 镜像） | `priotest` 1 hog：normal worst 2 ms，nice 0 **1000/1000** worst 1 ms，PASS；`free` peak 28 408 B |
| 真机 B（整片重烧） | `priotest` 1/2/3 hogs **全 PASS**，1 hog nice 0 重复两次仍 1000/1000；`accept.py` **24/24**；`py demo.py` sum:13 / fib(10):55、pytest 54/0、pytest2 21/0、`^C [pid 15] killed`；`transtest` 3/3 CRC、`rawstorm` 511 B、`clocktest` b=995.7731、`tosput` 32 KiB CRC `735de6d1` |
| 冷启动 | 3 次各 593 B、逐字节一致、无 panic；板上镜像 `de76bb4c…` / `48da9800…` 与构建产物一致 |
| 旧格式兼容（**已作废**） | 当时只烧旧 16 B 头 FS、保留新内核：shell 正常起、`hello`、`py demo.py` 全过。§18 之后不再兼容旧信封，这条只留作历史 |

**必须整片烧**：新 FS 是 28 B 头，旧内核的 `lz4_wrap_info()` 遇到 `flags != 0`
会拒绝信封、把它当 plain ELF，所有程序都加载不了；反过来（新内核 + 旧 FS）兼容。

### 收益与代价（诚实口径）

- 内核代码 `0x42010528 → 0x42010800`（**+728 B**），`esp32c3.bin` 329 000 → 329 728 B。
- 36 × 12 B 的头增长**没有多占 flash**：`df` Used 仍是 221 184 B，432 B 被
  littlefs 现有块内空隙吸收了。
- `free` peak 28 408 → **28 424 B**（+16 B，压缩件多 12 B 加块头对齐）。
- **堆峰值没有下降**，这步只把窗口分配提前、把数据通道和复核机制建好；
  解压缓冲仍在内核堆。真正把 56 KiB 堆压到几 KiB 由 **§18** 完成
  （堆 56 → 16 KiB、峰值 28 424 → 768 B）。
- 另外两个独立障碍：LZ4 输出必须连续（任务窗口正好满足）；`p_offset != p_vaddr`
  （`py` 448 / `sh` 384），线性 ELF 要一次 `memmove` 摆正并先备份 phdr、调整 rela_off。

## 18. 流式解压直写任务窗口（2026-11-06 深夜，已落地；B 路线第二步）

§17 铺好的窗口预分配到这里才真正兑现货：`exec` 不再把镜像搬进内核堆，
解压输出直接落进任务窗口。**内核堆从此与程序大小无关。**

### 落地内容

| 文件 | 改动 |
| --- | --- |
| `kernel/lz4.c` | 新增 `lz4_stream_decompress()`：输入侧 256 B 环形缓冲 + 回调 refill，token、255 扩展长度、2 字节 match offset 都可跨块。**删除**整块解码器 `lz4_decompress_block()` |
| `kernel/lz4.h` | `lz4_wrap_info_prefix()` 只读前 28 B + 文件总大小即可判型；信封为唯一格式，`flags` 必须恰为 bit0 |
| `kernel/ramdisk.c` | **删除** `find_locked()` / `ramdisk_find()` / `ramdisk_release()`（整份 `kmalloc` + 循环读）。顺序读复用已有的 `ramdisk_open/read/seek/close`（8 句柄 × 512 B littlefs 缓存） |
| `kernel/elf.c` | **删除**线性视图，只留窗口视图：`view_at()` 经 `PT_LOAD` 把「文件偏移」换算成「窗口地址」；程序头副本在滑动前拷出，再逐段 `memmove` 到 `p_vaddr - link_lo` |
| `kernel/process.c` | `exec` 单一路径：读前缀 → `proc_alloc` → 用本板常量算 `win` → `win_alloc` → 流式解压直写 `win_base` → 逐段摆正 → `elf_load_windowed()` → 复核三量与 ELF 一致 |
| `tools/mklfs.c` | 不再写 16 B 头：算不出 hint 的「ELF」直接报错打包失败，而不是产出一个内核加载不了的文件 |

`win_need` 用 `max(span, raw_size) + stack + heap_ask + guard`：解压先要能装下
**整份线性 ELF**，摆正之后才是 `span` 那份布局。现有 36 个程序都是 `span` 更大，
但 64 KiB 级程序在小板上可能是 `raw_size` 更大，所以两个都算进去。

### 验证（全部实测）

| 项 | 结果 |
| --- | --- |
| 宿主交叉验证 | `tmp/lz4stream/harness.c` 用 `tools/lz4.c` 压缩 36 个真实 ELF，chunk = 1/2/3/5/7/16/64/127/256/4096 各解一遍，加 short-cap 与截断用例，**432 例全过**，输出逐字节一致 |
| 离线 | 9 目标 build 全 rc=0；`go test -count=1 ./...` / `go vet` / `go build` rc=0；QEMU x86/rv32/arm/rv32smp smoke 全 OK；`compat` `COMPAT OK` |
| C3 真机功能 | `accept.py` **24/24**；`py demo.py` sum:13 / fib(10):55、pytest 54/0、pytest2 21/0；`source etc/demo.sh` 全标记；`^C [pid 15] killed`；管道、`dd pattern verified`；无 `hint disagrees` / `corrupt` / panic |
| C3 真机压力 | `transtest` 3/3 CRC；`rawstorm` 511 B / lost 0；`clocktest` b=995.7731；`tosput` 32 KiB CRC 过 |
| 冷启动 | 3 次各 593 B、逐字节一致 |

### 堆峰值：这才是真正的收益

| | 改前（§17 交付态） | 改后 |
| --- | --- | --- |
| `free` peak（只跑过 shell） | 28 424 B | **768 B** |
| `free` peak（跑过 `py demo.py`） | 54 752 B | **1 024 B** |
| C3 内核堆 | 56 KiB | **16 KiB** |
| C3 内核 SRAM（`kernel RAM ends`） | 120 048 B | **79 088 B** |
| C3 内核窗口余量 | 12 832 B | 52 KiB |

峰值不再是「最大那个程序」，而就是 littlefs 的文件缓存。程序大小的天花板因此
从**内核堆**换成了**任务窗口**（C3 240 KiB 用户区），64 KiB 以上的程序第一次有可能。

### `priotest` 1 hog 的 A/B（重要方法学）

新内核 1 hog 出现 FAIL，先按纪律扩样本，再做真机 A/B：

| 镜像 | 1 hog 样本 | PASS |
| --- | --- | --- |
| HEAD（`de76bb4c…`） | 20 | **16** |
| 流式加载 + 56 KiB 堆 | 9 | 6 |
| 流式加载 + 16 KiB 堆 | 20 | **17** |

**这个判据本身就有约 20% 的偶发 FAIL**，与堆大小、加载路径无关。结论：无相位回归。
（这也修正了 §16 的过度归因——不是「改内核就翻相位」，而是这条判据接近临界值，
任何布局变动都可能把它推过线。判断回归必须连跑 3 次以上、样本 ≥ 10。）

### 代价

- 内核 `.text` 因流式状态机与窗口视图变长（C3 上 ±数百字节量级），XIP 代码地址搬动。
- **必须整片烧**：新内核拒绝 16 B 信封，旧 FS 上所有程序都加载不了
  （用户明确表示不需要兼容旧格式）。
- 窗口里要多留「线性 raw ELF」的空间，`win_need` 因此取 `max(span, raw_size)`。

## 19. RP2040 的 RAM 到底被谁吃了（2026-11-06 实测盘点，未改动）

Pico 只有 **264 KiB** SRAM，比 C3 的 400 KiB 还紧，值得单独盘一次。以下全部是
`build/kernel-rp2040.elf` 与源码常量的实测/实算值，不是估计。

### 现状：内核只用了一半自己占的地

| 项 | 字节 | 说明 |
| --- | --- | --- |
| `.text` | 72,372 | **在 XIP flash（0x10000100），不占 SRAM** |
| `.data` | 28 | |
| `.bss` | 77,536 | 见下表 |
| `__kernel_end` | **77,568** | `0x20012f00`，链接脚本 ASSERT 卡在 `0x20020000` |
| 内核窗口（`0x20000000..0x20020000`） | 131,072 | 128 KiB |
| **窗口内闲置** | **53,504** | 因为 `PLAT_KERNEL_MAX` 写死 128 KiB |
| 用户区 | 136 KiB | `0x20020000..0x20042000`，grain 16 KiB → **8 个窗口** |

### `.bss` 明细（77,536 B）

| 项 | 字节 | 可调？ |
| --- | --- | --- |
| 内核堆 arena（默认 32 KiB） | 32,768 | ✅ `HeapBytes` |
| 内核栈（`ARM_KSTACK_BYTES`） | 16,384 | ✅ 需与 `kernel/cpu.h` 同步 |
| 任务表 `procs[16]`，`sizeof(proc_t)=728` | 11,648 | ✅ `MaxProcs` |
| littlefs 整块 bounce（4 KiB 块） | 4,096 | ⚠️ 拆开可省 3.5 KiB，但每次整块操作要拆 8 次 |
| tty：行缓冲 1024 + 历史 512 + 行 256 + 回滚 256 + raw 环 512 | 2,560 | 部分可关（`TOS_HIST_BYTES=0`） |
| 目录快照 20×32 + 名字缓冲 | 736 | |
| littlefs 3 个 512 B 缓存（read/prog/look） | 1,536 | 否 |
| 文件句柄池 `openfiles[8]`，`sizeof(ofile_t)=172` | 1,376 | 可降到 4 |
| 屏幕网格 20×48 | 960 | ✅ rp2040 没有 LCD，可条件编译掉 |
| 引脚表 48×2×8 | 768 | 可降到 16 |
| devfs 名字表 32×16 | 512 | 可降到 16 设备 |
| 控制台回显队列 | 256 | |
| `lfs_t` + `lfs_config` | 212 | |
| 其余零散 + 对齐 | ≈3,700 | |

`sizeof(proc_t)=728` / `sizeof(ofile_t)=172` 是 `clang -Xclang -fdump-record-layouts`
对 armv6m 目标实测的，不是手算。`proc_t` 里最大的是 `cwd[64]`、`regs_t saved`
（80 B）和 `file_t fds[8]`。

### 实测：两个旋钮能省多少

把 rp2040 临时改成 `HeapBytes: 8*1024, MaxProcs: 8` 重建（已还原，未提交）：

```
kernel ends at 0x20012f00   (77,568 B)   →   0x2000b840   (47,168 B)
```

**−30,396 B**，与「24,576（堆）+ 5,824（任务表）」逐字节吻合。也就是说这两个
数字不是纸面推算。

### 建议的动手顺序（收益大 → 风险高）

1. **先把白占的 50 KiB 让出来**（零代码）：`PLAT_KERNEL_MAX` 从 `0x20020000` 下移到
   `0x20014000`、同步改 `board/rp2040/kernel.ld` 的 ASSERT。用户区 136 → **184 KiB**
   （8 → **11 个窗口**），内核仍有 4.3 KiB 余量。这一步不碰任何 C 代码。
2. **堆 32 → 8 KiB**（`HeapBytes`）：−24 KiB。C3 上 16 KiB 已过全部 flash 压力测试，
   8 KiB 是新的未知，必须重跑 `tosput` / `transtest` / 大目录 `ls`。
3. **任务表 16 → 8**（`MaxProcs`）：−5.8 KiB。rp2040 无论如何最多只有 8 个窗口。
4. **内核栈 16 → 8 KiB**：−8 KiB。`ARM_KSTACK_BYTES`（`arch/arm/start.S`）与
   `KSTACK_BYTES`（`kernel/cpu.h`）必须同时改，并且用栈底哨兵在真板实测高水位。
   风险最高的一项，放最后。
5. 做完 2/3/4 后 `__kernel_end` ≈ 39 KiB，可把 `PLAT_KERNEL_MAX` 再下移到
   `0x2000C000`：用户区 **216 KiB / 13 个窗口**（+80 KiB，+59%）。

板级裁剪（屏幕 960 + 历史 512 + raw 环 256）是最后 1.7 KiB，优先级最低。

### 不要做的

- **拆 4 KiB bounce**：littlefs 可能一次要整块，省 3.5 KiB 换每块 8 次扇区循环，
  在 SRAM 最紧的板上也许值，但要先量 littlefs 实际请求分布。
- **只读 littlefs / 自研 FS**：早前已否决（掉电正确性验证成本过高，17.6 KiB 是必要成本）。
- **压缩内核 .bss / swap**：没有 MMU、没有 swap 介质语义，做到最后是自研换页，
  与本项目「宁可牺牲功能也不牺牲体积」的取舍冲突。

### 为什么现在没动

rp2040 手边没有可烧的 Pico，而项目纪律是**内核改动必须真板 A/B**（§16、§18）。
上面第 1 步是纯布局、可离线验证；2/3/4 需要真板。等有板子再按顺序做。


### 19.x 状态（2026-11-14）：已完成，数字比当初估计的更好

三条动作分两批落地，其中最关键的一条其实来自 `cf8cc33`（"derive the task area
from the kernel's link-time end"）：`board/rp2040/kernel.ld` 现在写的是

```ld
__app_base = ALIGN(__kernel_end, 0x4000);
```

也就是**不再预留 128 KiB**，任务区直接从真实内核结束处开始。加上
`internal/build/build.go` 里 rp2040 的 `HeapBytes` 16 → 8 KiB、`MaxProcs` 8、
`KStack` 8 KiB（后两项早就在），实测：

| 目标 | `kernel ends at` | `__app_base` | 任务区 | 4 KiB 窗口 |
| --- | --- | --- | --- | --- |
| `rp2040` | 0x2000b5c8（约 46 KiB） | 0x2000c000 | **216 KiB** | **54** |
| `rp2040smp` | 0x2000d6a8 | 0x2000e000 | 208 KiB | 52 |

比本节当初估的 184 KiB 还多 32 KiB，因为堆又少了一半、且内核本身也比当时小。
剩下的唯一"账单"是内核每长过一个 16 KiB 边界就少一个窗口，这是刻意的。

待真机确认的只有一行：`free` 里 `tasks` 应该显示 216 KiB（`rp2040smp` 是 208）。

## 20. C3 极限裁剪：把 §19 的动作先在能烧的板上跑一遍（2026-11-07，已落地并真机验证）

### 动机

§19 把 RP2040 的账算清了，但那四条削减一条都没验证过，因为手边没有 Pico。
C3 有板子、有串口、有 24 项验收套件，而且它同样"内核窗口写得比实际用的大"。
所以先在 C3 上把同一类动作做到底：**这不是给 C3 救火（它有 370 KiB），
是给 RP2040 做预演**——凡是能在这块板上暴露的错，就不要留到 Pico 上再踩。

### 三项削减（全部通过 `internal/build/build.go` 与 `kernel/cpu.h`）

| 项 | 之前 | 之后 | 省下 |
|---|---|---|---|
| 内核栈 `KSTACK_BYTES`（RV32） | 32 KiB | **16 KiB** | 16 384 |
| 内核堆 `HeapBytes` | 16 KiB | **8 KiB** | 8 192 |
| 进程表 `MaxProcs` | 14 | **8** | 4 752（792 B × 6 槽） |
| 合计 | 79 088 B | **49 760 B** | **29 328 B** |

`__kernel_end` 从 `0x403934f0` 落到 **`0x4038c260`**（逐字节吻合）。

RV32 内核栈减半的依据不是"猜"：ARM 端口从存在起就是 16 KiB（RP2350 整个内核只有
128 KiB），而两边跑的是同一套内核代码，内核态最深路径是"trap 帧 + 一次 syscall"，
`py` 的递归发生在**用户栈**上。所以 RV32 那 32 KiB 里的一半从来没被碰过。
`arch/rv32/start.S` 的 `KSTACK_SHIFT` 15 → 14，并且 `.space` 改成由同一个宏计算
（原来写死 `32768 * TOS_MAX_CPUS`，与 `KSTACK_SHIFT` 是两个独立的真相源，
i386 上就是这样漂移出了幽灵进程）。

`cpu.h` 的 `#if` 从 `arm` 扩到 `arm || riscv`，注释同步改写成"两个端口各自为什么
要 16 KiB"，x86 保持 32 KiB（`arch/x86/entry.S` 就是 `.space 32768`）。

### 第四项：布局下移（最大的一块）

`PLAT_KERNEL_MAX` 原本写 `0x403A0000`（128 KiB 预算），内核实际只用到
`0x4038c260`，中间 **50.8 KiB 是死区**：内核长不到（它用不了那么多），
窗口也拿不到（任务区从 `PLAT_KERNEL_MAX` 起算）。

改成 **`0x40390000`**（64 KiB = 4 grains，任务区能落脚的边界）：

- 余量 `0x40390000 - 0x4038c260` = **15 776 B**（超出就链接期 ASSERT，不会静默踩 pid 1）
- 任务区 `0x40390000..0x403dc000` = **304 KiB = 19 × 16 KiB**（原 240 KiB / 15）
- `free` 实测：`kernel 49 760 / tasks 311 296 / unused 17 584`
  （unused = 15 776 内核余量 + 1 808 尾部 ROM 保留）

同步改了三处引用：`board/esp32c3/kernel-xip.ld` 与 `kernel.ld` 的 ASSERT，
以及 `kernel/platform.h` 里 NAPOT 对齐那段注释里的地址。

### 真机结果（COM4，整片烧）

| 项 | 结果 |
|---|---|
| 启动 | `kernel heap: 8 KiB arena`、`tick self-check: 2`、shell 起 |
| `accept.py` | **24/24 PASS** |
| `py demo.py` / `pytest.py` / `pytest2.py` | 全过，54 + 21 项 checks 0 failed |
| 堆峰值 | **1 024 B**（跑完 py 之后），8 KiB 有 8 倍余量 |
| 进程表 | shell + 7 个后台 `sleep` = 8 满；第 9 个报 `exec: process table full` |
| `transtest` 1 KiB / 4 KiB | 2/2 CRC 通过 |
| `clocktest` | `b = 991.06`（1000 为完美；上次是 995.77，属测量抖动） |
| `priotest` 1 hog | 8 次中 7 PASS（符合该判据 ~20% 偶发 FAIL 的历史水位） |
| `priotest` 1/2/3 hogs | 3 次中 2 次全 PASS，1 次单点 FAIL |
| 冷启动 ×3 | 237 B 启动日志 SHA 三次一致 |
| 9 目标构建 | 全过（rv32 / rv32smp / rv32nc 也吃到 16 KiB 栈） |
| QEMU `smoke -target rv32` | **SMOKE TEST OK** |

产物：`build/esp32c3.bin` = `c0a117f1…`，`build/ramdisk-esp32c3.bin` = `48da9800…`
（后者未变，因为用户程序没动）。

### 对 RP2040 的映射（这是本次真正的产出）

| §19 的步骤 | C3 上是否已验证 | 说明 |
|---|---|---|
| ① 下移 `PLAT_KERNEL_MAX` | ✅ 已做 | RP2040 上同样能离线做，收益 136 → 184 KiB |
| ② 堆 32 → 8 KiB | ✅ 已做 | 同一套流式加载，堆峰值 1 KiB 级 |
| ③ `MaxProcs` 16 → 8 | ✅ 已做 | 满了报 `process table full`，不崩 |
| ④ 内核栈 16 → 8 KiB | ❌ 没做 | C3 只降到 16 KiB（ARM 本来就 16，没法用它验证 8） |

所以 C3 这一轮能替 RP2040 挡掉 ①②③ 的所有"配置写错、栈池漂移、进程表越界"
这类错，**唯独挡不掉 ARM 侧的 8 KiB 内核栈**——那必须在 Pico 上量（或者接受
"ARM 16 KiB 里也有一半空着"这个同样的论证，但项目纪律要求真板）。

### 不要做的（C3 上）

- **再减堆到 4 KiB**：峰值 1 024 B 看着够，但 littlefs 的目录遍历深度取决于
  文件系统内容，不是固定值；8 KiB 是 8 倍余量，再砍只省半个 grain（凑不出窗口）。
- **减 `bounce`（4 KiB）**：见 §19 的同一条否决。
- **`MaxProcs` 降到 6**：省 1.6 KiB，但少一个槽就少一个后台任务，
  而 8 已经是"shell + 前台子进程 + 2 后台"的舒适下界。

## 21. 一个 16 KiB 窗口的 shell：做得到（2026-11-07，原型已上板）

问题：`bin/sh` 现在要 **32 KiB 窗口**（镜像 20 464 + 栈 8 192 + 守卫 4 096 = 32 752，
离 32 KiB 只剩 16 字节）。能不能把脚本解释器摘出去，只留 `exec`/`source` 这种
启动脚本必需的东西，压进**一个** 16 KiB 窗口？

### 窗口预算是硬的

    16 384 = 镜像 + 栈 + 守卫(4 KiB)  →  镜像 ≤ 8 192

栈和守卫都有下限（一个页，而且要能用一个 NAPOT/MPU region 描述），
所以 8 KiB 是 `TOS_STACK(4K)` 之后的镜像预算。`user/msh/` 就是按这个预算写的原型。

| | text | rodata | bss | span | 余量 | 窗口 |
|---|---|---|---|---|---|---|
| `bin/sh`（-O2） | 10 766 | 4 623 | 5 008 | 20 464 | — | 32 KiB |
| `bin/sh`（-Oz） | 7 924 | 4 537 | 5 008 | 17 552 | — | 32 KiB |
| `bin/msh`（-O2, rv32，无 history） | 2 696 | 331 | 2 656 | 6 016 | 2 176 | 16 KiB |
| `bin/msh`（-O2, rv32，有 history） | 2 952 | 331 | 2 656 | 6 272 | 1 920 | 16 KiB |
| `bin/msh`（-O2, rp2040） | — | — | — | 7 968 | **224** | 16 KiB |
| `bin/msh`（-Oz, rv32，**gcc/旧 clang 量，已作废**） | 2 494 | 348 | 2 656 | 5 792 | 2 400 | 16 KiB |
| `bin/msh`（-Oz, rp2040，**gcc/旧 clang 量，已作废**） | — | — | — | 6 656 | 1 536 | 16 KiB |

`history` 内建精确地花掉 **256 B text、0 B bss**（rv32 6 016 → 6 272）。

### 224 B 余量是这次真正的发现

加完 history，rp2040 只剩 224 B（7 968 / 8 192）。这数字看着"还进得去"，但它
**不是稳态**：`bin/sh` 的 32 KiB 就只剩过 16 B（§21 开头），这是同一类陷阱。

它的失效方式还特别安静——**没有任何构建期检查**。`build.go` 只断言内核不越
`PLAT_KERNEL_MAX`，对用户程序的 `span` 是否超过窗口一个字都不查。超了会怎样：
`win_alloc()` 按 `span + 4 096 + 4 096` 对齐到 16 KiB 粒度，于是 msh 悄悄变成
**32 KiB 窗口**；在 rp2040 上那意味着 8 个窗口变 7 个，程序照跑，只是多吃一个
grain。更糟的组合是只剩一个空闲 grain 时——`exec` 直接失败，msh 在 Pico 上起不来。

解法不需要改一行代码，用项目已有的机制：`user/msh/opt` 里写 `-Oz`（`py` 同款）。
注意 **`opt` 只对目录型程序生效**——`build.go` 查的是 `user/<dir>/opt`，单文件的
`user/<x>.c` 走另一条循环，永远读不到 opt（第一次把 opt 放在 `user/msh/opt`
而源码还是 `user/msh.c`，日志里只有 `OPT py -Oz`，一个字的提示都没有）。所以
msh 改成了目录型，`user/msh/msh.c` + `user/msh/opt`。

| 目标 | -O2 span / 余量（gcc/旧 clang，已作废） | -Oz 现状（同上，已作废） |
|---|---|---|
| rv32 (C3) | 6 272 / 1 920 | 5 792 / 2 400 |
| x86 | 7 792 / 400 | 6 640 / 1 552 |
| rp2350 | 7 680 / 512 | 6 208 / 1 984 |
| rp2040 | 7 968 / 224 | 6 656 / 1 536 |

> **实测更新（2026-11-14，clang 23.1.4 -Oz — build.go 当前为 rv32/arm 选的工具链）**：
> 上面两列是在 gcc / 旧 clang 下量的，**已作废**。同样带管道 + `>` 重定向、
> `POOL_MAX=1536` 的源码，clang 23 下各板 msh **镜像原始尺寸**如下（span 一律向上取整
> 到 4 KiB 页 = 8 192，所以窗口仍是 16 KiB；「余量」是原始尺寸到 8 192 的距离，不是到
> 12 KiB span 的距离）：
>
> | 目标 | 镜像原始 | span | 到 8 192 的余量 | 窗口 |
> |---|---|---|---|---|
> | C3 / rp2350rv / rv32 | 7 364 | 8 192 | **828** | 16 KiB |
> | rp2350 | 7 684 | 8 192 | **508** | 16 KiB |
> | rp2040 | 8 132 | 8 192 | **60** | 16 KiB |
> | x86（64 KiB grain，无约束） | 8 756 | 12 288 | — | 64 KiB |
>
> **rp2040 只剩 60 B**：再多一个字节越过 8 192，span 跳到 12 288，窗口
> 12 288 + 4 096 + 4 096 = 20 480 > 16 384，自动变成 32 KiB（Pico 上 8 个窗口变 7 个；
> 只剩 1 个空闲 grain 时 `exec` 直接失败，msh 在 Pico 上起不来）。这是 **clang 升级**
> 把 `-Oz` 代码量涨了 ~400–450 B 带来的真实收窄，不是 msh.c 源码膨胀。给 msh 加任何
> 功能前先 `readelf -lW build/user/bin/msh | ...` 量一次，别信旧文档里的 1 536 B。
> 三个硬件 SMP 端口（rp2040smp / rp2350smp / rp2350rvsmp）复用同架构的非 SMP msh 镜像，
> 尺寸一致，同样守住 16 KiB。

x86 的 400 B 也一并解决了。换优化级别的代价是一个 shell 逐字符搬运、fork 程序，
没有可测的循环；真机上 `stk` 反而从 1.6 降到 1.3 KiB。

真机（C3，`ps`）：`2  1  1  wait  -  0.4  0  16  1.3/4  msh` —— 窗口 16 KiB、
栈高水位 1.3 KiB / 申请 4 KiB，跑的是嵌套 `source` 这条最深路径。

### 保留 / 砍掉

保留：读行、分词、`name=value`、`$name`/`${name}`/`$?`、`#` 注释、`&`、
`exec` 程序、`source`（同进程、可嵌套 2 层）、`exit`、`run`、`echo`、`true/false`、
`history`（列出）+ ↑/↓ 召回。

砍掉：`if/while/else/fi/done/break` + `eval_cond` + `scan_block`、`$(...)`、
管道、重定向、`incr`、`cd/pwd/rm/ps/prio/nice`、`sleep` 内建、长 help。
这些正是 `sh.c` 里 text 8 KiB / rodata 4.3 KiB 的来源。

### history 不用在这 8 KiB 里出钱

历史池不在 shell 里，在行规程（`kernel/tty.c`，512 B 内核 `.bss`，全平台同一个
尺寸），这也是 ↑/↓ 能用的原因 —— 它连 shell 是哪个都不知道，只认 `read()`
的字节流。于是：

- **召回（↑/↓、^W、退格、Delete）本来就是免费的**：msh 用 lib 的 `getline`
  走 cooked 路径，箭头在 tty 就被吃掉了，`read()` 返回的是重写过的整行。
  实测把手里的 msh（改动前那一版）启动，敲 `echo marker-abc`、按 ↑、回车，
  再次输出 `marker-abc`。
- **`history` 内建只是那个池的读者**：`hist_count()` / `hist_get()` 两个
  syscall（`SYS_HIST`），256 B 的复制缓冲放在栈上 —— 窗口已经为 4 KiB 栈付过钱，
  嵌套 `source` 的高水位才 1.6 KiB，这 256 B 不动 `.bss`。
- 所以"给 history 留 256 B"这个预算，花在了**代码**上（右对齐 + 循环），
  存储一个字都没花。

真机（C3）：`history` 打出 6 行右对齐列表（含 `run msh` 这条由完整 sh 敲进去的
命令 —— 池与 shell 无关，谁敲的都记），↑ 两次退格重绘回 `ls bin` 后回车正常执行。

**rp2040 在 gcc/旧 clang 下 224 B 被 `-Oz` 换成了 1 536 B；但 clang 23 升级后这 1 536 B 已经被吃光，现在只剩 60 B**（见上面的实测更新框），所以 pool 不必再动——但给 msh 加任何功能前必须先量一次。
真要再挤，两条仍然在桌上：pool 2 KiB → 1 KiB（`etc/rc` 941 B 够，`etc/demo.sh`
1 140 B 装不下了），或者反过来把内核 `TOS_HIST_BYTES` 从 512 降到 256，省 256 B
内核 `.bss` —— 代价是 `HIST_KEEP_MAX`（召回时暂存正在编辑的那一行）从 256 掉到
64，且池只能留住约五六条短命令。C3 / rp2040 上都没必要。

### 五个坑（都踩过）

1. **裸 ELF 不能 `exec`**：上传到板子上的文件不会经过 `mklfs`，没有 LZ4TOS 信封，
   `exec` 直接报 "not found or not a loadable program"（§17 之后不再有 plain-ELF 路径）。
   验证一个用户程序必须把它编进镜像。
2. **pool 必须装得下 `etc/rc`**：rc 941 B，所以 1 KiB 的池只剩 81 B 余量，
   `etc/demo.sh`（1 140 B）就进不去了。原型用 2 KiB。
3. **全注释脚本的返回码是 0**：`run_script` 的 `code` 从 0 起，不能跟
   `run_command` 的 -1（继续执行）混用 —— 第一版把 0 行的 rc 报成了 "cannot open"。
4. **`opt` 只对目录型程序生效**：`build.go` 查的是 `user/<dir>/opt`，单文件的
   `user/<x>.c` 走另一条循环，读不到。第一次把 opt 放在 `user/msh/opt` 而源码还是
   `user/msh.c`，构建日志里只有 `OPT py -Oz`，其余一片安静 —— 尺寸一个字节没变。
   这也解释了为什么 msh 最后是目录型。
5. **用户程序没有任何尺寸检查**：`build.go` 只断言内核不越 `PLAT_KERNEL_MAX`。
   程序超出 8 KiB 预算不会报错，`win_alloc()` 直接对齐到 32 KiB 窗口。在只有一个
   空闲 grain 的板上，症状是 msh 起不来而不是构建失败。

### 待拍板

`bin/msh` 目前只是**多一个程序**，`bin/sh` 没动，内核仍然 `process_start_shell("bin/sh")`。
两条路：

- **A. 换名**：`bin/sh` = 最小（init），完整版改名（如 `bin/shb`）留给带块语句的脚本。
  省一个 grain，但 `source etc/demo.sh`、`run sh <file>` 这些既有用法和文档全要跟着改。
- **B. 并存**：`bin/sh` 不动，小板上把 init 名字指到 `bin/msh`（要加一个板级常量），
  FS 里两个 shell 都在，多约 2 KiB flash。

### 管道塞进同一个窗口：能（2026-11-14，已上板）

问题：给 msh 加 `A | B` 之后还能不能守住 16 KiB 窗口？

先分清花谁的钱。内核侧一分不用：`pipe()` / `dup2()` 早就有了（§24），
管道缓冲是 `kmalloc` 的 2 KiB，记在**内核堆**上，不占用户窗口。所以这题
纯粹是 msh 自己的 8 KiB 镜像预算。

实测（`-Oz`，字节；span 是 `checkWindow()` 算的 PT_LOAD 跨度，按 4 KiB 页
向上取整，预算 8 192）：

| 目标 | text | rodata | bss | span | 余量 |
|---|---|---|---|---|---|
| C3 加管道前 | 3 466 | 744 | 2 656 | 6 944 | 1 248 |
| **C3 加管道后** | 3 792 | 924 | 2 144 | **6 944** | **1 248** |
| rp2040 加管道前 | 4 252 | 760 | 2 656 | 7 744 | 448 |
| **rp2040 加管道后** | 4 576 | 940 | 2 144 | **7 744** | **448** |
| rp2350 加管道后 | 4 112 | 940 | 2 144 | 7 264 | 928 |
| rp2350rv 加管道后 | 3 792 | 924 | 2 144 | 6 944 | 1 248 |

管道本身是 **+324~326 B text、+180 B rodata**（`run_pipeline` + `|` 分割 +
四条错误串），约 0.5 KiB。真正把账抹平的是一个宏：`POOL_MAX` 2 KiB → 1.5 KiB
（−512 B bss）。`etc/rc` 941 B、`etc/demo.sh` 1 140 B 都仍装得下；嵌套两个脚本
在 2 KiB 时就已经装不进（941 + 1 140 + 2 > 2 048），所以这不是新增的损失。

结论：**能守住，而且 span 一个字节没动**——+504 与 −512 正好抵消。但这不叫
有余量：rp2040 还是那 448 B，和加管道之前一样薄。

实现上的三个坑：

1. **`|` 必须在 `split()` 之前找**。`split()` 把空格改写成 NUL，之后再
   `strchr()` 只看得到第一个词，`a | b | c` 于是被当成 `wc | wc` 的普通参数，
   报 `wc: |: no such file`。第一版就是这么错的。
2. **三级管道直接拒绝**，不做链式解析：报 `sh: only two stages per pipeline`
   比让 `wc` 去找一个叫 `|` 的文件清楚。
3. **shell 必须关掉自己的两端**。EOF 的定义是"所有写端都没了"，shell 留着
   一份 `fds[1]` 的话，右边那个程序永远等不到 EOF；`close(1)` / `close(0)`
   之后 fd 回到控制台，用的是内核既有的"没有 fd 1 就写控制台"行为。

验证（QEMU rv32 / arm + 真机 rp2350rvsmp，RV32 150 MHz，16 KiB 窗口）：
`cat /readme.txt | wc` → `37 244 1402`；`wc /readme.txt | wc` → `1 4 24`；
`cat /demo.py | wc` → `116 343 2788`（2 788 B 挤过 2 KiB 的环，两端都真的阻塞过）；
`cat /readme.txt | wc | wc` 被明确拒绝。只写不读的极端情形没测——`cat big`
进管道后不消费会一直阻塞，那是内核 pipe 的语义，不是 msh 的。

一个没复现的插曲：调整 `|` 检查顺序之前的那版镜像，在 rv32 QEMU 上
`cat /demo.py | wc` 报过一次 `kernel stack out of bounds: sp=8009da84`；
同版本用 `run sh` 走完整 shell 的同一条命令正常，重建之后再没出现过
（之后的重复 6 次、ARM QEMU、RV32 真机都干净）。查不出来就先记着，
不当作已解决。

## 22. RP2350 双核实测：`getcpu()` 偶尔返回系统调用号（2026-11-08，未定性）

目标：用户明确要求「RP2350 也插着，做一下测试，貌似 SMP 还有一定问题」。
测试台：`-target rp2350smp`（2 核）、tick 1000 Hz、UART0 @ COM6 115200、
`user/smp.c` 的 `-s <n> <ms>` 单行汇总模式。Ctrl-D（0x04）写到 COM6 让固件自己
跳 ROM BOOTSEL，全程无需按键。

### 稳定复现的三件事

1. **`smp -s 4 500` 的退出码偶尔是栈指针**，且值固定落在某个任务初始栈附近：
   `537116152` = `0x2003BDF8`、`537181688` = `0x2004BE78`、
   `537214456` = `0x20053DF8`、`537148920` = `0x20043DF8`。
2. **`getcpu()` 偶尔返回 25** —— 而 `SYS_GETCPU` 的编号正好是 25
   （`include/tos.h`）。给 worker 加自检后拿到直接证据：
   `worker 1: BAD c=25 x2 (nr would be 25)`（500 ms 内约 2000 次调用中 1~2 次）。
   **返回的是系统调用号本身，说明这次 SVC 的 `r0` 回写没有落到用户帧上。**
3. **4 个可运行任务在 2 核上严重不公平**：同为 500 ms，块数
   `27 / 62 / 248 / 323` 对 `2500 ~ 5000`，差 9~100 倍；`smp -s 2` 反而正常
   （`5915 / 6123`）。同一 summary 里还会出现 `w1=-1`（`wait()` 找不到孩子）。

### 已排除（都带判据）

| 假设 | 判据 | 结果 |
|---|---|---|
| `make_ready()` 重复唤醒 READY/RUNNING 的任务 | 内核计数器 `wbad` | 0 |
| `block()` 被非 RUNNING 的任务调用（已在双核上跑） | `bbad` | 0 |
| 子进程退出时父进程还在 RUNNING（丢唤醒） | `rrun` | 0（个别 1） |
| 恢复的帧属于别的任务 | `bpc`：`saved.pc` 不在自己窗口内 | 0 |
| 恢复的 r0~r3 指向别的任务窗口 | `breg` | 0 |
| `plat_cpu_id()` 返回 25 | `SIO_CPUID` = `0xd0000000 + 0x000`，每核常量 | 不可能 |
| MSP 落到另一个核的内核栈 | `arm_svc` 的 pending 启动路径**故意不复制** `FR_TSP`，所以新任务的 MSP 天然是当前核的 | 否 |
| MPU 区域过宽导致串窗 | PMSAv8 base/limit 形式，32 B 粒度、精确 | 否 |

第二轮（用户指定「挖 r0 不回写」）又排掉三条，都是内核计数器，不靠打印：

| 假设 | 判据 | 结果 |
|---|---|---|
| `arm_resume` 走到「没有硬件帧地址就跳过写回」的分支 | 在 `arm_resume` 里给该分支加计数器 `arm_nohw_count` | **0**，一次都没走。写回总是发生 |
| 某次 SVC 被 `arm_svc` 的 pending-start 分支劫持（残留 pending 字） | `arm_pending_hits` 对比 `plat_enter_user_calls` | **2 == 2**，一次启动一次命中，没有残留 |
| `SYS_GETCPU` 的 case 没跑到（`sc.nr` 被读错） | 内核数 `probe_getcpu_calls`，与用户侧 `calls` 对账 | 某一轮增量 **7952 == 7952**，完全相等 |
| `plat_cpu_id()` 真的返回了 25 | 让 case 把 `id == 25` 换成 `99` 再返回 | 用户始终看到 25，**从没看到 99** |

把 `SYS_GETCPU` 的返回改写成哨兵这一条最能说明问题：如果内核返回的是 25，用户会看到
99；用户看到的仍是 25，说明那个值根本不是内核写进去的。而用户侧代码生成也查过了
（`clang --target=thumbv8m.main-none-eabi -Oz -S`）：`movs r0,#25 / svc #0 / mov r1,r0`
紧挨着，编译器没有把读取提到 svc 之前。

### 现在的证据链（互相矛盾，所以还没结案）

1. 用户每次 `getcpu()` 都对应一次内核 `SYS_GETCPU`（计数完全对得上）；
2. 该 case 每次都执行了 `plat_frame_set_ret(r, id)`；
3. `arm_resume` 每次都把 `frame->r0` 写进硬件帧（`nohw == 0`）；
4. 用户代码是把 `svc` 之后的 `r0` 直接搬走（汇编已确认）；
5. 可用户仍有约 1/2000 的概率读到 **25 = `SYS_GETCPU` 本身**，即「svc 之前的 r0」；
6. 出问题的下一次调用立刻正确（`next=0/1`），说明机制本身没坏；
7. 频率约每核每 1000 个 tick 一次 —— 与「一个 tick 落在 syscall 在飞的窗口里」这个
   概率同量级。

7 指向「tick 与 SVC 撞车」，但 1~4 又把所有已知的撞车路径堵死了。下一步最值得做的是
**让 `SYS_GETCPU` 同时写 r0 和一个 r4~r11 里的寄存器**（例如 `r->r9 = 0xAB00|id`），
用户侧用一小段内联汇编读回：如果 r9 是标记而 r0 是 25，说明帧确实被恢复了、只有 r0
是旧的（那问题在写回与读出之间的某个拷贝）；如果 r9 也不是标记，说明恢复的不是这一帧，
要回去查 `syscall_dispatch()` 返回值到 `arm_resume` 之间那两步。

### 顺带挖出的两个真 bug（与上面的谜团无关）

- **`exec()` 先发布后挂父**：`process_exec()` 里
  `proc_t *p = proc_create(...)` 已经把子任务写成 `ST_READY`（另核可立刻取走并运行），
  之后才 `p->parent = current`。子任务在那一瞬退出，`reap_into_parent()` 看到
  `parent == NULL` 直接丢退出码；更糟的是槽位已被回收复用，这一行会写到**别人的**
  `parent` 上。修法：把 `p->parent = current` 挪进 `proc_create_claim()` 的发布临界区
  （那里已经在用 `current` 拿 cwd/fds/prio）。
- **`wait(pid)` 的 `laggards`/`exit_code` 是单槽**：几个孩子先于父进程 `wait()` 退出时，
  退出码全部塌成最后一个，`wait(pid)` 拿到的码与 pid 对不上。实测
  `w1=w2=w3=27`、`w1=w2=w3=2188`、`w2=w3=2756`。**`smp -s` 的汇总在这一条修好之前
  不能当判据** —— 第一轮把 `27 blocks` 读成「worker 被饿死」是对的，但把
  `w1=w2=w3` 读成三个都饿死就错了。

### 方法论教训

第一轮我用 kprintf 做探针，得出「`make_ready()`/`block()` 都干净」的结论 —— **不可信**。
控制台在竞争下会丢整行（§16 的 `#78`），丢行与「没发生」无法区分：同一轮里
pid 18/19/20 的 `[E]` 行全部丢失，我因此误判「worker 1 从没退出」。
改成**内核计数器 + 空闲看门狗一次性输出**（`[Z dbl=.. wbad=.. wsram=.. bbad=.. rrun=.. bpc=.. breg=..]`）
之后结论才稳定。代价是 `dbl`（`current` 在 A 核、`cpu` 字段写 B 核）本身就是误报：
`sched_switch()` 走 idle 分支时**故意不清 `current`**，任务随后被另一核取走就满足该条件，
所以 `dbl` 只能当噪声看，不能当双跑的判据。

### 下一步（未做）

1. 定性 `r0` 不回写：把 `SYS_GETCPU` 的返回值同时写进 r0 和一个 r4~r11 寄存器
   （如 `r->r9 = 0xAB00 | id`），用户侧用内联汇编读回核对（理由见上）。
2. 4 任务 2 核的不公平要单独查（`sched_pick()` 的 `rr` 是每核的，round-robin 本身看着没问题，
   怀疑点更可能在 `sched_switch()` 里 `spin_unlock / plat_wake_cpu / spin_lock` 那段的
   交接时延）。
3. 修上面两个真 bug（`exec` 挂父时机、`laggards` 单槽）。

### 复现用的测试台（`user/smp.c`，未提交）

- `smp -s <n> <ms>`：n 个 worker，全部等完，**一行**汇总。汇总行必须一行，因为多 worker
  同时 `printf` 会被控制台丢行。
- worker 每轮检查 `getcpu()` 是否落在 `{0,1}`；落外面就打
  `worker N: BAD c=%d next=%d x%d (nr is %d), calls=%u` —— `next` 是紧跟的复测值，
  用来区分「机制坏了」和「只丢了这一个值」。
- worker 正常行带 `calls`，可以和内核计数器对账。
- 注意：`smp -s 4` 的 `result:` 行目前**不可信**（`laggards` 单槽，见下），
  要看单 worker 的 `worker N:` 行。

## 23. RP2350 双核 SMP 竞态审计（2026-11-08；check-then-sleep 已修，§22 帧 bug 未修）

§22 追的是一个具体现象（`getcpu()` 偶尔返回系统调用号）。这一节换成审计视角：
把跨核共享状态、原子性、屏障、唤醒时序全部过一遍，给出判据、结论和补丁。
代码基线 `a1d8c69`（HEAD），板子 RP2350 双 Cortex-M33，UART0/COM6。

### 23.1 数据竞争与屏障：先给结论

| 检查项 | 结论 | 判据 |
|---|---|---|
| `spin_lock` / `spin_unlock` 缺 DMB | **不缺** | `arch/arm/platform.c:491/505/511` 三处 `dmb`：acquire 成功 STREX 之后、trylock 之后、release 之前 |
| LDREX/STREX 序列本身 | 正确 | 失败即重试；`trylock` 失败路径补 `clrex`，避免留下独占标记 |
| 释放用普通 store（不是 STREX） | 可接受 | 独占持有期间唯一写者，`dmb` 已保证前序写可见 |
| 缓存一致性 | **不是问题** | RP2350 的 M33 核无数据 cache，SRAM 访问到总线即一致；`XIP` 的指令 cache 只影响自修改代码，内核不做 |
| 编译器重排 | 已处理 | 锁原语带 `"memory"` clobber；共享字段无 `volatile` 是靠锁边界的 DMB 而不是靠 volatile |
| ISB 缺失 | 不适用 | 只有改 CONTROL/MPU/VTOR 之后需要，`platform.c:807/board/rp2350:861` 已有 |

**所以"加打印就消失"不是屏障问题。** 这个 Heisenbug 的形状是「时序窗口被打印的
串口时间放大了」，不是「缺 dmb 导致读到自己写的旧值」——后者是确定性的，不会随机。

### 23.2 真正的竞争：check-then-sleep 不原子（不是"帧写在锁外"）

**先纠正一个容易被当成根因、其实次要的点。** `make_ready()` / `block()` 确实是
"帧在锁外写、状态在锁内写"，但 `plat_spin_unlock` 的 release `dmb` 把这个帧写和
unlock 绑在了一起，所以任何**通过锁**读 `saved` 的观察者都是安全的（帧写 → dmb →
unlock store；对方 acquire store → dmb → 读帧，传递性成立）。

唯一不取锁的读者是 `sched_pick()`（`process.c:339` 直接读 `procs[idx].state`）。
它依赖"同一核的两个 store，别的核按程序序看到"——ARMv8-M 对 Normal memory
**不保证**这一点，但这台板子的总线是顺序的，所以这属于"架构上不保证、实测看不出"
的一类。**它不是 Heisenbug 的来源，不要在这上面耗时间。**

真正能造成无限期卡死的是另一件事：**「查谓词」和「置 state」不在同一个临界区**，
而且 waker 用状态反查自己该不该动手。三处，全是同一形状：

| 位置 | 检查（锁外） | 睡眠 | waker 怎么找它 | 丢了会怎样 |
|---|---|---|---|---|
| `process_wait()` `:1597` | 扫 `procs[]` 找活着的子进程 | `block(ST_WAIT_CHILD)` | `reap_into_parent()` `:1536` 读 `state == ST_WAIT_CHILD` | **永久睡**（无兜底） |
| `process_read()` FD_PIPE_R `:2277` | `pipe_read()` 返回 `EAGAIN` | `block_on_pipe()` | `pipe_wake()` `:2164` 扫 `state == ST_WAIT_PIPE` | **睡到下一次写才醒** |
| `console_read()` `:2214` | `tty_line_ready()` 假 | `block(ST_WAIT_INPUT)` | `process_console_kick()` `:576` 扫 `state == ST_WAIT_INPUT` | 1 ms 后自愈 |

时间线（以 `wait` 为例，`-s 4` 时最容易撞上）：

```
CPU A: process_wait() 扫到子进程 c 还活着，正准备 block()
CPU B: c 退出 → reap_into_parent() 读 parent->state，还是 ST_RUNNING
       → 走 else 分支，code 进环/槽，没人唤醒
CPU A: block() 置 ST_WAIT_CHILD → sched_switch → 永远没人来叫它
```

**这解释了"为什么只有 `wait`/`pipe` 卡死、控制台从来不卡"**：控制台的 kick 在
`process_tick()` `:624` 里每 1 ms 重跑一遍（`cpu_id()==0` 时），丢一次 1 ms 后补上；
`wait` 的 `reap_into_parent` 只在子进程退出那一刻跑一次，`pipe_wake` 只在写那一刻
跑一次，**都没有周期性兜底**。

正确的结构是：谓词检查和 `state` 赋值在**同一个临界区**里，并且 `block()` 必须在
锁内**重查**一次——"结果可能已经躺在环里了，那就别睡，直接返回"。

```c
uint32_t irq = plat_irq_save();
spin_lock(&proc_lock);
if (已有人替我落了结果) {          /* 重查，这一步是关键 */
    spin_unlock(&proc_lock); plat_irq_restore(irq);
    return done(r, 结果);
}
p->saved = *r;                      /* 帧和状态现在同属一个临界区 */
plat_frame_set_ret(&p->saved, (uint32_t)-1);
p->state = ST_WAIT_CHILD;
p->cpu = -1;
spin_unlock(&proc_lock);
plat_irq_restore(irq);
return sched_switch(r);
```

`stash@{0}` 那个补丁**只把帧写挪进了 `block()` 的锁，没有做重查**，所以它只把窗口
从"几十条指令"缩到"几条指令"，**没有关掉**（见 23.6）。按上面这个形状重写的版本
已经落地并通过真板 A/B，见 23.10。

### 23.3 拿锁必须连带关中断，否则是自死锁

这一条不依赖任何吞吐数字，从代码里就能看出来——**给 `block()`/`make_ready()` 加
`proc_lock` 之后，那个临界区必须关中断**：

```
本核持有 proc_lock（中断开着）
        → SysTick 打断
        → process_tick() → 唤醒睡眠任务 → make_ready()
        → spin_lock(&proc_lock)   ← 这把锁是自己持有的
        → 自旋到 SPIN_LIMIT（4 000 万）
        → raw_puts("[spin] cpu N stuck on lock ...") + plat_panic_halt()
```

`block()` 在系统调用上下文里中断是开着的，所以这个窗口一直存在；`plat_spin_acquire`
撞到 `SPIN_LIMIT` 不是"放弃"，是**打印并停机**（`arch/arm/platform.c:477-489`），
所以它是硬故障而不是性能问题。

> 记录上要分清：这条是**代码推出来的必然性**。当时 `-s 2` 量到 1 411 的那一版确实
> 只加了 `spin_lock`，但那一轮没有留下 `[spin]` 行的记录，所以**不能把这个数字
> 归因给自死锁**（见 23.6 的污染问题）。结论不变，证据分级要说清楚。

正确写法是**save/restore 而不是无条件 disable**——因为 `make_ready()` 也会被 tick
调用，那里中断本来就是关的，无条件 `plat_irq_enable()` 会把 tick 处理器的中断提前打开。

```c
uint32_t irq = plat_irq_save();     /* ARM: mrs r,%0,primask; cpsid i */
spin_lock(&proc_lock);
...帧 + 状态...
spin_unlock(&proc_lock);
plat_irq_restore(irq);              /* 原来关着的，走的时候还关着 */
```

`plat_irq_save/restore` 是新加的原语（`kernel/platform.h`，ARM 实现读 PRIMASK，
其余端口 weak 默认退回 disable/enable）。

### 23.4 原子指令、锁正确性、优先级反转

| 项 | 结论 |
|---|---|
| 原子 RMW | ARM 侧只有 LDREX/STREX，没有 `ldadd`。**任何 `x++` 形式的跨核计数都不是原子的**——本轮的诊断计数器（`arm_r_calls` 等）在双核下实测会少记（`writes` 比 `calls` 少 10 是丢增量，不是逻辑错） |
| `cpu_count++` | 非原子，但只有每个核启动时各加一次，且第二次核启动时第一次已完成，实际无害；**将来加核需要改成锁内** |
| 锁的公平性 | 无排队，`plat_spin_acquire` 是抢；持锁时间都在几十条指令内，实测无饿死 |
| 优先级反转 | **存在但不可达**：自旋锁持有期间不阻塞、不调度（临界区内没有 `sched_switch`），所以低优先级任务不会被高优先级任务在锁上挡路 |
| 中断优先级反转 | SysTick 与 SVCall 同为可配置优先级；tick 里要拿 `proc_lock`，所以**必须**用 23.3 的 irqsave 形式，否则就是自死锁而不是反转 |

### 23.5 IPI、tick 同步、WFI 唤醒时序

| 项 | 实际实现 | 风险 |
|---|---|---|
| 核间唤醒 | `plat_wake_cpu()` = `sev`（`arch/arm/platform.c:398`） | **等于没有 IPI**。`sev` 只置位事件寄存器，能唤醒 `wfe`；本端口根本不用 `wfe`/`wfi`，idle 是忙轮询，所以 `sev` 无效果。跨核派发的延迟上限 = 一个 tick（1 ms） |
| tick 同步 | 每核独立 SysTick（`plat_timer_start_cpu()` 写 `CTRL=7`），各自 1 kHz，**不锁相** | 两核的 `plat_ticks()` 不同步；所有超时都是相对量（`now - wake_tick`），所以不影响正确性，但同一任务的 `cpu_ms` 统计在两核间不完全可加 |
| 双核 WFI | **不用 WFI**，`plat_cpu_idle()` 只有 `cpsie i` | 文档写明这是刻意的：WFI 在 MemManage 之后丢唤醒且无法解释。代价是一个核永远在跑 |
| `need_resched` | 每核一份（`cpus[i].need_resched`） | 跨核 `make_ready` 只会置**发起核**的标志，目标核要等自己的 tick。不是 bug，但派发延迟同上 |
| 抢占边界 | `arm_handle_tick()`：`if (!from_user) return f;` | 正确，且是必需的——内核态帧不具备可恢复性（见 23.7） |

### 23.6 修复补丁：改了什么、为什么没合并

补丁在 `git stash@{0}`（`smp-audit-wip`），也导出到 `/tmp/smp-patch.diff`（609 行）。
六个 hunk：

1. **`reap_into_parent()` 加锁 + 用环形槽记 (pid, code)**。原实现是
   `int exit_code; int laggards;` 一个槽，多孩子先退出时互相覆盖 —— §22 记的
   `w1=w2=w3=27` 就是它。改成 `LAGGARD_MAX=4` 的环形队列，溢出记 `lag_drop`
   而不是静默丢弃。
2. **`wait()` 从环里按 pid 取**，取走时移位收口，全程在锁内。
3. **`process_exec()` 把挂父挪进 `proc_create_claim()` 的发布临界区**（新增
   `parent` 参数）。原来先发布 `ST_READY`、再 `p->parent = current`，中间另一核
   可以把子进程跑完并退出，退出码丢失，槽位复用后这一行还会写到别人的 `parent` 上。
4. **`block()` / `block_on_pipe()` / `make_ready()` 的帧写进锁**（23.2）。
5. **`plat_irq_save/restore` 新原语**（23.3）。
6. `proc_create` 的调用点跟着改签名。

**补丁缺一块，所以不能合**：它把帧写挪进了锁，但 `process_wait()` /
`process_read()` / `console_read()` 里那三个"查谓词 → 睡"的序列仍然在锁外串着走，
`block()` 也没有在锁内重查一次。也就是说 §23.2 的表里那三行**一行都没被关掉**，
只是窗口变窄。补丁 3（`exec` 挂父）和补丁 1/2（环形槽）本身是对的、无争议，
可以单独立项先合。

**另外它把诊断探针一起打进去了**（`arm_resume` 里的四个计数器），所以下面的
"补丁后"一列量到的是"修复 + 探针"，不是修复本身。

**效果（真板实测）：**

| 指标 | HEAD | 补丁后 |
|---|---|---|
| `smp -s 2` 退出码与块数一致 | ✅ | ✅ |
| `smp -s 4` `w0` = 栈地址（537116144） | **复现** | 不再出现（本轮样本） |
| `smp -s 2` 吞吐 | 5 957 ~ 6 522 | **1 411（4 倍退化）** |
| `smp -s 4` 吞吐 | 53 / 3 698 / 5 563 | 90 ~ 1 523 |

**但这个 1 411 是脏数据，不能当作"修复的代价"。** 参与 A/B 的"补丁"里同时包含了
§22 的诊断探针——`arm_r_calls` / `arm_r_writes` / `arm_r_hret` / `arm_svc_nr25`
四个计数器的自增**全部加在 `arm_resume` 里**，而 `arm_resume` 是整台机器上最热的
代码（每一次异常返回都过，即每个 syscall + 每个 tick）：

```asm
    ldr     r2, =arm_r_calls        @ 4 个计数器 ×（ldr + ldr + adds + str）
    ldr     r3, [r2]
    adds    r3, #1
    str     r3, [r2]
    ...
    ldr     r2, [r0, #FR_VEC]       @ 外加两条判据分支
```

三个计数器还是**两个核同时 RMW 的同一批字**。所以 4 倍退化里有多少是锁、有多少是
探针，**这一轮根本没分开**。

结论要改成：**这个数字不作数。** 要判定修复的真实代价，必须把探针剥掉重测（探针
只留一个"输出后自锁"的版本，见 23.7 的判据纪律）。在剥离前，说"修复慢 4 倍"是
不成立的；同样，说"修复不慢"也不成立。

### 23.7 最小复现方案

内核不用改，只要打两个补丁点（都在 `user/smp.c`，已提交）：

1. **判定"写回是否发生"的回声**。寄存器残留会伪装成"写回成功"，所以不能只看
   标记值。让内核在 `SYS_GETCPU` 里把调用方自己的 `r2` 回写到 `r12`
   （`0xAB000000 | seq`），用户侧一次 `svc` 读回 `r0/r3/r12/r2` 四个寄存器：

   ```c
   register int r0 __asm__("r0") = SYS_GETCPU;
   register uint32_t *p __asm__("r1") = o;
   register uint32_t r2 __asm__("r2") = seq;
   __asm__ volatile("svc #0\n\t"
                    "str r0, [r1, #0]\n\t"
                    "str r3, [r1, #4]\n\t"
                    "str r12, [r1, #8]\n\t"
                    "str r2, [r1, #12]"
                    : "+r"(r0), "+r"(r2) : "r"(p) : "r3", "r12", "memory");
   ```

   判据：`r12` 的序号等于**本次** `seq` → 写回发生了；等于 `seq-1` → **整帧都没写回**，
   用户拿到的是 `svc` 入口寄存器（这正是实测结果）。

2. **`smp -s <n> <ms>`**：n 个 worker 各自跑 `<ms>` 毫秒，父进程等全部结束后
   **一行**汇总。汇总必须一行，因为多 worker 同时 `printf` 会被控制台丢行（#78）。

```
smp -s 1 500     → 干净（4 次）
smp -s 2 500     → 干净（4 次，约 50 000 次调用）
smp -s 4 500     → 每次都能复现至少一条 BAD 或一个栈地址退出码
```

**触发条件是"任务数 > 核数"**，这是最有价值的线索：它说明缺的是一次
"有任务在等、但没被派发到另一个核"的窗口，而不是单任务路径的 bug。

**两种故障要分开记，别混成一个**：

| 现象 | 属于 | 判据 |
|---|---|---|
| `worker N: BAD r0=...` / 退出码是栈地址 | §22，帧被恢复的地址不对 | `-s 4` 每次都能出（HEAD 基线） |
| `smp -s 4` 跑完不回提示符、或 `smp -s result:` 永远不出现 | **§23.2 丢唤醒** | 父进程停在 `ST_WAIT_CHILD`；`ps` 能看到 `wait` 状态的任务挂着 |

### 23.8 已排除清单（都带判据，别再重复挖）

| 假设 | 判据 | 结果 |
|---|---|---|
| `arm_resume` 走了"没有硬件帧就跳过写回"的分支 | 计数器 `arm_r_skips` | 0 |
| SVC 被 pending 启动分支劫持 | `arm_pend_hits` | 整轮只 1→2，与异常无关 |
| 内核把 `r0` 还是 25 的 svc 帧交出去 | `arm_svc_nr25` | 0 |
| tick 叠进 SVC 处理器造成丢写回 | 在 `SYS_GETCPU` 里 `plat_irq_disable()` 后再写 | **无效**，BAD 照出 |
| `plat_cpu_id()` 返回 25 | `SIO_CPUID` 是每核常量；让 case 把 25 改成 99，用户从没见到 99 | 否 |
| 用户侧代码生成把 `r0` 读早了 | `clang -Oz -S` 实测 `movs r0,#25 / svc #0 / str r0,[r1]` 紧挨 | 否 |
| 同一个任务被两个核同时选中 | `sched_pick()` 返回 `cpu != -1` 的任务：`probe.pick_busy` | 9 万次选取 0 次 |
| 锁缺屏障 | 见 23.1 | 不缺 |
| `sev` 唤不醒核 | idle 不是 WFI，`sev` 本就多余 | 不适用 |

### 23.9 结论

- **确认的缺陷（按优先级）**：
  1. **check-then-sleep 不原子**，三处（`wait` / pipe 读 / 控制台读），前两处
     没有周期性兜底 → 永久睡。这是"随机卡死"最可能的根因，也是"任务数 > 核数
     才触发"的最佳解释。
  2. `reap_into_parent()` 完全无锁 + 单槽 `exit_code/laggards`（多孩子退出码互相
     覆盖，§22 的 `w1=w2=w3=27`）。
  3. `process_exec()` 先发布 `ST_READY` 再写 `p->parent`。
  4. `block_on_pipe()` 的 `state` 写在任何锁之外。
  5. `sev` 是假 IPI（idle 不是 WFI），跨核派发延迟上限 = 1 tick。
- **确认不是缺陷**：锁屏障（`dmb` 齐全）、缓存一致性（M33 无数据 cache）、
  `plat_cpu_id()`、pending 路径、双跑（9 万次选取 0 次）、tick 锁相。
- **判据上不成立、不要当根因**：`sched_pick()` 裸读 `state` 与帧写之间的
  store-store 次序——架构上不保证，总线上是顺序的，实测不出。
- **不作数的数据**："修复慢 4 倍"。参与 A/B 的补丁里带着 `arm_resume` 的四个
  计数器，热路径被污染，**必须剥离探针重测**——剥离后实测没有退化，见 23.10。
- **仍未定性**：`getcpu()` 偶发拿回入口帧（`r0`=系统调用号、`r12`=上一次回声）。
  所有"内核写错值"的可能都被计数器排除了，剩下的唯一方向是**帧被恢复的地址
  与写入的地址不一致**——下一步不是再猜，而是把 `hw`（硬件帧地址）本身用回声
  打出来，比对"写回的帧"和"恢复的帧"是不是同一个。

### 23.10 修复落地与真板 A/B（2026-11-08）

按 23.2 的形状重写，**不带任何探针**，只动内核：

| 改动 | 位置 |
|---|---|
| `plat_irq_save/restore` | `kernel/platform.h` + `arch/{arm,rv32,x86}/platform.c` |
| `block_locked()`：帧 + 状态在调用方已持有的锁里 | `kernel/process.c` |
| `process_wait()`：扫子进程与入睡同一个临界区 | 同上 |
| `retire_and_reap()`：reap 与 retire 一步（父进程再也看不到"既没在等、槽也没空"） | 同上 |

`plat_irq_save` 三端口各自实现，没有走 weak 默认：默认的
`disable(); return 0;` 在 tick 上下文里会把"本来关着的中断"在 restore 时打开，
正是 23.3 要避免的那件事。

**A/B 条件**：`-target rp2350smp`，只差内核（同一个 `user/smp.c` 测试台）；
`scripts/rp2350/smptest.py` 每轮 11 条命令。

| 项目 | HEAD 基线 | 修复后 |
|---|---|---|
| `smp -s 2 500` 块数（3 轮） | 6095/6469 · 6077/6444 · 6096/6464 | 6501/6985 · 6978/7011 · 6500/6937 |
| `-s 4` 出 `BAD r0=00000019` | 3/5 | 4/10 |
| `-s 4` 退出码是栈地址（537181680） | 出现 | 出现（2/10） |
| `-s 4` 挂死（无 prompt） | 0/5 | 0/10 |
| 功能 7 项（echo/ls/free/ps/管道/py/sleep） | — | 7/7 |

三条结论要分开说，别合成一句：

1. **§22 的帧寻址 bug 一点没动**：`r0=00000019`（=25，`SYS_GETCPU`）、
   `r12=00000035`（上一轮回声的序号）与基线完全一致。它才是 `-s 4` 上唯一
   可见的故障，也是"退出码变成栈地址"的来源。
2. **没有 4 倍退化**：`-s 2` 从 6 077~6 469 到 6 500~7 011，同量级（修复后这一侧
   甚至略高，但只有 3 轮样本，不当结论）。上一轮的 1 411 全是探针的账——四个
   计数器都加在 `arm_resume` 这条每次异常返回都走的路径上，而且两核同时 RMW
   同一批字。
3. **"随机卡死"在这块板子上没有复现**：21 次 `-s 4` 一次没挂。丢唤醒的时序是
   真的、修复按构造是正确的，但它不是这台机器上可见故障的来源。同一形状**还没修**
   的两处是主要嫌疑：管道读（`pipe_wake`）和 console 读（`process_console_kick`）。
   前者一次写入才 wake 一次，丢了就是永久睡；后者靠 `process_tick` 每 1 ms 重踢
   兜底，所以从没表现出来。

其余回归：x86 / rv32 / rv32smp 的 QEMU 冒烟全过（rv32smp 报 `cpus=2`、`prot`/
`crash` 的 fault 隔离都在）；C3 真机 `accept.py` **24/24**。

顺带修掉一个坑：`scripts/esp-c3/flash.py --build` 调的是仓库根目录里那个
gitignore 掉的 `tos.exe`（2026-11-02 的陈货），它会用一个旧构建工具链编出
"kernel overflows PLAT_KERNEL_MAX" 的假失败，而同一棵树用 `go run ./cmd/tos`
编得过。已改成 `go run`。


## 24. 管道（2026-11-08）

§23 只修了 `wait()` 一处 check-then-sleep，形状相同的 pipe 读、以及 pipe 环形缓冲
本身都没有锁。这一节是把它修完，同时记下这轮**没有**修好的东西。

### 24.1 改了什么

| 改动 | 位置 | 理由 |
|---|---|---|
| 环形缓冲与"我睡了"同一个临界区 | `process_read`/`process_write` 的 `FD_PIPE_*`、`block_on_pipe_locked` | 写者写完才 wake，读者检查完才睡，两者必须在同一把锁里，否则窗口内丢唤醒 |
| 一次事件唤醒**所有**能推进的等待者 | `pipe_wake_locked`/`pipe_deliver_locked` | 原来只送一个：两个读者停在同一管道上，写端一关，第二个永远等不到 EOF |
| 引用计数自带锁 | `pipe_ref_*`/`pipe_drop_*`，`struct pipe` 加 `spin_t` | `fd_clone()` 在 exec 路径上取引用，**不持** `proc_lock`；裸 `++` 与另一核的 `--` 丢更新 → 写端还活着读者就看到 EOF、写者拿到 EPIPE |
| 关端与 `kfree` 分开 | `fd_close_in` | 计数归零与广播在锁内，`kfree` 在锁外（此时已无任何 fd 指向它） |
| `wait()` 记 (pid, code) | `proc_t.lag_pid/lag_code`，`LAG_MAX 8` | 单槽 `exit_code`+`laggards` 在多个孩子先退出时互相覆盖 |

引用计数那把锁的第一版只在 exec 侧上锁、**没有关中断**，真板上表现为两核同时
卡死：`fd_clone` 持 `p->lock`（中断开着）→ tick → `make_ready` → 要 `proc_lock`，
而持 `proc_lock` 的那一核正在等 `p->lock`。同一个 ABBA 形状，§23.3 的规矩照抄：
**拿锁必须连带关中断**。加上之后 `piperace 4 32` 从 1/6 变成 5/6。

### 24.2 `wait()` 为什么需要一张表

`piperace 2 64` 一次起 4 个孩子，全在父进程第一次 `wait()` 之前退出。旧的
`parent->exit_code = code; parent->laggards++;` 只留最后一个，父进程随后每个
`wait(pid)` 拿回的都是同一个（错）值，或者干脆 -1。真板上 `w=-1 r=-1` 是这个
原因，不是管道。

换成 8 个 `(pid, code)` 槽之后同样的命令 4/4 正确。代价是 `proc_t` 长了 64 B
（换掉 `exit_code`+`laggards` 的 8 B），C3 上 `procs[8]` 多占 512 B，仍有 17 KiB
余量（§20）。

### 24.3 用户态：短写会丢数据（`cat | wc` 的字节数一直是对的错觉）

`write()` 在管道上满环就返回短计数，而 `cat`/`puts`/`printf`/`putint` 都不看返回
值，直接把剩下的丢掉。所以 `cat demo.py | wc`（2788 B 的文件）在 HEAD 上三次跑出
**2788 / 2660 / 2532** 三个数——不是内核丢的，是 `cat` 丢的。

加 `write_all()`（`user/lib.c`）让 `puts`/`printf`/`putint`/`cat`/`sh` 都走它之后，
同一命令固定 2788，`cat pytest.py | wc` 固定 3447，正好是文件大小。

### 24.4 ~~仍未结案~~：>50 KiB 之后字节错位（HEAD 也有）

> **已结案（2026-11-08）**：第一因是“tick 抢在 SVC 前面、SVC 被 pended 时内核仍
> 切换任务”。修复与验证见 §24.4.5 末尾。

`piperace 2 64`（两对，各 64 KiB）在本树上 **5 次里 4 次失败**，HEAD 上同样失败
（1 次损坏 + 3 次直接卡死）。证据：

```
piperace: bad byte at 61824: got 11 want 139
```

`pat(off) = off*37+11 (mod 256)`，而 37*2048 = 75776 是 256 的整数倍，所以**图案
以 2048 字节（正好是环大小）为周期**。`pat(0)=11`、`pat(61824)=139`，收到的字节
属于 `0 mod 2048` 那一类，而位置 61824 属于 `384 mod 2048` —— 即流**错位了 384
字节（3 个 128 字节块）**。错位发生在 40~60 KiB 之后，1 对 64 KiB 不出现。

#### 24.4.1 第一个根因已修：M33 双核 LDREX/STREX 不互斥（2026-11-08）

rp2350smp 上 `proc_lock` 的自旋实现是 LDREX/STREX。Cortex-M33 **没有全局排他
监视器**——排他监视器是每核一份的，核 0 的 LDREX 在核 1 眼里不存在，STREX 永远
成功。两个核于是能**同时持锁**：`[L race]` 探针（持锁者互相发现对方也持锁）从
持续增长到修后归零，环记账 `[A hit]` 同步归零。这是本条错位形态的主根因。

修法：SIO 硬件 spinlock（`arch/arm/platform.c`，`TOS_ARM_SIO_SPIN` 由 build.go
对 rp2350 板定义）。不能全程持有（内核多锁嵌套会自锁），所以 SIO 锁（#31）只作
3 条指令的短门闩 + PRIMASK 屏蔽，保护 flag 的 test-and-set：外层 `while (*v != 0)`
带 SPIN_LIMIT 卡死报告，门内 claim → dmb → `if (*v == 0) { *v = 1; }`。
SIO 寄存器属 SoC 外设区（0xD0000000），不走 L1 cache，无需维护一致性。

顺带修的：`cpu_secondary_main` 的 CPU 归属判据、`process_resched` 的用户帧门
（tick 落在内核 Thread+MSP 帧上不再消费 `need_resched`，§22 链路的守护）。

**踩过的坑（EXC_RETURN 编码）**：v7-M 的 bit3 = mode（1=Thread）、bit2 = SPSEL
（1=PSP）。`0xFFFFFFF1`=Handler+MSP、`0xFFFFFFF9`=**Thread+MSP**（内核启动路径
kmain/cpu_take_task/arm_enter_user）、`0xFFFFFFFD`=Thread+PSP（用户任务）。
一度把 frame_is_user 改成测 bit3，结果 Thread+MSP 的启动帧被判成 user，tick 在
shell 启动路径上直接 sched_switch，从启动帧恢复任务 → HardFault，QEMU mps2 三个
镜像全挂。QEMU 三步二分定位后回滚：**测 bit2 本来就对**（regs.h 注释已修正）。

#### 24.4.2 SIO 修复后仍有残留（根因未定位）

> **2026-11-08 更新**：其中“-1 预置丢结果 / EPIPE 风暴 / r0 仍是 syscall 号”的
> 主形状已由 §24.4.5 的 pended-SVC 修复解决（单核 RP2350 `piperace 4 64` 10/10）。
> 本条剩下的偶发坏字节/短流仍在 `rp2350smp` 上以约 1/7 的频率出现，是另一条
> SMP 残留，尚未定位。
>
> **已抓到的 SMP 残留现场**（`piperace 4 128`，修复后的双核镜像）：
>
> - 某对写端退出码 **139**（`arm_handle_fault` 的 fault 退出码），读端先报
>   `bad byte at 22144: got 11 want 139`——`got` 正好是 `off-128` 处的字节，
>   即**一个 128 字节块被重复写入**；随后读端 EOF，写端 EPIPE。
> - 但 r0/r12 echo 探针（`plat_frame_set_ret` 写 r12）在这些失败里**没有报**
>   mismatch。说明用户拿到的返回值与 echo 一致，问题不是“结果没写进帧”，而更像
>   **同一次 write syscall 被回放**（pc 回到 svc 之前）或帧的 pc 被另一条路径
>   覆盖。
> - 事件探针显示健康 pair 的 EOF/最后 close 会覆盖失败 pair 的场景；需要按
>   pipe 指针/pid 做环形记录才能对上。
> - 探针加上后 15 轮不触发（时序敏感），源码补丁留在 `build/smp-probes.patch`。
>
> **2026-11-08 深夜：SMP 残留已定位并修复。**
>
> 用“用户 write/read 调用数 vs 内核 dispatch 数”的计数对账（只在 dispatch
> 入口 +1，开销可忽略）抓到了实锤：一次失败里读端 **753 次 read 调用、
> 内核只 dispatch 了 752 次**——**有一次 svc 没进 dispatch**，与之前
> “128 字节块重复 / 写端 fault 139”是同一根源。
>
> 根因是 §24.4.5 的窄判据漏洞：pended SVCall 会被**更高优先级的 pending
> 异常从 VECTPENDING 里盖掉**（常见的是紧随其后的第二个 SysTick）。此时
> `VECTPENDING == SVC` 不成立、`PENDSVSET` 在 M33/QEMU 上又不可靠，tick 仍然
> 切走任务，SVC 留在 pending；tail-chain 后在别的任务帧上执行，少掉一次
> syscall 结果。
>
> 修法：`arm_handle_tick` 在 `from_user` 之后，只要
> `ICSR.PENDSVSET` 或 `VECTPENDING` 的任意一位非零，就**不 reschedule**，
> 本 tick 直接返回。代价只是把抢占推迟到下一个 tick（通常下一拍就恢复）。
>
> 验证（同一镜像、真实板）：
>
> | 场景 | 结果 |
> |---|---|
> | `rp2350smp` + `run spin &` + `piperace 4 128`（计数探针） | 50/50 |
> | `rp2350smp` + `run spin &` + `piperace 4 128`（干净镜像） | 20/20 |
> | `rp2350smp` 无负载 `4 64` + `2 64` | 15/15 |
> | `rp2350` 单核 `4 64` | 5/5 |
> | QEMU mps2 单核 `4 64` | 5/5 |
>
> 修复前同一负载下窄判据版本在 1～10 轮内就会失败。探针补丁仍留档在
> `build/smp-probes.patch` / `build/smp-probes2.patch`。

`piperace 4 64` / `2 64` 偶发 FAIL，单 pair `1 64` 3 连过 → 并发相关。形态：

- 写端 mid-stream 返回 -1（failcode kind4, a=1；PIPE_EAGAIN=-1 与 EPIPE 经
  `pipe_deliver_locked` 的映射不可区分，但 `[E ep]` 持有者对账探针命中过
  `rhold 0`——reader 的 fd 确实没了 = reader 自己先退，writer 引用没丢
  （`[E wdrop]` 修正假阳性后零命中））。
- reader 提前 EOF（kind5：读到 26/35/41/49 KiB 就 0）。
- 流移位：off≈31488 处期望 `pat(off)=11` 得 107（坏字节，非错位 2048 周期）。
- p3 一次 off=0 双失败（`w=80001004`/`r=80000405`）：两个孩子开局即 EBADF/EOF
  形状，指向"child fd 全关"或"任务被重启"一类机制。
- `w r0=1 echo=00000000`：任务从入口帧直接恢复（`plat_frame_set_ret` 未应用）。
- 一次退出码 `0x80`：不属于 137/139/exit(a0) 任一已知来源。

已排除：writer/reader 引用计数丢失、fd→pipe 对象错配、argv 解析（0x7E 探针未
触发）、SIO 锁竞态本身（`[L race]`/`[A hit]` 归零）。

候选方向：`sched_switch` resume 路径的帧来源、`block_on_pipe_locked` 预置 -1
被错误唤醒消费、启动槽协议。撤探针前应先给预置返回值加标记位区分"预置未覆盖"
与"deliver 覆盖"。

#### 24.4.3 QEMU mps2 复现与排除清单收窄（2026-11-08 晚）

QEMU mps2（单核）上 `piperace 4 64` 稳定复现 0/4 → 加 marker 后 2/4，QEMU 也
丢行（推翻"QEMU 不丢行"）。本轮新证据与排除：

- **探针自污染定案**：arm_resume 尾部 C 探针的局部变量必然覆盖活帧低 32 B，
  幽灵帧证据全部作废；改纯 asm ring 捕获（label 7，64×16 字）。
- **窗口期彻底排除**：ring 检查 `*hw+0 == frame.r0` 且 `*hw+16 == frame.r12`
  （r12 槽盲区已补），全部自洽——cpsie i → bx lr 之间无人写坏帧。
- **-1 预置唤醒分类**（`w1=` 按 src 计数）：命中全部 src=4（合法 EPIPE 投递
  给 writer），src=2/3/5（丢失唤醒形状）= 0 —— 丢失唤醒假说被否。
- **`[B big]` 是误报**：er 环的巨大 r0（0x8c819405 等）= 任务的 exit code
  （failcode/offcode），set_ret 合法写入，echo 自洽。
- **`[N hw2]` 窗口观察者是误报**：任意嵌套 tick 读 PSP = 用户栈顶活动数据
  （r12=KEY^1 是 shell echo 变量残留），已撤。
- **`[P prev]` 0 命中**：sched_switch 抢占复制无 procs[0] 交叉写入。
- **argc/argv 损坏实锤（偶发）**：子进程报告 `0x7E000001`（argc<4 而
  argv[1] 完好）+ `w=00000001`（is_child 误判为 false → 走 parent 路径
  return bad=1）。piperace 加 "C" 标记参数 + argc/argv[1]/argv[2] 校验后
  通过率 0/4 → 2/4。**`[E argc]` 写后读回验证未命中** → 损坏发生在布局
  之后、crt0 之前（或 crt0 的 sp 错位）。
- **exit code 0 形状**：`w=00000000`/`r=00000000` 与"子进程走 parent 路径
  return bad=0"吻合；`w=8xx01004`（EPIPE@0-9 KB）与 reader 提前死级联。
- **proc_retire 泄漏 fd 引用已修**（exec 晚期失败路径，永久候选）。
- **HardFault 转储**（fault 任务 r12=0xa5a5a5a5 = -1 预置 echo、r9=0x1999999a
  = printf ÷10 魔数、故障在 `strh [r0,#12]`）：echo 失配 printf 路径崩溃，
  fault 任务被 exit(139) 处理；转储已加 `[F pid=...]` 尾行（console 丢行
  只吃行首，关键信息放最后）。

**当前第一嫌疑**：exec 初始栈（argc/argv/strings，build_initial_stack →
plat_prepare_user_frame → arm_enter_user 启动链）在窗口复用/连续 exec 下的
偶发损坏或 sp 错位；其次是假 EPIPE（readers 计数错误清零，`[E ep]` 场景已
入 dbg 行 `ep:` 字段，待命中）。

#### 24.4.4 二分推进（2026-11-08 深夜）

- **假 EPIPE 被否**：`epd=` 场景（pid/gen/r/w/cnt/rh/rpid/rfd 并入 dbg 行）
  显示 readers=0 且持有者扫描 rh=0 —— **计数与持有者一致，reader 真的先退
  了**，writer 的 EPIPE 是对的。第一因回到"reader 为什么提前死"。
- **argc 槽损坏确认 + 部分二分**：piperace 子进程报 `0x7E0000A3`（新魔数，
  低 4 位 = argc=3；布局写的是 5）。**[E argc] 写后读回（prepare_user_frame
  之后）从未命中** → 损坏在布局之后；**start-svc 消费点读回探针**（asm，
  [hw+32]）曾见 0 —— 但 `sac=0/bad=1` 恒定来自 **shell 的启动**
  （shell 以 argc=0 布局属正常，探针假设 5 系误报源，已修为只记 !=5 并存
  hw）。piperace 子的"消费点 argc 值"被 shell 的记录覆盖，**需要环形记录**
  才能对上"哪次 start 读到几"。
- **wait 卡死型**：一轮出现每轮 hang——writer（pid 3）已退出（fd 表无它）
  而父进程 fd4 未关（close(fds[1]) 未执行到），reader 停在空管道；父进程
  疑卡在 wait(wpid[0]) —— **writer 的 exit code 未送达（lag 路径待查）**。
- **hw/PSP 一致性检查**（ring 新增条件 psp!=hw）零命中 —— 写回目标无误。
- **探针污染教训再+1**：sac 探针假设 argc=5 把 shell 的正常启动记成坏。
- **临时工具**：scripts/tmp-arm.py 每轮后发 `ps` 抓 dbg:/er: 行；dbg 行含
  pair/race/ufb/wdrop/eof/ep/br/fr/exe/wake/big/w1/epd/sac/tak。

**下一步**：① start-svc 消费点改环形记录（值+hw+pc，8 项）以对上"哪次
start 读到几"；② lag_push/lag_take 的 exit-code 送达路径加对账；③ 查
`p->parent` 在 writer exit 时的正确性。

#### 24.4.5 决定性 A/B：触发条件是 tick 抢占，不是管道（2026-11-08 更晚）

**A/B 结果**：`QUANTUM` 从 1 改成 1000000（tick 不再主动抢占，只保留阻塞时的
自愿切换）后，`piperace 4 64` **2/2 全 ok，echo mismatch 归零**；改回 1 立刻
0/2~0/4。第一因锁定在**运行中的任务被 tick 抢占、之后再恢复**这条路径，与管道
环形缓冲、引用计数、阻塞唤醒、lag 送达都无关。

新增的 per-task 探针（都在 `proc_t` 里，随 `ps` 的 dbg 行输出）：

- `dbg_l*`：本任务最后一次 **syscall 向量（vec=11）** 的恢复帧；
- `dbg_a*`：本任务最后一次**任意**恢复帧（含 tick，vec=15）；
- `dbg_nr_disp/res`、`dbg_rd_disp`：dispatch / syscall 恢复 / read dispatch 计数；
- `svc in/disp/start`：`arm_svc` 进入、进入 dispatch、被 pending-start 吃掉的次数；
- tick-save 捕获：tick 抢占保存的帧若 r0 仍是 syscall 号而本任务上次 syscall 结果是
  另一个值，记下两边（`ts:` 行）。

**现场（每次失败形状一致）**：

```
ts: pid=8 tick pc=20100864 r0=00000002 r12=0000007f
    last r0=00000080 r12=5a5a5ada pc=20100864 v11
```

- 本任务最后一次 syscall 恢复：`pc=win+0x864`（`read_echo` 里 `svc` 之后的第一条
  指令），`r0=0x80`、`r12=0x80^KEY` —— 内核认为结果已经交付。
- 紧接着 tick 抢占保存的帧：**pc 相同**，但 `r0=2`（`SYS_READ`）、`r12=0x7f`
  —— 用户寄存器还是 **svc 之前**的值。即 eret 装上了 pc，却没装上 r0/r12。
- `arm_resume` 尾部新加的持久检查（frame 的 r0/r12、`*hw`、`*hw16`、`PSP` 四者
  全等）**0 命中**：eret 前一刻的写回目标、硬件帧内容和 PSP 都自洽。
- `arm_svc` 计数 `in = disp + start`，所有 svc 都进了 dispatch；但本任务的 read
  dispatch 计数**恒比用户 read 调用数少 1**，与"pc 已过 svc、r0 还是 syscall 号"
  完全一致：有一次 read 的结果从未被用户看到。

**已排除**（本轮）：窗口复用（win_alloc 与 hang dump 自洽）、跨窗口栈
（`fr=0/ufb=0`）、引用计数/假 EPIPE/提前 EOF（无 tick 抢占时全通过）、
`-1` 预置唤醒（`w1` 全 src=4）、写回丢失（上面的四者全等检查 0 命中）。
另外把 echo 指针从 `lr` 换到 `r4`（`lr` 是内核唯一需要从栈帧恢复的用户寄存器），
并在 asm 内直接存 raw r0/r12，排除了"测量被 epilogue 影响"这一层。

**当前唯一嫌疑**：tick 抢占的保存/恢复与 SVC 返回之间的交接。已在 `arm_resume`
尾部把实际写入的 `(pc,r0,r12,psp,hw,*hw,*hw16,exc)` 存成 `dbg_wr_f`，与下一次
tick save 对账：

```
ts: tick pc=200f0888 r0=00000001 r12=00000025
    wr   r0=00000080 r12=5a5a5ada pc=200f0888 psp=hw=200ffd68 h0=80 h12=...
    dwr=1  thw=200ffd68
```

- `dwr=1`：tick 是这次 syscall `arm_resume` 之后**第一个**异常；
- `thw == wr hw`：tick 的 PSP 就是刚写回的帧地址，没有 PSP 漂移；
- 但 tick 保存下来的 `r0/r12` 是 **svc 之前的 1/0x25**，而 `[hw]` 在 eret 前
  一刻确实是 `0x80/0x80^KEY`。

即：**写回目标、PSP、硬件帧内容三者都对，eret 却像只装了 pc/sp、没装 r0/r12**。
这与“tick 落在 `arm_resume` 内部”的形状一致。已试过在 `arm_resume` 入口
`cpsid i`、只在 `bx lr` 前按 exc bit2 重新 `cpsie i`：**启动即 HardFault
(exc=0xfffffff9, pc=0xee38)**，说明不能简单地对所有返回路径无条件改 PRIMASK，
该实验已回退。

**更晚的两组实验（2026-11-08 末）**：

- **marker 实验**：在 `arm_resume` 最后把 `0xDEADBEEF` 写进 user 帧的 r1 槽，
  下一次 tick 的 raw 压栈帧里看得到就说明 eret 真的 unstack 了。结果：
  - 正常恢复：`f1=0xDEADBEEF`（unstack 正常）；
  - 失败的那次：`f1=00000003`（**svc 前的 fd 参数**），marker 不在——
    **eret 没有 unstack 这个写好的帧**。
- **raw SysTick 入口**（在 `arm_trap_enter` 之前记录）：失败 tick 的
  `lr=0xFFFFFFFD, msp=0x20076c10, psp=hw, primask=0`，并且 `psp[0]=2`、
  `psp[4]=3`、`psp[24]=post-svc pc`。即它确实按 Thread+PSP 压栈，且压栈内容就是
  svc 前的寄存器；不是“压栈在 MSP、只是 LR 看起来像 FD”的普通 tail-chain。
- **原子化 A/B**：入口 `mrs primask` 保存、`cpsid i` 包住写回、末尾对 kernel 帧
  `msr primask` 恢复、user 帧 `cpsie i`——启动不再 HardFault，但**仍然 0/3**。
- **PENDSTSET 清除 A/B**：在 user 返回前若 ICSR.PENDSTSET 置位就 PENDSTCLR，
  **仍然 0/3**。所以不是“eret 处正好有一个 pending SysTick”。

**根因（QEMU `-d int` trace 确认，2026-11-08）**：

```
Taking exception 2 [SVC] on CPU 0
...taking pending nonsecure exception 15      <- SysTick 先被取走
...loaded new PC 0xefc1
Exception return: magic PC fffffffd previous exception 15
...tailchaining to pending exception 11        <- 被 pended 的 SVC 之后才执行
```

SysTick 优先级 0x00 高于 SVCall 0x40，所以 `svc` 执行的同一个指令边界上如果有
pending tick，**tick 先进入，SVC 被 pended**（ICSR 现场：`0x0000B80F`
= VECTACTIVE 15 + VECTPENDING 11；注意 QEMU/mps2 **不置 PENDSVSET**）。
这个 tick 的 EXC_RETURN 是 0xFFFFFFFD（Thread+PSP），内核按普通用户 tick 处理，
`process_resched()` 切走任务，并把 **svc 之前**的用户寄存器存进 `saved`
（r0 = syscall 号）。随后被 pended 的 SVC 才 tail-chain 执行，等原任务以后从
这份 saved 恢复时，pc 已经在 svc 之后、r0 仍是 syscall 号——一次 syscall 的结果
就这样丢了。短写/重复块/移位流/EPIPE/argc 与 fd 级联全部由此而来。

**修复**（`arch/arm/platform.c: arm_handle_tick`）：tick 处理完以后，如果
`ICSR.PENDSVSET` 置位，或 `ICSR.VECTPENDING == ARM_VEC_SVCALL`，**不要
reschedule**，直接返回本 tick 的帧。tick 返回后 pended SVC 立即 tail-chain，
在原来的帧上正常 dispatch。判定两个位都查，是因为真机（M33）会置
PENDSVSET，而 QEMU/mps2 只体现在 VECTPENDING。

**验证（QEMU mps2 单核，探针全部撤除后的干净镜像，原 `user/piperace.c`）**：

| 命令 | 结果 |
|---|---|
| `piperace 4 64` | 10/10 + 10/10 + 3/3 |
| `piperace 3 64` | 5/5 + 6/6 |
| `piperace 2 64` | 6/6 + 6/6 |
| `piperace 1 64` | 5/5 |

全部 `piperace: ok`。之前带探针的版本还跑过 `4 32` 5/5。修复前同一镜像每轮都有
错位或 EPIPE。

同时 `x86`、`rv32` 目标都恢复可编译（探针撤掉后 x86 内核重新回到 boot loader
的 92 160 字节限制以内）。`user/piperace.c` 保持原样——旧版用 `dup2` 的测试在
修复后的内核上同样通过（10/10、6/6、5/5）。

**真板 RP2350（ATK-DNRP2350AM，烧录修复后的镜像）**：

| 镜像 | 命令 | 结果 |
|---|---|---|
| `rp2350`（单核） | `piperace 4 64` | **10/10** |
| `rp2350smp`（双核） | `piperace 2 64` | 3/3 |
| `rp2350smp`（双核） | `piperace 4 64` | 19/22 |

单核 RP2350 全过；SMP 上修复前那种“每轮 EPIPE + r0=syscall 号”的风暴消失，
只剩 §24.4.2 记录过的偶发坏字节/短流（约 1/7 次 4×64，3×64 也会偶发），
属于另一条 SMP 残留，不在本次修复范围内。

探针已撤除，工作树已提交（`5de3b30`、`3a1be12`）。

### 24.5 块数吞吐指标在真板上不可用

本轮一度以为引入 5 倍退化（`smp -s 2 500` 从 6700 掉到 1000），复核后**不成立**：

| 镜像 | `smp -s 2 500` | `smp -w 0 500` | `smp -w 1 500` |
|---|---|---|---|
| HEAD | 6753 / 7121 / 6723 | 2953 | 9764 |
| HEAD 内核 + 只换新 `pipe.c` | 4891 / 5389 | — | — |
| 本树 | 926 ~ 1621（8 次） | 2529 | 591 |

HEAD 自己同一条命令的两个 worker 就差 3.3 倍（2953 vs 9764），说明这个数反映的是
**迁移/抢占次数**，不是每次迭代的成本。ramdisk 嵌在内核镜像里，改任何一个用户程序
都会移动 flash 布局，于是同一份内核源码换个用户程序就从 6900 变 5100。

所以：**不能拿它判回归，也不能拿它声称没有退化。** 要量真实吞吐得用 §20 那套
（`bench` + 固定的用户镜像），或者干脆数 tick 里的切换次数。要量**双核加速比**
用 §24.9 的 `smpbench`（固定工作量、测时间，不是块计数）。

### 24.6 资源悬崖：10 个任务时 exec 会失败

`piperace 4 32` = 8 个子进程 + 父 + shell = 10 个任务，偶尔 `exec` 失败（窗口分配
不到）。表现是 `w=0`（写端第一次写就 EPIPE）。子进程现在会在开工前 `close(3..11)`
把自己继承来的另一头关掉，所以伙伴没起来时这边得到 EPIPE 而不是永久挂住；父进程
也会打印 `p N: exec failed` 把资源和管道两种失败分开。

板子 384 KiB 任务区跑 10 个 64 KiB 窗口本就到边，这不是 bug，但测试要按 1~3 对跑。

### 24.7 复现工具

`user/piperace.c`：一对一个写端一个读端，各 128 字节一次，图案按位置生成，读者
逐字节校验。`piperace <pairs> <KiB>` 一行汇总。这是唯一能在真板上稳定复现管道
竞态的装置——`smp` 测的是调度器，`cat | wc` 只能在单核 QEMU 上验字节数精确。

`scripts/rp2350/smptest.py --func` 里保留 `cat readme.txt | wc`。

### 24.8 验收

- 真板 `rp2350smp`：历史结果 功能 7/7；`piperace 1 64` / `2 32` / `3 32` 全 ok。
  `2 64` 的根因已修（§24.4.5）。修复前固件上复现：`piperace 2 64` →
  `p0: w=95201004 r=00000020`、`[E ep: pid 74 gen 33 r=0 w=1 cnt=1920]`。
  烧修复镜像后：单核 `rp2350` `4 64` 10/10（宽判据前）+ 5/5（最终版）；
  `rp2350smp` `2 64` 3/3、`4 64` **15/15**；加 `run spin &` 负载的
  `4 128` **70/70**（含计数探针 50 轮、干净镜像 20 轮）。SMP 的 pended-SVC
  残留已按 §24.4.2 的宽判据修掉。
- QEMU：mps2 单核最终版 `4 64` 5/5；rv32smp（2 hart）`4 64` 10/10；
  x86/rv32/arm/rp2350/rp2350smp 均可构建。
- `rp2350smp` 最终镜像的**长浸泡**：`run spin &` + `piperace 4 128` 40 轮
  40/40；每 10 轮插 `cat demo.py | wc`，四次都是 **2788** 字节；浸泡后
  func 检查 7/7。
- **官方电池等价**（`scripts/rp2350/smptest.py` 的判据，本机无 pyserial，
  用同命令手工复刻）：5×`smp -s 4 500` + 3×`-s 2 500` + 2×`-s 1 500` +
  `smp` 拓扑，**0 失败**；`--func` 7 项（echo/ls/free/ps/cat|wc/py/sleep）
  7/7。
- C3 真机 `accept.py` **24/24**。
- QEMU：x86 全套冒烟 ok；rv32smp（`cpus=2`）`piperace 1 16` ok、`cat demo.py | wc`
  2788 精确。
- QEMU mps2 单核（探针撤除后的干净镜像）：`piperace 4 64` 23/23、
  `3 64` 11/11、`2 64` 12/12、`1 64` 5/5、`4 32` 5/5；`tostest smoke -target arm`
  （hello + `piperace 2 64`）OK。
- `tostest compat -targets x86,rv32` OK；x86 / rv32 / rp2350 / rp2350smp 均可构建。
- 镜像 `e90e21a5…`（与实测镜像 md5 相同）。

### 24.9 SMP 性能基准（smpbench）

`user/smpbench.c` 回答“第二个核到底带来多少”，替代 §24.5 那个不可靠的块计数：

```
smpbench [iters]     # 默认 5,000,000 次/worker，best of 2
```

- **固定工作量**：一个 worker 单独跑 N 次，得 T1；两个 worker 各跑 N 次并行，
  得 T2a/T2b。加速比 = `2*T1 / max(T2a,T2b)`。
- 每个 worker 用 `clock_ms()` 量自己的墙钟；热循环里没有 syscall、锁或输出。
- 启动用每个 worker 一根 pipe 同步：父进程在两个 exec 都返回后才发 go 字节。

2026-11-08 实测（ATK-DNRP2350AM，board 自己的 USB CDC console）：

| 镜像 | N | T1 | dual (T2a + T2b, wall) | speedup |
|---|---|---|---|---|
| `rp2350`（单核） | 5M | 139 ms | 277 + 276 (277) | **1.00x** |
| `rp2350smp` | 5M | 142 ms | 143 + 156 (156) | **1.82x** |
| `rp2350smp` | 10M | 282–284 ms | 282 + 309 (309) | 1.83x |
| `rp2350smp` | 20M | 564 ms | 619 + 559 (619) | 1.82x |
| QEMU mps2（单核） | 20M | 25 ms | 44 + 45 (45) | 1.1x |

大工作量下稳定在 **1.8x**，不是 2.0x：两个 M33 共享 XIP/总线，且其中一个 worker
与 console tick 共享 CPU0（它稳定慢 ~9%）。单核镜像 1.00x、QEMU 单核 ~1.0x，
说明工具没有把时间算成两倍。连续 3 次 5M 都是 1.82x，重复性够用。


## 25. RP2350 RISC-V (Hazard3) 移植

`-target rp2350rv` / `-target rp2350rvsmp` 在**同一块 ATK-DNRP2350AM** 上把
RP2350 切到它的 Hazard3 核：内核从 XIP flash（0x10000000）原地执行，
`.data/.bss` 在 0x20000000 的 SRAM，littlefs 仍在 flash 0x80000，用户程序在
0x20020000 起的 384 KiB 窗口里跑 U-mode。`rp2350rv` 单 hart；`rp2350rvsmp`
把第二个 Hazard3 也拉起来。

新增文件：`board/rp2350rv/{kernel.ld,image_def.S,platform.c,layout.c,
board_devs.c,board_internal.h,rp2350rv_memmap.h}`；驱动位于
`drivers/gpio/rp2350rv/`、`drivers/spi/rp2350rv/`、
`drivers/display/st7789/rp2350rv/`、`drivers/usb/rp2350rv/`（复用 ARM 侧
TinyUSB 栈：`usb_cdc.c/.h`、`tusb_shim.c`、`tusb_config.h`）；
`internal/build/build.go` 多两个 target，
`internal/build/uf2.go` 多一个 `emitRP2350RVUF2`（family **0xe48bff5a**，
IMAGE_TYPE **0x1101** = EXE|CPU_RISCV|CHIP_RP2350，带 ENTRY_POINT item）。
`arch/rv32/start.S` 增加可选的 `.data` 拷贝（`TOS_COPY_DATA`）；ROM 只跳到
入口点，不会搬段。

三个真机坑，都是烧进去才看见的：

1. **不要在未切走 clk_sys 的情况下复位 PLL_SYS。** RISC-V boot ROM 可能把
   clk_sys 留在 PLL_SYS 上；第一版照 ARM 端口的顺序直接 reset PLL，CPU 当场停，
   UART 一个字节都没有。正确顺序是 pico-sdk 的：先把 clk_sys/clk_ref 的 SRC
   清到 glitchless 源并等 SELECTED，再动 PLL。第一版镜像先用不碰 PLL 的方式
   上板（实测 clk_sys ≈ 11.94 MHz），确认入口/PMP/UART 都对之后，第二步补上
   这个顺序：`[A] pre-pll ok` 在 12 MHz 下发出并 flush，随后 PLL_SYS 150 MHz、
   `[B] clk=0x08f0d568`。UART 分频和 mtime 间隔始终来自 FC0 的测量值。
2. **RP2350 的 Hazard3 PMP 不支持 TOR**（A=1 被 WARL 成 OFF）。通用 rv32 层用
   TOR 描述代码/数据区，于是用户程序在窗口基址 0x20020000 立刻 instruction
   access fault。现在每个任务窗口按 2 的幂取整、基址对齐到窗口大小
   （`TOS_PMP_POW2_WINDOWS`，只在 rp2350rv 定义），一个 NAPOT entry 精确覆盖
   该窗口；U-mode 只能碰自己的 code/data/heap/stack，内核、flash、MMIO 和别的
   任务都在外面。窗口内部的 code/data/guard 分界仍不细分（要再分得让镜像的
   `wx` 落在对齐边界上），RP2040 的 flat 模型也是这个粒度。真机上
   `prot stack` 会越界写进 shell 的窗口并被杀，证明逐任务边界生效。
3. **RISC-V 的 `sev` 是 Hazard3 的 `h3.unblock`，不是 fence。** core 1 在 boot
   ROM 里以 `msleep SLEEPONBLOCK|POWERDOWN` 的 `h3.block` 等待；FIFO push 后
   必须执行 `slt x0, x0, x1`（编码上的 unblock），否则握手超时、只有 1/2 CPU
   上线。握手序列是 pico-sdk 的 `{0,0,1,mtvec,sp,_start}`；core 1 从 `_start`
   走 `.Lsecondary`，等 `cpu_release` 后用自己的栈和 `trap_vectors_h1` 进入
   `cpu_secondary_main`。mtime 是两核共享的，但 **mtimecmp 是 core-local**
   （pico-sdk riscv_platform_timer.h），所以每 hart 都能有自己的 1 kHz tick。

USB CDC 使用 ARM 侧同一套 TinyUSB 设备栈，只是把 IRQ 14 改成轮询（Hazard3
外部中断要走自己的 CSR 窗口）：枚举期间 `usb_cdc_console_init()` 的紧循环负责
控制传输，之后 CPU 0 在 console idle/tick 里 `usb_cdc_poll()`。因为 shell 可能
被调度到 CPU 1，输出不能只由 CPU 0 写 FIFO：新增 1 KiB 跨核 TX ring，
`usb_cdc_putc()` 在任意核入队（短 spinlock + 本核关中断），CPU 0 在 poll 里
排空。COM7 上 `help`（约 3 KB）和 `cat demo.py | wc` 在双 spin 负载下都完整。

真机验收（COM6 = UART0，COM7 = USB CDC，115200；clk_sys = 150 MHz；
板子当前烧的是 `rp2350rvsmp`）：

| 项目 | 结果 |
|---|---|
| 启动 | `[A] pre-pll ok` → `[B] clk=0x08f0d568` → `[U] usb hw=1 cfg=1` → `[smp] 2 of 2 CPU(s) online` |
| `free` | SRAM 512 KiB，kernel 108 KiB，tasks 384 KiB，heap 32 KiB |
| `ls` / `df` | 300 KiB littlefs（75 blocks），46 个文件 |
| `hello` | `hello from ring 3!` |
| `cat demo.py \| wc` | 116 / 343 / **2788**（UART 与 USB 都一致） |
| `py pytest.py` | **54 checks, 0 failed** |
| `piperace 4 64` / `4 128` | 4 对全部校验通过；双 spin 负载下 `4 128` 10/10 |
| `dd of=... / dd if=...` | 4 KiB 写入、读回、pattern verified、`rm` 后 df 复原 |
| `reboot` | ROM 正常重启，SMP 重新上线 |
| `smpbench 5000000` | 单 hart 1.00x；双 hart **1.89–2.01x**（single 209–227 ms） |
| `sleep 2000` | 主机计时 2.07 s |
| `tostest compat -targets x86,rv32` | OK |

`plat_now_ns()` 一开始把 mtime 当 150 MHz 算（12 MHz 下 `clock_ms` 快 12.5 倍，
基准看起来像卡死）；改成用实测 `g_clk_hz` 后计时正常。150 MHz 下 `smpbench`
每 5M 次 ~210 ms，与 12 MHz 时的 ~2.5 s 正好差 12.5 倍，说明时钟链和计时都是
一致的。

尚未做：窗口内部 code/data/guard 的细分（需要用户镜像的 writable 起点对齐）。
RP2040 目标当前因 `user/smp.c` 的 Thumb-2 内联汇编无法在 M0+ 编译而构建失败，
与本次移植无关。


## 26. CoreMark 1.0

`user/coremark/` 是 EEMBC CoreMark 1.0（Apache-2.0，`LICENSE.md`）的 TinyOS
port。上游的 5 个 core 文件算法未改，只加了：

- `core_portme.[ch]`：2K performance run（`MEM_STATIC`、`SEED_VOLATILE`）、
  用 `clock_ms()` 计时，`CORE_TICKS` 是毫秒；`HAS_FLOAT 0`，因为 RV32 用户
  程序不链 soft-float。
- `ee_printf.c`：只改 `uart_send_char()` 为 `putchar()`，并把 `coremark.h`
  改成相对 include。
- `core_main.c`：只加一行 `[tos] CoreMark 1.0`，用毫秒 ticks 算分；官方的
  整数秒路径在 10–20 s 的跑分里只有 1 s 分辨率。算法、CRC 和验证逻辑未动。

运行：

```
coremark              # 自动校准到 ~10 s
coremark 6000         # 固定 6000 次，便于比较
```

QEMU rv32 用 `coremark 100` 验证过 CRC（seedcrc 0xe9f5、crclist 0xe714、
crcmatrix 0x1fd7、crcstate 0x8e3a）；`crcfinal` 随迭代数变化，不是固定值。

真板、150 MHz、默认 `-O2`/PIE、TinyOS 抢占 tick 下：

| 镜像 | iterations | ticks (ms) | iter/s | CoreMark/MHz |
|---|---|---|---|---|
| `rp2350`（M33，150 MHz，单 hart） | 11000 | 20875 | **526.9** | **3.51** |
| `rp2350rv`（Hazard3，150 MHz，单 hart） | 6000 | 14628 | **410.2** | **2.73** |
| `esp32c3`（RV32IMC，160 MHz，单 hart） | 2000 | 11749 | **170.2** | **1.06** |
| `rp2350smp`（M33，1 worker） | 6000 | 11825 | 507.4 | 3.38 |
| `rp2350rvsmp`（Hazard3，1 worker） | 6000 | 13604 | 441.1 | 2.94 |

单 hart 绝对吞吐：M33 领先 Hazard3 **1.28×**、领先 C3 **3.10×**；Hazard3 领先
C3 **2.41×**。按每 MHz：3.51 / 2.73 / 1.06，M33 对 C3 是 3.31×。

C3 是 160 MHz 的 RV32IMC 小核（无 A 扩展、无分支预测），绝对分和每 MHz 分都
明显低于 Hazard3；这是核本身的定位差异，不是 TinyOS 开销。

绝对值低于公开的 4.09 / 3.81–4.15 CoreMark/MHz：公开数通常是 `-O3` + 裸机，
而这里是 `-O2` + PIE + 1000 Hz 抢占 + USB 轮询的 TinyOS 用户程序。两边用
**同一套 flags**，所以 1.28× 是同口径结果；和上一节 smpbench 的 1.5× 相比，
CoreMark 的差距更小，符合它比 LCG 循环有更多指令级并行的预期。

试过 `TOS_OPT=-O3`，但整个镜像反而慢约 1.7×（`smpbench` 139→237 ms，
`coremark 6000` 18.7 s），疑似 I-cache/代码布局效应，因此正式数据用 `-O2`。

### 26.1 设备端口

`board/rp2350rv/` 现在与 ARM 端口设备同源（驱动位于 `drivers/.../rp2350rv/`）：

- `drivers/gpio/rp2350rv/gpio.c`：GPIO（30 pin）+ ADC0..3 + 片上温度通道（PLL_SYS/4 = 37.5 MHz）。
- `drivers/spi/rp2350rv/spi.c`/`spi.h`：PL022 轮询 SPI。
- `drivers/display/st7789/rp2350rv/lcd_st7789.c`/`font5x7.h`：ST7789V2 135x240（SPI1 + DMA 通道 10）。
- `board_devs.c`：ATK-DNRP2350AM 的 11 行设备表（led0/key0/lcd0/tf0/uart0/
  usb0/adc0..3/flash0）；TF 卡和 ARM 端口一样只描述、不驱动。
- `board_internal.h`：`plat_led_owned()`，心跳让位给用户。
- `rp2350rv_memmap.h`：补齐 ADC/SPI/DMA/TIMER 的寄存器定义。

`lcd_delay_ms()` 不再读 SysTick（RV32 没有），改为 RP2350 TIMER0 的
1 MHz 自由计数器（`0x400b0028`）。原因和 ARM 端口读 SysTick 下计数器一样：
面板初始化发生在 `plat_irq_enable()` 之前，`g_ticks` 还没开始走。

真机验证（`rp2350rvsmp`）：

| 项目 | 结果 |
|---|---|
| `/proc/dev` | 完整 11 行，`board: ATK-DNRP2350AM (RV32)` |
| `/dev` | `led0 key0 lcd0 screen fb0 gpio adc` |
| `gpio 3 0/1` | 写读一致（蓝色 LED） |
| `echo 0/1 > /dev/led0` | 取得所有权后心跳停止，引脚保持用户值 |
| `cat /dev/key0` | `0`（释放） |
| `adc 0` / `adc 4` | 0 mV / 866 counts ≈ 697 mV（温度） |
| `screen` / `screen text` / `screen dev` | 返回并绘制 |
| `fb info` / `fb demo` | 240x135 RGB565；画完 240x135 位图 |
| `lcdconsole on` | 控制台镜像到面板 |
| 设备加入后 | `smpbench 5M` 1.88×、`piperace 2 64` 通过、`reboot` 正常 |

尚未做：窗口内部 code/data/guard 的细分（需要用户镜像的 writable 起点对齐）；
TF 卡只有设备表描述，没有 SD 驱动（与 ARM 端口一致）。


## 27. /proc/cpuinfo

Linux 风格的 `/proc/cpuinfo`，和其他 proc 文件一样在 `open()` 时生成快照。
每个在线 CPU 一段：

```
processor       : 0
model name      : Hazard3 (RP2350)
isa             : rv32imac
cpu MHz         : 150.000

processor       : 1
...

board           : ATK-DNRP2350AM (RV32)
cpus            : 2
tick Hz         : 1000
```

三个平台钩子（`kernel/platform.h`，`kernel/cpu.c` 给弱默认）：

- `plat_cpu_model()`：板级填“核 + 芯片”，如 `Hazard3 (RP2350)`、
  `Cortex-M33 (RP2350)`、`ESP32-C3`；未知返回 `"unknown"`。
- `plat_cpu_hz()`：板级填实际核心频率（RP2350 用测量后的 `g_clk_hz`，
  C3 用 `plat_apb_hz() * 2`），不知道返回 0，文件里显示 `unknown`。
- `plat_cpu_isa()`：架构层按编译宏填，RV32 用
  `__riscv_atomic`/`__riscv_compressed` 区分 `rv32imac`/`rv32imc`/`rv32im`，
  ARM 用 `__ARM_ARCH_8M_MAIN__`/`7M`/`6M` 区分 `thumbv8m.main`/`thumbv7m`/
  `thumbv6m`，x86 返回 `i686`。
- 每段的数量来自运行时的 `cpu_count`，所以 `rp2350rvsmp` 自动两段。

真机/模拟器实测：

| 目标 | model | isa | cpu MHz | board |
|---|---|---|---|---|
| `rp2350rvsmp` | Hazard3 (RP2350) | rv32imac | 150.000 | ATK-DNRP2350AM (RV32) |
| `rp2350` | Cortex-M33 (RP2350) | thumbv8m.main | 150.000 | ATK-DNRP2350AM |
| `esp32c3` | ESP32-C3 | rv32imc | 160.000 | ESP32-C3 core (CH340K) |
| `rv32` (QEMU) | QEMU virt RISC-V | rv32imc | unknown | QEMU virt (RV32) |
| `arm` (QEMU) | Cortex-M3 (QEMU mps2) | thumbv7m | 25.000 | QEMU mps2-an385 |
| `x86` (QEMU) | i686 (PC) | i686 | unknown | PC (i686) |


## 28. RV32 双核 SMP：四个真 bug 与一套开关式诊断（2026-11-14，已真机验收）

起点是 `rp2350rvsmp`（Hazard3 ×2，150 MHz）跑 `dd` 写 flash 间歇报
`dd: write error at block 0 (-1)`，偶尔连 shell 都起两份。四个独立的 bug，
每一个单独存在时都能装成"偶发"：

1. **RV32 缺 `plat_spin_try_acquire()`**（`arch/rv32/platform.c`）。只有 ARM 实现了
   它，`kernel/cpu.c` 的弱默认是"单核，锁不会争用，直接返回 1"，于是
   `spin_trylock()` 在 RV32 SMP 上恒成功、`proc_lock` 形同虚设。指纹很清楚：
   shell 横幅打两次、`PANIC no runnable process` 前 `[sched] cpu 0 idle:
   c0=1/1 c1=1/1`、`smpbench` 1.00x、`smp` 的 worker 全报 cpu 0。实现用
   `amoswap.w.aq`：它无条件写入 1，失败时锁原样不动，只有返回值说明归属。
2. **park 握手只发布一次 ack**（rp2350 / rp2040 / rp2350rv 三端口同一个错）。
   驻留核在 `rp_flash_park_loop()` 里写 `g_flash_parked = 1` 然后等 flag 落下；
   写者清掉它再等下一次 ack。littlefs 背靠背两次块操作时，驻留核还在循环里、
   不会重新进入，第二个请求等不到 ack，20M 圈后返回 -1 → `dd` 报错。
   改成**代际计数**：`myreq = ++g_park_req`，判据 `g_park_ack == myreq`，
   驻留循环每轮都重新发布 ack（flag 只在 XIP 恢复后才清，所以语义安全）。
3. **`console_write()` 抢不到锁就整体丢弃**（`kernel/console.c`）。
   双核上通常是对面核在 1 ms tick 里排空回显，此时整块写被丢掉：命令行 ≥16 字节
   就没输出、连提示符一起消失（16 字节的回显刚好在程序启动前排完，17 字节排不完）。
   改成记录持锁 CPU：**别的核持锁 → 等，自己持锁（中断重入）→ 丢**。
   `kprintf()` 保留 trylock，诊断行宁可丢也不能把卡死的板子卡得更死。
4. **双调度窗口**（`kernel/process.c`）。`block_locked()` 清 `cpu` 与
   `sched_switch()` 之间，唤醒落在窗口内会把任务重新置 READY 且 `cpu < 0`，
   两个核可能同时选中它 —— 同一个 shell 跑在两套内核栈上，输的那份拿走了
   控制台。`sched_switch()` 现在用 `requeued` 标记识别这种情况，就地恢复自身
   并返回被唤醒者补好的帧，不再走 `sched_pick()`。

顺带修掉的两个"看起来像原因"的问题：

- **SIO 门锁的判定**（`arch/arm/platform.c`）：RP2350 对 `SIO_SPINLOCK0 + 4n` 的
  读返回 one-hot（lock 31 给 `0x80000000`，lock 30 给 `0x40000000`），
  `>> 31` 只在 lock 31 上成立。判"非零"两个芯片都对。
- **写 flash 期间不能关看门狗**。旧代码在 ROM 调用前 `wdt_disable()`，
  一次 wedge 就从"可恢复的错误"变成"永远静止的板子"。现在全程武装只喂不关
  （2 s 重装，一次擦写 ~50 ms），并给 `rom_enter_bootsel()` 加了
  `rom_stop_other_core()`：ROM 引导器只跑 core 0 且事后不复位芯片，
  另一核必须停死，否则新镜像和旧内核共享一套 `.bss`。

### 诊断开关 `TOS_DIAG`

这轮排查靠的是"板子自己留证据"，不是探针。`[features] diag = true`
（`configs/README.md` 有说明，默认关、关掉零成本）打开后：

- 每核 tick 心跳 + 三个"现在在不在里面"的标志（屏蔽区 / 自旋 / park），
  健康核能判断对面是**卡在屏蔽段里**还是**还在周期性地进临界区**；
- 屏蔽点记 site id + 调用者 LR（`TOS_MASKSITE_*`），
  `addr2line -e build/kernel-<target>.elf <lr>` 直接落到源码行；
- 全部放 `.noinit`（链接脚本在 `.bss` 之后），看门狗复位不清 SRAM，
  下次启动第一行打 `[PREV] ...`；RP2350 另有 `WATCHDOG_SCRATCH0..7`
  记 flash 序列走到了哪一步（只有上电才清）。

两条方法学上的教训，写在这里免得下次再踩：**抓冷启动必须先挂好读线程再按
RESET**（CH343 不随 MCU 复位掉线，第一个字节抓得到）；**压力测试走 CDC 不走
CH343**（约 18 轮 dd 之后 UART 的 host→MCU 方向会单向死掉，探针显示
`cr`/`pad`/`funcsel` 全正常而 RX FIFO 恒空）。另外 `-DTOS_DIAG` 本身会改变
时序，A/B 结论要在同一个固件里用运行期开关复核。

### 验收（`rp2350rvsmp` 真机，ATK-DNRP2350AM）

| 项目 | 结果 |
|---|---|
| `dd of=/big.bin bs=4096 count=1` × 12 轮（写 + 读校验，CDC） | 0 失败 0 重启 |
| 单扇区写累计 200+60+30+40+20 轮（诊断版固件，同一天） | 0 失败 0 重启 |
| `smpbench`（关闭诊断的提交版） | **1.97x**：single 206 ms，dual 205 + 209 ms |
| `smp -s 2 300` | worker 0 → cpu 0，worker 1 → cpu 1，各 5197 / 5243 blocks |
| 16 字符命令行 ×18 次 | 0 丢（修前 10 次丢 9 次） |
| 11 个目标构建 | 全 OK；`diag = true` 的 rp2350 / rp2350smp / rp2350rvsmp 也能编译 |

未验证：`rp2040smp` 只过构建（本机没有 rp2040 板），它的 park 握手是同一份修复。
`threadbench` 的 ratio 与 SMP 性能数字在 QEMU 里没有意义，别用它们下结论。


## 建议的讨论顺序

1. ~~单文件多入口~~（§6 结论已进 §7.1，等拍板要不要实现）。
2. ~~段头表裁剪~~（2026-11-06 已做，§16；+12 KiB littlefs 可用空间）。
3. **控制台输出锁**（§16 上半）：需要布局稳定的实现，别直接改 `console.c` /
   `process.c` 就发版，先解决 `priotest` 的相位敏感性。注意 §16 的归因修正：
   地址搬动本身不必然翻相位，改完仍要做真机 A/B。
4. ~~`script` 先合、`sched-prio` 后 rebase~~（2026-11-02 已按此顺序完成）。
5. ~~B 路线第二步：输入侧分块 + 输出直写窗口~~（2026-11-06 深夜已做，§18；
   C3 堆 56 → 16 KiB，堆峰值 28 424 → 768 B）。
6. ~~RP2040 的 RAM 布局~~（§19，2026-11-14 完成：任务区 216 KiB / 54 个窗口，见
   19.x。原描述：）内核窗口写着 128 KiB、实际只用 77.6 KiB，
   50 KiB 白白占着；把 `PLAT_KERNEL_MAX` 下移 + 缩堆/任务表/内核栈，能把用户区
   从 136 KiB 抬到 190 KiB 以上。同一套动作已在 C3 上完整验证（§20：
   内核 79 088 → 49 760 B、任务区 15 → 19 窗口、24/24 验收通过），
   所以 RP2040 上要验的只剩 ARM 侧的 8 KiB 内核栈。仍要先攒一台可烧的 Pico。
7. **XIP** 只在「真要跑 64 KiB 以上的程序」时回到桌上，先做 `irom.S` 探针。
8. **最小 shell 进不进 init 位**（§21）：`bin/msh` 已实测一个 16 KiB 窗口够用
   （rv32 5 792 B 镜像、余 2 400），但谁叫 `bin/sh` 会牵动脚本、文档和验收，先拍板。

## 29. 待真机验收：SMP 的删除/回收路径与 RV 的 USB 中断（2026-11-14）

两条都只能在有 RP2350 的机器上做，代码已在 `main`（原 `threads-preemptive`，2026-11-15
并入后该分支退休）。

### 29.1 `rp2350smp` / `rp2350rvsmp`：`dd` + `rm` 回收 200 轮

§28 的 200 轮都是**覆盖写同一个文件**：第一轮之后基本复用同一批块，erase 和
littlefs 元数据更新的流量远小于"删掉再重新分配"。而停核握手的代际计数正是在
**背靠背块操作**上暴露的（`dd: write error at block 0 (-1)`），所以回收路径要
单独压一遍。

```sh
# 主机侧循环 200 轮，每轮写完就删，逼下一轮重新分配
for i in $(seq 200); do
    dd of=/x bs=4096 count=8
    rm /x
done
df
```

判据：

- 200 轮内没有 `dd: write error at block N (-1)`；
- 没有 `[flash] park timeout`（park 握手超时的日志）；
- 结束后 `df` 的 used 回到循环前的值（块没有泄漏）；
- 两个镜像都要过：`rp2350smp` 和 `rp2350rvsmp`。

失败时怎么读：`park timeout` → 代际计数没生效；`write error` → 另一核在 XIP
被拿走的瞬间还在取指；`df` 涨上去不回落 → littlefs 回收没跑完。

### 29.2 `rp2350rv`：USB 走中断

RV 端口的 USB 一直是轮询（`usb_cdc_poll()` 在调度器空闲时跑 `tud_task()`），
因为 Hazard3 没有 NVIC。现在有一条与 ARM 对等的中断路径，而且**已经是默认**
（`drivers/usb/rp2350rv/usb_cdc.c` 里 `TOS_RV_USB_IRQ` = 1）：

- 外部中断统一是 `mcause = 11`（machine external），**不是** mcause 里的线号；
- 每根线的使能/挂起在 Hazard3 的 XH3IRQ 数组 CSR 里：`meiea` / `meipa`
  （0xbe0 / 0xbe1，元素 0 覆盖 0..31 号线），USBCTRL 是 **14 号线**；
- `usb_cdc_irq_enable()` 置 `meiea` 的 14 位 + `mie.MEIE`；
- `plat_irq_foreign()` 收到 cause 11 读 `meipa`，命中 14 就调
  `usb_cdc_irq_task()`（`dcd_int_handler` + ISR 版 `tud_task`，`g_in_task` 防重入）；
- idle 轮询保留作兜底：中断没来就退回旧行为，不会变成死控制台。

验收：

| 项目 | 期望 |
|---|---|
| 启动日志 | `[u0]`~`[u4]` 全部出现，`[U] usb hw=1 cfg=1 stage=0` |
| 主机 | 能枚举出 CDC 口并交互 |
| `help`（3 KB） | 不丢字（丢字 = 中断在跑但 FIFO 排空不够，tick 里的 `tx_kick` 应兜住） |
| 跑 `bench` 时敲键 | 有回显（轮询版在 CPU 不空闲时会明显迟钝） |
| `dd of=/x bs=4096 count=8` 期间 | USB 不掉线，命令正常返回 |

失败时：UART 正常但 USB 完全没反应 → 大概率是 `meiea` 的编码或 14 号线号不对，
把 `plat_irq_foreign()` 里读到的 `meipa` 打到 UART 上，一行就能定位。要回退到
轮询，把 `usb_cdc.c` 里那个 `#define TOS_RV_USB_IRQ` 改回 0 即可，idle 轮询和
tick 排空都还在。

## 30. RP2040 与 C3 同构的窗口：软件栈守卫 + 4 KiB 步长（2026-11-14，待真机）

RP2040 是整个仓库里唯一**没有任何内存保护**的用户态（Cortex-M0+ 既无 MPU 也无
MMU，`prot` 在 `configs/rp2040.conf` 里被排除）。所以"窗口和 C3 一致"这件事在
它上面不是改一个常量，而是要先**用软件造出 C3 靠硬件得到的那次 fault**。

### 30.1 落地了什么

- **软件栈守卫**（`kernel/process.c`）：`exec()` 在护栏洞的顶部（`stack_low - 4`）
  写一个 `"STAK"` 哨兵字；每次进入内核（`syscall_dispatch()`）检查它。被踩坏就
  当作栈溢出：先尝试一步增长，失败则打印
  `stack overflow: guard word at 0x... destroyed` 并杀掉任务（退出码 139）。
  用弱符号 `plat_user_stack_guard()` 开门，只有 RP2040 返回 1，其它端口零成本。
- **一步增长**：`plat_window_grow_reserve()` 在 RP2040 上返回 `PLAT_STACK_BYTES`
  （4 KiB），于是没有声明栈的程序拿到一步 4 KiB 余量，和 C3 完全同构。
- **窗口**：`PLAT_APP_GRAIN` 16 KiB → **4 KiB**，`PLAT_STACK_BYTES` 8 KiB →
  **4 KiB**；`plat_window_needs_stack_alignment()` 返回 0（这里没有需要编码的
  region，与 C3 的 TOR 同理）。

### 30.2 这个守卫能做什么、不能做什么

- **能**：越界的第一笔写在护栏洞里（4 KiB 池子），下一次系统调用就发现并处理，
  不会一路写进镜像；报错明确，不再伪装成"野指针"；
- **不能**：紧递归且完全不调系统调用的程序，要到下一次进内核才被抓到，期间可能
  已经吃掉几 KB 堆；另外**堆写坏、跨窗口野指针、写内核内存仍然拦不住**，那需要
  MPU，RP2040 没有。这条要写在这块板的 README 里，别让人以为它有了保护。

### 30.3 待真机验收（有 RP2040 的机器）

**2026-11-15：这一版（4 KiB 窗口 + 软件栈守卫）在真机上确认可以启动**，但 §30.3
的判据还没跑。口径要分清：**"能启动"只证明镜像/启动层和内核初始化是好的**；窗口
几何（`ps` 的 `wink`、并发窗口数）、`deep 3`/`deep 6` 的增长与拒绝、`dd`+`reboot`
的文件系统行为，仍然要靠下表逐条量。跑之前先看 `board/rp2040/README.md` 的"排障"
小节（UART0 而不是 USB；`PLAT_LFS_BLOCKS = 384` 会触发一次 `lfs_fs_grow()`）。

> 跟踪：[issue #1](https://github.com/yafengabc/TinyOS/issues/1)（和 §32 共用工单；
> 结论回写到本节，别在工单里维护第二份状态）。

```sh
go run ./cmd/tos build -config configs/rp2040.conf
python scripts/rp2040/autoflash.py --uf2 build/rp2040.uf2   # 按 BOOTSEL
```

| 项目 | 期望 |
|---|---|
| 启动 | 进 `tos>`，`/proc/dev`、`ls`、`dd` 正常 |
| `ps` 里 `msh` 的 wink | **16 KiB**（镜像 8K + 护栏 4K + 栈 4K） |
| `sleep` 之类的 wink | **16 KiB**（原来 24/32），并发窗口数明显变多 |
| `deep 3`（6 KiB 递归） | `stack grown to 8 KiB` + `journal intact` |
| `deep 6`（12 KiB） | 先长到 8K，再打 `stack overflow: guard word ...`，最后 `no room to grow it; killing` |
| `deep 6 0 8`（堆先占余量） | 同上，应在增长阶段就拒绝；`deep.c` 已改为 `sleep(0)` 也进入 syscall，软件守卫才能看到溢出（见 §43） |
| `dd of=/x bs=4096 count=8` × 若干轮 + `reboot` | 文件系统行为不变 |

失败签名：

- `deep 3` 直接被 `store access fault`（或 journal 损坏）→ 守卫没生效：
  检查 `plat_user_stack_guard()` 是否返回 1、`exec()` 是否真的写了哨兵字；
- `deep 6` 打出了 `guard word` 但没有增长也没有 `killing` → `process_stack_grow()`
  的参数不对（它用 `sp = low - 4` 表示"已经出界"）；
- 窗口还是 24/32 KiB → `layout.c` 的 grain/stack 或 `WindowGeometry()` 没对齐。

### 30.4 顺带一提

x86/PC 端口也是"无分页 + `plat_task_protect()` 空实现"，处境和 RP2040 一样。
守卫是同一个弱符号，打开只需让 `arch/x86/platform.c` 返回 1，而且 QEMU 里就能
验——如果 RP2040 这轮通过，可以顺手把 x86 也打开。

## 31. RP2350 RV 的 4 KiB 窗口（分块 NAPOT）与 x86 守卫（2026-11-14，真机已验）

C3 的 4 KiB 步子能成立，是因为它的 PMP 有 TOR（边界任意）。Hazard3 没有 TOR，
所以 `rp2350rv` 走的是"每段用若干 2 的幂块拼"的路子；x86 没有分页，补的是软件
守卫。两件事一起把"所有带保护的端口同一套窗口数字"推到最后一步。

### 31.0 真机结论（2026-11-14，COM14 / rp2350rvsmp，刷完 + ROM RESET + 硬件 RESET）

**`4ef146c` 的 W^X 三段布局在真机上是坏的**：`msh` 第一条指令就
`load access fault at 0x2001c000`，系统反复重启。QEMU rv32 / rv32smp 全绿，
所以这是纯硬件差异，符合用户对"这代码刚改过"的判断。

受控 A/B（同一镜像内运行期逐级放宽，日志 `build/sizeprobe/pmp_ladder*.log`）：

| 变量 | 结果 |
| --- | --- |
| 只改写序（addr-first ↔ cfg-first） | 无差别，`[pmpenc] wr=080071ff off=080071ff napot=080071fc` 证明低 2 位只是 G=2 的 WARL 裁位 |
| 读 `mseccfg`(0x747) 清 Smepmp MML | **该 CSR 不存在**，`illegal instruction mcause=2`，假设证伪 |
| 同样的三块 4 KiB NAPOT / 同样 guard hole，只把 RX/RW/RW → RWX/RWX/RWX | **启动成功**（刷完、ROM RESET、硬件 RESET 三次一致） |
| 只放宽 entry 0（RWX，data/栈仍 RW） | 仍 fault |
| entry 0 保持 RX，只给 data/栈页加 X | **启动成功** |

根因不是 PMP 编码也不是权限语义，而是**页粒度切分点**：实测
`wx=0x2001d420`、`brk=0x2001e000`，两者落在同一 4 KiB 页。把 `ro_end` 向下
取整到 `0x2001d000`，`[0x2001d000, 0x2001d420)` 这段**真实 .text** 被划进了
RW/no-X 区，取指即 fault（原注释说"代价是代码可写"，实际是"代码不可执行"）；
向上取整则把 .data/.bss 划进 RX/no-W 区。Hazard3 无 TOR，无法用重叠条目做
权限并集。

**已落地修复**（`board/rp2350rv/platform.c`、`arch/rv32/platform.c`）：

- `[win_base, wx & ~0xfff)` 保持 R+X；从含 `wx` 的那一页起到 `brk`、以及栈，
  全部 R+W+X；guard hole 仍不覆盖；entry 5 仍是 trap vector。
- `pmp_program()` / `pmp_open_trap_vector()` 统一为 addr-first（A=OFF 时写
  地址，再写 cfg）。A/B 已证明写序**不是**根因，统一顺序只是避免"旧地址 +
  已生效的 A 字段"这一中间态。
- 删掉所有一次性探针和重试阶梯，`PMP_ENTRIES` 从 16 收到 **8**（0..7 才是
  软件可写的；8..10 是 bootrom 硬连线 RWX，11..15 硬连线 OFF）。
- `rv32` / `rv32smp` / `rp2350rv` / `rp2350rvsmp` 四个目标构建通过；
  QEMU `tostest smoke -target rv32|rv32smp` 均 `SMOKE TEST OK`。

真机验收（COM14，最终镜像）：

| 项目 | 结果 |
| --- | --- |
| 启动（刷完 / ROM RESET / 硬件 RESET） | 三次均进 `tos>`，无 fault、无降级 |
| `ps` 里 msh 窗口 | **16 KiB** ✓ |
| `prot heap` | `store access fault` ✓ |
| `prot stack` | `store access fault` ✓ |
| `prot rodata` | **SURVIVE**（rodata 落在含 wx 的 RWX 页里） |
| `prot null` | **SURVIVE**（地址 0 落在 bootrom 硬连线 RWX 区，软件关不掉） |
| `deep 3` | 打 `4 KiB stack and no room to double it` 后 store fault，**没有长到 8 KiB** |
| `echo` / `df` / `dd` | 正常 |
| §29.1 `dd`+`rm` 200 轮 | **PASS**（errors=0，df 回收 YES，存活 OK） |
| §29.2 RV USB | 设备侧 `[u0]..[u4]` + `[U] usb hw=1` 全在；主机侧 COM17 被独占未响应 |
| §22 `getcpu` sanity | `smp -s 4 500` × 5 轮，**BAD=0**（历史 ~1-2/轮） |

日志：`build/sizeprobe/accept_s31.log`、`accept_s29.log`、
`accept_s29b_s22.log`、`final_boot.log`、`final_cmds.log`。

**剩下的开口**：

1. 窗口内 W^X 与 `prot rodata` 要同时成立，得改 `user/user.ld` 把 `.data`
   推到 4 KiB 页边界（现在是 `ALIGN(32)`），让 `wx` 与 `brk` 分属两页；
   代价是镜像普遍变大一页。改完需重跑本节 A/B。
2. `prot null` 要 fault，需要在 `plat_init()` 里把 bootrom 硬连线的 8..10
   条目覆盖/关掉——但它们是硬连线，先确认能不能写；不能写就只能在验收
   口径里把它列为"该硬件上不可保护"。
3. `deep 3` 没能长栈：`plat_window_grow_reserve()` 返回 4 KiB，但 16 KiB
   窗口已被 `span 0x1cc4 + 4K 栈 + 4K guard` 占满，`process_stack_grow()`
   又依赖 `mtval`，而 Hazard3 把 `mtval` 硬连线为 0。要修得改用用户 `sp`
   判定并给窗口留一步余量。
4. §31.1 那张"R+X / R+W"三段表描述的是 `4ef146c` 的旧布局，已不成立，
   以本节为准。

**2026-11-14 晚补记**：上面第 3 条（`deep 3` 不长栈）已修。
`arch/rv32/platform.c` 的 growth 调用改成 `fault_addr = f->mtval ? f->mtval : f->sp`
——Hazard3 的 `mtval` 恒为 0，所以之前每次都是 `addr = 0 < low`，直接走到"没地方"
分支。用 `sp` 当证人正是 `process_stack_grow()` 原本的设计前提（`sp` 出界才考虑）。
顺带把 fault 打印里 `(address 0x%08x)` 改成只在 `mtval` 非零时打印，免得每次都
报 `address 0x00000000`。

第 1 条（`prot rodata`）和第 2 条（`prot null`）需要新决策，不是笔误级别：

- **rodata**：Hazard3 的 PMP 是 4 KiB 粒度，**一个页里无法表达两种权限**，所以
  只要镜像的 `wx` 落在第 0 页，"整张镜像 RWX"就是唯一可编码的布局。真要做
  W^X，得让 `user.ld` 把 `.data` 推到 4 KiB 边界（现在 `ALIGN(32)`），代价是每个
  程序最多多 4 KiB 镜像、窗口也跟着涨——**C3 上会把 `msh` 的 `TOS_ONE_GRAIN`
  顶破**（16K → 20K）。所以这是"每任务 4 KiB 换 rodata 写保护"的全局取舍；
  而 `rp2350`（PMSAv8，32 字节粒度）可以按真实 `wx` 精确切分，**不需要这个代价**。
- **null**：读数 0 落在 bootrom 硬连线的 8..10 条目里。要确认的是**负面影响
  有多大**：如果那几条也是 RW，用户态还能直接写外设寄存器，那就不只是"能读 ROM"。
  测试办法是给 `prot` 加一个 `prot dev`（写一个 UART 寄存器）看是否 fault；结果
  决定这条是"记录为不可保护"还是"必须找 ROM/OTF 的办法"。

**决策（2026-11-14）：`prot rodata` 不再作为开口项**

不是"做不到"，而是它不属于这一层要守的边界：

- 页粒度硬件上，`.rodata` 只读**靠链接器把段摆到页边界**才成立。Windows 的 PE
  就是这样：`.rdata` 映射成 `PAGE_READONLY`，但前提是 `SectionAlignment = 4K`；
  没有这个前提，页粒度保护根本分不开 `.rdata` 和 `.data`。Hazard3 的 PMP 是
  4 KiB 粒度，而 `user.ld` 现在是 `ALIGN(32)`，所以"含 `wx` 的那一页整页 RWX"
  是唯一可编码的布局。为它改链接脚本，代价是每程序最多 4 KiB 镜像 + 窗口
  （C3 上 `msh` 的 `TOS_ONE_GRAIN` 会被顶破），换到的是"程序别写自己的常量"。
- 真正要守的三条边界是：**内核 / 另一个任务 / 外设与 MMIO**。前两者由窗口两端
  保证（`prot heap`、`prot stack` 在这个布局下都 fault）；第三条见 `prot null`。
- `rp2350`（PMSAv8，**32 字节**粒度）本来就能按真实 `wx` 精确切分，W^X 在那边是
  免费的；所以这一项的期望**按板子分**，验收时按表判而不是"四项都必须 fault"：

| 板子 | rodata | heap | stack | null |
| --- | --- | --- | --- | --- |
| `rp2350` (M33, PMSAv8) | fault | fault | fault | fault |
| `rp2350rv` (Hazard3) | **survive**（页粒度） | fault | fault | **survive**（bootrom 硬连线） |
| `esp32c3` (PMP TOR) | fault | fault | fault | fault |
| `rp2040` (无 MPU) | survive | survive | survive（软件守卫只管 sp，管不了野指针） | survive |
| `x86`（无分页） | survive | survive | survive | survive |

`prot` 自己的注释（`user/prot.c` 顶部）写的就是这个口径：没有保护单元的机器
"survives"是诚实答案。剩下唯一还要查的是 `prot null` 的**危害面**——如果 bootrom
硬连线的 8..10 条目也是 RW，用户态就能直接写外设寄存器，那要从"能读 ROM"升级为
隔离漏洞。查法：给 `prot` 加一个 `prot dev`（写一个 UART 寄存器）。

**已查（2026-11-14 晚，COM14）**：`prot dev 0x40070000` 在 `rp2350rvsmp` 和
`rp2350smp` 上都 FAULT，用户态写不了 UART0 数据寄存器。所以 `prot null` 的
SURVIVE 只是"能读 ROM"，不是隔离漏洞，按上面按板子分的表记成已知限制即可，
不必再找 ROM/OTF 的办法。过程见 §33.0。

### 31.1 `rp2350rv`：分块 NAPOT，4 KiB 步子

`board/rp2350rv/platform.c` 的 `plat_board_task_protect()` 不再要求窗口是 2 的
幂，而是把它拆成三段分别覆盖：

| 段 | 权限 | 覆盖方式 |
| --- | --- | --- |
| `[win_base, wx)` | R+X | 从底向上，每次取"能放下且 base 对齐"的最大 2 的幂块 |
| `[wx, brk)` | R+W | 同上 |
| 护栏 `[brk, stack_low)` | — | **不覆盖**，写进去即 fault |
| `[stack_low, stack_top)` | R+W | 同上 |

- entry 5 仍是 trap vector（`arch/rv32` 开机时设一次，这里每次切换重写同一个值），
  其余 15 条是预算；典型窗口 3~5 条；
- `kernel/process.c`：去掉 `win_pow2()`（窗口不再向上取整到 2 的幂），
  `win_alloc()` 的基址改成按**最大块**对齐（`largest pow2 <= bytes`），这样 20K
  窗口落在 16K 边界上，拆成 16K+4K 两块；
- `board/rp2350rv/layout.c`：grain 16K → **4K**，默认栈 8K → **4K**，
  `plat_window_grow_reserve()` 返回 4K，`plat_window_needs_stack_alignment()` 返回
  0（栈增长只是多覆盖一个 4K 块，不再要求栈顶按新大小对齐）。

预算耗尽（极端形状）时保留已覆盖的部分、打一行 `[pmp] window needs more NAPOT
blocks than the budget`，该任务访问未覆盖区域会 fault —— 响的失败，不是静默的。

待真机（`rp2350rv` / `rp2350rvsmp`）：

| 项目 | 期望 |
|---|---|
| 启动 | 进 `tos>`，`ls` / `dd` / `run prot *` 正常 |
| `ps` 里 `msh` | **16 KiB**（原来是 16 KiB，不变；但 44K 那类程序会小一档） |
| `deep 3` | `stack grown to 8 KiB`（4K 默认栈，一步） |
| `prot rodata/heap/stack/null` | 四条都按预期 fault（分块后护栏仍未被覆盖） |
| `dd` × 若干轮 + `rm` + `reboot` | 与 §29.1 相同的判据 |

失败签名：`prot stack` 不 fault → 护栏被某一块误覆盖了（看 `pmp_cover` 的边界）；
启动即 fault 在窗口内 → 某段的第一块 base 没对齐（看 `win_alloc` 的对齐）；
`[pmp] ... budget` 出现 → 窗口碎片太多，需要把该程序的栈/镜像取整。

### 31.2 x86 / PC：软件守卫打开

`arch/x86/platform.c` 的 `plat_user_stack_guard()` 返回 1（分页关着，没有 fault
可依赖，和 RP2040 同处境）。守卫本体在 `kernel/process.c`，检查两处证据：这次
系统调用带进来的用户 `sp`（`plat_frame_get_user_sp()`，新增的三个端口实现）和
护栏洞顶的 `"STAK"` 哨兵字。

已在 QEMU 验证：临时把 PC 的默认栈改成 4 KiB，`deep 3`（6 KiB 递归）打印

```
[pid 2] stack overflow (sp 0x0011e678, stack 0x0011f000..0x00120000)
[pid 2] stack grown to 8 KiB, heap ceiling 28 KiB
```

然后继续跑完；恢复 32 KiB 默认栈后无任何误报，`SMOKE TEST OK`。

### 31.3 还剩：`rp2350`（Cortex-M33 / PMSAv8）——比原计划小得多

**修正**：PMSAv8 的 region 是 `RBAR = base` / `RLAR = limit` 两个寄存器，32 字节
粒度，**没有 2 的幂要求**（分块/对齐那套麻烦只存在于 ARMv7-M 的 RASR+SRD，见
`docs/NUTTX-COMPARE.md` §2.2）。我们的 `arch/arm/platform.c` 早就在用这个形式，
所以把 `rp2350` 拉到 4 KiB 只需要：

1. `board/rp2350/layout.c`：grain 16K → 4K、`PLAT_STACK_BYTES` 8K → 4K；
2. `board/rp2350/platform.c`：`plat_window_needs_stack_alignment()` → 0、
   `plat_window_grow_reserve()` → `PLAT_STACK_BYTES`；
3. `internal/build/build.go` 的 `WindowGeometry()` 里 rp2350 的 16 KiB 注释/断言；
4. 重跑 §28 的 SMP 200 轮与 `deep`。

`pmp_cover()` 那套分块逻辑只在 `rp2350rv`（NAPOT）需要，ARM 不复制。

## 32. PIO 三关（2026-11-15 真机通过：`rp2350` 17/17、`rp2350rvsmp` 17/17；
`rp2040` 未做）

> 跟踪：[issue #1](https://github.com/yafengabc/TinyOS/issues/1)（和 §30.3 共用）。
> 2026-11-15 起顺序改为**先 RP2350**：板子在对方手上、`pio` 特性在四个 RP2350
> 目标上默认打开；RP2040 侧还没有自动化流程，等它的机器再接。

一条命令（脚本见下，`--no-flash` 对已经在跑的板子）：

```sh
python scripts/rp2350/pio_accept.py --image rp2350 --uf2 build/rp2350.uf2
python scripts/rp2350/pio_accept.py --image rp2350rvsmp --no-flash --visual --strip
```

脚本能**完全自动判断**的部分：三个程序汇编出的字表（`loopback` 5 字、`blink`
11 字、`ws2812` 4 字）、`pio: loaded into pioN smN`、以及回环的四字往返
（GP4 同时做 OUT/IN，不需要跳线）。需要眼睛的两项（LED 2 Hz、灯带亮红）只有加
`--visual` 才会问，不加就只报"已装入"。

**这块板的 LED 是 GP3，不是 Pico 的 GP25**（`RP_LED_GPIO = 3`），所以
`files/pio/blink3.pio` 是同一段程序只换了 `.pin 3 1`；两者指令流相同，所以共用
一张期望字表。`--led-pin 25` 切回 Pico 的 `blink.pio`。

PIO 的代码路径是完整的，但**一次都没有在硬件上跑过**：实现完不久就撞上 §28 那
批 SMP/flash 问题，板子时间全花在那里了。现在它同时在三类目标上编进去了，覆盖面
比当初更大，也就更需要一轮验收：

| 目标 | PIO 形态 | 备注 |
| --- | --- | --- |
| `rp2040` | 2 块 × 4 SM，FUNCSEL 6/7 | 随 `pio` feature 默认打开 |
| `rp2350` / `rp2350smp` | 3 块 × 4 SM，第三块 FUNCSEL 8，pad 需要清 ISO | `drivers/pio/rp2` 按板参数化 |
| `rp2350rv` / `rp2350rvsmp` | 同上，RISC-V 侧 | 唯一带 PIO 的 RV 端口 |

验收步骤在 `docs/PIO.md` 和 `docs/HW-ACCEPTANCE.md` 关卡 B–D，摘要：

1. **回环**（不用接线）：`pio asm /pio/loopback.pio 0 0` 期望字表
   `e081 80a0 6001 4001 8020`，`start` → `tx 0 0 1 0 1 1` → `rx 0 0 4`
   读回 `80000000 00000000 80000000 80000000`（一位的 `in pins` 落在 ISR 的
   bit31，不是 bit0——见 32.2）；
2. **板载 LED**：`pio asm /pio/blink.pio 0 0` + `start`，GP25 约 2 Hz；
3. **WS2812**（需灯带接 GP4）：`pio asm /pio/ws2812.pio 0 0` 期望
   `6221 1123 1400 a442`，`tx 0 0 0x00ff0000` 应亮红。

失败时优先怀疑的地方（按顺序，前三条都是真机上踩过的）：

- **回环读回全 0，但 `pio tx` 报 `wrote 4`** → 先看 `SHIFTCTRL`：复位值是
  `0x000c0000`（IN/OUT 都向右移），驱动若用调用者的位直接覆盖就变成**左移**，
  `out pins,1` 出的是 MSB，`tx 1` 出去是 0。`pio regs` 里 `shiftctrl` 没有
  `000c0000` 就是它；
- **换了数据位型结果不成比例（全 1 能通、`1 0 1 1` 全 0）** → 同上，左移/右移；
- **清了 FIFO 却没清掉**（`tx` 报 `wrote 0`，`regs` 里 `fifo tx0=4`）→ `FJOIN_RX`
  的位置：RP2040 bit 15/14，**RP2350 bit 31**。改这一位才会清 FIFO；
- 字对但引脚不动 → 引脚窗口/PINCTRL，或（RP2350）pad 的 ISO 没清。用
  `pio exec 0 0 0xe081`（`set pindirs,1`）+ `pio exec 0 0 0xe001`（`set pins,1`）
  直接驱动一次，能把"机器不跑"和"引脚没接上"分开；
- 只有 RP2350 的第三块不对 → `PIO2` 的 FUNCSEL 8 与 RESETS 位。

### 32.1 2026-11-15 真机第一轮（`rp2350`，COM14）：7/17 → 16/17，剩回环一项

按 issue #1 的评论跑了 `pio_accept.py --image rp2350 --uf2 build/rp2350.uf2`。
第一次 **7/17**，逐条查下来是**四个真 bug**（都不是脚本的判据问题），修完 **16/17**：

| # | 位置 | 症状 | 根因 |
| --- | --- | --- | --- |
| 1 | `drivers/pio/rp2/pio.c` `plat_pio()` | `asm` 打印 `loaded into pio0 sm0`，之后 `start`/`tx`/`rx`/`stop`/`rel` 全报 `failed (not owner, or no PIO)` | shell 每条命令一个进程，`pio_owner[block][sm] = pid` 是 `asm` 那个进程的 pid，后续命令必然不等。改成"空位可认领"（`claim_sm()`），与 `pio_load()` 原有的语义一致 |
| 2 | 同上 `plat_pio_release()` | 同上，且 `blink` 那种"启动后一直闪"不可能工作 | 进程退出时它调 `release_sm()` → `stop_sm()`，`pio start` 一退出就把 ENABLE 清了。改成只放弃所有权、不停机不还引脚；释放硬件仍由 `pio rel` 显式完成 |
| 3 | `files/pio/{loopback,blink,blink3}.pio` | `set pindirs, 1` 写了但引脚不驱动 | `SM_RESTART` 把 PC 设到 **`wrap_bottom`**，而这条初始化写在 `.wrap_target` **之前**，从不执行 → GP4 一直是输入。移到 wrap 窗口内（字表不变，`wrap` 由 `4..1`/`10..1` 变 `4..0`/`10..0`） |
| 4 | 同上 `SM_EXECCTRL` 编码 | （**事后证明是误判，见 32.2**）以为 wrap 从来没生效 | 当时按"相邻寄存器"的直觉认为 `WRAP_BOTTOM [4:0]`/`WRAP_TOP [11:7]`，于是把 `top << 12 \| bottom << 7` 当成错的，改成 `top << 7 \| bottom << 12`。**这正好改反了**：pico-sdk 的头文件里 RP2040 和 RP2350 都是 `WRAP_TOP [16:12]`、`WRAP_BOTTOM [11:7]`、`SIDE_EN bit30`、`SIDE_PINDIR bit29`，原本那版是对的 |

脚本本身的两处笔误也一并修了：`WORDS["blink"]` 里第 5/10 字写成 `0x1f43`/`0x1f48`
（`jmp x--` 没有延迟，正确是 `0x0043`/`0x0048`），以及 pin window 检查写成
`gp4..gp4`（`pio asm` 打印的是 `gp4..4`）。

**仍然 FAIL 的一项：回环读回 0**（当时没查出来，第二轮才结案，见 32.2）。

### 32.2 2026-11-15 第二轮：回环通了，17/17

两个镜像都是 **17/17**：`rp2350`（ARM）与 `rp2350rvsmp`（RV32）。真 bug 有两条，
另外第一条是**把上一轮的"修复"退回去**：

| # | 位置 | 症状 | 根因 |
| --- | --- | --- | --- |
| 1 | `drivers/pio/rp2/pio.c` `EXEC_WRAP_TOP/BOTTOM` | `start` 报 ok，`addr` 读 `0x0e`/`0x10`（都在 5 字程序之外），`tx` 的 4 个字永远不被拉走，引脚不动 | 上一轮把 wrap 字段当成"写错了位置"改到 `[11:7]`/`[4:0]`，**改反了**。pico-sdk 的头文件里 RP2040 与 RP2350 一致：`WRAP_TOP [16:12]`、`WRAP_BOTTOM [11:7]`、`SIDE_EN bit30`、`SIDE_PINDIR bit29`。恢复后立刻回到"`tx` 报 wrote 4、`rx` 读回 4 个 0"——也就是 32.1 的原症状，这才是能继续往下查的状态 |
| 2 | `SM_SHIFTCTRL` 赋值 | `out pins, 1` 出的是**字的 MSB**：`tx 0xffffffff` 回读全是 1，`tx 1 0 1 1` 回读全是 0 | 驱动用调用者的 `q->shiftctrl`（=0）直接覆盖寄存器，而复位值是 `0x000c0000`（`IN_SHIFTDIR`/`OUT_SHIFTDIR` 都是 1=向右）。写 0 就把两个移位器都变成左移。改成 `q->shiftctrl \| 0x000c0000` |
| 3 | `clear_fifos()` 的 `FJOIN_RX` 位 | 重新 `pio asm` 后 `pio tx` 报 `wrote 0`（FIFO 满），`regs` 显示 `fifo tx0=4` | 清 FIFO 靠翻 `FJOIN_RX`：RP2040 是 bit 15/14，**RP2350 是 bit 31**（两个阈值搬到中间去了）。按 RP2040 的 bit14 翻，在 RP2350 上根本没清，反而动了 `FJOIN_RX_GET`。位上移到板级 memmap 的 `RP_PIO_FJOIN_RX_BIT` |

三条一起修完之后：`tx 0 0 1 0 1 1` → `rx` 读回 `80000000 00000000 80000000 80000000`，
`gpio dev 4` 读 `1`；`tx 0 0 0 1 0 1` → `00000000 80000000 00000000 80000000`。

**这轮学到的四条硬件事实（都别忘）**

1. **`INSTR_MEM0..31` 是只写的**（四个读口全给状态机）。回读永远 0，看起来和"程序
   没装进去"一模一样——为这条绕了一个小时。要验程序内容只能让它跑：`pio exec`
   注入 `jmp N` 再读引脚。
2. **`SMx_INSTR` 能带外执行一条指令**，机器 enabled 或 disabled 都吃。用它
   `set pindirs,1` + `set pins,1` 能直接驱动引脚，从而把"机器不跑"和"引脚没接上"
   彻底分开——这一步是这次定位的分水岭。
3. `in pins, 1` 读进来的位落在 **ISR 的 bit31**（右移），不是 bit0；而且
   **没有一拍延迟**：`out pins` 之后紧跟的 `in pins` 读到的是同一拍驱动上去的电平，
   32.1 里"读到上一拍"的猜测是错的。
4. `FSTAT` 的 TXFULL 在 `[19:16]`、RXEMPTY 在 `[11:8]`，驱动原来就是这么用的，是对的；
   `FLEVEL` 是 `[3:0]=TX0`、`[7:4]=RX0`。两者可以互相当校验。

**新增的诊断面**（对面提议的 `pio regs` 已在 `3fa4b9a` 落地，这里在它上面扩了）：

- `pio regs <block> <sm>` 现在是 11 个字：`ctrl fstat execctrl shiftctrl pinctrl
  clkdiv addr owner gpio_ctrl pad flevel`，另加一行解码后的 `pin gp4 funcsel=6
  ie=1 od=0 iso=0` 和一行 `fifo tx0=.. rx0=..`。加后三个的原因是"引脚"本来就是
  PIO 问题的一半：FUNCSEL/IE/OD/ISO 和 FIFO 层数能直接回答"机器没驱动"还是
  "驱动了但没人读"。
- `pio exec <block> <sm> <word>`（新动词，`PIO_EXEC`）：把一条指令写进 `SMx_INSTR`
  立即执行。没有它这轮得多刷五次固件。

**验证矩阵与未覆盖项**

| 镜像 | 结果 | 说明 |
| --- | --- | --- |
| `rp2350`（ARM） | **17/17** | 刷写路径 + 三个程序字表 + 回环四字往返 |
| `rp2350rvsmp`（RV32） | **17/17** | 同一驱动、另一套 memmap，`pio_fence()` 走 `fence` |
| `rp2040` | — | 本机无板；`FJOIN_RX` 位与 wrap 布局都已按 2040 写进 memmap，未上机 |

`blink`（GP3 约 2 Hz）与 `ws2812`（灯带首像素亮红）仍是**需要眼睛**的两项，
`--visual` 才问；这一轮只判到"汇编字对 + 装入成功"。灯带也没接。

### 32.3.1 `blink` 的"眼睛"这项：pad 在翻，板载 LED 常亮（RP2350 引脚假设，未结案）

> 这条记录的是 ATK-DNRP2350AM 的 **GP3 引脚/接法假设**，不是 PIO 代码 bug；
> RP2040 的 GP25 blink 已在 §43 目视通过。

`blink3` 跑着的时候实测：

- `pio regs 1 1`：`ctrl=00000002`、`execctrl=0000a000`（wrap 10..0）、
  `clkdiv=03e80000`（INT=1000）、`gpio_ctrl=00000007`（FUNCSEL 7 = PIO1）、
  `pad=00000056`（IE=1、OD=0、ISO=0），`addr` 在 9 和 10 之间来回——机器确实在跑；
- `gpio dev 3` 连续采样：18 次跳变，间隔 `188/283 ms` 交替（≈2.1 Hz）。**pad 在翻**；
- 同一根脚用 `pio exec 1 1 0xe081`（`set pindirs,1`）+ `0xe000`/`0xe001`
  （`set pins,0/1`）能把 pad 钉在 0 或 1（读回 0/1 都跟着变）。

**但是眼睛看到的是"LED 常亮不闪"。** 所以 PIO 这条链路（SM→PINCTRL→pad）是通的，
没通过的是"pad 电平**就是**那颗 LED"这个假设：

1. 板子上可能不止一颗灯（电源指示灯 + 用户灯），看的那颗不归 GP3 管；
2. GP3 与灯之间可能还有一级（三极管/背光那种 S8550 结构），低电平点亮的是
   **集电极侧**，pad 的高低不一定直接等于灯的亮灭；
3. 或者这块板 revision 的 LED 不在 GP3 上，`docs/BOARD-ATK-DNRP2350AM.md` 的
   `led0=GPIO3` 需要按实测改。

**下次上板的做法**（板子拔了，这项挂着）：先 `pio stop 1 1`，再用
`pio exec 1 1 0xe081` + `pio exec 1 1 0xe000` 把 pad **钉低 5 秒**，问"现在有灯亮吗"；
再 `0xe001` 钉高 5 秒，问"灭了吗"。若两颗灯都不跟，改 SIO 路径
（`gpio dev mode 3 out` + `gpio dev 3 0/1`）复测——两条路径读回一致而灯都不动，
就是接线/文档问题，与 PIO 无关。

`pio_accept.py` 把这项记成"已装入"是对的：它判的是 pad，不是灯。

### 32.3.2 2026-11-15 RP2040 第一轮：PIO 其实是过的，是判据旧了

按 §32 的顺序上板（`run_rp2040_accept.py`，原始回显
`build/rp2040-accept-1115-213218.log`）：

| 关卡 | 结果 |
| --- | --- |
| A 镜像自检 | **PASS**（`pio0`/`pio1` 都在 `/proc/dev`，`/bin/pio` 存在） |
| B PIO 回环 | 报告 FAIL，**但这是判据的问题，见下** |
| C PIO LED | 汇编 11 字与清单逐字一致；闪烁没肉眼验 |
| E 外设 | **PASS**（`dma` 256 B 校验、`pwm`/`uart`/`spi`/`i2c` 命令都正常） |
| E littlefs | **PASS**（`dd` 写 4096 B，`reboot` 后文件还在） |

**B 的"FAIL"是期望值写反了，不是驱动 bug。** 实测读回

```
80000000 00000000 80000000 80000000
```

而脚本期望 `00000001 00000000 00000001 00000001`。这正是 **RP2350 上量到的那个
形状**：`SMx_SHIFTCTRL` 的复位值里 `IN_SHIFTDIR = 1`（右移），一位的 `in pins` 从
**ISR 的 bit31** 进来，所以高电平读回 `0x80000000` 而不是 `0x00000001`。四次的
"有无"是 `1 0 1 1`，一位不差，只是位置在顶端。`scripts/rp2350/pio_accept.py` 里
`RX_WORDS` 从 RP2350 那一轮起就是 `80000000` 基准的，注释也写了"没有一拍延迟"。
**所以 RP2040 的回环是通的**（pad 驱动、IN 索引、移位方向三件事都对），只是
RP2040 这一轮用的是另写的一个脚本，期望值停在了修 `SHIFTCTRL` 之前。

下次直接跑仓库里的那一份，判据和平台无关：

```sh
python scripts/rp2350/pio_accept.py --image rp2040 --uf2 build/rp2040.uf2
python scripts/rp2350/pio_accept.py --image rp2040 --no-flash --visual   # 眼睛那两项
```

**剩下没验的只有 C 的"眼睛"**：GP25 是否约 2 Hz、灯带是否亮红（需要接 GP4）。
§32 的 RP2040 半边因此只差这一项。

**顺带修掉的两件噪音**（同一轮报告）：

- `[usb@]` / `[tr N]` / `[usblog]` 每次启动刷屏：那是
  `board/rp2040/platform.c` 里 1 s 和 3 s 两次自动 USB 快照，调试枚举时加的。现在
  由 `TOS_USB_BOOT_SNAPSHOT` 控制、**默认关闭**；同一个 dump 仍然按一个键就要得到
  （`TRACE_CHAR` → `g_trace_req`）。要原来的行为在构建时加
  `-DTOS_USB_BOOT_SNAPSHOT=1`。
- **Ctrl-D 不生效是设计使然**：RP2040 端口里它就是关掉的（`[bootsel] Ctrl-D
  disabled: use the BOOTSEL button`），因为 ROM 的 `reset_usb_boot()` 在这块板子上
  不可靠（见 `clocks_init` 上方那段注释）。不再追这条。

## 33. 待真机清单（2026-11-14 汇总）

这一节只列**代码已落地、等板子**的项，按“刷哪个镜像、跑什么、判什么”写。上机
顺序建议从上到下：前两项是这一轮刚改的，越早暴露问题越省事。

`scripts/rp2350/accept33.py` 会按本表的顺序把下面这些问一遍，并保存原始日志
（`build/sizeprobe/accept33-*.log`，不入库）：

```
python scripts/rp2350/accept33.py --image rp2350rvsmp --uf2 build/rp2350rvsmp.uf2
python scripts/rp2350/accept33.py --image rp2350 --no-flash     # 板子已经在跑
python scripts/rp2350/accept33.py --image rp2350rv --replay <日志>  # 只跑判定
```

`--uf2` 走的是"刷完**不按 RESET**"那条路：串口先开着，拷 UF2 之后**不碰 RTS、不重开
端口**，所以 `[A]` 一定是 ROM 自己重启出来的；首字节超过 `--first-byte-max`（默认
5 s）就算失败——33.4 的故障形状是"120 s 沉默"，只判"有没有输出"会放过它。

| # | 镜像 | 要做的事 | 判据 | 状态 |
| --- | --- | --- | --- | --- |
| 0 | `rp2350rv` / `rp2350rvsmp` | 刷完**不按 RESET**，看 `[A]` 的时钟快照 | 见 33.4 | **PASS**（11-15，0.68 s 进 shell） |
| 1 | `rp2350rv` / `rp2350rvsmp` | 复测 PMP 修复后的三件事 | 见 33.1 | **PASS** |
| 2 | `rp2350` / `rp2350smp` | 4 KiB 窗口（新） | 见 33.2 | **PASS** |
| 3 | `rp2350smp` / `rp2350rvsmp` | §29.1 的 `dd`+`rm` 200 轮 | 见 §29.1 | **PASS**（两端口各 200 轮） |
| 4 | `rp2350rv` / `rp2350rvsmp` | §29.2 的 USB 中断版枚举 | 见 §29.2 | 设备侧 PASS；主机侧须 **DTR=1** |
| 5 | `rp2040` | §30.3 的 4 KiB 窗口 + 软件栈守卫 | 见 §30.3 | 未做（无板） |
| 6 | `rp2350` / `rp2350rv` | §32 的 PIO 三关（回环 / blink / ws2812） | 见 §32 | **PASS**（`rp2350` 17/17、`rp2350rvsmp` 17/17；blink/ws2812 仅判到装入） |
| 7 | `rp2040` | 同上 | 见 §32 | 未做（无板） |

**为什么第 3 项和第 2 项里的 `smpbench` 这次是回归、不只是验收**：
`f37e58d` / `84009e7` / `537df98` 三条锁语义改动（`spin_lock_irqsave`、`pipe`/`mailbox`
多返回路径、`proc_lock`/`heap_lock` 加屏蔽）目前只在 QEMU 的 `rv32smp` 和 C3 上跑过，
RP2350 的两个核上一次跑的是改之前的代码。所以这两个判据要当"没验过的代码"对待。

**每轮附加：两个单核镜像（不是功能验收，是防烂）**

真机回归目前全在上面那些 `*smp` 上做，`rp2350` 和 `rp2350rv` 事实上是 build-only。
它们只差一个 `CPUs` 字段（ARM 上每核内核栈减半，内存代价为零），但价值是**SMP
bug 的 bisect 基线**：出现"两个核抢同一个东西"的症状时，先刷单核镜像就能一步
排除调度器和锁。放在那儿没人跑就会烂，所以每轮顺带各刷一次，每个约 2 分钟：

| 镜像 | 跑什么 | 判据 |
| --- | --- | --- |
| `rp2350` | 启动 banner、`ps`、`prot rodata`/`heap`/`stack`/`null` | `[B]`~`[E]` 齐全（**ARM 端口没有 `[A] pre-pll`**，那是 RV 端的行）且 `[mpu]` 行 `regions=3`；`ps` 里 msh 的 `wink` 与 `rp2350smp` 上一致；四条 `prot` **全 fault** |
| `rp2350rv` | 同上 | banner 里 `[A] pre-pll ok sys=/ref=/xosc=` 三个值都有、`[B] clk` ≈150 MHz（RV 端**没有** `[C]`~`[E]` 和 `[mpu]`）；`ps` 里 msh 的 `wink` 与 `rp2350rvsmp` 上一致；`prot heap`/`stack`/`dev` fault，`rodata`/`null` 按 RV32 分表 SURVIVE |

两条都**不承诺新功能**：跑不过时先判"单核专属还是共性问题"——共性问题按正常流程
修，单核专属（SMP 镜像正常）就记成 `33.x` 一条待办，不要让主验收等它。

### 33.0 2026-11-14 晚真机收口（COM14 / rp2350rvsmp + rp2350smp）

本机只插了一块 ATK-DNRP2350AM（UART0 = COM14，原生 USB CDC = COM17），所以
**第 5、6 项（RP2040、PIO 三关）没做**，其余四项全部上板。脚本与原始回显在
`build/sizeprobe/s33_*.log`（该目录被 `.gitignore` 忽略，只留本机）。

**复位口径（别混）**：`reboot` 是软件走 ROM，**不是**硬件复位；脚本里的
"RTS pulse + close/reopen" 只是拉 RUN 线／重开串口，也**不是**按板上 RESET
键。用户手按 **RESET 键** 才是真硬件复位，PLL / USB / MPU 会整条冷启动链重跑，
状态与"刚刷完"不同。按这个要求补做过一次：合并远端锁重构后刷入 ARM 修复
镜像，读线程在复位前挂好（不发 `reboot`、不发 RTS、不重开串口），手动按 RESET，
抓到完整冷启动 banner（`[B] clk` / `[C] vtor+sau` / `[D] cpu0` /
`[E] usb hw=1` / `[smp] 2 of 2` / `[mpu] ... regions=3`）后自动跑 §33.2
全套，全部 PASS（`smpbench` 1.94x）。日志
`build/sizeprobe/manual_reset_arm.log`，脚本 `manual_reset_accept.py`。

顺着这个 RESET 后的状态又跑了 **100 次 `dd of=/x bs=4096 count=8`**（不 `rm`，
`build/sizeprobe/dd100.log`）：ok=100、err=0、无输出=0、启动 banner=0，
平均 1.05 s/轮；`df` 停在 352 KiB / 3.5 MiB（9%，覆盖写不会累积），
`dd if=/x bs=4096 count=8` 回读 `pattern verified`；`uptime` 274 s 连续、
`cpus=2` 双核在线。用 `uptime` 复核比只看 banner 可靠——一次静默复位可能
来不及打启动日志，但 uptime 一定归零。

**换另一个 port 复测（同一块板，`rp2350rvsmp` / Hazard3 RV32 双核）**：刷完
镜像后用户手动按物理 RESET，`cat /proc/cpuinfo` 显示 `rv32imac` / `cpus=2`；
同样 100 次 `dd` → ok=100 / err=0 / 无重启，平均 1.12 s，`dd if=/x` 仍是
`pattern verified`，`uptime` 连续 236 s，`build/sizeprobe/dd100_rv.log`。
两点端口差异：

1. **刷完 RV 镜像后 120 s 内 UART0 一个字节都没有，是用户按物理 RESET 之后
   才起来的**——又一次印证"刚刷完"和"RESET 后"不是同一状态；
2. **RV32 的 `df` 是 `307200 total / 323584 used / 105%`**，ARM 是
   `3670016 / 352256 / 9%`。根因是 `board/rp2350rv/layout.c` 的
   `PLAT_LFS_BLOCKS = 75`（300 KiB，注释写明"把分区 grow 到剩余 flash 是
   后续改动"），ARM 是 896（3.5 MiB）；`df` 的 total 取配置值、used 取
   `lfs_fs_size()*4096`，两者不一致就出现 >100%。覆写同一个 `/x` 靠块回收
   仍能成功，但 RV 端口几乎没有空闲卷空间，写第二个大文件会失败。
   要让 RV 也 grow 到 896，得先确认 RV32 冷启动期间写 flash superblock
   的安全性（见 §9 的"写后取指挂"）。

**（已修，2026-11-14）** 根因比“故意不 grow”更具体：`build.go` 里 `rp2350rv`
的 `RamdiskSectors` 是 **704**（352 KiB），而 `PLAT_LFS_BLOCKS` 是 **75**
（300 KiB）——打包出来的镜像比分区大，超级块记的块数和交给 littlefs 的分区对
不上，`df` 才会出现 105%。把 `PLAT_LFS_BLOCKS` 改成 **896**（3.5 MiB，与 ARM
一致）后两边同构：镜像仍小于分区，首次挂载走 `lfs_fs_grow()`，它只提交一个新
超级块，其余块在首次分配时才擦（ARM 端口从发布起就是这么做的）。

“冷启动写 superblock”这条担忧也解除了：写路径已有 200 轮 `dd`+`rm` 和 100 轮
`dd`+RESET 的实测；而且 `lfs_fs_grow()` 失败只打
`[ramdisk] warning: fs grow to 896 blocks failed` 然后继续用小的文件系统，不会
让板子起不来。待真机确认两点：刷完后 `df` 应是 `3670016 / ~9%`；启动日志里
**不应**出现那行 grow 警告。第 1 条（刷完 120 s UART 无输出、要按 RESET）另计，
见 **§33.4**（时钟顺序 + `[A]` 快照，已改，待上板）。

构建与回归：`rv32` / `rv32smp` / `rp2350` / `rp2350smp` / `rp2350rv` /
`rp2350rvsmp` 六个目标全过；QEMU `tostest smoke -target rv32|rv32smp|arm`
三个都是 `SMOKE TEST OK`。

| # | 结果 |
| --- | --- |
| 1 §33.1 | **PASS**：`deep 3` → `stack grown to 8 KiB` + `journal intact`；`prot dev 0x40070000` **FAULT**；`prot heap` / `prot stack` FAULT；`ps` 里 msh 16 KiB。刷完、ROM RESET 稳态、硬件 RESET 三轮一致 |
| 2 §33.2 | 首轮 **`deep 3` FAIL**（见 33.2.1），当晚已修并复验 **全 PASS**：ps msh 16 KiB、`prot` 四条全 FAULT、`prot dev` FAULT、`smpbench` **1.98x**、`deep 3` GROW 8 KiB + journal intact、§29.1 200 轮 PASS、§22 BAD=0 |
| 3 §29.1 | **PASS**：`rp2350smp` 与 `rp2350rvsmp` 各 200 轮 `dd`+`rm`，errors=0、df 回收 YES、存活 OK |
| 4 §29.2 | **PASS（判据要改）**：见下面的 DTR 说明 |

**`prot dev` 的结论**：UART0 数据寄存器 `0x40070000` 从用户态写会 fault，说明
bootrom 硬连线的 PMP 8..10 条目**没有给用户态开外设**。§31.0 里"`prot null`
SURVIVE"只是"能读 ROM"，不是隔离漏洞，按板子分表记为已知限制即可，不需要找
ROM/OTF 的办法。

**§29.2 主机侧（上次未完成的那半）**：设备侧 `[u0]`~`[u4]` 与
`[U] usb hw=1 cfg=1 stage=0` 每轮都在。主机侧的关键是 **DTR**：

- `rp2350_drive.py` 的 `s29b` 用 `cdc.setDTR(False)` 打开 COM17 → 设备侧
  `g_cdc_fix` 的 no-reader 保护把输出丢掉，只剩每 100 ms 一个探测字节，
  于是 `help` 0 字节、看起来像"USB 没反应"；
- 改成 **DTR=1** 后 `echo CDC_OK` 回显、`dd of=/x bs=4096 count=8` 写
  32768 字节、`rm /x` 都正常；
- 3 KB 不丢字的判据不能再用 `help`：`help` 是 `sh` 的内建命令，默认 shell
  是 `msh`，这个镜像里 `/bin/help` 不存在。改用 `cat /pytest.py`（3447 B），
  `g_cdc_fix` 保持默认 1，**连续 4 轮都是完整 3569 字节且回到 `tos> `**。
- 之前看到的 877 B / 1232 B 截断是测试脚本"读到 0.6 s 静默就提前收读"
  以及翻 `/proc/cdcfix` 的时序副作用，不是固件丢字。`cat /proc/cdcstat` 里的
  `line` / `idle_ms` 是**上一次丢弃时**冻结的快照（那两个字段只在丢弃分支写），
  别拿它判断当前有没有读者。

### 33.1 `rp2350rv`：PMP 修复后的三件事

1. **`deep 3` 现在应该长栈**：`arch/rv32/platform.c` 已把 growth 的地址改成
   `mtval ? mtval : sp`（Hazard3 的 `mtval` 恒为 0）。期望输出
   `[pid N] stack grown to 8 KiB` + `journal intact`；如果还报
   `4 KiB stack and no room to double it`，把 `ps` 里这个任务的 `wink` 一起贴回来
   （窗口应当是 20 KiB，含 4 KiB 增长余量）。
2. **`prot dev 0x40070000`**（RP2350 的 UART0 数据寄存器）：这就是 `prot null`
   那个问题的定性实验。fault → bootrom 硬连线的 8..10 条目只覆盖 ROM，“能读 0”
   记成已知限制即可；**不 fault → 用户态能写外设，属于隔离漏洞**，要单独记一条。
3. **`prot heap` / `prot stack`** 仍应 fault。注意 `prot heap` 的探针是
   `brk + 64`，而 `rp2350rv` 的布局把 `brk` 向上取整到页，所以**只有 `brk` 恰好
   页对齐时它才落在护栏洞里**——测出来 survive 时先看 `brk` 是否对齐，再判断是
   不是布局问题。

### 33.2 `rp2350`（Cortex-M33）：4 KiB 窗口

改动只有三处：`layout.c` 的 grain 16K→4K、栈 8K→4K，`platform.c` 的两个钩子
（增长余量 4 KiB、栈不需要按大小对齐）。PMSAv8 是 base/limit、32 字节粒度，所以
`arch/arm/platform.c` 现有的三段（code / data / stack）切分**本身就是精确的**，
不需要分块。

| 项目 | 期望 |
| --- | --- |
| `ps` 里 `msh` | 16 KiB（不变） |
| `ps` 里 `sh` | 36 KiB（原来是 48） |
| `ps` 里 `py` | 44 KiB（原来是 48） |
| `prot rodata` / `heap` / `stack` / `null` | **四条全部 fault**（32 字节粒度，rodata 也是 RX）—— 实测四条全过 |
| `deep 3` | `stack grown to 8 KiB` —— 首轮 FAIL，修复后 **PASS**（见 33.2.1） |
| `rp2350smp` 的 `smpbench` | 仍 ≥1.8x —— 首轮 1.97x，修复后 **1.98x** |

`ps` 里 `sh` 36 KiB / `py` 44 KiB 这两行**没有直接观测**：默认只有 `msh` 一个
进程，要在它运行期间另开一路 `ps` 才能看到，本轮没做。其余行在刷完、ROM RESET、
硬件 RESET 三轮都一致。

### 33.2.1 `deep 3` 在 Cortex-M33 上不长栈（2026-11-14 真机，当晚已修）

**现象**（`rp2350smp`，三轮一致，`build/sizeprobe/s33_arm.log`）：

```
[pid 7] MemManage at 0x00000000 (address 0x20028eb8)
  cfsr=0x00000092 ... mmfar=0x20028eb8
  (stacking error: sp 0x20028e98 left the stack - stack overrun, not a wild pointer)
  hwords: 00000000 ... 00000000   lr=0x00000000 xpsr=0x00000000
```

不是普通 store fault，是 **MSTKERR**：用户 sp 越过 `stack_low` 后，异常入口往
PSP 压栈的那次写落在 `[stack_low-4K, stack_low)` 的 `MPU_ATTR_GUARD` 区
（`AP 00` = 仅特权 RW），压栈失败，硬件帧**根本没建立**——`hwords` / `lr` /
`xpsr` 全是 0。RV32 那条"growth 后返回 `f` 重试指令"的路在这里走不通，连
要重试的 PC 都没有。

**根因**：`arch/arm/platform.c` 的注释就写着"The ARM ports have no stack
growth; rv32's process_stack_grow() does"。全树只有两个地方会调
`process_stack_grow()`：RV32 的 `trap_handler()`，以及 `process_stack_guard()`
（只在 syscall 时跑，且只有 x86 / rp2040 把 `plat_user_stack_guard()` 打开）。
`rp2350` 三处都没接。8 KiB 栈时 `deep 3`（6 KiB）不溢出，所以一直看不出来；
`c3a7250` 把栈降到 4 KiB 后必然踩到，这是这轮 4 KiB 窗口改动的回归。

软件守卫也救不了：`deep.c` 的溢出发生在递归途中（每层 2 KiB frame、无
syscall），只有最深帧才 `sleep()`，而 `process_stack_guard()` 只在 syscall
入口检查。等得到 syscall 时早就 MSTKERR 了。

**已落地修复（当晚，三处代码）**：

- `arch/arm/platform.c`：PMSAv8 的 guard 洞拆成两段——顶部
  `ARM_STACK_LANDING = 2560 B` 用 `MPU_ATTR_WINDOW`（用户 RW、XN），
  下部 1536 B 仍是 `MPU_ATTR_GUARD`（仅特权 RW）。着陆区让异常压栈成功，
  下半段保证 `prot heap`（探针 `brk+64`，在洞底）与 `prot stack` 仍 fault。
  ARMv7-M / M0+ 分支不动；顺手改掉那段"PMSAv8 仍要求 2 的幂"的过时注释。
- `board/rp2350/platform.c`：`plat_user_stack_guard()` 返回 1，让
  `process_stack_guard()` 在每次 syscall 检查 canary / sp 并调
  `process_stack_grow()`。走的是**已有**的软件守卫路径，没有新增 fault 分支。
- `kernel/process.c`：`process_stack_grow()` 毒化新区时**跳过
  `[sp, old_stack_low)` 的活动帧**。第一版只加了前两条，`deep 3` 打印
  `stack grown to 8 KiB` 后立刻 `HardFault at 0xcccccccc`（返回地址被 0xcc
  覆盖），shell 随之失联；补上这个保护才真正跑通。RV32 的 fault-driven
  growth 里 sp 仍在旧栈内，`poison_end` 不变，行为零回归。

**验证**（`build/sizeprobe/s33_arm_verify.log`，刷完 + 硬件 RESET 两轮一致）：
`deep 3` → `stack overflow` → `stack grown to 8 KiB` + `journal intact`，
无 HardFault；`prot` 四条 + `prot dev` 全 FAULT；ps msh 16 KiB；
`smpbench` 1.98x。回归：六个目标构建通过，QEMU rv32/rv32smp/arm 三个
smoke OK；ARM 上 §29.1 200 轮 PASS、§22 BAD=0；**刷回 RV 镜像复测**
`deep 3` 仍 GROW 8 KiB + journal intact、prot heap/stack 仍 FAULT、
rodata/null 按板子分表 SURVIVE、prot dev FAULT，共享代码改动无回归。
另外按用户要求做了**手动物理 RESET**（`manual_reset_arm.log`）：读线程先挂好，
不发 `reboot`、不发 RTS、不重开串口，按键后冷启动 banner 完整，全套结果与
上面一致（`smpbench` 1.94x），确认修复不依赖某一种复位路径。

**剩余限制（按布局推断，未上板）**：着陆区 2560 B 只够 `deep 3` 约 2 KiB
的越界；`deep 6`（12 KiB）会越过着陆区、重新踩到 MSTKERR。要在 ARM 上
支持多步增长，仍需编译器栈探测（`-fstack-limit-*`）之类的提前检测，
或把着陆区扩到整个 guard 洞（那会放掉 `prot heap`）。判据不变：
`deep 3` 长栈 + journal intact，且 `prot heap` / `prot stack` 仍 fault、
`smpbench` ≥1.8x。

### 33.3 已在这边验过、不用再测的

- x86 的软件栈守卫：临时 4 KiB 栈 + `deep 3`，能看到 `stack overflow` 并长到
  8 KiB；恢复 32 KiB 栈后无假阳性（QEMU `SMOKE TEST OK`）。
- C3 的 4 KiB 窗口 / 4 KiB 默认栈 / 一拍增长：`prot` 四连、`deep 3`、`dd`+`rm`、
  `accept.py` 24/24。
- `prot dev` 本身：QEMU rv32 上 `prot dev 0x10000000` 正确 fault，说明测试路径可用。

### 33.4 `rp2350rv` 刷完不出字：时钟顺序（2026-11-14 改，2026-11-15 真机确认已修）

§33.0 第 1 条（刷完 RV 镜像后 UART0 一个字节都没有、要按物理 RESET 才好）的原因
候选在 `board/rp2350rv/platform.c::clocks_init()`：它是**唯一**还在用 pico-sdk 老顺序
的端口——先把 clk_sys 切到 clk_ref，再把 **clk_ref 切到 ROSC**，然后才去开晶振。
`rp2040`、`rp2350` 两个端口早就是"晶振先起 → clk_ref 上晶振 → 最后才动 clk_sys"。

老顺序成立的前提是 ROSC 一定在跑。当时的假设是 ROM 的 USB/BOOTSEL 路径把 ROSC
停了，于是第二次写就把 CPU 接到一个停摆的时钟上：没有输出、没有 fault，直到
RUN/上电复位把 ROSC 带回来——正好是"刷完没字、按 RESET 就好"的形状。

**这个假设已被实测否定一半**（见下面的 `[A]` 对比）：两条路径交出的时钟源**完全相同**，
`clk_ref` 都在 ROSC 且 `xosc=0`，没有任何"ROSC 被停掉"的迹象。能确证的只是
**老代码那次 `CLK_REF_CTRL = 0` 写本身是致命的**——它对 ROSC 做一次 glitchless
重选，而那一刻 ROSC 的可用性无法从软件侧保证；新顺序干脆不写这个寄存器。

改动（`board/rp2350rv/platform.c`）：

1. 不再写 `CLK_REF_CTRL = 0`（不再主动选 ROSC）；
2. 顺序改成：开晶振并等 `STABLE` → 只有 STABLE 时才把 clk_ref 切到 XOSC →
   最后才把 clk_sys 放到 clk_ref（`pll_sys_init()` 重置 PLL_SYS 的安全性仍然靠这步）；
3. 晶振没起来时 clk_ref 保持 ROM 留下的源（CPU 正在它上面跑），退化成慢速启动而
   不是死机；
4. `[A]` 行现在带快照：`[A] pre-pll ok sys=0x.. ref=0x.. xosc=0x..`，这三个值是在
   第一次时钟写之前读的，就是"ROM 交给我们时"的状态。

**实测结果（2026-11-15，`build/sizeprobe/s334_noreset.log`，脚本
`s334_noreset.py`）**：UF2 拷贝完成后驱动盘 0.6 s 消失、芯片自重启，读线程全程
**一个字节都没写**（不发 CR、不发 `reboot`、不拉 RTS、不重开串口）：

```
[20.28s] UF2 drive gone after 0.6s - chip restarted on its own
[20.33s] FIRST BYTE after 0.05s of listening
[20.96s] shell prompt seen after 0.68s
```

- **刷完 0.68 s 就进 `tos>`**，不需要任何 RESET。改动前同一路径是 120 s 零字节。
- `[A] pre-pll ok sys=0x00000001 ref=0x00000001 xosc=0x00000000`
  ——ROM 交给我们时**晶振没起**（`xosc=0`）、`clk_ref` 在 **ROSC**（`ref` bit0）、
  `clk_sys` 已经坐在 `clk_ref` 上（`sys` bit0）。老代码那次 `CLK_REF_CTRL = 0`
  写在这个状态下是纯粹的 glitchless 重选，一旦 ROSC 在那一刻停摆，CPU 就没了——
  与新顺序的行为差正好落在这一个写操作上。
- `[B] clk=0x08f0d568 Hz` ≈ 150 MHz，`[smp] 2 of 2 CPU(s) online`，`usb-cdc=up`。
- 启动日志里**没有** `[ramdisk] ... grow ... failed`，`df` = `3670016 / 286720 / 7%`
  ——§33.0 第 2 条（3.5 MiB 分区）同时确认。

**「刷完」对「物理 RESET 后」的同一条 `[A]`**（`build/sizeprobe/reset_snapshot.log`，
脚本 `wait_reset.py`，同样只读不写，用户手按 RESET 后 64.6 s 抓到）：

| 启动路径 | `[A] pre-pll` | `[B] clk` | 到 `tos> ` 用时 |
| --- | --- | --- | --- |
| 刷完（bootloader 自重启） | `sys=0x00000001 ref=0x00000001 xosc=0x00000000` | 150 001 000 Hz | 0.68 s |
| 物理 RESET | `sys=0x00000001 ref=0x00000001 xosc=0x00000000` | 150 000 000 Hz | 0.6 s |

两次抓到的原始输出都是 **455 字节、逐行相同**，`[B]` 差 1000 Hz 是 UART 线路时间
测量的抖动。结论有两条：

1. **两条路径 ROM 交出的时钟状态一样**，所以"刷完不行 / RESET 后行"不能解释成
   两者交接的时钟源不同——原先"ROM 的 USB 路径停了 ROSC"的说法**不成立**，
   至少 sys/ref/xosc 三个寄存器看不出区别。
2. 修复后的行为也一致：两条路径都在 0.6–0.7 s 内起 shell。修的是老代码那次多余的
   `CLK_REF_CTRL` 写，不是"某条路径的特殊状态"。

要不要把机制查到寄存器级（比如量 `CLK_SYS_DIV`、`XOSC` startup 计数、PLL_USB 残留
状态）已经没有收益：故障不再复现。真要在老代码上复现，得把新顺序的 `[A]` 打印
移植回去，再刷一次——不建议，那块板子已经用来跑正事了。

两个可能的失败形状仍保留在这里，供以后复用：

- 仍然一个字节都没有，看设备管理器：**还有 BOOTSEL 的 UF2 盘符/U 盘** → 芯片根本
  没离开 ROM，问题在刷写/重启路径而不是时钟；**盘符消失、没有任何 COM 口** → 我们
  的镜像在跑但死在更早的地方，把 `[SCR]`（TOS_DIAG 构建）里的 step 号贴回来；

### 33.5 2026-11-15 凌晨：锁重构 + 时钟顺序 + 3.5 MiB 分区一次过（`rp2350rvsmp`）

拉到 `537df98`（6 个提交：`plat_spin_lock_irqsave` 全量收口、console 下半契约、
rp2350rv 时钟顺序、RV32 3.5 MiB littlefs）后在本机同一块 ATK-DNRP2350AM 上验证。

**静态与模拟**：十个目标（`x86` / `rv32` / `arm` / `rp2040` / `rp2040smp` / `rp2350` /
`rp2350smp` / `rp2350rv` / `rp2350rvsmp` / `esp32c3`）构建通过；QEMU
`x86` / `rv32` / `arm` / `rv32smp` 四个 smoke 全 `SMOKE TEST OK`。

**§33.4（第 0 项）**：刷完**没有按 RESET**，读线程全程只读，0.68 s 进 `tos>`；
随后用户手按 RESET，同样的 `[A]` 快照、0.6 s 进 `tos>`。两条路径交出的时钟状态
完全相同，所以修掉的是老代码那次多余的 `CLK_REF_CTRL` 写，而不是某条路径的特殊
状态（明细见 33.4）。

**§33.0 第 2 项（RV32 分区）**：`df` = `3670016 / 286720 / 7%`，与 ARM 同构；
启动日志没有 `[ramdisk] ... grow ... failed`。刷完后 `ls /` 内容完整
（`demo.py` / `pytest.py` / `pytest2.py` / `readme.txt` 都在），说明
`lfs_fs_grow()` 提交新超级块没有伤到已有文件——**RV32 冷启动写 flash 的顾虑就此消除**。

**锁重构回归**（`proc_lock` / `heap_lock` 改 irqsave，`pipe.c` 6 处、
`mailbox.c` 3 处、`process.c` 21 处的实际风险面）：

| 测试 | 结果 |
| --- | --- |
| §29.1 `dd`+`rm` 200 轮 | PASS（errors=0、df recovered YES、liveness OK） |
| 100 轮纯 `dd`（此轮为最后一次，之后按约定只跑 200 轮 dd/rm） | ok=100 / err=0 / resets=0，1.07 s/轮，`pattern verified` |
| `smp -s 2 400` | w0=6761（cpu1）/ w1=6812（cpu0），双核均衡 |
| `smp -t 4 2 300` | 两 worker 跨 cpu0/cpu1，13640 / 13686 块 |
| `piperace` | 64 KiB 发/校全部 `ok` |
| `ls /bin \| wc` | `44 176 1751`，管道正常 |
| `mem` / `wheap` / `free` | 64 KiB 堆 demo 完整、12 KiB 窗口模式完整、kernel heap peak 1792 B |
| `uptime` | 149.5 s 连续、`cpus=2`，无静默复位 |

**两个单核镜像（§33 新增的每轮附加项）**：`single_core.py` 各刷一次，都是刷完
即起、不需要 RESET。

| 镜像 | 结果 |
| --- | --- |
| `rp2350rv` | `[A] pre-pll ok sys=0x1 ref=0x1 xosc=0x0`、`[B] clk`≈150 MHz、427 B banner；`ps` msh `wink=16`（与 `rp2350rvsmp` 一致）；`prot heap`/`stack`/`dev` FAULT，`rodata`/`null` SURVIVE（RV32 分表）；`deep 3` 长栈 |
| `rp2350` | `[B]`~`[E]` 齐全、`[mpu] regions=3`、582 B banner；`ps` msh `wink=16`（与 `rp2350smp` 一致）；**四条 `prot` 全 FAULT** + `prot dev` FAULT；`deep 3` 长栈 |

两条注释免得下次误判：`regions=3` 指的是窗口的 code/data/stack 三个区，landing(6)
和 guard(7) 是固定编号、不进这个计数；`rp2350` 的 banner 从 `[B]` 开始，`[A] pre-pll`
只属于 RV32 端口（判据表已按此修正）。另外 ARM 那块在复位瞬间会漏半个字节进 banner
首行（`P?[B] clk=`），是 UART 在芯片复位沿上的噪声，不是解析问题。

**`scripts/rp2350/accept33.py` 实跑**（它是 `98eb55c` 收进仓库的一键版，替换掉
`build/sizeprobe/` 下这一轮临时攒的脚本）：

| 调用 | 结果 |
| --- | --- |
| `--image rp2350rvsmp --uf2 … --dd-rounds 200` | **17/17**，`first byte 0.35s`，`smpbench 2.00x` |
| `--image rp2350 --uf2 …` | **13/13**，`first byte 0.42s`，四条 `prot` 全 fault |
| `--replay` 一份 RV32 日志 | **8/8**（无板也能验解析） |

实跑修掉脚本三处判据 bug（都已提交，值得记住，因为它们都是"看起来像固件坏了"）：

1. **banner 抓不到 `[A]`**：`flash()` 在等盘卸载时会 `pump()` 端口，而这块板
   `0.35 s` 就起 shell，`[A]` 在刷写**期间**就进了 log。偏移必须取在 `flash()` **之前**，
   取在之后正好把那一行切掉（第一次跑报 `no snapshot: old image?`，其实镜像是对的）。
2. **`prot` 的 fault 用词分架构**：RV32 打 `load/store access fault`，M33 打
   `MemManage`。只认前者会让 ARM 镜像五条 `prot` 全 FAIL。
3. **RV32 的 `rodata`/`null` 是** `survived`（§31.0 的分表），判据要按 `rv` 分支；
   ARM 才是四条全 fault。

一个使用注意：脚本**不会自己触发进 BOOTSEL**（这是有意的，任何 RTS 脉冲都会破坏
33.4 那条"不碰 RTS"的前提），所以板子还在跑固件时要先发 Ctrl-D 或手按 BOOTSEL，
否则它会打出 `no BOOTSEL drive: hold BOOTSEL and replug, or --no-flash`。

### 33.6 第二个核从来没设过自己的 SCB（2026-11-15 发现并修）

在 `rp2350smp` 上跑完整一轮时，**刷完第一次启动**的 `prot rodata` 报的是
`HardFault` 而不是 `MemManage`：

```
[pid 3] HardFault at 0x200240f8
  cfsr=0x00000082 hfsr=0x40000000 mmfar=0x2002422e bfar=0x2002422e
  sau_ctrl=0x00000001 sau_type=0x00000008
  aircr=0xfa050000 shcsr=0x00000004
  shpr1=0x00000000 shpr2=0x00000000 shpr3=0x00000000
```

同意镜像上紧接着的 `prot heap` 却是正常的 `MemManage`（`shcsr=0x00070001`、
`sau_ctrl=0`），再后来手动重跑三次 `prot rodata` 也全都正常。**间歇性**，就是全部线索：
两次 fault 落在**不同的核**上。

根因：`SHCSR`（`MEMFAULTENA`/`BUSFAULTENA`/`USGFAULTENA`）和 `SHPR1/2/3`
（异常优先级）都是 **SCB 的每核寄存器**，`arch/arm/platform.c::plat_init()` 只在
**CPU0** 上设过；`cpu_secondary_main()` 只登记 CPU、起 timer、开中断，
**一次都没设**。于是：

- CPU1 上 `SHCSR=0` ⇒ MemManage 没有使能，`hfsr` 的 FORCED 位置 1，
  违规被升级成 `HardFault`，报告里说不出是哪次访问被拒；
- CPU1 上 `SHPR1/2/3=0` ⇒ fault 优先级 0，高于 tick。这正是源码里早写明、
  在 CPU0 上专门避开的那个死锁（fault handler 里没有可运行任务时 WFI 卡死），
  只是从没人在 CPU1 上检查过。
- `sau_ctrl=1` 是 CPU1 自己那份 SAU 的残留状态，CPU0 是 0；它不改变结论，
  但同样说明"每核状态没初始化"。

修复（3 个文件，都是把已有设置变成"每核都要跑"）：

1. `arch/arm/platform.c`：把 `plat_init()` 里那两块（`SHPR3/2` + `SHPR1` + `SHCSR`）
   抽成 `arm_exceptions_init()`，`plat_init()` 调用它；
2. 新增 `plat_cpu_secondary_init()` → `arm_exceptions_init()`；
3. `kernel/platform.h` 声明 + `kernel/cpu.c` 给 weak 空默认，并在
   `cpu_secondary_main()` 里 `plat_timer_start_cpu()` 之前调用
   （rv32 / x86 没有每核 SCB，走空默认，零成本）。

**验证**：十目标构建全过，QEMU `x86`/`rv32`/`arm`/`rv32smp` smoke 全 OK；
刷 `rp2350smp` 跑完整一轮 **16/16**，`prot rodata` 在 **cpu 1** 上（`ps` 显示
msh `c=1`，与出问题那次同一个核）报的是正常的 `MemManage`
（`hfsr=0`、`shcsr=0x00070001`、`sau_ctrl=0`），整轮 5 处 MemManage、**0 处
HardFault**；`smpbench` 1.97x、200 轮 `dd`+`rm` PASS。

**教训**：凡是"只在 CPU0 看起来正常"的 per-core 状态（异常优先级、fault 使能、
SAU、MPU 使能位、VTOR），都要在 secondary 路径上再设一次。这次是靠"刷完第一次
启动恰好把第一个用户故障调度到 CPU1"才暴露的，重跑就消失——**"间歇性 + 重跑就好"
在 SMP 上第一个该怀疑的就是每核寄存器没初始化**。

## 34. MPU/PMP 的段接口（2026-11-15 已做）

改之前三个后端吃的是同一个**TOR 形状**的签名：

```c
plat_task_protect(win_base, win_end, wx, brk, stack_low, stack_top)
```

TOR 后端（C3）直接用；NAPOT 后端（rp2350rv）要在 `pmp_cover()` 里重新拆；PMSAv8
后端（rp2350）在 `arch/arm/platform.c` 里自己切三段。"哪些字节用户可写"这个问题
的答案散在三个文件里，每加一个后端就要重新理解一遍窗口形状。

现在是段列表，内核只谈"段和权限"：

```c
enum { PLAT_SEG_CODE, PLAT_SEG_DATA };
typedef struct { uint32_t base, top, attr; } plat_seg_t;   /* [base, top) */
#define PLAT_SEG_MAX 3
void plat_task_protect(const plat_seg_t *segs, int n);
```

`apply_protection()` 每次切换只发三块，按地址升序、互不重叠、**洞不出现**：code
`[win_base, wx)`、data+heap `[wx, brk)`、stack `[stack_low, win_end)`（`stack_top`
和 `win_end` 本来就是同一个值）。空段不发——一个还没 `sbrk` 过的任务就是两块。

接口注释里写死了一条**后端不得违反的规矩**：不许把洞盖住。洞正是 `prot heap` 和
`prot stack` 探的地方，一个把 region 向上取整、溢进洞里的后端，等于顺手把这两个
测试关掉了——而这两个测试正是能发现它做错了的东西。

各后端（差异全部留在后端，并在源码里写明降级方式）：

| 后端 | 编码 | 行为 |
| --- | --- | --- |
| TOR（`arch/rv32`，C3 / qemu-virt） | 边界就是编码；洞用一条 `A=OFF` 的项收尾 | **精确**，无对齐/大小要求；最多 5 项，entry 5 留给 trap vector |
| NAPOT（`board/rp2350rv`） | 先算每页的属性：整页 code → RX，沾了 data/stack → RWX；同属性的页连成一块，洞的页跳过 | 4 KiB 粒度，所以 `.rodata` 在那块混页里守不住（§31.0 的已知限制）；预算仍是 8 条 |
| PMSAv8（`arch/arm`，rp2350） | base + limit，32 字节粒度；三段各一条 region，guard 洞劈成 2560 B 着陆区 + 1536 B 私有区 | **精确**，`.rodata` 真的是 RX |
| ARMv7-M（`arch/arm`，qemu-mps2） | 自然对齐的 2 的幂 region；预算不够就整窗一个 RWX region 并打印原因 | 与改动前逐字节一致（mps2 上仍是 `3+8 blocks (budget 7)` → 1 个 region） |
| M0+ / x86 | 无 MPU / 无分页 → 空实现 | 只靠软件栈哨兵 |

`board.h` 的板级钩子也跟着改了签名（`plat_board_task_protect(const plat_seg_t*, int)`），
NAPOT 的页映射就是从这个列表算出来的——它和 TOR 版本吃的是同一份输入。

验证：

- 十一个目标构建通过；
- **C3 真机（COM4）**：`accept.py` **24/24**；五条 `prot` 全部 fault 且地址合理
  （rodata `0x4039021e`、heap `0x40391040`、stack `0x40389ed7`、null load fault、
  `prot dev 0x60000000` fault）；`deep 3` → `stack grown to 8 KiB` + `journal intact`；
  `ps` 正常。TOR 的精确性没有变：洞仍然不被任何 entry 覆盖；
- QEMU `rv32` / `rv32smp`：prot 四连 + `prot dev` 全 fault，`deep 3`、管道、`piperace`；
- QEMU `arm`（Cortex-M3，走 **ARMv7-M** 那条分支）：region 预算回退逻辑与改动前
  一致，`prot stack` / `prot null` fault，`deep 3` 正常；
- x86：空实现，`prot` 按预期 survive，`deep 3` + `piperace` 正常。

**另外两个后端已在真机上补齐（2026-11-15，`scripts/rp2350/accept33.py` 各跑一轮）**：

| 镜像 | 后端 | 结果 |
| --- | --- | --- |
| `rp2350smp` | PMSAv8 | **16/16**：`prot` 五条全 fault、`deep 3` 长栈、`ps` wink 16、`smpbench` 1.95x、200 轮 `dd`+`rm` PASS |
| `rp2350rvsmp` | NAPOT | **17/17**：同上，`smpbench` 2.00x；`rodata`/`null` 按 RV32 分表 SURVIVE |
| `rp2350` | PMSAv8 | **13/13**（单核基线） |
| `rp2350rv` | NAPOT | **14/14**（单核基线） |

四个镜像都是**刷完即起**（0.33–0.44 s 进 shell），不需要 RESET——§33.4 的时钟顺序
修复在四种镜像上同时成立。

段接口没有改变任何实际布局，这一点在两个后端上都能从日志核对：

- PMSAv8：`[mpu] win=20020000..20024000 wx=20021560 brk=20022000
  stk=20022000..20023000 regions=3` —— code `..20021560`、data `..20022000`、
  guard `20022000..20023000`、stack `20023000..20024000`，与改动前逐段一致
  （`stk=` 打印的向来回是 guard 洞 `stack_low-4K .. stack_low`，不是栈本身）。
- NAPOT：`prot rodata` 仍 SURVIVE（每页 RWX 的已知限制，§31.0），
  `prot heap`/`stack`/`dev` 仍 fault —— 说明「洞不覆盖」这条规矩在新页映射里守住了。

顺带确认 `[mpu] regions=3` 指的是 code/data/stack 三段，landing(6)/guard(7)
是固定编号、不计入，与 §33.5 的记录一致。

### 34.1 窗口/段浸泡：QEMU 版与**真机版**（2026-11-15）

`scripts/soak.py`（`6567119`）把累积性失效压出来：每轮 exec 五种大小的程序、长堆、
64 KiB 管道、再跑一遍保护探针，判据是 `free` 前后逐项相同（heap 的 `peak` 是水位，
允许不动）。它只跑 QEMU，因为入口是 `tostest smoke`。

**真机更需要这个负载**：板子给的是 4 KiB 栈（QEMU 给 32 KiB），窗口更紧，而且两个核
真的同时在跑。所以补了 `scripts/rp2350/soak_board.py`（同样的 `CYCLE`、同样的判据，
走 UART0 逐条等 prompt）。四个镜像各 **8 轮**：

| 镜像 | 结果 | `free` 前后 |
| --- | --- | --- |
| `rp2350`（ARM 单核） | **PASS**，`deep 3` 8/8 长栈、`piperace` 8/8 | `kernel heap 61440/0/61440`、`tasks 409600`、`unused 1400` |
| `rp2350smp`（ARM 双核） | **PASS** | `61440/0/61440`、`tasks 393216`、`unused 568` |
| `rp2350rv`（RV 单核） | **PASS** | `32768/0/32768`、`tasks 425984`、`unused 12112` |
| `rp2350rvsmp`（RV 双核） | **PASS** | `32768/0/32768`、`tasks 409600`、`unused 11616` |

四轮 uptime 都是连续的（59–2917 s），pid 到 100–108，**没有一次窗口不归还或段列表
残留**。段接口重构在真机的四种形态下都是干净的。

**QEMU 侧的两个假失败，值得写下来**（这次踩了两遍）：

1. `scripts/soak.py` 用 `-commandwait-ms 1500`，在本机 `x86` 和 `rv32` 上报 FAIL，
   而 `arm` / `rv32smp` PASS。原因是 **`piperace` 把 64 KiB 挤过 2 KiB 管道在 TCG
   单核上极慢**，1.5 s 的窗口远不够，后续命令灌进去、回显与输出错位（能看到 `ps`
   的结果出现在 `ps` 回显之前）。`cmd/tostest/serial.go` 的注释里早就记过同一个坑
   （`piperace 1 16` 300 ms 内完成、`piperace 1 32` 就显得"挂了"，手工驱动两者都过）。
   给脚本加了 `--commandwait-ms`，240 s 下 `rv32` 的 `piperace` 正常返回。
2. 一开始把"QEMU 进程消失"当成了闪退，实际是脚本超时后自己 `kill` 掉的假象；
   `qemu alive=True` 才是真相——**guest 卡在 `piperace`，QEMU 好好的**。

结论：QEMU 上的这两个 FAIL 是**测量窗口**问题，不是段接口或窗口分配器的回归；
真机四个镜像 8 轮零漂移是可以直接引用的结论。

剩下两条驱动侧重构，**都已核完，结论是这条清单空了**：

- **`connected/disconnected`（不适用，不实现）**：NuttX 的 `uart_connected()` 是
  **每设备**语义，而我们的控制台是复合的（UART0 + CDC），UART 侧从软件看永远"连着"，
  所以一个 `plat_console_connected()` 在这些板上恒为真，是实现即死代码。真正能承载
  `-ENOTCONN` 的是**设备节点**，而 `/dev` 里没有 `usb`/`cdc` 节点（板上实测只有
  `rgb0`/`key0`/`gpio`/`adc`），要给 CDC 造一个 read/write 节点是另一次设计。另外
  两个端口都是**轮询**，没有"等一个不会来的中断"，所以也没有会挂住的路径；状态本身
  已经可观测——`/proc/cdcfix`（`no_reader` / `pending` / `dropped`）在 C3 和 RP 上都
  打得出来。哪天 CDC 变成 `/dev` 节点，再在这一条下面接 `-ENOTCONN`。
- **`SYS_IOCTL(fd, cmd, arg)`（早已存在）**：`include/tos.h` 的 `SYS_IOCTL = 30`，
  内核 `process_ioctl()` 走 `dev_ops.ioctl(devpriv, cmd, arg)` 分派，用户侧
  `user/syscall.c` 有 `ioctl()` 包装；`led`/`key`/`lcd`/`fb` 四类设备各有自己的
  `*_dev_ioctl()`，`fb`/`screen`/`splash`/`gpio`/`wificonn` 已经在用
  （`LCD_OP_*`、`FB_OP_*`、`GPIO_OP_*`）。这条当初是照 NuttX 清单写的，没核树——核完
  发现逃生口本来就在。

（"控制台的上下半拆分"也已做，见下面。）

**（2026-11-14 已做）控制台的下半契约**：`kernel/platform.h` 把
`plat_console_{init,putc,tx_room,flush,getchar}` 明确写成"下半"，并列出四条规矩
——不取内核锁、不调调度器、不跑状态机；**每个等待必须有界**；`putc` 允许丢弃；
`getchar` 只做一次寄存器读（它跑在 `tty_poll()` 里，而 `tty_poll()` 在关中断的
tick 路径和块设备等待路径上都会被调用）。环、回显、行编辑、输出锁全部留在内核
（`console.c` / `tty.c`）一份，四块板本来就没有自己的环，所以这次是**把纪律写
下来 + 补齐违反它的三处**，不是搬家：

| 位置 | 改之前 | 改之后 |
| --- | --- | --- |
| `board/esp32c3/platform.c` | `while (uart_tx_count() >= 100);` / `while (uart_tx_count() > 0);` | 100000 次有界，超时照写（丢一字节） |
| `board/qemu-virt/platform.c` | THRE / TEMT 无界自旋 | 同上 |
| `board/qemu-mps2/platform.c` | CMSDK TX 空标志无界自旋 | 同上 |

没有做成 NuttX 那种 ops 表：一块板只有一个控制台，表只会给每个字符加一次间接
调用，和 devfs 不引 VFS 是同一个理由。

验证：十个目标（`x86`/`rv32`/`arm`/`rp2040`/`rp2040smp`/`rp2350`/`rp2350smp`/
`rp2350rv`/`rp2350rvsmp`/`esp32c3`）构建通过；QEMU `x86`/`rv32`/`arm` 三个 smoke
都是 `SMOKE TEST OK`；**C3 真机（COM4）`accept.py` 24/24**。注意本机 `tos.conf`
的 `[user] exclude` 把 `hello` 等程序排掉了，此时跑 `accept.py` 会是 23/24
（`source s.sh` 找不到 `/bin/hello`）——那不是回归；临时放开 exclude 重刷就是
24/24，测完已把 `tos.conf` 原样恢复（不入库）。

**（2026-11-14 已做）`plat_spin_lock_irqsave()`**：加进 `kernel/cpu.h` / `cpu.c`，
先关中断再取锁、先放锁再恢复，返回值就是中断状态。全部"一个临界区一把锁"的配对
现在都用它了：`process.c` 14 处机械替换 + 7 处手工（`block_locked`/`block`/
`process_wait`/`process_thread_create`/`process_thread_exit`/`process_thread_join`/
`block_on_pipe_locked`，这些有多条返回路径或多把锁），`pipe.c` 6 处，
`mailbox.c` 3 处（含两条多返回路径的 send/recv）。`mailbox.c` 默认不参与编译
（`[build] mailbox` 默认 off），所以它是在临时打开 mailbox 的镜像上验的：rv32、
rv32smp 和 C3 真机三处 `mailtest` 都是 `reply 1..3`。

剩下的 `plat_irq_save()` 分两类，都**故意不换**：

- **纯关中断、不取锁**：`process_ktask_create()` 里保护 `ktask_stack_used` 位图的那段
  （`proc_alloc()` 自己会取 `proc_lock`，这里持锁就是死锁，注释已写明）、
  `procfs` 里切 `g_cdc_fix`、以及 `sched_switch()`——后者要求"锁"和"中断"两个
  生命周期分开：它在循环里反复 `plat_irq_disable()`，中途为了 `plat_wake_cpu()`
  只放锁、不放中断，返回时还要把中断留给 trap exit 的 `mret` 去恢复；
- **只取锁、不关中断**：这一轮已经逐个核完，结论按锁分别写进了源码注释：

| 锁 | 结论 | 理由 |
| --- | --- | --- |
| `proc_lock` 的短临界区（`win_alloc`、`win_largest_free`、`proc_alloc`、`proc_retire`、pid 分配、发布槽位） | **改成 irqsave** | tick 自己会取 `proc_lock`（回收、唤醒控制台读者），这些地方原本只靠"调用者都关着中断"这条隐式契约；显式关一次的成本是一条指令 |
| `heap_lock`（`kmalloc`/`kfree`） | **改成 irqsave** | 原本的注释是"没有中断处理程序分配，所以不必关"。这条不变量要靠每个新驱动自觉维持，而一旦破就是自旋死锁；一次 first-fit 只有十几条指令，比审计便宜 |
| `fs_lock`（`ramdisk.c`） | 保持 lock-only | 临界区里真的有 20 ms 级的块擦除，关中断会把 tick 和输入一起停掉；`tty_poll()` 出现在块操作里正是为此。它在源码里已写明"holder always runs to the unlock and interrupts stay on" |
| `glock`（线程组的 brk/fd 表） | 保持 lock-only | 调用者全是 syscall 处理函数（trap 里本来就关中断），中断上下文不碰 fd 表 |
| `out_lock`（console） | 保持 trylock | 跨核等待会死锁，丢一行比挂住整个核好（原有注释）；写完一整行才放锁，关中断会拖 tick |
| `screen` 面板锁 | 保持 lock-only | 只在控制台输出路径上（out_lock 之内，来自 syscall 或 tick），本来就已关中断；一个单元格要走 SPI，不宜再拉长 |

`proc_lock`、`glock`、`screen`、`fs_lock` 的规则现在都写在各自的锁定义旁边，
下一个人不必再推断。

验证：十一个目标构建通过；QEMU `x86`/`rv32`/`arm` smoke 全 OK（`ps`、重定向、
`ls /bin | wc`、`piperace`、`free`）；`rv32smp` 的 `smp -s 2 200` /
`smp -t 4 2 200`（两种 worker 都跨到两个核）、`piperace`、管道与 `free` 全过；
**C3 真机（COM4）`accept.py` 24/24**，另跑 `dd` 写 + 回读 `pattern verified`、
`free`、`df`（8%）、`rm`、`wheap`（12 KiB 模式完整）、`mem`（64 KiB 堆 demo）。

顺序上它们都排在"三块 PMP/MPU 代码稳定之后"，和段接口重构一起做最省事。

调度/内存侧还有三条（`docs/NUTTX-COMPARE.md` §2.7、§2.8）：

- **`spin_lock_irqsave(&lock, &flags)`**：把"取锁 + 关中断"并成一个原语。§23.3 的
  自死锁就是两者分开写导致的，这个改动小、收益是消掉一类 bug；
- **granule 分配器**：`win_alloc()` 的"按最大块对齐 + first-fit"正是它的形状
  （granule = grain，对齐参数 = 最大块）。MAX_PROCS=16 时没必要换，等窗口数或
  不连续窗口的需求出现再说；
- **工作队列**：现在只有 USB 一个延迟用户，`g_idle_poll` 足够；出现第二个时再上
  HP/LP 两级队列，别加第二个钩子。

另一个可以顺手借的点：region 编号用位图分配（NuttX 的 `ffs(~mask)`），而不是现在
写死的“entry 5 是 trap vector、0..14 是块”。Hazard3 上现在没问题，但如果以后有
第二个 RV 平台从 bootloader 手里接管 PMP，就需要先跳过 `L` 位占用的条目。

## 35. RP2040 双核 dd/rm：console kick 的 slot 竞态（2026-11-16，已收口）

现象是 `rp2040smp` 上反复 `dd of=/x` + `rm /x` 时偶尔 HardFault，PC 有时落在用户任务的
rodata（实测 `sh` 帮助字符串），不是 XIP/flash park 故障：故障现场 `g_flash_park=0`、
owner=-1，`[PREV]` 显示最后一次 flash 已 `DONE`。

### 根因

`process_console_kick()` 原来在没有 `proc_lock` 的情况下：

1. 扫描 `procs[]` 找 `ST_WAIT_INPUT`；
2. 直接往 `p->in_buf` 写控制台输入；
3. 调用 `make_ready()`。

在 SMP 上，另一个核可以在扫描和写入之间 retire/reuse 这个 slot；`in_buf` 于是变成
旧任务的栈地址。`sh` 的 `read()` 已把返回地址压栈，下一次 console 输入写到那个旧栈槽，
任务恢复时 `pop {pc}` 就跳到错误地址（这次正好是 sh 的 rodata 帮助串）。

同时，`process_tick()` 里 `current` 是 `cpu_self()->cur` 宏，原来的
`if (current && current->state ...)` 求值两次，另一个核清空当前槽时第二次会解引用
NULL；现在先快照为 `cur`。

### 修复

- `process_console_kick()`：scan + `tty_take_raw/line` + `plat_frame_set_ret` +
  `state=ST_READY` 全部放进同一个 `plat_spin_lock_irqsave(&proc_lock)` 临界区，
  解锁后再 `preempt_if_higher()`；不再调用会自锁的 `make_ready()`。
- `process_tick()`：使用 `cur` 快照。
- 定位期间本地加过 `[PREV]` / watchdog / fault-record 诊断；上游已 revert 那两笔
  flash breadcrumb/trace，这次修复提交只保留 `kernel/process.c` 的两个竞态修复。

### 验收（真机）

- `rp2040smp` 上 `dd of=/x bs=512 count=1` + `rm /x` **1000 轮**：
  `ALL OK`，无 HardFault、无 park timeout、无复位；每轮约 0.21–0.35 s。
- 之前同脚本在第 19 / 40 / 91 轮可复现 HardFault；修复后 1000 轮通过。
- 弱符号/锁审计：`rp2040smp` 编译带 `TOS_ARM_M0P` + `TOS_ARM_SIO_SPIN`，
  `plat_spin_acquire/release` 的强符号（SIO gate 31）生效，没有退化成单核 no-op；
  `plat_flash_park_poll`、`plat_start_cpu` 也由 board 强定义覆盖 weak。

## 36. 构建期的窗口几何还停在 16 KiB 时代（2026-11-16 发现，待改）

`internal/build/build.go::WindowGeometry()` 给带保护单元的板子返回
**16 KiB grain / 8 KiB stack / 4 KiB guard**：

```go
case "esp32c3", "rp2040", "rp2350", "rp2350rv":
    return 16 << 10, 8 << 10, 4 << 10
```

但四块板的 `board/*/layout.c` 在 4 KiB 窗口那一轮之后都是
**4 KiB grain / 4 KiB stack / 4 KiB guard**。这个函数只被 `checkWindow()` 用来校验
`TOS_WINDOW()` / `TOS_ONE_GRAIN()` 的承诺，不影响运行时，所以它一直"安静地"用旧数字：

- `msh` 写的是 `TOS_ONE_GRAIN()`（"必须放得进一个 grain"）。按 16 KiB 算，
  8192+4096+4096 = 16384 ≤ 16384 → 通过；按真实的 4 KiB grain 算，这个承诺早就
  不成立了（它的窗口是 16 KiB，也就是四个 grain）；
- 所以 CI 那次 `msh` 在 clang 18 下编到 12288 时报 "would take a 32 KiB window"：
  结论没错（真实窗口确实会涨到 32 KiB），但"grain"这个词已经名不副实。

**要改**：`WindowGeometry()` 换成真实的 4K/4K/4K（`qemu-virt` 的 64K/32K/16K 本来
就对），把 `msh` 的注解从 `TOS_ONE_GRAIN()` 改成 `TOS_WINDOW(16*1024)`，然后
`build-config.txt` 里那三行 `check-*` 才配得上它们的名字。改完要重新确认每个程序的
`TOS_WINDOW` 承诺仍然成立（至少 `msh`、`sh`、`py`），值得单独一次提交，别和别的改动
混。

## 37. x86 从来没有在 CI 里构建过（2026-11-16 发现）

给 CI 加 QEMU 冒烟 job 时才发现：发布矩阵里没有 `x86`（它是 PC 镜像，不是可刷写的
板子），所以**这台目标的构建在本机之外从没跑过**。在 `ubuntu-24.04` + 发行版
clang/lld 上直接失败：

```
ld.lld: error: relocation R_386_16 cannot be used against local symbol;
               recompile with -fPIC
```

原因是 i386 的 PIE 链接不接受端口生成的 16 位绝对重定位——本机（MSYS2 的
clang/lld）容忍它们，发行版的不容忍。要修有三条路：给 x86 的用户程序换一种非 PIE
的装载方式（内核已经支持按地址装载）、把这几处 16 位重定位改成 32 位、或者显式
`-Wl,-z,notext`（治标）。**在那之前，`x86` 只是本机可用**，CI 的 `qemu smoke`
先只覆盖 `rv32`/`rv32smp`/`arm`。

## 38. 2026-11-16 项目审查的落实（SMP / 板级 / 构建）

本轮按 `PROJECT-REVIEW-2026-11-16.md` 处理了可直接改、可验证的项；纯架构去重和 ABI 演进没有混进来。

### 已修

- **N-01 SysTick 优先级**：`arm_exceptions_init()` 改为调用可覆盖的
  `plat_arm_systick_priority()`；RP2350 返回 0x20，USBCTRL 保持 0x00。
  删掉了 `plat_console_init()` 里时机错误的 SHPR3 写入，二级核也会拿到同一优先级。
- **N-02 RP2350rv park 超时**：`rp_flash_park_other()` 在调用者已经清 MIE 后不再
  保存一个必然为 0 的旧值；erase/write 的失败路径按 `was_enabled` 恢复 `mstatus.MIE`。
- **N-03 / A-1 wdt RAM 驻留**：RP2350 ARM 的 `wdt_feed()` / `wdt_enable()` 加
  `RAMFUNC`；RP2350rv 删除 `RAMFUNC_WDT` 副本，两端口统一用 `RAMFUNC`。
- **N-04 信号竞态**：`process_signal()` 用 `proc_lock` 包住 lookup + 状态写；
  运行在另一核的任务只置 kill/stop pending，非运行任务用 `ST_KILLING` 占住槽位，
  `task_release()` 在锁外执行后再锁内 reap/retire。`process_setprio()` 同样补锁。
- **N-05 sleep 唤醒**：`process_tick()` 一次持锁扫描到期 sleeper，锁内写 saved
  frame + READY，锁外只做一次 `preempt_if_higher()`；不再让两个 tick 重复唤醒。
- **N-06 LCD DMA 顺序**：`dma_armed` 在写 `CTRL_TRIG` 之前发布，并加 `dmb`。
- **N-07 低风险项**：`sio_gate_irq_restore()` 补 `isb`；RV32 TOR 的每个数组下标
  自增前都检查 `PMP_TOR_ENTRIES`。
- **C-2**：`checkWindow()` 的 span/stack/heap/guard 求和改 uint64，并拒绝
  超过 uint32 的 ELF span，避免 note 回绕后静默通过。
- **C-3**：`WindowGeometry()` 改 4K/4K/4K；`msh` 在 4K 板上用
  `TOS_WINDOW(16 KiB)`，64 KiB grain 板仍用 `TOS_ONE_GRAIN()`；构建把
  `TOS_APP_GRAIN` 传给用户程序；新增 `geometry_test.go` 解析四块 `layout.c` 比对。
- **B-1/B-2/B-3**：`tty_ctrl_deliver()` 无控制键时早退；tick 的
  `1000/plat_tick_hz()` 缓存为 `ms_per_tick`；console 批量输出只取一次当前 pid。
- **C-1**：删除未调用的 `py_split/py_join` 及其文件、`ldLldPath()`、
  `ReadFileIfExists()`、`map2()`、悬空 `compile_block()` 声明。
- **C-5**：CI 新增 `checks` job（`go test ./...`、`go vet ./...`），release 依赖它。

### 验证

- `go test ./...`、`go vet ./...` 通过。
- `rp2040`、`rp2040smp`、`rp2350`、`rp2350smp`、`rp2350rv`、`rp2350rvsmp`、
  `esp32c3`、`rv32`、`rv32smp`、`arm` 全部构建通过。
- QEMU `rv32`/`rv32smp`/`arm` smoke 通过（`piperace` 在单核 QEMU 上的长输出
  时序仍会使 soak 偶发“命令交换窗口”误判，基线同样复现，不是本轮回归）。
- **RP2350 真机（ATK-DNRP2350AM）**：
  - `rp2350smp` 启动日志 `[B]..[E]` 齐全，`[E] usb hw=1 cfg=1`，USB CDC
    `2e8a:000a` 重新枚举，shell 正常；
  - `dd of=/x bs=512 count=1` + `rm /x` **1000 轮 ALL OK**；
  - `screen mirror on/off` 正常，面板控制台未死锁；
  - `rp2350rvsmp` 启动正常，**100 轮 dd/rm ALL OK**。
- **RP2040 真机**（换回 RP2040 后）：`rp2040smp` 启动为 `cpus=2`，USB CDC
  枚举正常；`dd` + `rm` **1000 轮 ALL OK**。
  - `smpbench`：single 179 ms / dual 173+176 ms，**2.03x**；
  - `smp -s 2 400`：两个 worker 分别在 cpu1/cpu0，1179/1177 blocks；
  - `smp -t 4 2 300`：两个 worker 跨 cpu1/cpu0，2376/2353 blocks；
  - `piperace`（64 KiB 单对）：发送/校验全部 `ok`；
  - `deep 3`：`stack grown to 8 KiB` + `journal intact`；
  - `mem` / `wheap` / `ls /bin | wc` 正常；`ps` 的 `msh wink=16`。
  - `piperace 2 16` 的第二对因 20 KiB 窗口只剩 16 KiB 连续块而明确报
    `exec failed`，没有崩溃；这是 RP2040 200 KiB 用户区上的窗口碎片边界，
    不是本轮锁修复回归。
  - **`reboot` 修复**：原来 `SYSRESETREQ` 后 USB CDC 留下僵尸节点、重启
    有时停在 banner 之后。改用 watchdog + `PSM_WDSEL` 冷复位（与 BOOTSEL
    handover 相同），并在复位前拉低 D+ 200 ms。复测：COM19 完整打印
    `[p]`、`[smp] 2 of 2`、`starting /bin/msh`，COM17 重新枚举后 shell 正常。
- **Pico 2 对照**：官方 MicroPython UF2 能枚举 USB；TinyOS 的 v0.3.0 发布版和
  本轮镜像都在启动早期 HardFault、USB 不出现。官方固件正常说明 USB/线材没问题，
  Pico 2 的板级适配需另开一项，不混在本次 review 修复里。

### 暂缓

- A-2–A-6、C-4/C-6、F/G/H 的跨端口抽象、ABI schema、配置代码生成等是结构性
  重构，需单独分支和完整回归，不在这次 bug 修复里一起改。

## 39. 2026-11-16 review 第二批（LCD 锁 / fd 布局 / 屏障）

按“code review 不是圣旨”的原则，只做了有实际收益且能验证的三项，其余低收益项没有硬上。

### 已做

- **N-06 完整 LCD 驱动锁**：`drivers/display/st7789/rp2350/lcd_st7789.c`
  的所有公共入口（`clear/cell/row/scan/sync/info`）现在用一把驱动锁覆盖
  `data_phase -> kick -> sync`；`rowbuf`、`cellbuf`、CS 和单 DMA 通道不再可能
  被 `/dev/lcd0` 与屏幕镜像同时改写。锁同时保存/恢复 PRIMASK，避免同一个核上
  tick 的控制台镜像嵌套进半成品命令。
- **N-07 内存序**：`cpu_count` 的发布/读取与 `cpu_release` 的 magic store
  加了 `__sync_synchronize()`；RV32 secondary 在等到 magic 后执行
  `fence rw, rw`。仍只有一个 secondary 写入者，不做昂贵的 `__atomic_*`
  库调用。
- **B-5 `file_t` 联合体**：`pipe` / `chr{dev,devpriv}` / `path` 合并为一个 union，
  并把 `writable` 移到 `type` 旁边；`file_t` 从 36 B 降到 24 B。
  RP2350 `free` 的 kernel 占用从约 127 KiB 降到 **125 KiB**。
- **B-6 对齐读直通**：`bd_read` 在扇区偏移、长度和目的地址都对齐时直接读进
  caller 的 buffer，只有非对齐的情况才经过 4 KiB bounce + memcpy；ESP32-C3
  的 ROM 仍要求字对齐，所以条件里保留了 `(uintptr_t)buffer & 3`。
- **B-8 `PROC_CAP` 缩放**：从固定 1536 B 改为 `512 + TOS_MAX_PROCS*64`；
  16-slot 板保持 1536 B，8-slot 的 RP2040 降到 1024 B。
- **C-4 / C-6 没做**：ELF 解析器去重和 Pico/PIO/softfloat 小清理属于低收益
  重构，暂不混进本批。

### 验证

- T0：`go test -count=1 ./...`、`go vet ./...` 通过。
- T1：十个目标 build 全部 rc=0。
- T2：QEMU `rv32`/`rv32smp`/`arm` smoke 全 OK；`scripts/soak.py --cycles 3`
  3/3 PASS。
- T3（ATK-DNRP2350AM，本批镜像）：
  - `smpbench` **2.06x**；
  - `smp -s 2 400`：3317 / 3320 blocks，双核均衡；
  - `smp -t 4 2 300`：6724 / 6677 blocks；
  - `piperace 2 64`：两对全部发送/校验 `ok`（fd union 回归）；
  - `screen info/text/clear blue/mirror on|off/backlight on|off` 全部返回，
    面板未死锁；
  - `dd` + `rm` **1000 轮 ALL OK**；
  - `free`：kernel 125 KiB；`shpr3=0x20e00000` 确认 SysTick 优先级 0x20；
  - `cat /proc/ps`、`dd if=/x ... pattern verified` 正常（B-6/B-8）；
  - `deep 3`、`prot stack`、`ls /bin | wc` 正常。
- **RP2040 本批未重测**：按新约定“RP2350 默认测，RP2040 最后统一测”，
  `rp2040smp` 本批镜像标记为 **NOT RUN**；之前 1000 轮结果只对应上一批镜像。

## 40. 2026-11-16 A-5：ARM USB 状态机移出 console getchar

A-5 是 review 里少数“不是去重、而是实际上下文错误”的项：RP2350 ARM 的
`plat_console_getchar()` 会在 `tty_poll()` 的 tick/块设备路径里被调用，而那里
中断是关的；同一段代码却直接跑 `usb_cdc_poll()`。RV32 端口已经因为同类问题
把 TinyUSB 状态机移到 `g_idle_poll`，ARM 端口一直没有对齐。

本批只做这一项，不碰三块板 console 的重复代码：

- `board/rp2350/platform.c` 增加 `usb_idle_poll()`，在 `plat_board_init()` 装入
  `g_idle_poll`；
- `plat_console_getchar()` 只取已完成的 `usb_cdc_getchar()` 字节，不再运行
  TinyUSB 状态机；
- 中断上下文的 `tty_poll()` 仍只搬 UART/tty 队列，不再进入 TinyUSB task。

验收（ATK-DNRP2350AM，本批镜像）：

- 启动 `[B]..[E]` 完整，`[E] usb hw=1 cfg=1`；
- COM17 USB CDC shell 可交互，`smpbench` **2.05x**；
- `piperace 2 64`、`screen info`、`dd`/`rm`、`free` 正常；
- T0/T1/T2 仍全通过；RP2040 按约定 **NOT RUN**。

其余 review 项继续按价值取舍：C-4/C-6、A-2/A-3/A-4/A-6、F/G/H 等没有实际
故障证据的结构性改造，暂不为了“清空 review”而实施。

## 41. 2026-11-16 B-7：路径解析去掉四段栈缓冲

`resolve_path()` 原来每次路径 syscall 都在内核栈上放 `cwd[64] + tmp[128] +
norm[128] + seg[64]`（约 384 B），而 RP2040 的任务栈只有 4 KiB。现在改成：

- 直接用 `process_cwd_str()`，不再复制 cwd；
- 用 `path_segments()` 在源串上按段解析，不再需要 `tmp` 和 `seg`；
- 只保留一个 128 B 的 `norm` 输出缓冲。

`.`、`..`、重复斜杠、绝对/相对路径和 root 语义保持不变。QEMU 和真机都验证了
`pwd`、`cd /bin`、`cd ..`、`ls ./bin`、`ls /bin/../bin`、`cat /proc/uptime`。

- T0/T1 全通过；`rv32smp`/`arm` smoke+soak PASS；`rv32` 的 `piperace`
  长输出仍会在 QEMU 单核上触发既有的命令窗口误判（在 B-7 前的 `63ac1e4`
  基线同样复现，不是本项回归）；
- ATK-DNRP2350AM：上述路径命令、`piperace 2 64`、`free` 正常；
- RP2040 按约定 **NOT RUN**。

这一项优先于 A-2/A-4/A-6：后三者主要是跨端口源码去重，不会让单个镜像变小，
而且改动落在 flash park/时钟等高风险路径；B-7 直接减少每个路径 syscall 的内核
栈峰值，对 4 KiB 栈的 RP2040 更有稳定性收益。

## 42. 2026-11-16 N-06 的 RV32 端口补齐

用户核对发现 ARM 版本的 `dma_armed` 顺序/屏障/驱动锁只修了 `board/rp2350`，
`board/rp2350rv` 仍是“先写 TRIG，后置 `dma_armed`”。这确实会留下同一个
窗口：DMA 已经读 `rowbuf`，嵌套 console 路径却看到 `dma_armed == 0`。

已把 ARM 的修复对等地搬到 `drivers/display/st7789/rp2350rv/lcd_st7789.c`：

- `dma_armed = 1` 移到 `CTRL_TRIG` 写之前，并用 RV32 的 `fence rw, rw`
  作为屏障；
- 增加与 ARM 相同的 `lcd_lock`，覆盖 `clear/cell/row/scan/sync/info` 的
  `data_phase -> kick -> sync`，锁内保存/恢复中断状态，避免 tick 的
  控制台镜像嵌套进半成品命令。

真机验收（ATK-DNRP2350AM，`rp2350rvsmp`）：

- `screen info/text/clear blue/mirror on|off` 全部返回，面板未死锁；
- `piperace 2 64` 两对全部 `ok`；
- `dd` 写入/读回 `pattern verified`，`rm` 正常；
- `smpbench` **1.99x**；`free` 正常。

T0/T1/T2 仍通过；RP2040 按约定 **NOT RUN**。

## 43. 2026-11-17 RP2040 收口：§30.3 窗口/守卫 + PIO 视觉（issue #1）

RP2040 已接上（UART0 = COM19，USB CDC = COM17），这一轮把
`docs/OPEN-ITEMS.md` §1 和 §2 的 RP2040 部分一次跑完。

### 镜像与 PIO

构建：`go run ./cmd/tos build -target rp2040`，产物 `build/rp2040.uf2`
（2,277,376 B），BOOTSEL 刷入。以下判据都来自这个**单核 `rp2040` 镜像**，
不是拿之前的 `rp2040smp` 结果顶替。

```sh
python scripts/rp2350/pio_accept.py --image rp2040 \
    --uf2 build/rp2040.uf2 -p COM19 --log build/pio-rp2040-final-1117e.log
```

结果 **17/17**：三个程序字表、pin window、装入、回环
`80000000 00000000 80000000 80000000` 全过。随后：

```sh
pio start 1 1
pio regs 1 1     # addr 在 4 / 9 之间移动
gpio dev 25      # 0/1 交替
```

用户目视确认 GP25 约 **2 Hz** 闪烁。WS2812 没有接灯带，**视觉项 NOT RUN**；
`ws2812.pio` 的 `6221 1123 1400 a442` 字表和装入由脚本判定通过。

### §30.3 窗口与软件守卫

| 项目 | 实测 |
| --- | --- |
| `ps` 的 `msh` | `wink=16` KiB（`stk/sz 0.9/4`） |
| `sleep 3000 &` 后的 `sleep` | 同样 `wink=16` KiB（`0.3/4`） |
| `deep 3` | `stack grown to 8 KiB` + `deep: 3 levels, journal intact` |
| `deep 6` | `stack overflow` → `4 KiB stack and no room to double it` → `no room to grow it; killing` |
| `deep 6 0 8` | 先 `malloc stopped after 4 KiB`，同样在护栏处 kill（`deep.c` 已让 sleep(0) 进入 syscall） |
| `dd of=/x bs=4096 count=8` / `dd if=/x ...` | 32768 B 写 + `pattern verified`；`rm /x` 正常 |
| 写入后 `reboot` | 重新回到 shell，`dd if=/x ...` 仍 `pattern verified`；随后 `rm /x`、`df` 正常 |
| `mem` / `wheap` / `free` / `df` | 正常；littlefs 356352 / 1572864 B 已用 |
| `ls /bin \| wc` | `48 192 1916` |
| `scripts/rp2040/heartbeat.py --port COM19` | **6/6**（启动、1 s 时间、fs 读、hello、fs 写回、crash 隔离） |

> 判据修正：`deep 6 0 8` 原来把 `sleep` 参数设成 0，而旧代码用 `ms > 0` 把
> `sleep()` 整段跳过了；RP2040 的软件守卫在 syscall 入口检查，于是这个用例
> 静默越界后还打印 `journal intact`。`user/deep.c` 已改成 level 1 无条件
> `sleep(ms)`（`sleep(0)` 也是 syscall），本表结果是修复后的 `kill`。

完整原始回显在 `build/rp2040-accept-1117.log`。

### blink 首次启动失败的根因

不是 PIO 驱动，而是**验收脚本自己覆盖了程序**：PIO 的 32 字指令存储由同一
block 的四个 SM 共享。`pio_accept.py` 在 RP2040 上先给 `PIO1 SM1` 装入
`blink`（11 字，origin 0），随后又给 `PIO1 SM3` 装入 `ws2812`（4 字，origin
0），把 blink 的前 4 条指令覆盖成 ws2812 的开头。此时 `pio start 1 1`
报告 ok，但 PC 跑到地址 4 的 `jmp y--`，Y 没有被 `set y,31` 初始化，
`y--` 从 0 回绕成 0xffffffff 后死循环，GP25 一直保持低电平；重新
`pio asm /pio/blink.pio 1 1` 后立即恢复。

修复只改验收脚本：RP2040 的 ws2812 改到 **PIO0 SM3**，blink 留在 PIO1 SM1。
RP2350 仍用 PIO2，原有 17/17 证据不受影响；`drivers/pio/rp2/pio.c` 未改，
避免把未在 RP2350 上复测的驱动改动带进这次收口。

## 44. 2026-11-17 SMP 并发 exec：两处进程无关的全局状态（A-0）

**问题**（issue #2 裁决）：

- `kernel/elf.c` 的 `g_win_lo/g_win_hi` 是文件级 static，由 `elf_set_window()` 设置；
  `proc_create_claim()` 的 `elf_set_window(base, base+win) -> elf_load -> elf_set_window(0,0)`
  之间不持锁。两核同时 exec 可交错成 A 设 -> B 设 -> A 校验，A 的段写入于是用 B 的窗口
  边界做检查。单核不可见（tick 不抢占内核态），SMP 可见。
- `kernel/syscall.c::do_exec` 的 `static char path[EXEC_ARG_MAX]` 同理：A 填入
  `"progA"` 后，B 在 `envelope_probe`/`stream_load`/`ramdisk_open` 期间可以改写它。

**修复**：

- `lo/hi` 进 `elf_view_t`（由 `win`/`win_size` 派生）；`user_range_ok/zero_user/read_u32/
  write_u32` 全部带 `const elf_view_t *`；`elf_set_window()` 与 `elf.h` 的声明删除，
  `process.c` 的三处调用删除。
- `do_exec()` 的 `path` 改栈上（256 B；最小 8 KiB 内核栈的 3%，该帧无递归）。
- `kernel/ramdisk.c` 的静态缓冲**未动**：它们已在 `fs_lock` 下（每个公开 API 入口取锁），
  exec 的文件读取本来就已经串行；改成 per-call 是拆掉一个已验证的设计。

**验收**：

- T0：`go build ./...`、`go vet ./...`、`go test ./... -count=1` 全绿；
- T1：11 个目标构建全部 `build ok`；
- T2：`rv32`/`rv32smp`/`arm` smoke 均 `SMOKE TEST OK`；`scripts/soak.py --cycles 3
  --targets rv32,rv32smp,arm` 3/3 PASS；
- 并发压力（`rv32smp`）：10 轮、每轮两个后台 `piperace 1 8 &` 同时跑，
  **20/20 `piperace: ok`**，无 `exec failed`/`not found`/panic。同路径的压力覆盖的是
  loader 边界（BUG-A）；不同路径的 BUG-B 由"per-call 栈缓冲"按构造消除，
  没有可以确定性注入的交错点，这一点如实记录。
- 真机（RP2040 SMP，2026-11-17，`7453bd6`）：10 轮、每轮两个后台
  `piperace 1 8 &`，**20/20 `piperace: ok`**；随后 10 轮 `dd`+`rm` bad=0，
  无 `exec failed`/`not found`/panic。
- 真机（RP2350 Hazard3 RV32 SMP，2026-11-17，`7453bd6`）：同样 10 轮并发 exec
  **20/20 ok**，10 轮 `dd`+`rm` bad=0，heartbeat UART/USB 6/6，`smpbench` 2.00x。
- 真机（RP2350 Cortex-M33 ARM SMP，2026-11-17，`7453bd6`）：UART0 上 10 轮并发
  exec **20/20 ok**，10 轮 `dd`+`rm` bad=0，heartbeat 6/6，`smpbench` 2.06x。
  USB CDC 长输出会截断，ARM 轮以 UART0 为准。
## 45. 2026-11-17 RP2040 SMP 回归：2350 review 修复在双核上的验证

本轮先在 `88ef705` 上跑常规 SMP 回归；随后把当前 HEAD `7453bd6`（A-0）
重新构建并刷入同一块 RP2040，补跑 §44 的并发 exec 压测。

在 `rp2040smp` 最终镜像（`build/rp2040smp.uf2`）上补跑
2350 review 涉及的锁、唤醒、信号、console、文件系统和 PIO 路径。

| 项目 | 实测 |
| --- | --- |
| CPU | `/proc/cpuinfo`：`cpus=2`，两个 Cortex-M0+ @125 MHz |
| PIO | `pio_accept.py --image rp2040smp --uf2 ...` **17/17** |
| `smpbench` | single 179 ms，dual 172 + 175 ms，**2.04x** |
| `smp -s 2 400` | worker 0 cpu1 1181 blocks；worker 1 cpu0 1182 blocks |
| `smp -t 4 2 300` | worker 0 cpu1 2378；worker 1 cpu0 2362 |
| `piperace 2 64` | 两对 64 KiB 发送/校验全部 `ok` |
| `deep 3` | 增长到 8 KiB + `journal intact` |
| `deep 6` / `deep 6 0 8` | 均在护栏处 `no room to grow it; killing` |
| `dd` + `rm` | **100 轮** `dd of=/x bs=512 count=1` + `rm`，bad=0（此前一轮 200 轮也 bad=0） |
| `reboot` 持久化 | 写 32 KiB → `reboot` → 回 shell 后 `dd if=/x` 仍 `pattern verified`；随后 `smpbench` 2.04x |
| `sleep 3000` + `^C` | 20/20 回到 `tos>`，无残留 sleep 任务 |
| heartbeat | UART COM19 **6/6**；USB CDC COM17 **6/6** |
| 路径解析 | `pwd` / `cd /bin` / `cd ..` / `ls ./bin` / `ls /bin/../bin` / `cat /proc/uptime` 正常 |

A-0 刷入 `7453bd6` 后另跑：10 轮、每轮两个后台 `piperace 1 8 &` 同时 exec，
**20/20 `piperace: ok`**，无 `exec failed`/panic；10 轮 `dd`+`rm` bad=0。

`prot` 四项在 RP2040 上仍然不存在：这块板没有 MPU/PMP，`board/rp2040` 默认
不打包 `/bin/prot`，所以不是“失败”，而是构建期不存在。日志：
`build/rp2040smp-review-1117.log`、`build/rp2040smp-dd100-1117.log`、
`build/heartbeat-rp2040smp-uart.log`、`build/heartbeat-rp2040smp-usb.log`、
`build/pio-rp2040smp-review.log`、`build/rp2040smp-a0-stress.log`。

## 46. 2026-11-17 LZ4TOS V1：flags 高字节版本（B-3）

**背景**：C2 要求格式版本化。V0 的 `0x0001` 没有版本字段；V1 是
`(1 << 8) | caps`，即 `0x0101`。兼容承诺是单向的：新内核读旧文件，旧内核不承诺读新文件。

**改动**：

- `kernel/lz4.h` / `kernel/lz4.c`：接受 V0（`0x0001`）与 V1（高字节 = 1，低字节 =
  capabilities，hint 位仍必须置）；其他版本直接拒绝，不猜。
- `tools/mklfs.c`：写 `0x0101`（`hdr[6]`/`hdr[7]` 分两字节写）。
- goc32 的 `internal/lz4tos` 仍写 V0（`hdr[6] = 1`）。内核继续接受它，正好留下旧分支的
  真实样本；改 goc32 留到它自己的发布节奏，不在这轮扩。

**验收**：

- T0 绿；11 目标构建通过；
- `build/ramdisk-rv32smp.bin` 里所有 `LZ4TOS` 头都是 `01 01`（前 6 处是实际文件）；
- QEMU `rv32`/`rv32smp`/`arm` smoke（`ps`、`piperace`、`deep 3`、`deep 6`、`mem`）通过
  ——走的是 V1 路径；
- 临时把 `LZ4_WRAP_VERSION` 改 0 重建 `rv32smp`：头部 `01 00`，smoke 通过（V0 路径），
  随后恢复成 1；
- 真机 **NOT RUN**，见 `OPEN-ITEMS.md` §2c。

## 47. 2026-11-17 B-1a：板级"硬件不存在"的用户程序移进 board.conf

**背景**：C1/B-1 要求板级事实只有一个来源。`Targets` 里的 `UserExclude` 同时承担了两件
不同的事：`rp2040Users` 是"这块板没有 MPU，`prot` 不可用"，`rpNoWifiUsers` 是"板子没有
WiFi 硬件"——都是硬件事实，却和 `configs` 里"本镜像不带某个程序"的可逆裁剪混在 Go 源码里。

**改动**：

- `board/<board>/board.conf` 增加 `[user] exclude`：RP2040 排除
  `wifiscan,wificonn,ping,net,dhcp,host,http,prot`；RP2350（ARM/RV32）排除前七项；
  C3/QEMU/PC 为空。
- `internal/build/boardconf.go` 解析该节；`ApplyConfig()` 的用户排除基线改从
  `BoardConfig` 取，`configs` 的 `[user] exclude` 仍在其上追加（两种语义不再混）。
- 删除 `Targets` 的 `UserExclude` 字段以及 `rp2040Users`/`rpNoWifiUsers` 两份 Go 列表。

**验收**：

- `go test ./internal/build` 新增 `TestBoardUserExcludes`：RP2040 含 `prot`、RP2350 不含，
  C3/QEMU/PC 为空；
- 用 `configs/rp2040.conf` 在改动前后两棵树各构建一次：
  `build/ramdisk-rp2040.bin` 的 SHA256 都是 `C4BE5C94...5479B94`，**字节相同**；
- T0、11 目标构建通过。

**剩余（B-1b）**：`Targets` 的 chip/arch、驱动目录、镜像默认值（heap/kstack/ramdisk 扇区）
仍在 Go；生成 `build/gen/board_config.h` 与把 `Targets` 完全从 conf 派生留到下一半。

## 48. 2026-11-17 B-1b：chip 表 + 生成 board_config.h + 启动交叉校验

**背景**：B-1a 把用户排除搬进了 `board.conf`。B-1b 处理编译器事实与生成物：`Targets`
里每块板重复写 triple/mcpu，板级事实在 Go 里还有一份。

**改动**：

- 新增 `internal/build/chip.go`：`Chip{Name, ISAs map[arch]{Triple, Machine}}`。
  RP2350 同时有 `arm` 与 `rv32` 两项，所以 `board.conf` 的 `chip = rp2350` 对
  `rp2350`/`rp2350rv` 都成立；`-march` 留在 target（`rv32` 与 `rv32nc` 是同一 hart 的
  不同镜像选择，不是芯片事实）。
- `LoadBoardConfig()` 的 `chip=` 改为查 `Chips`；`ensureBoardConfig()` 校验
  target 的 triple/mcpu 与 chip 一致，不一致直接拒绝构建。
- 每次构建写 `build/gen/board_config.h`：board/chip/variant、窗口三个数、
  `TOS_HAS_*` 外设位。生成物不入库。
- 新增 `kernel/board_check.c`：启动时比较生成值与 `layout.c` 的
  `PLAT_APP_GRAIN`/`PLAT_STACK_BYTES`/`PLAT_HEAP_GUARD`，不一致 `panic` 并打印两侧数字。

**验收**：

- `go test ./internal/build`：`TestTargetsMatchChipFacts`（12 个 target 的 triple/mcpu
  与 chip 表一致）、`TestBoardHeaderGeneration`（内容 + 两次生成字节一致）；
- 故意把 `board/qemu-virt/board.conf` 的 `guard` 改成 8k 重建 `rv32`，启动即
  `*** KERNEL PANIC *** board_config.h (qemu-virt) disagrees with layout.c:
  grain 65536/65536 stack 32768/32768 guard 8192/16384`；恢复后 smoke 通过；
- T0、11 目标 + x86 构建、`rv32`/`rv32smp`/`arm` smoke 通过。

**剩余（B-1c）**：`Targets` 仍手写 chip/arch、驱动目录与镜像默认值；下一步从
`board.conf` + `chip` 表派生，`Targets` 只保留"这块板有哪些镜像（单核/双核）"。

## 49. 2026-11-17 B-1c：Targets 只剩镜像选择

**背景**：B-1b 建立了 chip 表和生成头，但 `Targets` 仍逐条重复 triple/mcpu、flash 方式、
ramdisk 扇区、XIP 基址、驱动目录与默认 feature——同一事实在 Go 和 `board.conf` 各一份。

**改动**：

- `board.conf` 增加板级构建事实：`fs_backing`、`ramdisk_sectors`、
  `xip_flash_base`（仅 C3）、`drivers`、`features`。
- `Targets` 字面量只保留 `Name/Board/Arch/March/CPUs/HeapBytes/MaxProcs/KStack`。
- `Target.applyBoard()` 从 chip 表填 triple/`-mcpu`，从 `board.conf` 填其余；
  `ensureBoardConfig()` 在每次构建前调用；`TargetByName()` 供 menuconfig 这类没有
  Builder 的调用方使用（菜单测试因此仍能看到 rp2350 的 LCD 驱动）。
- 删除 `esp32c3Drivers`/`rp2040Drivers`/`rp2350Drivers`/`rp2350rvDrivers` 与三份
  feature 列表。

**验收**：

- `go test ./...`：`TestTargetsMatchChipFacts` 改为"先 enrich 再比对"，并检查
  `fs_backing`/`ramdisk_sectors` 已被 conf 填上；`internal/menu` 测试恢复通过；
- 12 目标构建 + `rv32/rv32smp/arm` smoke 通过；
- **字节相同**：`configs/rp2040.conf` 的 `ramdisk-rp2040.bin` 仍是
  `C4BE5C94...5479B94`；`configs/esp32c3.conf` 的 `esp32c3-full.bin` 仍是
  `9B5A1AFC...ACC386`（与 B-1b 的 5fae53b 构建一致）。

**剩余**：镜像清单（同一块板的单核/双核）仍是 `Targets` 字面量；它既不是 chip 事实
也不是 board 事实，若将来需要自动化，另行引入一份 targets 清单（B-1d）。

## 50. 2026-11-17 A-3 补刀：exec 真正按表分派；A-5/A-7 口径对齐

**背景**：复核指出 A-3 的接缝只是把 `envelope_probe(...)` 换成了
`lz4tos_exec.probe(...)`——结构体有了，`proc_create_claim()` 仍是单实例调用，
加一种格式仍要改控制流。同时 `ARCHITECTURE-NEXT` §7/§9 仍把 A-5/A-7 画在 Phase A，
与"推迟到 B-5/B-4"的共识不一致。

**改动**：

- `kernel/process.c`：`exec_formats[]` / `exec_image_formats[]` 两张以 NULL 结尾的
  表；容器按 `probe` 顺序尝试，成功者 break，`load` 也走同一个指针；镜像格式同理。
  代码里不再出现 `lz4tos_exec.` / `elf32_exec.` 的直接调用。
- `internal/build/execformat_test.go`：静态钉住"表 + 循环、无直接调用"，防止回退。
- `ARCHITECTURE-NEXT` §7 把 A-5/A-7 移出 Phase A 收口、§9 的对应行改为 B-7/B-4 目标。
- `OPEN-ITEMS` §2d（运行级 mock 未做）、§2e（推迟口径）。

**验收**：

- 11 目标构建通过（含 `rp2350smp`）；
- QEMU `rv32`/`rv32smp`/`arm` smoke（`ps`、`piperace`、`deep 3`、`hello`）通过；
- `go test ./internal/build` 含新的结构测试；
- **运行级 mock 没有做**：`OPEN-ITEMS` §2d 记录了它需要的开关与测试文件生成器。

## 51. 2026-11-17 B-2a：三块 RP 板共享 park 状态

**背景**：rp2040 / rp2350 / rp2350rv 各自维护五项 park 状态（请求号、ack、flag、
parked、owner）和两三条谓词，四处抄同一套不变式；A-4 已经给了内核侧
`plat_flash_exclusive_begin/end`，缺的是板级去重。

**改动**：

- 新增 `board/rp_park.h`：`struct rp_park_state`、`RP_PARK_STATE_INIT`、
  `rp_park_should_park()`、`rp_park_acked()`、`rp_park_release()`。
- 三块板改为一个 `static struct rp_park_state park = RP_PARK_STATE_INIT;`，
  删除十来个 `g_flash_park*` / `g_park_*` 全局；`board/` 加入内核 include 路径。
- `internal/build/rppark_test.go` 钉住"三块板都 include 共享头、无旧全局"。

**没有动的**：进入/退出序列（IRQ 屏蔽与恢复、`dmb`/`fence`、`sev`、超时恢复、
诊断相位）。它们和架构、RAM 函数段、调试输出耦合，QEMU 不跑 RP park，抽错会直接把
XIP 写死；等三块板能在台面上跑 flash soak 再抽（`OPEN-ITEMS` §2f）。

**验收**：

- 六个 RP 目标（单核 + SMP × 三块板）全部构建通过；11 目标 + x86 通过；
- `go test ./...` 含新增结构测试；QEMU `rv32/rv32smp/arm` smoke 通过；
- **真机 NOT RUN**：QEMU 只验证编译与调度路径，park 只在 RP flash 写时触发。

## 52. 2026-11-17 B-6 第一半：C7 接口 + loopback lower + `rselftest`

**背景**：C7 冻结的是形状。真 lower（P4 LP mailbox、C6 SPI 帧）还没有，但接口如果
等到那时候才写，mock、文档和调用点都来不及验证。

**改动**：

- `kernel/remote_ep.h/.c`：C7 形状落地——`send/recv`（任务上下文）、
  `poll/link_state`（任务或 tick 上下文，可碰 lower）、`remote_ep_irq()` 只置
  `pending`；liveness 是 `last_rx_tick` 属性，不是 `heartbeat()` 命令；容量由
  `remote_ep_get_caps()` 返回，不写成宏。
- 一个 loopback mock lower（4 帧 × 64 B，自旋锁保护，SMP 上两核同时 send/recv 也安全）：
  `SYS_REMOTE_TEST` 跑 send → recv 顺序、空队列返回、IRQ 只置 pending、`poll` 清
  pending 并更新链路。
- `include/tos.h` 追加 `SYS_REMOTE_TEST = 53`，`abi/syscalls.csv` 同步；用户侧
  `remote_selftest()` + `user/rselftest.c`。
- `TESTING.md` §4.1 的 smoke 命令加上 `rselftest`。

**范围说明**：`remote_ep_poll`/`remote_ep_irq` 目前**只由 selftest 驱动**——还没有真 lower，
也就没有 tick/ISR 挂载点。C7 的契约要求真 lower 接入时在 tick 里调用 `poll`、在 ISR 里
只调 `irq`；这半句等 B-6b。

**验收**：

- `rselftest: ok (loopback send/recv/link/poll)`：QEMU `rv32`/`rv32smp`/`arm` 三个
  目标与 **C3 真机**都通过；
- 11 目标 + x86 构建通过；T0 全绿；
- 真 lower 未实现，`OPEN-ITEMS` 没有新增阻塞（mock 不需要板子）。

## 53. 2026-11-17 A-5：mem_domain 接缝

**背景**：C4 要求内存域成为类型，而不是散落的 `PLAT_APP_*` 读取；P4 的 PSRAM 将来只能
作为数据域，不能被 `exec`。

**改动**：

- `kernel/mem_domain.h/.c`：`struct mem_domain {name, base, size, grain, flags}`，
  `mem_domain_init()` 从 `PLAT_APP_BASE/MAX/GRAIN` 填充唯一的 `DOMAIN_EXEC` 域；
  `mem_domain_exec()` 返回它。
- `win_alloc(p, dom, bytes)` 与 `win_largest_free(dom)` 改为吃域参数；分配器拒绝非
  `DOMAIN_EXEC` 的域，所以"PSRAM 不能执行"以后是代码约束。
- `proc_create_claim()` 的窗口尺寸/取整/失败信息改用 `dom->size`/`dom->grain`。
- `board_check.c` 启动时比对域与 `PLAT_APP_*`，不一致直接 panic。
- `kmain()` 在 `plat_init()` 之后、`process_init()` 之前 `mem_domain_init()`。

**验收**：

- 11 目标 + x86 构建；T0 全绿；
- QEMU `rv32`/`rv32smp`/`arm` smoke（`ps`/`piperace`/`deep 3`/`rselftest`）与
  `soak.py --cycles 3` 通过；
- **C3 真机**：`accept.py` 24/24、`rselftest` ok；
- 窗口几何未改：`win_alloc` 的 base/size/grain 与 `PLAT_APP_*` 相同（域是视图，不是
  第二个真相），`geometry_test` 与 `prot heap/stack` 路径未动。

## 55. 2026-11-17 B-8 小额收缩：heap 头 8 字节、ofile 用路径哈希

**背景**：review 的 B-8 还剩两处"省字节但不急"的项：`blk_t.pad[8]` 和
`ofile_t.path[64]`。

**改动**：

- `kernel/heap.c`：`blk_t` 去掉 8 字节 pad，头从 16 变成 8；`_Static_assert(sizeof(blk_t)
  == 8)` 守住。对齐不靠 pad：arena 16 对齐、大小按 8 取整、块前进 8+size，payload 自然
  8 字节对齐。
- `kernel/ramdisk.c`：`ofile_t.path[64]` 换成 `uint32_t path_hash`（FNV-1a）。
  `unlink_locked()` 比较哈希；碰撞的唯一方向是**误判"仍被打开"而拒绝删除**，不会误删，
  比继续留 64 字节/句柄更划算。

**验收**：

- 同配置（`target = rv32smp`）改前/改后：`free` 的 kernel 从 **705 712 → 705 488**
  （省 224 B），unused 对应增加；kernel heap 数字不变；
- T0、11 目标 + x86 构建；
- QEMU `rv32`/`rv32smp`/`arm` smoke 与 `soak.py --cycles 3` 通过；
- **C3 真机**：`accept.py` 24/24、soak 5 轮 `resets 0, errors 0`。

## 56. 2026-11-17 B-1c 漏迁修复（#8–#11）

**背景**：监督侧在 B-1c 之后实测到四个回归，全部由"把事实搬出 Go"引起，修法都不大：

- **#8 `tos doctor` 全 NOT FOUND**：B-1c 从 `Targets` 删除了 triple/mcpu，但 `doctor`
  仍读裸 `Targets[name]`，空 triple 让 `DetectToolchain` 落到 x86 路径。
- **#9 `chip` 不再与物理板校验**：B-1c 删掉了旧的 target↔chip 校验后，只剩"chip 表里
  有这个键"，把 rp2040 写成 `chip = rp2350` 会安静产出 M33 镜像。
- **#10 `WindowGeometry()` 仍是硬编码 switch**：`board.conf` 的窗口三项没有写回
  `Target`，新板只改 conf/layout.c 会在构建期放行、运行时才被 `exec()` 拒绝。
- **#11 缺字段报 `<nil>`**：`parseSize` 对缺键返回 `(0,nil)`，`LoadBoardConfig` 把它
  打印成 `[window] grain: <nil>`。

**改动**：

- `doctor` 改用 `build.TargetByName(name)`（含 QEMU 循环）。
- 新增 `boardChips` 策略表：每块板允许的物理 chip 集合；`rp2350rv` 与 `rp2350` 共用
  rp2350（两种 ISA），其余一对一。`LoadBoardConfig` 对不匹配的 `chip =` 构建期报错。
- `Target` 增加 `winGrain/winStack/winGuard`，由 `applyBoard()` 从 `board.conf` 填充；
  `WindowGeometry()` 只返回它们，不再按板名 switch。
- `geometry_test.go` 改为遍历 `board/*/layout.c`（不再手写四块板），并用
  `ensureBoardConfig()` 补齐后的 target 比较 conf/layout/Go 三方。
- `LoadBoardConfig` 区分缺键与非法值：`missing [window] grain` vs
  `invalid [window] grain "xyz"`。

**验收**：

- `tos doctor`：x86/rv32/arm/rp2040/rp2350/rp2350rv/rp2350rvsmp/esp32c3 全部显示
  工具链，`NOT FOUND` 计数 0；
- 新增负例：`board/rp2040` + `chip = rp2350` 被拒；`rp2350rv` + `chip = rp2350` 通过；
- 新增负例：缺 `[window] grain` 的错误含 `missing [window] grain` 且不含 `<nil>`；
- T0、11 目标 + x86 构建、QEMU smoke/soak 通过；**C3 镜像与修复前 b26458d 字节相同**
  （构建侧改动不改内核产物）。

## 57. 2026-11-17 RP2350 真机验收：B-3 V1 与 B-2a park（关闭 #3/#4）

**证据卡**：

- `docs/acceptance/2026-11-17-b2a-b3-rp2350-a16513b.md`
- `docs/acceptance/2026-11-17-head63f336a-rp2350-63f336a.md`

**B-3 LZ4TOS V1（#3）**：ATK-DNRP2350AM 上 `rp2350smp`（Cortex-M33）与
`rp2350rvsmp`（Hazard3）都从 V1 镜像启动到 shell，heartbeat 6/6，`hello` 正常，
`ls /bin` 有内容。C3 之前已由实现侧测过（accept 24/24、soak 0 错误）。格式代码自
`d0a3cee` 未再改动。RP2040 按新口径不作为关闭依据。

**B-2a park 共享状态（#4）**：

```text
ARM  1000x dd/rm: rounds=1000 bad=0 timeouts=0 restarts=0
RV32 1000x dd/rm: rounds=1000 bad=0 timeouts=0 restarts=0
reboot persistence: 32768 bytes pattern verified on both
```

两个镜像都没有 `[flash] park timeout`，没有复位；park 状态代码自 `20004a5` 未再改动。
RP2040 的 park 证据拆到专项 #13，等板主排期。

**一个未关闭的观察**：工作线程的构建机上 `-target x86` 报
`kernel image 93756 > bootloader 92160`；本机同一提交构建成功（`tinyos.img` 390 KiB）。
x86 本来就不在 CI/发行工具链（`OPEN-ITEMS.md` §5），这里只记录差异，不在本轮处理。

## 58. 2026-11-17 B-4a：ST7789 协议上移成一份 upper（`lcd_proto.h`）

**问题**：`drivers/display/st7789/rp2350/lcd_st7789.c` 与 `.../rp2350rv/lcd_st7789.c`
各自带着一份**逐字相同**的复位/唤醒时序、厂商初始化表、`MADCTL`/`COLMOD`、地址窗口。
两块屏是同一块 ATK 面板，两份代码只是因为一个跑 Cortex-M33、一个跑 Hazard3。改一次
参数要改两处，漏一处就是"ARM 上颜色不对、RV32 上正常"这种最难查的差异。

**做法**：把"面板说的话"抽成 upper——`drivers/display/st7789/lcd_proto.h`：
`lcd_proto_panel_init()`（SWRESET/SLPOUT/init 表/INVER/DISPON）、`lcd_proto_window()`
（CASET/RASET/RAMWR）、`lcd_proto_cmd_data()`。端口只提供 lower 三件事：

```c
struct lcd_proto_ops { void (*cmd)(uint8_t); void (*data)(const uint8_t *, uint32_t);
                       void (*delay_ms)(uint32_t); };
```

CS/DC、SPI 字节、DMA kick/sync、毫秒延时仍是端口的（ARM 轮询 SysTick 下计数器，
RV32 轮询 TIMER0，两者本来就不能合并）。两个端口都只留 bus bring-up + `proto_ops`。

**与 A-7 草案的差异**：草案写的是
`struct lcd_lowops {init, write_cmd, write_data, fill_rect, sync, delay_ms}`。
`fill_rect`/`sync` 描述的是**总线与 DMA**，不是面板；放进 upper 会逼每个 lower（将来
P4、新板）接受同一套 DMA 策略，而 DMA 恰恰是各板差异最大的地方。所以先只抽协议层，
渲染（字模、行缓存、扫描、`fill_rect`）留在 lower——那是 B-4b。

**等价性**：搬之前确认两个端口的 init/window 文本相同；搬之后同一棵树前后各构建一次，
按 ELF 段比较：`.text` `rp2350smp` 70840→70864（+24 B）、`rp2350rvsmp` 79068→79100
（+32 B），ELF 总长与 `.uf2` 块数不变。差值就是 ops 表的一次间接调用，命令顺序、参数、
延时数值未变。

**防回退**：`internal/build/lcdproto_test.go` 要求两个端口 include 共享头、调用
`lcd_proto_panel_init`/`lcd_proto_window`，并且全树只有一份 `pvgam[]` init 表。反向
验证过（往端口塞一行 `pvgam[]` 立即 FAIL）。

**证据**：`docs/acceptance/2026-11-17-b4a-lcd-proto-968b246.md`（`968b246`），T0/T1/T2
PASS（11 目标 + QEMU arm/rv32/rv32smp），**T3/T4 NOT RUN**——屏要人看，跟踪 issue #15，
`OPEN-ITEMS` §2e。

**B-4b 待做**：`font5x7.h` 两份字节相同；`draw_char`/`fill_rect`/行扫描仍是两份。
等有真机显示回归手段再动，避免一次改"接缝"和"像素"两件事。

**另一处口径修正**：`HISTORY` §57 里写的 RP2040 park 专项 #13 与 #12 重复，已关闭并
统一指向 #12（`OPEN-ITEMS` §2g）。

## 59. 2026-11-17 fs_ro 构建被打断（issue #14）：`hash_path` 回到无条件定义

**现象**：`fs_ro = true` 的内核编译失败——`kernel/ramdisk.c:637` 调用 `hash_path()`，
而 `hash_path()` 的定义落在 `#ifndef TOS_LFS_RO` 块里。B-8（`f4bafc0`）把
`ofile_t.path[64]` 换成 `path_hash` 时，`open_with()` 在新的 `#ifndef` 块**之后**，
helper 却跟着 `unlink_locked()` 一起留在了块内。

**为什么一直绿**：`fs_ro` 是 `configs/*.conf` 的公开选项（`config.go` 的
`parseOnOff(s["fs_ro"])`），但**没有一个默认 config 开它**。T0/T1 只构建默认配置，
B-8 的 C3/真机验收也走默认配置，所以编译错误只存在于"别人真的想用只读镜像"的时候。

**修法**：把 `hash_path()` 移到保护块外无条件定义；`unlink_locked()`（唯一的读者）仍是
读写专属。另一条路——把 637 行的赋值包进 `#ifndef TOS_LFS_RO`——被否掉：只读镜像照样
`open()`，句柄应该带着和读写镜像一样的 `path_hash` 不变量，而不是让 `ofile_t` 的含义
随构建选项漂移。碰撞方向没变：哈希只用于"同名就当同一个文件、拒绝删除"，最坏是假拒绝。

**等价性**：读写路径产物逐字节相同（`rp2350smp`：`.text` 70864 / `.data` 584 /
`.bss` 55520，前后一致），所以这条不需要真机。`fs_ro = true` 的 x86、`rp2350smp`、
`esp32c3` 三个构建通过。

**防回退**：`internal/build/fsro_test.go` 不需要编译器——它只保留 `-DTOS_LFS_RO`
构建会看到的行，若这些行调用了"只在读写块里定义"的函数就 FAIL。对旧 `ramdisk.c`
立刻报 `hash_path is defined only when !TOS_LFS_RO but used by a read-only build`。

**流程补丁**：`TESTING.md` §3 明确 `fs_ro = true` 也算一个 T1 目标——碰
`kernel/ramdisk.c`、`TOS_LFS_RO` 或"某段代码在 `#ifdef` 块里外"的边界时必须跑一次。
这比给 CI 加一条构建便宜，也比"下次记得"可靠。

**已知未修**：`stat_locked()` 注释里的 `*size/*type` 触发 `-Wcomment`，是旧问题，
按 issue 边界另记，不混进本次提交。

**证据**：`docs/acceptance/2026-11-17-fsro-ramdisk-a271253.md`（`a271253`）。

## 60. 2026-11-17 x86 在发行版工具链上构建并启动（OPEN-ITEMS §5 关闭）

**症状**：CI 与对方的机器上 `-target x86` 直接失败，`ld.lld: error: relocation R_386_16
cannot be used against local symbol`，所有报错都指向 `build/boot/stage1.o`。本机 MSYS2
一直能构建，所以这条挂了很久没人推动。

**第一段根因：链接被 clang 转交给 gcc。** 发行版 clang 18 没有自己的 i386-elf 链接器，
`-fuse-ld=lld` 只是被塞进 `/usr/bin/gcc` 的命令行，真正决定 PIE 的是 gcc 自己的发行版
默认 `-pie`。而 `-no-pie` 是 clang 的车夫参数，clang 不会转给 gcc（`clang -###` 的输出里
看得一清二楚）。于是链接变成 static PIE，ld.lld 的 i386 后端按 PIE 规则拒绝引导扇区的
16 位绝对重定位——引导扇区是实模式代码，这条规则与它无关。

修法不是加链接器开关，而是**不走 clang**：x86 的 `LD` 改成裸 `ld.lld -m elf_i386`，
和 arm/rv32 一样。链接辅助函数在裸链接器下本来就不加 `-Wl,` 前缀，所以其余不用动。
本地验证：换之前/之后 `tinyos.img` 与 `stage1.bin` **逐字节相同**，说明只改了链接方式。

**第二段：预算。** 链接好了以后，发行版 clang 18 产出 94012 字节内核，引导扇区只读
180 扇区（92160）——这正是对方报过、我在 `HISTORY` §57 里记成"观察"的那条。本机
clang 23 更小，所以一直没踩到。预算抬到 200 扇区（100 KiB），littlefs 从 LBA 181 移到
201；`boot/stage1.S`、`internal/build`、`board/pc/layout.c` 三处一起改，构建期会去源码里
读一遍交叉校验，漏改一处就构建失败。

**为什么值得做**：x86 是唯一能在没有板子的情况下跑完整内核的"临时真机"——它是真的
有 ATA、键盘、定时器、分页。它长期不能构建，等于丢了一台免费的回归机器。

**覆盖**：x86 进了 CI 的 `qemu smoke` job（构建 + 启动 + `ps`/`ls`/`piperace`/`prot stack`/
`deep 3`/`rselftest`），但仍不进 Release 资产——发布物是 `.uf2`/`.bin`，原始磁盘镜像
没有打包路径。想发再说。

**证据**：`docs/acceptance/2026-11-17-x86-ci-b2db294.md`（`b2db294`）；CI run
`44015548419` 的 `qemu smoke` job 里 `qemu-system-i386` 起机并 `SMOKE TEST OK`。

**过程记录**：为了拿到真实诊断，先加了 `workflow_dispatch` 的 `x86-probe.yml`（手工触发、
不影响 push），两轮后带着日志定位到 gcc 转发与内核预算，再把它删掉——诊断工作流只该
活到问题解决为止。

## 61. 2026-11-17 OPEN-ITEMS 清理：§4 与 §5 移进 HISTORY

待办清单的规矩是"只放现在还开着的"，但 §4 与 §5 的结论早就落地，条目却一直留着，
读的人会以为还要改代码。两个条目已从 `OPEN-ITEMS.md` 删除（`bb4bde7`），结论在这里：

- **§4 构建期窗口几何**：11-16 先改成 4K/4K/4K（`59a09e5`，见 §38 的 C-3：
  `WindowGeometry()`、`msh` 的 `TOS_WINDOW(16 KiB)`、`TOS_APP_GRAIN`、
  `geometry_test.go`）；11-17 B-1c 漏迁修复（`81411d4`，见 §56 / #10）又删掉按板名
  switch，改为从 `board.conf` 派生。清单里那段"修法两行"已经没有任何指向。
- **§5 x86 在发行版工具链上构建**：结论见 §60（`7948a37` 换裸 `ld.lld`、`4047f73`
  内核预算 100 KiB、`b2db294` 进 CI smoke）。清单里"三条路"的旧建议随之作废。

顺带核对，未动：§2（PIO 目视）与 §2b（A-0 真机）标题上已写"已关闭/已验"，正文还占着
位置；它们的结论分别在 §43 与 §44–§45，**本轮不搬**，避免一次改两个仓库都在读的文件
（#20 的边界也这么写）。要收就单独一次提交。

## 63. 2026-11-17 A-2 收尾：goc32 的 syscall 快照（#19）

**问题**：§3.1 要求 goc32 入库一份 TinyOS syscall 快照，作为它**自己的输入**——goc32
不能读 TinyOS 工作区，否则"发布 goc32"就依赖另一个仓库的当前状态。核对下来，TinyOS 侧
的 `abi/syscalls.csv` 与 `abi_test.go`（比对 `tos_abi.h` ↔ CSV）都在，goc32 侧没有这份
快照；`goc32/internal/ir/syscalls.go` 是 Linux ABI 表，跟这个无关。

**做法**（`a02fe47` + goc32 `d3b6cd0`）：

- `scripts/syscalls-snapshot.py` 是唯一写入者：逐字节复制 `abi/syscalls.csv`，头部写
  `tinyos_commit`（生成时的 HEAD）与 `tinyos_csv_sha256`（正文哈希）。
- **校验分两半**，因为失败方式不同：
  - goc32 侧的 `abi/snapshot_test.go` 只读自己的文件：正文哈希必须等于记录值、值必须
    严格递增（"只追加"这条承诺的机器版）、`SYS_EXIT` 必须还是 0；
  - TinyOS 侧的 `internal/build/syscallsnapshot_test.go` 比对快照正文与
    `abi/syscalls.csv` 的字节、比对哈希，并在不一致时把重新生成的命令打出来。
- CI 的 `checks` job 现在会取 goc32 子模块（`.gitmodules` 是 ssh URL，runner 用不了，
  所以那一条命令把 `git@github.com:` 重写成 `https://`）。少了这一步，测试在 CI 里会
  静默 skip——而跳过闸门等于没有闸门。

**一个刻意的让步**：`tinyos_commit` 只做溯源，不参与相等比较。快照是在那次提交**之后**
才入库的，要求它等于"最后一次改 CSV 的提交"会制造先有鸡还是先有蛋；内容与哈希才是
真正的判据，测试只额外要求这个 sha 在本仓库里是一个真实 commit。

**反向验证**：往 `abi/syscalls.csv` 塞一行 `SYS_FAKE,54` 之后，TinyOS 侧的测试同时报
"行数不同"与"哈希不同"；在 goc32 里把 `SYS_WRITE` 改成 2，`snapshot_test.go` 同时报
哈希不符与"值不再递增"。两边都不是只看前缀。

**证据**：`docs/acceptance/2026-11-17-a2-goc32-snapshot-a02fe47.md`；goc32 的
`go build/test/vet`、`internal/native32` 测试与 `go run . ../user/hello.c` 单文件编译
均通过（`goc32-hello.tos` 1242 B）。

## 64. 2026-11-17 B-4a LCD 真机目视确认（issue #15 关闭）

§2e 留下的"屏幕没亮过"现在有人的眼睛作数了。板子持有者在 ATK-DNRP2350AM 上
分别刷了 `rp2350smp`（Cortex-M33）与 `rp2350rvsmp`（Hazard3）的当前 `main` 镜像
（`0751f9d`），用 `flash.py --boot-uart COM14` 切 BOOTSEL，逐项目视确认：

- 开机 banner 与 `tos>` prompt 可见、可交互（心跳 6/6 同时在两块板通过）；
- 静态蓝底 + 左上角 `LCD OK` + 背光：方向/颜色/反色与改动前一致；
- `screen mirror on` + `ls /bin` 多行输出无撕裂、无错位（DMA 相位）；
- 背光开关正常。

两块板都正常，没有刷 `b57f89f` 做 A/B——方向与颜色既然与已知表现一致，
就按 issue #15「效果变了才刷基线」的约定跳过对比。目视结论由板子持有者给出，
串口命令只作指令记录，不替代肉眼。证据：
`docs/acceptance/2026-11-17-lcd-visual-0751f9d-rp2350.md`。#15 据此关闭。

## 65. 2026-11-17 测试线程的 soak 1/3：harness 的等待窗口，不是内核回归

对方的 RP2350 复核卡（`167db55`、`0751f9d`）都有一个共性：T2 的
`scripts/soak.py` 在**他们那台机器**上 1/3，本机 3/3；同一份 `rv32smp` 镜像逐字节
相同（`51DA5C33…`）、基线 `87f5bf6` 也过过 3/3。这排除了代码回归，剩下的解释只有一个：
窗口按快主机调的，慢主机上 `piperace` 还没跑到提示符，下一串命令已经发进去了。

两个原因，都在 harness：

1. **`waitFor()` 到点就放弃**，哪怕字节还在源源不断到来。于是一台"慢但健康"的 guest 被
   掐断，下一条命令的回显落在上一条输出中间——soak 解析 `free` 时看到的就是"丢命令输出"。
   现在：**只要还有新字节，截止时间就往后滑**，但最多滑到三倍窗口，避免一个永不回提示
   符的 guest 把测试挂死。
2. **`piperace` 推 64 KiB 的整段时间不发一个字节**，所以"有进展"根本看不见。soak 的
   `--commandwait-ms` 默认 1500 → 4000。这条不花时间：正常的命令一看到提示符就返回，
   4000 只对真正慢的命令生效。

`cmd/tostest/serial_test.go` 用 `net.Pipe` 钉住三种行为：稳定输出会延长等待、静默仍按时
失败、永不停的输出在三倍窗口处收手。把"滑动"那段删掉，第一条在 200 ms 就失败——正是
这个 bug。

**为什么不改内核**：`free` 的前后数字在慢主机上也是稳定的（他们的卡里 `tasks` 数值与
本机一致），失败只发生在解析阶段。修内核等于给一个不存在的问题加代码。

## 67. 2026-11-17 B-2b 前半：park 握手顺序共享，循环仍分板（#17）

**共享的是顺序，不是循环。** 三块板各自手写同一套握手：新代号 → 归属 → 屏障 → flag，
被挂起的一侧每轮重新发布 ack。这两条恰好是历史两个 bug 的所在——ack 只发一次
（`dd: write error at block 0 (-1)`，§35）与代号错配。现在它们在 `board/rp_park.h` 里各
只有一份：`rp_park_begin()` 与 `rp_park_ack()`，屏障按架构拼写（ARM `dmb`、RISC-V
`fence rw, rw`）。

**循环没有动**，因为它们已经分叉，而且分叉的地方都是安全性取舍：rp2040 的 park 循环不
喂狗、没有"core1 不许回来"（那台没有 BOOTSEL 前的 ROM 跳转路径），rp2350 与 rp2350rv
的诊断变量组不同，RISC-V 的"唤醒"是一条编译器绊线而不是 `sev`。把循环合并意味着在
XIP 关键路径上引入回调钩子——这件事需要台面时间，不是桌面改动（issue #17 保持打开）。

**等价性**：六个目标的 `platform.o` 对比，SMP 的差异只落在被改的两处
（`.text.plat_flash_exclusive_begin`，rp2350smp 上 164 → 168 B；以及内联了
`rom_stop_other_core` 的 `rom_enter_bootsel`）。`rp_flash_park_loop` 与
`plat_flash_park_poll` 逐字节相同；三个单核目标整份对象相同。变的是屏障之前几条 store
的排序，屏障与 store 的相对位置没变。

**把规则变成可执行的**：`internal/build/testdata/rppark_model.c` 用 host 编译器把
`rp_park.h` 编进来，模拟两核跑 15 条断言（一次握手、过期 ack、连续两代且挂起侧仍在循环、
手写一个过期 ack 值）。把 `rp_park_ack()` 改回"只发一次"，三条断言立刻失败——正是 §35
记录的那个缺陷。这条测试只在桌面跑，不替代 1000 轮 soak。

**证据**：`docs/acceptance/2026-11-17-b2b-park-ordering-1120aac.md`（`1120aac`）；
T0/T1（12 目标 + fs_ro）/T2（smoke 4 + soak 3/3）通过。T3 归 #17 的双端 soak。

**一个未解释的 CI 抖动**：同一次 push（`44043886856`）首跑时 `qemu smoke (rv32)` 与
`(rv32smp)` 报「shell prompt never appeared」，transcript 停在 `TinyOS shell (pid 1).`
之后；`gh run rerun --failed` 同一提交 13 个 job 全绿。两个 job 的 kernel 与上一轮全绿的
提交相比没有变化，失败时 banner 已打印，说明 guest 活着、卡在 msh 打印提示符之前。只出现
一次，本地未复现，记在这里而不是当成已修。

## 69. 2026-11-17 soak 这条线收口：复核机 3/3（`a8d55b7`）

`3dae711` + `a8d55b7` 之后，复核线程在同一台机器上重跑
`python scripts/soak.py --cycles 3 --targets rv32,rv32smp,arm`：**3/3 PASS**，日志里没有
`smoke: no prompt after ...` 行（卡片 `docs/acceptance/2026-11-17-soak-verify-fd3f079.md`）。

他们补的旁证正好回答了"是不是某个端口的问题"：

- 在 `a8d55b7` 之前用旧 harness 重跑两次是 1/3 和 2/3，**失败的 target 会变**
  （一次 rv32smp、一次 rv32，arm 始终 PASS）；
- 同一份内核 ELF（rv32smp `51DA5C33…`）在本机与复核机成败不同。

所以结论是"慢主机上的静默命令超时"，不是代码回归。§65 里那句"没在对方那台机器上复测"
到这里补齐；`HISTORY` 不改旧记录，补记在此。

同一轮他们还顺手确认了 `cat /proc/execfmt`（rp2350rvsmp）：`lz4tos 1` 与 `elf32 1`
两份注册都在，与 `075a90c` 一致——B-3 第二节的 `/proc` 面在真机上可达。

## 70. 2026-11-17 B-2b 收尾：park 进入/退出序列也共享（#17 关闭）

§67 把**握手顺序**（`rp_park_begin/ack`）收进 `board/rp_park.h`，循环仍分板，留给台面。
这一轮把循环也收进去： `RP_PARK_OWNER_TAKE`（取 flash 的一侧）与
`RP_PARK_PARKED_LOOP`（挂起的一侧）现在是两份宏，三块板只保留芯片/策略差异。

**为什么是宏不是函数**：parked loop 在 XIP 关闭时从 SRAM 执行，必须展开进调用者的
`.data.ramfunc`/`.data.flash_ram`；函数指针 hook 会回调进 flash，正是要避免的总线错误。
板级在 include 前只定义 watchdog 节奏、`g_core1_stopped`、诊断与 timeout 提示；屏障、
唤醒、IRQ 屏蔽按 ARM/RV32 在头文件里选。

**等价性**：三块板的 `.data` 段（RAM 中的 park loop + 内联进 `plat_block_erase/write`
的 owner）与改前**逐字节相同**，`rp_flash_park_loop` 与 `plat_flash_park_poll` 反汇编
相同，符号名 793 个一致。`.text` 小 10–12 字节，差异落在地址常量/布局，不在 park 代码。
`rppark_test.go` 改成钉住共享宏（`RP_PARK_OWNER_TAKE(&park` / `RP_PARK_PARKED_LOOP(&park`），
并确认 `rp_park.h` 里才有 `rp_park_begin/ack`——守卫更严了，不是放宽。

**真机**：ATK-DNRP2350AM 两镜像各跑 1000 轮 `dd`+`rm`，`bad=0 timeouts=0 restarts=0`，
32 KiB 回读 pattern verified，`smpbench` 2.02x / 1.99x；T2 soak 3/3。RP2040 无板，
按 AGENTS.md 不作关闭依据（其 RAM 段对象级相同）。证据：
`docs/acceptance/2026-11-17-b2b-park-merge-rp2350.md`（`73b7914`）。§67 里“循环仍分板”
的悬置到此结清，#17 关闭。

## 71. 2026-11-17 RP2040 专项验收（#12 关闭）

RP2040 无自动 BOOTSEL（CH343 的 DTR/RTS 未接复位），它不是任何其它 issue 的关闭依据，
证据集中在本条。板子就位后按 OPEN-ITEMS §2g 的四条判据一次跑完（镜像 `2be39bd`，
`rp2040smp`，UART0 COM19，BOOTSEL 盘 F:）：

1. **启动**：banner + `[smp] 2 of 2 CPU(s) online` + `flash writes enabled` + shell；
   heartbeat **6/6**（hello、`ls /bin`、wfile/cat/rm、crash 故障隔离）。
2. **park 1000 轮**：`dd of=/x bs=512 count=1` + `rm /x` × 1000，`bad=0 timeouts=0
   restarts=0`（497.7 s），无 `[flash] park timeout`、无复位；32 KiB 回读 pattern
   verified；之后 heartbeat 仍 6/6。这一轮同时给 B-2b 的 park 序列共享补上了 RP2040
   真机证据（之前只有对象级等价）。
3. **持久化**：写 `/keep` → `reboot`（TinyOS banner 重现）→ 回读 pattern verified。
4. **goc32 V0 `.tos`（可选）**：`goc32 -target rp2040` 产出 V0 `LZ4TOS`（hdr[6]=1），
   经 `tosput-cli` 上传（crc32 verified）后在板上执行，打印 `hello from ring 3!`。
   顺带确认：默认 `-target rv32` 的产物会被内核正确解开 V0 信封、仅在 ELF machine 处
   拒绝（rv32 vs arm），即 V0 容器仍被接受。

**结论**：四条判据全部通过，#12 关闭，OPEN-ITEMS §2g 移入本条。RP2040 仍不进自动回归
矩阵（无自动 BOOTSEL），需要时再由板主人工安排。证据：
`docs/acceptance/2026-11-17-rp2040-accept-2be39bd.md`。

## 73. 2026-11-17 板组合（`base =`）与 `board/pico2`（#7 的 B1/B2）

**动机**：Pico 2 与 ATK 板是同一颗 RP2350，差别只在板级：LED 在 GP25 且**高电平点亮**
（ATK 是 GP3 低电平）、没有屏、没有 TF 槽、没有用户按键。`ARCHITECTURE-NEXT` 的 C1
把“同一 chip 多块板”列成了 variant 的验收点，而在此之前 `variant` 只是一个字符串，改它
不改变任何行为。

**做法**（`b6be508`）：

```ini
[board]
base = rp2350          # 复用该板目录的 platform.c / layout.c / ld / PICOBIN
```

构建规则只有一条：**variant 目录里同名文件遮蔽 base 的文件**，且 variant 的 include
目录排在 base 和 `arch/<arch>` 之前。于是 `board/pico2/` 只有一个新的 C 文件——
`board_data.c`（设备表），没有第二份 `platform.c`，内核零改动。

为了做到这一点，`board/rp2350/board_devs.c` 里 LED/按键的实现被改成**读设备表**：极性来自
表里的 `TOS_DEV_ACTIVE_LOW`，引脚来自行里的 `pin`。这样“高电平点亮的 LED”是一行数据，
不是一条代码路径——这也是 pico2 能只写 40 行数据的原因。

顺带拆掉两处按板名硬编码的清单：TinyUSB 的 include 路径和 UF2 打包器的 switch 现在跟
**chip**（rp2040/rp2350）走，而不是跟板名走。新板落在同一颗硅上时，这两处不需要再改。

**产物**：`rp2350pico2`（单核，故意的——它是 bring-up 探针，SMP 会把早期 fault 搅浑）：
`build/rp2350pico2.uf2` 1,769,984 B，`build-config` 里 board=pico2、chip=rp2350。

**没有证的**：

- **Pico 2 没有上板**：`PC=0xeffffffe` 的 A 轨一点没动，这张卡只证明“同一 chip 的第二块板
  可以零内核改动地构建出来”；
- **ATK 的 LED/按键路径改了实现**（表驱动），`.text`/`.data` 哈希变化、尺寸不变
  （197540/143972 与改前相同），需要一次真机 heartbeat + LED/按键冒烟；
- `rp2350rv` 仍保留自己那份 `board_devs.c`（它的 `platform.c` 是 RISC-V，走不了
  `base =`），所以两份板文件在结构上暂时不对等——记在这里，不假装已经统一。

## 74. 2026-11-17 B-1d：镜像清单变成数据（`targets/*.conf`）

**问题**：13 个目标原本是 `internal/build/build.go` 里的一个 Go 字面量。加
`rp2350pico2` 就必须改 Go——这正是 C1 说的“新板要改代码”。板的事实已经在
`board.conf`，芯片的事实已经在 chip 表，只剩下“有哪些镜像、每个镜像什么堆/进程数”
这一层还是代码。

**做法**（`45fc869`）：

```ini
# targets/rp2350smp.conf
[target]
name = rp2350smp
board = rp2350
arch = arm
cpus = 2
heap = 60k
```

- `Targets` 仍是 map（build/doctor/menu/测试都当查找表用），内容改为 init 时从
  `targets/*.conf` 读；**全有或全无**——半张表会让菜单和 CI 悄悄少几个镜像；
- 字面量里那些“为什么是 60 KiB / 为什么 8 个进程”的注释没有丢，搬进
  `targets/README.md` 与各文件头；
- **`boardChips` 删除**：board.conf 自己声明 chip；variant 必须与 base 同 chip，
  目标的 ISA 必须在该 chip 的 ISAs 里（两条都有测试）。原来那个“板目录只允许某颗芯片”
  的白名单，抓的是新板 conf 写错芯片——这类错误现在会在几秒内编译失败，因为板级
  platform 代码用的是该移植端的头文件；
- **UF2/镜像格式 switch 改为按 `(chip, arch)` 分派**，不再按板名；没有格式的组合直接报错，
  而不是静默不产出。

**验证**：13 个目标全部构建，且各自的 `build-config.txt` 与字面量时代**逐字节相同**
（对照文件保存在本地 `build/goc32probe/b1d/`）。新增 `targets_test.go` 钉住 13 组
`name/board/arch/march/cpus/heap`、每个 board 可解析、每个 ISA 在芯片上存在。

**下一步（未做）**：把 `board/rp2350` 拆成 `board/rp2350-generic` + `board/atk-dnr2350am`，
`board/rp2350rv` 拆成 `board/rp2350rv-generic` + `board/atk-dnr2350am-rv32`，pico2 的
`base` 改指 generic。两个已知约束：`layout.c` 的 `PLAT_LFS_*` 无条件被 ramdisk 引用，
所以 generic 的 embedded 形态需要 `#if TOS_HAS_FLASH` 分支；RV32 的 generic 要自带
`platform.c`/`kernel.ld`/`image_def.S`，只能从 ARM generic 继承 `board_devs.c` 这类
与 ISA 无关的文件。

## 75. 2026-11-18 镜像按板名命名，产物加 `tinyos-` 前缀

**背景**：`rp2350smp`、`rp2040` 这些名字是芯片名，但同一颗芯片上有多块板——
ATK-DNRP2350AM 一直占着 `rp2350smp`，Pico 2 只能叫 `rp2350pico2`，而 RP2040 的
`rp2040` 又同时是 chip 名和 Pico 板名。MicroPython 的约定正好相反：板名带厂商
（`RPI_PICO2`），产物带项目（`micropython-rpi_pico2-....uf2`）。

**改动**（`e52ad7d`）：

- 板目录：`board/rp2040` → `board/rpi-pico`，`board/pico2` → `board/rpi-pico2`。
- 目标名：`rp2040`/`rp2040smp` → `rpi-pico`/`rpi-pico-smp`；
  `rp2350`/`rp2350smp`/`rp2350rv`/`rp2350rvsmp` →
  `atk-dnr2350am`/`atk-dnr2350am-smp`/`atk-dnr2350am-rv32`/`atk-dnr2350am-rv32-smp`；
  `rp2350pico2` → `rpi-pico2`。**不加 alias**：旧名直接 `unknown target`，让旧脚本
  显式失败，而不是悄悄编出另一块板的镜像。
- 产物：`build/tinyos-<target>.uf2`、`build/tinyos-<target>.bin`、
  `build/tinyos-ramdisk-<target>.bin`；`kernel-<target>.elf`、`build/build-config.txt`
  等中间件保持原名——前缀是给“人会拿去烧写的文件”的。
- configs：`configs/rp2040.conf` → `configs/rpi-pico.conf`；两个 kthreads 配置同步改名。
- 脚本、CI 矩阵、文档里的 `--target/--uf2/--image` 全部改到新名。

**踩到的坑**：第一遍批量替换把 **chip 名**也当成了板名——`chip == "rp2040"` 变成
`"rpi-pico"`，`#include "rp2350rv_memmap.h"` 变成不存在的
`atk-dnr2350am-rv32_memmap.h`。后者会直接打断 RV32 编译；前者让 ATK 丢掉
`TOS_ARM_MPU_V8`/`TOS_SYSCALL_TRACE` 等 flag，重新出现
`[mpu] window needs 5+5 blocks (budget 7)` → pid1 被杀的重启循环（与 §74 结尾那次
回归同一个症状）。现已按事实恢复：chip 仍叫 `rp2040`/`rp2350`，flag 仍按
**(chip, ISA)** 选，driver 目录仍是 `drivers/*/rp2350rv`，memmap 头仍是
`rp2350rv_memmap.h`。`TestNoBoardNameSelectsBuildFlags` 继续守这条线。

**验证**（Windows，go 1.27.3 / clang 23.1.4 / qemu 11.1.3）：

- `go vet ./...`、`go test ./... -count=1` 全绿；
- 13 个目标全部构建，`configs/rv32-fsro.conf` 构建通过；
- QEMU smoke 4/4（`arm`、`rv32`、`rv32smp`、`x86`），命令
  `ps, deep 3, rselftest`；
- 硬件 **`NOT RUN`**：ATK 可刷 `build/tinyos-atk-dnr2350am-smp.uf2`（与改名前的
  `rp2350smp` 同源，符号表一致），但本轮未上板；Pico 2 仍停在 #7 A 轨的
  `PC=0xeffffffe`，本次未动。

**下一步**：`rpi-pico2` 的 8 MiB flash 事实要等 #7 A 轨启动修好后改；generic 目标
（`rp2350-generic`/`rp2350rv-generic`）见 §76。

## 76. 2026-11-18 generic 镜像与 `tos build all`

**背景**：`board/rp2350-generic` / `board/rp2350rv-generic` 作为芯片基线已经分出来，
但 `targets/` 里没有对应镜像；而且构建只在 `fs_backing = flash` 时打包 UF2，嵌入式
文件系统的板子只得到 ELF——没有东西可以拖进 BOOTSEL。加上两台板子的块设备仍按
XIP 读 `LBA 0`，而 RAM disk 根本没有被链接进来，所以“generic 能构建”和“generic
能启动”之间还差两处。

**改动**：

- `targets/rp2350-generic.conf`（Cortex-M33，`heap = 60k`）和
  `targets/rp2350rv-generic.conf`（Hazard3，`march = rv32imac`，`heap = 32k`）。
- 镜像格式改由**硅片**决定：`rp2040` / `rp2350 + ISA` 一律出 UF2；打包器自己判断
  是“在 flash 分区里拼上 littlefs”还是“RAM disk 已经在镜像里”。ESP32-C3 仍走
  `esptool` 的线性 bin。
- `plat_block_read/erase/write` 按 `TOS_HAS_FLASH` 分成两条：有 flash 时是原来的
  ROM 调用，没有时直接读写链接进来的 `.data.ramdisk`；`plat_block_count()` 保持
  `PLAT_LFS_BLOCKS * 8`（flash 3.5 MiB / embedded 600 扇区）。
- 两个 `platform.c` 补上 `#include "board_config.h"`。没有它 `TOS_HAS_FLASH` 在
  这个编译单元里是未定义（=0），所有 flash 板子都会编到 RAM 分支、引用不存在的
  `__ramdisk_start`，链接期报错——这是本轮先失败 6 个目标的直接原因。
- `tos build all`（也可写 `-target all`）：按名字顺序构建 `targets/*.conf` 里的
  全部**规范**目标，失败不中断、最后汇总并以非零退出；不应用 `-config`/`tos.conf`，
  因为镜像是逐目标的。`cmd/tos` 的帮助和 `docs/TESTING.md` 的 T1 已经改成这一条。

**验证**（Windows，go 1.27.3 / clang 23.1.4 / qemu 11.1.3）：

- `go vet ./...`、`go test ./... -count=1` 全绿；
- `go run ./cmd/tos build all`：**15/15**，含两台 generic（ARM UF2 834,560 B、
  RV32 UF2 813,056 B，RAM disk 已在内）；
- flash 后端未受影响：`atk-dnr2350am-smp.uf2` 与改动前**逐字节相同**
  （sha256 `b30be458…`）；
- `configs/rv32-fsro.conf` 构建通过；
- QEMU smoke 4/4（`arm`、`rv32`、`rv32smp`、`x86`），命令 `ps, deep 3, rselftest`；
- 硬件 **`NOT RUN`**：两台 generic 镜像都**没有上板**，启动与 RAM disk 挂载未验证；
  它们没有 flash 分区，重启后文件系统回到镜像里的初始状态。（芯片基线代码在 ATK 上
  以临时 `generic-flash` 目标跑过 6/6，见
  `docs/acceptance/2026-11-18-atk-review-rename-2d87ded.md`；那是另一条 flash 后端
  路径，不是这里的 embedded 镜像。）

## 77. 2026-11-18 ESP32-C3 也按板名命名（`esp32c3-generic`）

**背景**：RP2 的镜像已经改成板名（`atk-dnr2350am` / `rpi-pico` / `rpi-pico2`），
只有 C3 还叫 `esp32c3`——那又是芯片名。C3 在树里没有厂商命名的板子，参考开发板就是
这颗芯片的 generic 板，于是按 `rp2350-generic` 的同一规则改名。

**改动**（`c77319d`）：

- 板目录 `board/esp32c3` → `board/esp32c3-generic`，`variant = generic-esp32c3`。
- 目标 `esp32c3` → `esp32c3-generic`；产物
  `build/tinyos-esp32c3-generic.bin` / `-full.bin` /
  `tinyos-ramdisk-esp32c3-generic.bin`。
- **芯片名保持 `esp32c3`**：chip 表、`board.conf` 的 `chip =`、镜像格式分派、
  `drivers/{gpio,serial,wifi}/esp32c3` 全部不动。
- 顺手修了两个按目标名判断的地方：WiFi blob 链接原来问
  `Target.Name == "esp32c3"`，现在问板子的 chip——同一颗芯片上的第二块板也能拿到
  WiFi；ESP 镜像文件名原来硬编码，现在和 UF2 一样跟目标名走。
- `configs/esp32c3*.conf` 文件名不变，内容里的 `target =` 改到新名；脚本、CI 矩阵、
  `FLASH-<target>.txt` 的路径同步。

**验证**（Windows，go 1.27.3 / clang 23.1.4 / qemu 11.1.3）：

- `go vet ./...`、`go test ./... -count=1` 全绿；
- `go run ./cmd/tos build all`：**15/15**；
- QEMU smoke 4/4（`arm`、`rv32`、`rv32smp`、`x86`）；
- C3 镜像在 RV32EMU-C 上启动：`filesystem: ok` + `SMOKE TEST OK`（`tostest emu`），
  这是改名后镜像仍可运行的证据；
- 镜像不再与改名前逐字节相同：板名字符串长了 8 字节，代码地址随之平移。功能以 emu
  smoke 为准，不做“字节相同”的声明。
- **C3 真机（COM4）**：`flash.py --full --build -p COM4` 刷入
  `tinyos-esp32c3-generic-full.bin`，到 shell（`uptime: 0.112 s`）；
  `scripts/esp-c3/accept.py -p COM4` **24/24 PASS**——PMP 四个隔离项、crash 隔离、
  文件写入/读取/source、^C、reset/reboot 后文件系统保持。T4 soak 未跑。

## 78. 2026-11-18 soak 假 FAIL：先等回显，再等 prompt

**现象**（#23）：复核机的 T2 soak 间歇丢一个 cycle——`deep 2/3`、`journal 2/3`、
`piperace 1/3`、`free` 解析失败，但同一份 ELF 在别的机器/别的次跑能过；
`a8d55b7` 把单命令窗口从 15 s 再放宽后仍然出现。

**根因与窗口无关，是同步点选错了**：`tostest` 的 `markSent()` 在写串口**之前**把
搜索起点设为缓冲区末尾。上一条命令的 `tos> ` 可能还在 pump 里没读出来，于是落在
mark 之后；`waitFor("tos> ")` 立刻匹配到**上一条的 prompt**，驱动以为命令结束，把
下一条写进去——下一条的回显就插进了上一条的输出。soak 按输出计数，正好少一个
cycle。窗口再大也治不好，因为匹配是“成功”的。

**改动**（`5f0eb55`）：

- `socketConn.waitForMark()`：匹配后把 mark 推进到匹配末尾（`waitFor()` 行为不变，
  两者共用一个内部实现）。
- `smoke` 每条命令先等它自己的**回显**，再从回显之后等 prompt；找不到回显会打印
  `smoke: no echo of "<cmd>"`，不再默默拿上一条的 prompt。
- 回归测试 `TestWaitForMarkConsumesTheCommandEcho`：缓冲区里只有上一条的 prompt
  时必须**不**匹配，本条输出到达后才匹配。

**验证**（本机 QEMU，go 1.27.3 / qemu 11.1.3）：

- `go test ./cmd/tostest -count=1`、`go test ./... -count=1`、`go vet ./...` PASS；
- `build all` 15/15；
- QEMU smoke 4/4（arm/rv32/rv32smp/x86），没有 `no echo` / `no prompt` 行；
- soak 连续三次 `rv32,rv32smp,arm`（3/4/4 cycles）：**每次 3/3 targets PASS**。
  改动前大约每次跑都有 1 个目标假 FAIL。
- 没有加“失败重试一次”来遮住问题：修的是同步点本身，重试会掩盖真正的间歇 bug。
- 硬件 `NOT RUN`（只动 harness）。

## 79. 2026-11-18 embedded UF2 的 4 KiB 对齐（实现侧 `20e445f`）

**背景**：§76 给 `fs_backing = embedded` 的 RP2350 板加了可启动 UF2，但没上板；
2026-11-18 在 ATK 上逐个刷时发现 `rp2350-generic` / `rp2350rv-generic` 刷完
**BOOTSEL 盘不弹出、板子不重启**，而同盘的 `atk-dnr2350am-smp` 0.8 s 就 eject。

**根因**：embedded 分支的 `flat` 在 PICOBIN end block 之后（`endOff + 20`）就结束，
长度不是 4 KiB 的整数倍；flash 分支因为 littlefs 分区是 512 KiB 而“碰巧”对齐。
RP2350 ROM 拒收不对齐的 UF2，停在 BOOTSEL。

**修复**（实现侧，`20e445f`）：`internal/build/uf2.go` 增加
`rp2350RoundToSector()`，两个 emit 函数的 embedded 分支把 `flat` 补到 4 KiB；
flash 分支行为不变；`TestRP2350RoundToSector` 钉住不变式。

**验证**（`docs/acceptance/2026-11-18-atk-rp2350-all-targets.md`）：修复后两台
generic 在 ATK 上启动并 heartbeat **6/6**；同一轮 7 个 RP2350 目标（ATK ARM/RV32
单双核、两台 generic、`rpi-pico2` 板定义的镜像）全部 6/6；ATK 镜像未受影响。
`rpi-pico2` 刷到 ATK 只证明“同硅镜像能启动”，Pico 2 真机仍归 issue #7。

这条修复关闭了 `OPEN-ITEMS.md` 原来的 §10（generic 未上板），也说明 §76 里
“generic 未上板”的 `NOT RUN` 已由真机证据取代。

## 80. 2026-11-18 Pico 2：先跑标准 XIP 设置，再升 clk_sys

**现象**：`tinyos-rpi-pico2.uf2` 刷进真正的 Pico 2 后无反应、USB 不枚举。同一镜像
在 ATK（同硅 RP2350A）上 6/6，所以镜像格式、PICOBIN、M33 flags 和启动链都没问题，
差异在板子焊的 flash 部件。

**对照**：MicroPython 的 RP2 端口在 `ports/rp2/CMakeLists.txt` 里设
`PICO_EMBED_XIP_SETUP=1`（注释：“to put flash into continuous read mode”）。pico-sdk
的 RP2350 `crt0.S` 在这项打开时，把 `boot_stage2/boot2_w25q080.S` 拷到 SRAM 执行，
把 QMI 从 ROM 的保守模式（03h、CLKDIV=12）切到 **EBh+A0h 连续四线读、
CLKDIV=2、RXDELAY=2**。我们自己的 `platform.c` 注释早就写明 ROM 那套延迟按
clk_sys 周期计、150 MHz 下短 12.5 倍——但只在 flash 写完恢复 XIP 时用了，启动路径
没有。

**改动**（`d16f949`）：

- `board/rp2350-generic/boot2_w25q080.S`：pico-sdk boot2 的 ARM 部分（BSD-3，RPi），
  自包含常量，必须从 SRAM 执行；
- `arch/arm/start.S`：`_start` 在 **.data 拷贝之前**把它拷到 `__boot2_ram` 并执行
  ——那一步 .data 拷贝本身就是切时序后的第一次批量 flash 读；
- `board.conf` 新键 `xip_setup`（板级事实：用不用取决于 flash 部件），未知值在加载
  时拒绝；只有 `board/rpi-pico2` 设 `boot2-w25q080`。

**验证**：`go vet`、`go test ./...`、`build all` 15/15；pico2 编译命令含
`-DTOS_RP2350_BOOT2`，ATK 不含，**ATK-SMP 的 UF2 与改动前逐字节相同**。

**未验证**：硬件 `NOT RUN`——本机没有 RP2350 板。需要把
`build/tinyos-rpi-pico2.uf2` 刷到 Pico 2 一次；进 shell 就收敛 #7 A 轨，仍黑屏则用
SWD 在切时钟前后读 QMI `M0_TIMING`/SCK。卡片：
`docs/acceptance/2026-11-18-pico2-xip-setup-d16f949.md`。

**更正（同日，`cff442f`）**：boot2 **不是修复，反而破坏 XIP**。真机 A/B（带 boot2
只闪 2 下，不带 boot2 三组探针全过）与 QMI 实测（ROM 交接时 flash 已经是 EBh 四线，
`M0_TIMING = 0x60007203`；切换后对 4 KiB flash 求校验和不变）证明 ROM 的时序在
150 MHz 下够用，不需要第二次配置；这段 blob 对 SRAM/QE/QMI 的改写才是新的故障源。
真正的死因是**切 clk_sys 的那一次 flash 取指**（Pico 2 的 W25Q64 克隆在切换窗口
余量不足），加上**早期串口按猜测的 12 MHz 算分频**把故障点伪装成“零输出”。
现修复：`clk_sys_to_pll_sys()` 在 `.data.ramfunc` 里只切 mux、不动 QMI；VTOR/SAU
在 `plat_board_early()` 最前接管；串口先测频率再算分频。`rpi-pico2` 已不再启用
`xip_setup`，这条路径保留给真正需要四线的板子。详见
[`PICO2-VS-ATK-BOOT.md`](PICO2-VS-ATK-BOOT.md) 与
`docs/acceptance/2026-11-18-pico2-boot-rp2350-cff442f.md`。

## 81. 2026-11-18 Pico 2 补 RISC-V 与 SMP 对照镜像

**结果**：`d16f949` 的 XIP 设置在真机 Pico 2 上**没有效果**——仍然无反应、USB 不
枚举。所以不能再拿“ARM + flash 时序”一个假设往下押；需要把 ARM 启动链和共同路径
（flash/XIP/板级）分开。

**改动**（`4fd6857`）：

- 新板目录 `board/rpi-pico2-rv32/`：`base = rp2350rv-generic, rpi-pico2`，
  只写 `board.conf`，不复制任何 C 文件（和 `atk-dnr2350am-rv32` 同一分层写法）；
- 四个目标：`rpi-pico2`、`rpi-pico2-smp`、`rpi-pico2-rv32`、`rpi-pico2-rv32-smp`；
- `build all` 现在 18 个目标；UF2 family 随 ISA 不同（ARM `...59` / RISC-V `...5a`），
  不能混刷。

**怎么用**（诊断矩阵，全部待真机）：

| 镜像 | 结果的含义 |
|---|---|
| `tinyos-rpi-pico2.uf2` | ARM 单核；当前：Pico 2 不启动、ATK 6/6 |
| `tinyos-rpi-pico2-smp.uf2` | ARM 双核；确认同一启动入口与 SMP 构建 |
| `tinyos-rpi-pico2-rv32.uf2` | **能启动 → 问题在 ARM 启动链（M33/secure/boot2）；不能 → 共同路径** |
| `tinyos-rpi-pico2-rv32-smp.uf2` | Hazard3 双 hart |

**验证**：`go test ./...`、`build all` **18/18**。硬件 **`NOT RUN`**；卡片：
`docs/acceptance/2026-11-18-pico2-isa-matrix-4fd6857.md`。

## 82. 2026-11-19 boot 阶段实测 flash 容量（JEDEC RDID）

**动机**：同一版型的板子贴的 flash 容量五花八门，`board.conf` 写死一个数就是赌。
赌大了挂载时按虚报容量算，超级块能把地址走出芯片；赌小了一直浪费。所以把
`board.conf` 的 `flash_bytes` 降级成「测不到时的兜底假定」，能用就按 1 MiB 编，
启动读芯片自述、再给分区扩容。

**结果**：`plat_flash_detected_bytes()` 以前在 RP2350 上只是回显 ROM 的
FLASH_DEVINFO，也就是 OTP 配置；未编程时那是**保守默认 16 MiB，是上界不是实测**。
现在四个镜像都真发 JEDEC RDID（0x9F），四板六镜像全部对上任一配置：

| 板 / 镜像 | 芯片 | RDID | code | detected | lfs_blocks | df total |
| --- | --- | --- | --- | --- | --- | --- |
| Pico 2 ARM / RV32 | W25Q64 | `EF 40 17` | 23 | 8388608 | 1920 | 7864320 |
| ATK ARM / RV32 | W25Q32 | `EF 40 16` | 22 | 4194304 | 896 | 3670016 |
| Pico 1 / SMP | W25Q16 | `EF 40 15` | 21 | 2097152 | 384 | 1572864 |

修复前 RP2350 报 `detected 16777216`（ROM 默认值），RP2040 根本没有探测、直接用配置值。

**改动**：

- `board/rp2350-generic/`、`board/rp2350rv-generic/`：`rp2350_flash_detect_jedec()`
  （`RAMFUNC`）在 `rom_exit_xip()` 与 boot2 恢复 XIP 之间手动驱 QMI direct 模式
  （`DIRECT_CSR`/`TX`/`RX` 逐字节 FIFO 交换），失败回退 ROM FLASH_DEVINFO。
- `board/rpi-pico/`：`rp_flash_rdid()`（`.data.flash_ram`）走 PL022 SSI，片选用
  QSPI pad override，读写只碰 `RXFLR`/`SR`/`DR0`。
- `kernel/ramdisk.c`：`plat_lfs_blocks()` 从 `min(detected, configured)` 改成
  **detected 优先、configured 兜底**。挂载时的超级块校验不变，配置虚报仍会被拒。
- `kernel/procfs.c` + `plat_flash_probe_debug()` 弱钩子：`detected == 0` 时
  `/proc/flash` 打印 12 个字（SSI/寄存器现场、读到的 4 字节、最后到达的 stage）。
- `kernel/main.c` 顺序未动：探测发生在 `ramdisk_init()`，早于 `cpu_init()`，
  单核、中断未开，所以 SMP 镜像也不需要 parking。

**扩容实测**（ATK，`flash_bytes = 1m` 故意编小）：

| 规则 | detected | configured | lfs_blocks | df total |
| --- | --- | --- | --- | --- |
| 旧 `min()` | 4194304 | 1048576 | 128 | 524288 |
| 新「实测优先」 | 4194304 | 1048576 | **896** | **3670016** |

**两个坑，都值得单独记**：

1. **先查 UB，再怀疑编译器**。容量解码写成 `code < 0x20u || code > 0x24u` +
   `1u << code`，即移位 32~36 位。clang `-O2` 把 UB 折成 poison，于是整个
   `id` 组合/比较/返回被判成死代码：三次 `volatile` 读保留却都读进同一寄存器，
   IR 里甚至能看到 `define internal fastcc void @rp2350_flash_detect_jedec`
   （返回类型被 IPSCCP 改成 void），调用方静默走 ROM 回退。现象极像「clang
   miscompile（尾调用覆盖返回值）」，实际根因是自己的 UB。边界必须是**十进制
   20..24**（0x14..0x18，`1<<20`=1 MiB .. `1<<24`=16 MiB），与 C3 端一致。
2. **RP2040 的 SSI 有四个「在 SSI 侧看不出来」的陷阱**，每个都表现为
   `detected 0` 或卡启动：`SER` 选不中片（`exit_xip()` 后 ROM 已用 pad override
   钉住 SS，override 优先级更高）；`OUTOVER` 是 `0 正常 / 1 反相 / 2 强制低 /
   3 强制高`，写成 0/1 时 FIFO 照常收发 5 帧、`ok=1`，但芯片没被选中；`SR` 的
   not-empty 位在 bit2/bit3 之间随文献漂移，信错的那个会写出无上限轮询、把启动
   卡死在 `ramdisk_init()`（串口停在 `[p] timer init`）——现在一律只看 `RXFLR`
   计数且所有循环有界，探测失败只能是「测不到」；`rx[0]` **不是** opcode 回显
   （芯片收完 opcode 才驱动 MISO，首字节是 `0xff`），ID 在 `rx[1..3]`。

**验证**：`go build` / `go vet` / `go test ./...` 全绿，`build all` **18/18**；
四板六镜像真机通过（含 Pico 1 的 SMP 镜像 `cpus=2`、shell 在双核间迁移、20 轮
写删不掉速）。提交 `a9345c9`（RP2350 双端）、`0dedccc`（容量语义）、`ac0796e`
（RP2040，片选不对）、`58a45e8`（RP2040 修好）、`d08b1fa` / `0e158bc`（验收卡）。
卡片：`docs/acceptance/2026-11-19-rp2350-jedec-rdid-a9345c9.md`、
`docs/acceptance/2026-11-19-rp2040-jedec-rdid-ac0796e.md`。

**架构备注**：为什么探测不能做成用户态程序（当初讨论过）。不是「RAM 执行」决定的
——用户 ELF 本来就整体 memcpy 到 SRAM 窗口跑。三条硬约束：① 消费点是
`ramdisk_init()`，用户进程在其后，而用户程序本身就在被定尺寸的那个 littlefs 里；
② QMI / SSI 都是特权外设（M33 MPU、RV32 PMP）；③ 关 XIP 是全局的（中断须关、
SMP 须 park 另一核）。用户态只保留 `flashinfo` 读 `/proc/flash`。

## 83. 2026-11-20 Pico 2 SMP 闸门复测：`reboot` 没停从核（`109a61e`）

**动机**：SMP 镜像在 RP2350 上有过“间歇楔死”的历史，闸门的做法是把上电路径反复
走一遍，看每次能否回到 shell。用 `reboot` 而不是拔电：`plat_reboot()` 走 ROM 的
`BOOT_TYPE_NORMAL`，它会重新扫 flash 里的 IMAGE_DEF 再引导同一个镜像，就是上电走
的那条路。

**结果**（修复前后对比，同一台 Pico 2、同一批 HEAD 镜像）：

| 镜像 | 修复前 | 修复后 | 每轮 uptime |
| --- | --- | --- | --- |
| `rpi-pico2-smp` | 1/3 | **20/20** | 0.52–0.53 s |
| `rpi-pico2-rv32-smp` | 1/15 | **35/38**（20 s 窗）、**10/10**（45 s 窗） | 0.40–0.45 s |

RV32 那 3 次未过不是启动失败：CDC 在 20 s 内没枚举完，而**下一轮同一块板能被复位**
（卡死的板是复位不动的），45 s 窗口下 10/10，属主机侧枚举延迟。

**根因**：`plat_reboot()` 在另一个核还在跑旧内核时就让 ROM 重启了 core 0。同一个文件
里的 `rom_enter_bootsel()` 一直有 `rom_stop_other_core()`，重启路径却没有。症状是
“第一次 reboot 能回来，第二次留一个枚举得出来、打得开、永远不答话的 CDC”——正是
AIRCR 那段注释里描述过的形状。

- ARM 端：`rom_reboot()` 前调 `rom_stop_other_core()`；`g_core1_stopped` 让被停的核
  留在循环里，不需要再 unpark。
- RV32 端：ports 里没有对应机制，用 flash-park 的握手加一个 `g_hart1_stopped`，
  并新增 `RP_PARK_STOP_FOREVER()` 钩子——被 park 的 hart 停在 RAM 里喂狗，不回到
  即将被替换的内核。

**#29 顺带量到**：新增 `/proc/usbpoll`（`plat_usb_poll_ns()`，其他端口弱符号 0），
在固定时间片里用 mtime 测稳态单次 `usb_cdc_poll()`：`2666 / 2666 / 2659 ns`，
即 **2660 ns/poll、250 ms ≈ 94 000 次**。这条数据**否掉了原来的解释**——40 000 次
× 2.66 µs 只有 106 ms，所以 2026-11-19 那次“照搬 ARM pump 就挂死”不是预算太大，
更可能是 RV32 现有循环里那个 **40 周期间隔**被去掉造成的。换有界 pump 之前要先解释
`mcause=0x3 @ 0x10013d0a`（panic 路径）那个 trap。

**方法论两条**（都写进脚本了）：① CDC 的 DTR 必须拉高，否则固件按“主机不在”丢弃
输出，看起来和死板一样；② 每轮必须验 `uptime` 归零，否则“复位没发生”和“复位成功”
无法区分——第一版闸门就这样“15/15 通过”过。

**未跑**：#31 RP2040 pump 四项测量全部 `NOT RUN`（RP2040 不在台上，代码在、没验）。

**附带结论**：板子“卡死”（CDC 枚举着、shell 不应答）时 **Ctrl-D 仍然有效**，
`scripts/rp2350/bootsel_poke.py <port> 25 --dtr` 能踢回 BOOTSEL，本轮两次靠它救回；
1200-baud touch 对 TinyOS 无效（那是 pico-sdk 的复位接口）。另外 **刷机后 UART0 哑**
在 ARM 镜像上稳定复现（0/20 轮无输出、CDC 20/20 正常），所以它和 RISC-V 端口无关，
触发条件是“BOOTSEL 刷机后的那次启动”；根因当天就查清了，见 §84
（不是固件：板子的 GP0 网络被拉在低电平）。

卡片：`docs/acceptance/2026-11-20-pico2-smp-boot-gate.md`。

## 84. 2026-11-20 UART0 只丢 TX：三个自检口，和一个是非题

§83 留下的尾巴是「刷机后 UART0 哑，CDC 正常」。今天的结论是**它不是固件问题**，
而板子现在能自己把这件事说清楚——为此加了三个端口无关的自检口（`kernel/platform.h`
里三个弱钩子，没有实现的端口自动回 "not available"）：

| 节点 | 钩子 | 回答什么 |
| --- | --- | --- |
| `/proc/uart0` | `plat_uart_debug()` | UART 现在的编程：`CR`、`FR`、`IBRD/FBRD`、`LCR_H`、TX/RX 两个引脚的 `GPIO_CTRL` 与焊盘、`clk_peri`、`RESETS_DONE` |
| `/proc/uart0tx` | `plat_uart_tx_probe()` | 发 32 字节 `0x55`，跨整个帧采样 `SIO_GPIO_IN` 统计 GP0 的高低与跳变；gp1（适配器 TX）与 gp25（LED）当对照脚；另给一段发送前的空闲基线 |
| `/proc/gp0drive` | `plat_gpio_drive_probe()` | 把 GP0 的 FUNCSEL 临时改成 SIO(5)、置 OE、输出 1/0 各读回 2048 次，并回读 `pin_mux`/`sio_oe` 证明写确实落地 |

**问出来的三件事**（输出见 `docs/acceptance/2026-11-20-uart0-tx-diagnosis.md`）：

1. UART0 的**收方向一直是好的**：在 UART0 上敲 `uptime`，回显从 CDC 出来。这一条
   直接判死了「ROM 改了 pad/时钟、`plat_init` 没重做」的原假设——分频、RX、初始化都活着。
2. `/proc/uart0` 与正常启动逐项相同：`cr=301`、`ibrd=0x51/fbrd=0x18`（150 MHz → 115200）、
   引脚 `FUNCSEL=2`、焊盘 `0x56`（`iso=0 od=0 ie=1`），和 RX 侧字节相同。
3. **GP0 这根线拉不高**：UART 空闲时读回全低（本应为高），发送时 65536 次采样只有 44 次
   越过阈值；换 SIO 直接驱动、确认 `pin_mux=5`、`sio_oe` bit0 已置，仍然 2048/2048 读低。
   同一时刻 gp1/gp25 稳定读高，回读链路和整个 bank 都正常。

**拔线对照把最后一格补上了**：新增 `scripts/rp2350/gp0_watch.py` 每秒采一次判定、
只在变化时记一行，人工只做"拔掉 GP0 那根线 → 停 3 秒 → 插回"：

```text
11:35:40 driving 1  high=0    low=2048   (插着)
11:36:17 driving 1  high=2048 low=0      (拔掉)
11:36:31 driving 1  high=0    low=2048   (插回)
```

一拔就高、一插就低，同一 pad 同一固件——**"pad 坏了"和"固件没驱动"一起排除**，
故障在线束/适配器（跳线错位、接 GND、或 RX 端强下拉/分压）。这也解释了
「20/20 → 0/20 与刷机同步」：刷机时插拔线束碰到了这根线。修复动作在台面上，
固件一行都不用改；见 `docs/OPEN-ITEMS.md` 第 5 条与卡片 T6/T7。

**§83 那个 `mcause=0x3` 也解释清楚了**：3 = breakpoint = `ebreak`。全镜像 47 条 `ebreak`
全部来自 TinyUSB 的 `TU_ASSERT/TU_VERIFY`（`tusb_verify.h:87`），所在函数清一色是 USB 栈
（`tud_task_ext`、`process_set_config`、`dcd_event_handler`…），内核一条都没有。所以那
次「照搬 ARM pump 就挂死」是 **TinyUSB 断言在本机被触发**，不是预算问题；panic 打印的
PC 落在 USB 栈区间。具体是哪条断言对不上——11-19 的镜像是本地实验、未提交，地址在现行
镜像里落在指令中间；按 `docs/OPEN-ITEMS.md` 第 4 条的安全做法重做才能钉死。
本轮**故意没做**这个复现：断言型 hang 发生在枚举之前，而 UART0 现在又是哑的，
刷进去就只能等人按 BOOTSEL。

**走错的两步**（写进卡片了）：第一版采样在写完 DR 后立刻密集读，整个窗口落在**起始位**
上，健康引脚也读成 `low=1533 high=3`，差点被当成"pad 没驱动"；另一版拿
`IO_BANK0.GPIO0_STATUS` 的 bit17 当 `INFROMPAD`，读回 `0x2000/0x2200` 跟芯片布局对不上，
换 `SIO_GPIO_IN` 后既不需要依赖 status 位布局，也顺手拿到了对照脚。

## 85. 2026-11-20 RV32 SMP 的 34 秒静默：不是启动慢，是 `reboot` 根本没复位

§83 收尾时留下的最后一个开口是“RV32 SMP `reboot` 之后约一半的启动要 34 秒才出声”。
今天的结论是它跟启动、UART、时钟、ROM 全都无关：**两个核以相反顺序抢同一对锁**。

**先纠正一个方法论错误。** 之前用 `WATCHDOG_SCRATCH(3)` 记“最后到达的阶段”，然后
相信 `prev_phase=17` 说明卡住那次走到了 17。这不可靠：卡住那次被看门狗清掉之后，
**恢复成功的那次启动会立刻把小节覆盖成自己的终值**。换成 `.noinit` 里的环形日志
（`boot_step_t`，追加而不是覆盖，每条还带 `RP_UART_FR`、`g_clk_hz`、IBRD/FBRD、
`CLK_SYS_SELECTED` 和 mtime）之后，事实是：`reboot` 进入后 **431 ms** 走到
`usb_critical_enter()` 返回，然后就再没有下一条——`usb_tx_drain()` 没返回。

**“两个看门狗周期”是巧合，而且是第二次误导。** `stall_probe.py` 同时盯 UART0 输出、
Windows 里的 CDC 设备节点、以及往那个节点发 `uptime` 有没有回应。慢轮次里 **CDC 节点
整整 33 秒都在**：芯片若真复位了，D+ 上拉会掉、Windows 毫秒级就会看到断开。所以那
33 秒是“芯片还活着但控制台已经关了”（`console_shutdown()` 在 `plat_reboot()` 第一句），
不是“启动被清掉两次”。

这一条后来是直接量出来的：在 `plat_reboot()` 里插一句 `for (;;) ;`（看门狗已 armed、
没有任何 `wdt_feed()`）再跑两次，两次都是 **33.8 s 后被复位**。也就是说这块板子
**一次挂死的清场时间就是 ~33.5 s**，不是 16.78 s——`0x00ffffff` µs 这个算术恰好凑成
两倍，把两次排查都引到“两次启动”上。至于为什么是两倍（有效 tick 不是 1 MHz，还是有
一步重新装了计时器），没有继续追；重要的是**任何挂死在这块板子上都要等 33 秒才回来**，
所以判据不能只看“最后它回来了”。

**根因。** `drivers/usb/rp2350rv/usb_cdc.c`：

```c
/* 修前 */
usbpm = usb_critical_enter();     /* USB 锁（SIO 自旋锁 30）先拿到手 */
usb_tx_drain();                   /* 里面：g_tx_lock -> USB 锁        */
```

`usb_tx_drain()` 的既有顺序是 **`g_tx_lock` 在前、USB 锁在后**（同一份文件里的注释
写得很清楚）。核 0 在 reboot 路径里持 USB 锁等 `g_tx_lock`，核 1 的 1 ms tick 在
drain 里持 `g_tx_lock` 等 USB 锁——互等，谁都不动。核 1 是在 `plat_irq_save()` 之后
卡住的，于是 tick 停了、看门狗没人喂。命中率约一半，正好是“tick 那一刻在不在 drain
里”。ARM 的两个端口没有这个问题，因为它们的 `usb_cdc_flush()` 只做
`tud_cdc_write_flush()`，从不 drain。

**修复**：flush 改成先 `usb_tx_drain()`（它自己按正确顺序加锁）、再单独取 USB 锁做
FIFO flush；另外 `plat_reboot()` 置 `g_rebooting`，`plat_console_flush()` 在该标志下
不走 USB——要复位的机器不该等主机把最后几个字节取走，也不该等一把即将被复位的核可能
还握着的锁。UART 那条腿（串口抓包看到的那条）照常 flush。

**验证**：46 次连续 `reboot` 全部 0.50–0.58 s（修前同口径约一半 34 s）；
`scripts/rp2350/gate_boot.py -n 10 --cpus 2` **10/10 PASS**，uart0 10/10、cdc 10/10、
uptime 0.31 s。卡片 `docs/acceptance/2026-11-20-rv32-reboot-stall.md`。

**留下的仪表**（都是 diag-only，release 时间线不变）：`.noinit` 环形启动日志，只在
**上一轮没走到 shell** 时打印，正常启动一个字节都不多说；`plat_boot_stage(n)` 是
`kernel/main.c` 的弱钩子，在 `kmain()` 各阶段之间打点，端口有环形日志就记、没有就
什么都不做；`scripts/rp2350/stall_probe.py` 是双通道观察重启的工具。

**两条经验**：单槽标记会被下一次启动覆盖，跨复位的状态必须追加着记；把“34 s ≈ 2×
看门狗”当成“两次启动都被清掉”是过度解读，直接把“芯片到底复位没有”当问题问
（看 CDC 节点在不在）只花了一次实验。


## 86. 2026-11-20 预 tick 的单价：A-6 折算系数也要有出处（#29）

上一轮为了 #29 量到了稳态 `usbpoll: 2660 ns/poll`，据此说“40 000 次只有 106 ms，
不是预算太大”。这个结论对，但依据用错了 regime：那个数是**跑着的 shell**里量的
（两核、中断开、tick 在排空 ring），而真正要算的等待跑在**单核、中断关、没有 tick**
的 boot console 阶段。

在等待内部加自计时，第一次拿到 `bootpump: 0 ns/poll, 72588 of 1730780 polls in 0 ms`
——循环确实在跑，时钟是死的。原因很快定位：`plat_now_ns()` 读 RV32 mtime，而
`plat_timer_init()`（kmain 阶段）才把 `SIO_MTIME_CTRL` 清零、mtime 归零、再按
`EN|FULLSPEED` 重开；boot console 发生在更早的 `plat_early_init()` 里。换成
TIMER0 `TIMERAWL`（1 MHz，早两个 phase 就由 `ticks_init()` 启动，面板驱动的
延时一直在用它），并用弱钩子 `plat_boot_us()` 暴露给驱动。

**数据**（Pico 2 RV32 SMP，`/proc/usbpoll` 第二行）：

- 有主机：72 183 / 1 730 780 次、346 822 µs、**4 804 ns/poll**、mounted；
  暖重启 71 869 次 / 345 340 µs / 4 805 ns/poll。
- 无主机（临时 `usb_cdc_replug(0)` 强制跑满界，测完撤回）：
  **1 730 780 / 1 730 780 次、8 295 302 µs、4 792 ns/poll**、bound reached。

**结论三条**：① 预 tick 比稳态慢 1.8×（4.8 vs 2.7 µs），ARM 的数字确实不能照搬，
但不是因为“次数太多”；② 40 000 次在这里是 **192 ms**，“预算太大”第二次被否；
③ 现行 `clk_hz*3/260` 的界其实是 **8.3 s**，注释写“约 1.5 s”错了 5.5 倍——
A-6 要求折算，却没要求折算系数本身有出处，这次把它补上：`/proc/usbpoll` 现在
同时打印两个 regime，`usb_cdc_wait()` 注释改成实测值。

11-19 那次“换紧循环就全哑”的原因**仍未解释**，本次没重做那个实验，也没删等待。
卡片：`docs/acceptance/2026-11-20-pre-tick-usb-pump-cost.md`。

## 87. 2026-11-20 两个 11-19 现象都不复现（#29 保留等待）

上一节把预 tick 的单价量清了，接着按 #29 的安全做法复现 11-19 的两个现象：
`TOS_KEEP_SYMS=1` 构建、UART0 在刷机前就抓（一次性 banner）、CDC 节点和 shell
应答双通道观察（新工具 `scripts/rp2350/pump_repro.py`），实验代码都只改
`usb_cdc_wait()` 的写法。

- **40 000 次紧泵**：`[C] usbwait polls=40000/40000 ns=2716 us=108677 bound`，
  CDC 出来、shell 2.3 s 应答；`reboot_soak.py` 20/20（0.28–0.29 s）。
  那次“刷入即全哑”没有发生，而且 108.7 ms 的数字第三次否掉“预算太大”。
- **完全去掉等待**：没有 trap，UART0 上没有 `mcause=0x3`，CDC/shell 正常，
  20/20 重启（0.18–0.19 s，比保留等待快 0.11 s）。因此没有 `mepc` 可供符号反查。

不复现的理由不能省：本次是 Pico 2，11-19 是 ATK-DNRP2350AM；11-19 镜像是未提交的
工作树，锁序反转 bug 今天才由 `695db5b` 修掉；当时 GP0 线是坏的（能解释“UART 0
字节”，不能解释 CDC 消失）；本次没有拔电冷启动，只有刷机首启 + 20 次暖重启。

按 #29 的边界“不在没有现场的情况下删掉等待”，**原样保留**，实验代码已撤、
板子已刷回正式镜像，风险继续挂在 `OPEN-ITEMS.md` 第 4 条。要删等待得补两块板
各 20 次冷启动（人工），不是再刷一次镜像。卡片：
`docs/acceptance/2026-11-20-rv32-tight-pump-no-repro.md`。

## 88. 2026-11-20 无等待镜像的 20 次冷启动：0 trap（#29 待决）

上一节的复现实验只有暖重启，#29 的关闭条件却明确写着“RV32 冷启动 20 次”。
这次让用户人工拔插板子供电，操作者没有计数（自述“可能拔了 30 次”），前台用新工具
`scripts/rp2350/cold_watch.py` 常开 UART0，同时盯 CDC 节点和 shell 提示符；
镜像仍是带符号的无等待版。**次数一律以日志里的 banner 为准。**

结果：监视器记到 **30 个 `[A] pre-pll`**（插拔瞬间偶尔两次复位），其中
**28 次走到 `TinyOS shell` + `tos> `**，**0 个 `mcause=`/`ebreak`**。逐字节看过两段
没有 shell 的：一段是监视器启动时正好赶上刷机首启，另一段只有 93 字节、0.25 s 后
就是下一次完整启动，都不是 trap。加上之前的 20/20 暖重启，无等待镜像累计
约 48 次启动没有复现 11-19 的 trap。

边界：只有 Pico 2；11-19 出事的 ATK-DNRP2350AM 没接台。因为没出 trap，
带符号 ELF 依旧没有 `mepc` 可反查。实验代码已撤、正式镜像已刷回并验证
（`bootpump: 4805 ns/poll, 72836/1730769 polls`）。

按用户的“结论先行 + 可审可控”习惯，这里不停在“证据够了就自己删”：
产品代码未动，#29 保持打开，把两个选择交给用户——接受 Pico 2 证据则删等待关
issue（省 0.11 s 启动、无主机时省 8.3 s），保守则等 ATK 板补 20 次冷启动。
卡片：`docs/acceptance/2026-11-20-rv32-nowait-cold-start-20.md`。

## 89. 2026-11-20 删掉 RV32 枚举等待，#29 关闭

用户在两个方案里选了第一个：接受 Pico 2 的证据（28 次完整冷启动 + 20 次暖重启
+ 刷机首启，零 trap），删等待、关 #29；ATK 板未验写进关闭说明，若复现再开新 issue。

代码侧：`drivers/usb/rp2350rv/usb_cdc.c` 删掉 `usb_cdc_wait()` 和调用；同时撤掉
只为 #29 加的整套仪表——`struct usb_boot_pump` / `plat_usb_boot_pump()` /
`plat_boot_us()` 两个弱钩子、`/proc/usbpoll` 的 `bootpump:` 第二行、
`[C] usbwait` 启动行、`early_put_dec()`。稳态 `usbpoll:` 节点保留。
新代码只在注释里留一句为什么可以不等，和证据卡的指针。

收益：有主机时启动少 0.11 s，无主机时少 8.3 s（原先那 1 730 780 次的界）。
历史数据留在三张卡里，不随代码删除而改写；`OPEN-ITEMS.md` 第 4 条顶部改成
“已结案”，`ARCHITECTURE-NEXT.md` A-6 保留“折算系数必须在同一 regime 量过”的规则。

## 90. 2026-11-20 ATK 板复现 `mcause=0x3`：Pico 2 的证据不具可移植性

上一节 §89 按 Pico 2 的 28 次冷启动删了等待、关了 #29，并在关闭说明里写明
「ATK 板未验」。用户随即把 ATK-DNRP2350AM 接上台（UART0=COM14、CDC=COM26），
刷入同样删掉等待的带符号镜像，**第一次启动就复现 11-19 的症状**：CDC 不枚举、
UART0 在 `tos> ` 之后 0 字节；但 UART0 上的 Ctrl-D 仍能踢回 BOOTSEL（tick 活着）。

刷机前打开 UART0 抓到一次性现场：

```text
*** RV32 TRAP ***
breakpoint: mcause=0x3 mepc=0x10016362 mtval=0x0
ra=0x10015820 sp=0x200169f0 s0=0 a1=0x80000000
```

`addr2line` → `usbd_control_xfer_cb`（mepc）/ `tud_task_ext`（ra）；`objdump` 显示
`0x10016362` 是 `li a0,0; ebreak`，对应 TinyUSB `usbd_control.c:157` 的
`TU_ASSERT(0 == xferred_bytes)`。`a1=0x80000000` 就是状态阶段报上来的非 0 长度。
11-19 的推断这次拿到了当前代码上的完整现场。

**恢复**：Ctrl-D 回 BOOTSEL，重刷带等待的 `atk-dnr2350am-rv32-smp`，
CDC 在 0.50 s 内出现、shell 正常、`[U] cfg=1`；`usb_cdc_wait()` 回到代码里，
`3/260` 的界没加长。#29 重开，以「跨板差异无法定位」结案：留等待并把风险记进
`OPEN-ITEMS.md` 第 4 条。三张旧卡的结论已在卡首标记被推翻。

**方法论**：单板 20+ 次冷启动通过不等于另一块同 ISA 板也通过；跨板结论要么两块都测，
要么在关闭说明里明确「未验」并保留原有保护。这次因为明写了未验，回退只花了一次
重刷。为什么 ATK 触发而 Pico 2 不触发仍未定位（枚举时序 / USB 走线 / flash 容量
都只是候选），别再靠单板证据下结论。卡片：
`docs/acceptance/2026-11-20-rv32-atk-trap-reproduced.md`。

## 91. 2026-11-20 RP2040 启动期 pump 验收（#31 关闭）

#31 的代码在 `670a712` 就落地了（与 M33 同形：按主频折算的 40 000 次、
`clamp(4000, 200000)`、`tud_mounted()` 即退），缺的是四项真机数据。用户把 RP2040
接上台并人工按住 BOOTSEL 刷入 `rpi-pico-smp`，本次补齐：

- 普通 PC 口：两轮共 16 次冷启动，其中 8 次精确打点
  `[rp2040] boot clk=` → `[usb] init done` / CDC 出现 = **0.52–0.58 s**；
- USB hub：**5/5**，0.36–0.47 s；
- 充电头供电（无主机）：**5/5**，banner→`tos> ` = 0.35–0.45 s，pump 跑满窗口也没拖慢；
- `flash.py --smoke` 走 UART **7/7**（含 `reboot`），GP25 `gpio blink 25 6`
  用户目视确认 6/6。走 CDC 的 smoke 在 `reboot` 那步撞 Windows 端口重枚举的
  `PermissionError(13)`，是脚本还在读已消失的端口，不是固件失败。

计时口径要写清：从固件 banner 起算，ROM/上电到 banner 的几毫秒无法从 UART 侧打点。
26 次冷启动 0 trap、0 退避；老的 5.5/11.3 s 枚举退避没有再出现。

#31 关闭。pump 在 ARM 两端口可用、在 Hazard3 上不可用（#29 的负结果），
这个 ISA 差异现在两边都有真机证据。RP2040 唯一 USB 序列号仍是 `0001`，
不在 #31 范围。新工具 `scripts/rp2350/cold_watch.py` 本轮补上了 RP2040 的
`[rp2040] boot clk=` banner 识别（此前只认 RP2350 的 `[A] pre-pll`）。
卡片：`docs/acceptance/2026-11-20-rp2040-boot-pump-31.md`。

## 92. 2026-11-20 RP2040 USB 序列号：4Bh 没有长度字节

RP2350 的 CDC 序列号从 `SYS_INFO_CHIP_INFO` 取芯片 ID，RP2040 没有这个寄存器，
一直写死 `0001`。本轮加弱钩子 `plat_flash_unique_id(uint8_t out[8])`，在
`board/rpi-pico/platform.c` 里用 flash 的 4Bh（Read Unique ID）读 64 位出厂 ID；
调用点在 `plat_console_init()`，早于 `plat_board_init()`，所以三个 ROM flash
辅助函数按需解析。实际 SSI 收发放在 `.data.flash_ram` 的 RAM 函数里：复制 boot2、
`flash_exit_xip`、用 QSPI pad override 拉 CS、逐帧收发（所有等待有上限）、
`flush_cache` + boot2 恢复 XIP。驱动把 8 字节转成 16 位十六进制放进 `iSerialNumber`。

排查花了一次刷机：第一版按"4Bh + 4 dummy + 08h 长度字节 + 8 字节 UID"解析，
读回全 FF 就回退了。同一点 RDID 能读到 `ef4015`，说明早期 flash 访问是好的；
一次刷机跑四组对照（9F / 4B×13 / 4B×17 / 5A×13）后发现
`4b13: ff ff ff ff ff e6 60 9c b2 d3 4a b7 33`——**没有 08h 长度字节**，
UID 就在 `rx[5..12]`，pico-sdk 也是读这个窗口；SFDP 的 `53 46 44 50` 说明
多字节帧本身没问题。假设一个不存在的长度字节，等于把好读数扔掉。

上板：Windows 报 `CDC COM29 serial = E6609CB2D34AB733`，`reboot` 后不变；
`flash.py --smoke` 7/7，无 trap。台上只有一块 RP2040，双板不撞号没有直接验；
读不到时仍回退 16 个 0，但 `[uid]` 启动行会打出原始字节。卡片：
`docs/acceptance/2026-11-20-rp2040-unique-usb-serial.md`。

## 93. 2026-11-20 双 RP2040 同插：序列号实测不撞

§92 留的边界是"台上只有一块 RP2040，双板不撞号未直接验"。用户接上第二块
（**只有板载 CDC、无 UART0**），按住 BOOTSEL 刷同一 `rpi-pico-smp` 镜像，
Windows 同时枚举出两个 CDC：

```text
COM29  E6609CB2D34AB733   (W25Q16JV, 2 MiB)
COM30  464A383332112312   (/proc/flash: detected 16 MiB)
```

第二块板 shell 正常（`uptime`、`cat /proc/flash`）；同一进程内 `reboot` 后
uptime 29.01 → 3.05 s 确认真复位，两个序列号都不变。两块 flash 型号/容量不同
也各自取到唯一 ID，说明取 `rx[5..12]` 的实现不依赖第一块的具体部件。

这补上了 §92 的唯一直接证据缺口；没有改产品代码，只回填验收卡与 OPEN-ITEMS 第 2 条。

## 94. 2026-11-20 纸面收尾：#33 核对关闭、OPEN-ITEMS 5b-0c 过期文本

#33 的唯一评论逐条回了 P1/P2/P3 并在 `b90df38` 实机验证，但 issue 一直没关。
本轮在**当前树**（其后又合了 #29 反复、RP2040 序列号等提交）逐条复核修复仍在：

- `boot_log_dump()` 按最后一相判定：`0x63`（ROM 复位）/ `0x2b`（shell）静默，
  其它停机相 dump；不再是"到过 shell 就静默"。
- phase 1 只存 phase/seq，寄存器字段从 phase 2 起读；`sys_sel` / `peri_sel`
  双字段与输出都在；`& 0xff` 已统一；`BOOT_LOG_MAGIC` 防刷机后 SRAM 垃圾。
- 文档里的 `plat_boot_mark()` 已无残留，验收卡 `b90df38` 的 commit/baseline/T0–T4
  合规，索引两行是真 sha、旧卡标了"过程记录，非验收证据"。

顺手修掉自己的漏改：`OPEN-ITEMS.md` 5b-0c 仍写着"唯一序列号未实现、两块 RP2040
同插撞 0001"，而该条已于本日实现并双板实测（第 2 条、HISTORY §92/§93）。现改为
"冷启动三组数据是在加早期 4Bh 命令前测的"。

**残留缺口不在 #33 关闭范围**：`process_start_shell()` 到提示符没出声这段内核侧看不到，
要闭需加 syscall；已在 `boot_log_dump()` 注释里写明，要做另开 issue。#33 以
"回帖逐条处理 + 当前树核对通过"关闭，不开新 issue 除非用户要那个 syscall。

## 95. 2026-11-20 架构偏移复核：七契约守住，偏移在文档没跟上

按用户要求对照 `ARCHITECTURE-NEXT.md` 的 C1–C7 + Phase A/B，在当前 HEAD 上做只读
复核，结论发 #2（按规矩不另写 docs 报告文件）。**没有真破坏**：内核无板级 `#ifdef`、
ABI/syscall 有单一真相与静态断言、exec 按表分派、C4/C5/C7 唯一入口都在、
"明确不做"清单（通用 pause / 多域 / heartbeat 命令 / 全量 upper-lower）无人做进来。

唯一的真偏移是**契约边界没写清**：RP2040 早期读 flash 的路径
（`rp_flash_rdid(&id, 0)` 和 4Bh 唯一 ID 的 `rp_flash_cmd()`）直接关 XIP 驱 SSI，
不走 `plat_flash_exclusive_begin()`。代码安全（早于 `cpu_init()`、单核、中断未开），
但 A-4 没有"早期单核免 park"的例外条款。本次补进 A-4：判据是调用时机，
探测若挪到 SMP 之后必须改走独占入口。

文档过期已修：头部"提案未实施"、7 处"12 目标"（当前 18/18）、B-1"剩镜像清单"
（B-1d `45fc869` 已落地）、§10 Pico 2 根因（`cff442f` 已修）。历史验收卡里的
"12 目标"保持原样——那是当时的真实记录。

另发现一处悬空引用：#2 某条评论指向 `docs/SUPERVISION-2026-11-17.md`，该文件
在当前树与全部 git 历史中都不存在；但评论正文已完整包含结论，§2d/§2e 落到
`HISTORY.md` §50。按"旧记录只追加、不伪造历史"不补文件，在回帖里说明。
同步 #2 索引表 #7/#22 的"已关闭"状态。提交前 go build/vet/test 全绿。

## 96. 2026-11-20 `PLATFORM-DESIGN.md` 就地更正：那份"无内存保护"的论断是错的

用户指出这份 1912 行的草案 v2（正文日期全在 11-01～11-06）严重过期。核查后确认
是**结构性过期**：架构已被 `ARCHITECTURE-NEXT.md` 的 C1–C7 取代，而正文里
`kernel/core/` 与 `kernel/include/` 两个目录根本不存在，rp2040 的验证表还写着
"没有任何硬件、从未烧进过一块 Pico"——今天刚在两块 Pico 上做完冷启动和
唯一序列号；§13.9 说 core1 还没做，而三块 SMP 镜像早就真机验过。

其中最实质的是 §1 那句"用户程序可以读写内核内存，这是 MCU 级 OS 常态"。
**这句只对无保护单元的平台成立**：

- RV32：`pmp_deny_user()` 在 `plat_init()` 清零 pmpcfg0..3，U-mode 默认什么都
  碰不到；`plat_task_protect()` 用 TOR 条目只开当前任务的段，段间洞留空供
  `prot heap/stack` 探针验内核内存不可写；只有 trap 向量表开 256 B 的 RX
  例外（ESP32-C3 硬件要求）。
- ARM Cortex-M33：PMSAv8 MPU 在首次 `plat_task_protect()` 时按核开启，
  `prot rodata/heap/stack/null` 四项真机通过。
- 仍成立：x86（protect 空实现）与 RP2040 Cortex-M0+（无 MPU，代码注释明说
  "unprivileged but unprotected"）。

平坦地址空间指没有虚拟地址转换，不等于用户态能访问内核内存。

处理方式按用户选的**就地更正**、不全文重写：顶部加过期声明并指向权威文档，
§1 论断改为按平台分级，§2 目录图标注已失效，验证表折叠为历史快照并补当前事实，
§4 内存表加"建议值非实测"注，§13.9 作废已完成的两条。机制描述（PMP/MPU 分段、
ELF 重定位、启动链、调度、设备文件）保留不动——那部分仍然有效。

## 97. 2026-11-21 rcc 后端按镜像选：远端修法取代了本地的自动探测

RP2040 板上跑 `csc -> rcc -> 执行` 时，`rcc` 生成的镜像在 `0x2001000a`（程序窗口
第一条指令）HardFault。根因是 `rcc.c` 对**任何** `__arm__` 都落到 `thumb2.inc`：
`tos build` 只传了 `-mcpu`，于是 M0+ 镜像里装着一个 Thumb-2 代码生成器，它产出的
每个镜像都会在第一条 32 位编码上 fault。

本地的修法是在 `rcc.c` 里按 `__ARM_ARCH_6M__` 自动定义 `RCC_ARCH_THUMB1`，已验证有效
（板上 `arith`/`strings2`/`float3` 输出与 `rvm` 逐行一致）。远端随后用更干净的方案
覆盖了同一问题：

- `7c51dae`：chip 表给 rp2040 加 `-DRCC_ARCH_THUMB1`；
- `451fa4d`：改成按**镜像**表达——`targets/*.conf` 的 `[target] rcc_arch`
  （`rv32 | thumb1 | thumb2`，缺省=编译器默认），`build.go` 转成 `-DRCC_ARCH_*`
  传给每个用户程序；`targets.go` 还拒绝"thumb2 配 ARMv6-M"这种核心执行不了的组合。

按"一个事实只有一个真源"撤回本地的 `rcc.c` 改动（否则同一件事有两个开关）。保留
`user/aeabi.c` 的 `__aeabi_lmul`：ARMv6-M 没有 32×32→64 指令，`rcc` 的 64 位算术
（字符串池/哈希路径）在 M0+ 上必然要它，而 `libgcc.c` 没有——远端提交里明确记为
"未修，记在 #39"。补上后 `configs/rpi-pico-rir.conf` 能完整链接。

**尚未定案的一条**：同一个根因也能解释 #38 撤回时看到的"板上直接 HardFault"
（形态相同：程序窗口一执行就 fault），但 #38 的 44 个镜像是宿主 `--arch thumb1`
预生成、`v6mcheck.py` 已确认只含 v6-M 编码，所以两者未必是同一件事。结论要等
44 个 `t1-*` 重刷一次才能下，#38 保持打开。

## 98. 2026-11-21 #38 撤回解除：同一 sha256 的镜像两轮 37/37

当天 15:39 #38 被以"板上实际 HardFault"撤回。按原样重建 `configs/rpi-pico.conf`
+ 44 个 `t1-*`，得到的 UF2 **逐字节相同**（sha256 `39c9ae20…`，与卡片记录一致），
重刷后：

- `heartbeat.py -p COM30 --target rpi-pico --dtr` → **6/6**；
- `thumb1-run.py --port COM30 --dtr --set all` → **strict 37/37**，16:17 与 16:18
  连续两轮，7 个观察项无 fault。

结论：撤回时看到的 fault 不来自这份镜像，而来自当时板上那份 #39 的 rir 镜像
（其内的 `rcc` 是 Thumb-2 代码生成器，见 §97）。两件事现象相同、根因不同。
卡片改为"复现记录"，README 索引恢复 PASS 并合并重复行，OPEN-ITEMS §13b 记为
已通过。#38 关闭。

这也是"撤回要有可复现镜像"的正面例子：先重建比对 sha256，再决定是撤回还是查出
另一份镜像——`v6mcheck.py` 拦住了"镜像其实是 Thumb-2"这条错路，才没把时间花在
代码生成上。

## 99. 2026-11-21 RP2040 板内 csc/rcc 链路验收，补上缺失的 elfwin.py

`configs/rpi-pico-rir.conf` 能构建之后，在 RP2040 上跑通了三例：

- `/src/arith.c -> /arith.rir -> /bin/nd-arith`：2424 text，输出 `-3 -2 17 9 20 14
  2 -14 -2`；
- `/src/strings2.c`：3020 text，输出含空行的 13 行，与 `rvm` 一致；
- `/src/float3.c`：2556 text，Q16.16 到 `-0.6667` 都对。

三份 `build/thumb1/expected/*.txt`（宿主 `rvm` 产生）逐行吻合。

**窗口是这次的主要结论，也是配置取舍的依据**：#39 把 `elfwin.py` 列为证据，但两仓
里都没有这个文件，本轮补了 `scripts/elfwin.py`——按 `exec()` 真正的口径
（`max(span, raw_size) + stack + heap + guard`，再按 grain 向上取整）从 ELF 的
`PT_NOTE`（name `TinyOS`, type 1/2）读数。实测：

```
csc 128 KiB   rcc 100 KiB   rvm 44 KiB   用户区 216 KiB
```

`csc` + `rcc` = 228 KiB > 216 KiB，两者无法同时驻留；`rcc` + `rvm` = 144 KiB 可以。
所以三个工具只能作为文件放在 littlefs 里、由 shell 一次跑一个，这是 #39 三个候选
方案里唯一成立的那个。

顺带记两条板上边界（与 §12 一致，不是新问题）：板内 `csc` 编 `hugeir.c` 报
`AST full at line 40`（256 节点上限），`rcc` 也受约 2000 IR 限制。

`git push` 那次带 `-c http.proxy` 报 access rights（SSH 不吃该设置），裸 `git push`
直接成功——写在这里免得下次再试一遍。

## 100. 2026-11-21 Thumb-2 上 Pico 2：44 个程序两轮 37/37

RP2350（Cortex-M33）此前只有 QEMU mps2 的 M3 证据，本轮补上真机：

```
镜像   build/tinyos-rpi-pico2-smp.uf2  sha256 075c90cc…
       littlefs 自动长大到 1 MiB / 97 个文件
心跳   HEARTBEAT OK 6/6
语料   strict 37/37（18:27、18:28 各一轮），7 个观察项无 fault
```

目标用的是 `rpi-pico2-smp` 而不是 issue 里的 `rpi-pico2-quiet.conf`（单核）：单核 ARM 带
44 个语料时到不了 USB 枚举，已立 #42，本轮按用户要求先用 SMP。两者 `build-config.txt`
只差 `cpus 1|2` 一行。

**顺带发现一处真缺陷**：`file1` 在 M33 上 `write("hello",5)` 返回 **5**、读回 5 字节；
在 RP2040 和宿主 `rvm` 上返回 **24**、读回 0 字节。5 才是对的，所以可疑的是 RP2040 与
解释器那条路径，不是 Thumb-2——#38 卡片里记的"既有 fs 语义"要改口径，另开 issue 追。

另外记两条今天踩到的板级事实：17 MB 的"擦除+刷写"合成 UF2 会被 ROM 拒（34817 个块太
多，文件留在盘上不消费），擦除要单独写；ARM 端口没有 `plat_boot_stage()`，`[E]` 到
banner 之间是盲区，做单核 #42 时得先补这个。

## 101. 2026-11-21 同一套 44 个程序补上 RV32 端：三个后端齐了

Thumb-2 的验收只在 ARM 侧跑过，而这块板另一侧是 Hazard3 RISC-V，验收口径要两端都过。
补的办法不是新写一套判据，而是给 `thumb1-prep.py` 加 `--arch rv32`：`rcc.c` 早就有
`RCC_ARCH_RV32` 后端（`#if defined(__riscv) || defined(RCC_ARCH_RV32)`），所以只是把
宏选对、镜像目标换成 `rpi-pico2-rv32-smp`、配一份安静镜像
（`configs/rpi-pico2-rv32-quiet.conf`）。

关键点：**期望输出由宿主 `rvm` 产生，与后端无关**，所以 `thumb1-run.py` 和
`build/thumb1/expected/*.txt` 一行没改，换的只是代码生成器。`v6mcheck.py` 那道闸门
仍然只对 thumb1 生效——它拒绝一切非 ARMv6-M 编码，RV32 镜像按定义就过不了。

结果：`rpi-pico2-rv32-smp` + 44 个语料，心跳 6/6、`strict 37/37` 两轮，7 个观察项
无 fault。至此同一套 44 个程序三个后端全绿：Thumb-1/RP2040（#38）、Thumb-2/M33（#40）、
RV32/Hazard3（`2026-11-21-corpus-rv32-rp2350-67a70ea.md`）。

两个副产物：

- `file1` 的 `write("hello",5)` 在 RV32 上也返回 **5**（与 M33 一致），只有 RP2040
  native 与宿主 `rvm` 返回 24。#43 的怀疑范围因此进一步收窄到那两处；
- 同一个 87 文件 / 1 MiB 的暂存集在 RV32 端正常启动，所以 #42 的"带语料起不来"
  只属于单核 ARM，与 littlefs 大小、与镜像尺寸都无关。

脚本名 `thumb1-prep.py` 比它现在做的事窄，但改名要动所有引用它的验收卡命令，成本大于
收益，所以在 docstring 里说清楚它能出三种后端。

## 102. 2026-11-21 NAPOT 预算：8 块墙与逐级降级（#44）

16 KiB 粒度上板后，第一次运行板上编译器就刷屏：

```
[pmp] window needs more NAPOT blocks than there are regions
```

Hazard3 只有 8 个软件可写 PMP region，其中 entry 5 固定给 trap vector，窗口只有
7 块。用 `elfwin.py` 的同一套口径把 `build/fs-stage/bin` 里 46 个程序全部算一遍，
真正越界的只有 `rcc`：68 KiB 镜像 + 16 KiB 栈 = 96 KiB 窗口，wx 在 +28 KiB 时
code 3 块 + data 4 块 + stack 1 块 = 8 块。

关键点是**它取决于 `win_alloc` 给窗口的基址**：0x20020000、0x20028000…… 这些
32 KiB 对齐的基址只要 7 块，0x20024000、0x2002c000…… 要 8 块。所以现象看起来
是随机的；而旧代码在失败时只打印一行，然后带着半套 PMP 继续跑，每次任务切换都
打印一次——这就是"刷屏"。

修法不是把保护关掉，而是把映射按保护强度排成阶梯
（`board/rp2350rv-generic/pmp_map.h`）：页粒度切分 → 按 grain 对齐切分（最多
一个 grain 的 .text 变成 RWX）→ 整个 image 一条 RWX → 整个窗口一条 RWX（会
盖住 guard hole，只在开机提示一次）。四级都放不下才把用户内存全部关掉并只报
一次。用同一套脚本重算 46 个程序：45 个保持页粒度切分，`rcc` 落到第二级，没有
程序需要第三级。

算法本身可以在宿主机上验证：`pmp_map.h` 是纯算术，
`internal/build/pmpmap_test.go` 编译真实头文件，固定 rcc（必须降级）和 csc
（128 KiB 窗口必须保持完整保护）两组实测几何，并枚举 32–192 KiB 的所有页粒度
切分（4180 组：SPLIT 3068、SNAP 1032、IMAGE 80、WINDOW 0、放弃 0），逐块检查
不越窗、不盖 guard hole、段页全覆盖。

## 103. 2026-11-21 用户态堆：从 bump 到 first-fit 空闲链表

`free()` 原来是 `(void)p;`，所以任何 `malloc/free` 循环都稳定泄漏到窗口的堆上限；
`malloc` 只是把 break 往上推。工具和多数程序都短命，这个问题一直没暴露，但它是
用户态最容易踩的坑（Berry 评估就卡在这里）。

换成 `user/heap.c`（FreeRTOS `heap_4` 形状）：

- 地址有序的块链表，每块 16 字节头（32 位目标）；
- `malloc` 首次适配，找到就切掉尾部留成新的空闲块；整张链表都不够才 `sbrk`；
- `free` 标记后与**物理相邻**的空闲块合并（相邻用地址检查，不信任链表顺序，
  所以中间被裸 `sbrk` 挖出的空隙不会被跨过）；
- **从不收缩 break**，`free` 只让内存可复用。这样堆和栈增长、以及程序自己的
  `sbrk` 都不冲突。

`kthread_create` 的栈和 start 记录改走 `malloc`，不再直接 `sbrk`，所以
“先建线程再 malloc”的规则取消了。`bench`/`wheap`/`mem` 的 `TOS_HEAP` 各加 64
字节，因为声明的区域现在要容纳块头；`wheap` 仍然能一次拿走 12 KiB。

验证：

- `internal/build/heap_test.go` 用 mock `sbrk` 编译真实的 `heap.c`，覆盖复用、
  切分、合并、增长、裸 `sbrk` 空隙、窗口尽头、double free、`free(NULL)`；
- T1：18/18；T2：QEMU rv32 上 `wheap`/`mem 16`/`bench`/`deep 3`、mps2 上
  `kthreadtest`/`prodcons` 全部通过；goc32 的 `benchgoc` 在 mps2 上四个校验和不变；
- T3 `NOT RUN`（没有板子）。

未做：`realloc`/`calloc`、线程安全的锁、收缩 break。需要确定性时仍推荐固定块池。

## 104. 2026-11-21 单核 ARM 起不来：QMI 探测的 CLKDIV 被清零（#42）

现象是 Pico 2 单核 ARM 镜像从不到 USB 枚举，UART0 上 `[A]..[E] usb hw=1 cfg=0`，约 4 秒
一轮复位，`[PREV]` 全 0。此前分不开的两个变量（1 MiB 初始镜像 / quiet 配置）其实都不相关。

ARM 端口一直**没有** `plat_boot_stage()` 实现（只有 RV32 有），`[E]` 到 banner 之间是盲区，
所以先补它：一次 .noinit 存储（不读寄存器——RV32 环形日志自己的注释记录了这些读会干扰被
测的启动），下一次启动打印 `[PREV] ph=NN`，并在每个阶段喂狗（看门狗在时钟树起来前就上膛，
而只有 tick 喂它）。再在探测内部用 RAM 常驻的原始 UART 单字节标记，得到 `1234` 后停在
CS 拉低之后、FIFO 循环之内。

根因在 `rp2350_flash_detect_jedec()`：写 `QMI_DIRECT_CSR` 只写了 `EN|ASSERT_CS0N`。
CLKDIV[29:22] 是这个寄存器的字段、复位值 6；不写它就是 0，等于 SCK = clk_sys = 150 MHz，
这颗芯片不回应，`RXEMPTY` 永远不清，于是每个字节的两次有界等待各跑满 `qmi_spin_limit()`
（约 1e6 次，实测每次约 0.4 s）。整个探测拖到数秒，落在 XIP 关闭窗口内、tick 之前，2.1 s
后看门狗把启动踢掉——这就是"没有 banner、没有 fault"的形态。

修法三条：保留 CLKDIV 并在退出时恢复原寄存器值（写 0 同样清分频）；有界等待从 1e6 降到
20000（要答就是微秒级，不答必须快速失败，探针整体从数秒降到约 20 ms，容量改由 ROM 的
FLASH_DEVINFO 兜底，`/proc/flash` 一直报的 8 MiB 就是它）；`plat_boot_stage()` 阶段喂狗。

结果：单核镜像枚举、启动到 shell（uptime 32.8 s / tick 1000 Hz / cpus=1），SMP 对照
心跳 6/6 不变。单核心跳仍 4/6——第 3、6 项失败的原因是**控制台输出在约 192 字节处截断**
（`ls /bin` 停在 `coremark`，`crash` 停在 `sfar=…`），SMP 没有这个现象，另开 #46 追。

顺带同步了一处钉住副本漂移：`user/rcc/thumb1.inc` 在 TinyOS 侧带着 #43 的修复（add 的
目标寄存器在被覆盖前先保存），tinyos-script 侧还没有，`TestPinnedToolchainSources` 因此
变红；把它复制过去并在 canon 仓提交（`78df25c`）。

## 105. 2026-11-22 #42 勘误：修复有效，但"探测等待超时"的根因不成立

用户追问"SMP 为什么没有这个问题"时做了一组对照，结果推翻了 §104 写的机制。
先把事实摆清：

- **修复前可复现**：`fb62836`（`dc393de^`）在今天的同一块板上构建单核
  `rpi-pico2` 镜像（UF2 `107effea…`），刷入后 30 s 内 CDC 一次都没有，UART 每约
  4 s 一轮 `[A]..[E] usb hw=1 cfg=0` 复位。所以修复本身确实解决问题。
- **探测并不慢**：临时 DWT 周期计数经 `/proc/flash` 的 `probe_dbg` 打出——
  修复参数（CLKDIV 保留、bound=20000）下探测 **47 µs**；故意恢复旧参数
  （写 DIRECT_CSR 时清掉 CLKDIV、bound=1e6）后单核探测也只有 **108 µs**。
  "1e6 次 × 每次 0.4 s" 这个估计错了两个数量级以上。
- **没有偷偷喂狗**：同一次 `probe_dbg` 显示 `in=1, out=1`，即整个探测窗口内
  看门狗一次都没被喂。所以"SMP 靠另一件事喂狗而活"不成立；SMP 启动在
  `cpu_init()` 之前，那时核 1 根本还没起来。
- **旧参数单独不足以复现**：在修复后的树上只回退写入方式（进入探测时清 CLKDIV、
  bound=1e6、去掉阶段喂狗），单核仍正常启动（uptime 32 s；带 44 语料 1 MiB
  镜像也正常，uptime 11 s、87 文件）。
- **退出写 0 才是要害**：把修复后代码的唯一改动改成"探测退出时
  `mmio_write32(QMI_DIRECT_CSR, 0)`"，（配合其它旧参数）就再次不枚举。
  CLKDIV[29:22] 和 EN 在同一个寄存器里，写 0 进入直接模式会清分频、写 0
  退出又清一次；ROM 留下的 6（÷7）一旦丢失，XIP 恢复后 flash 访问时序就不对。

因此 §104 中"有界等待跑满 → 数秒 → 被 2.1 s 看门狗踢掉"是错的：等待根本没跑满，
探测前后各一次喂狗就够。真正有害的是**退出时把分频字段清零**，至于它为什么
在单核上致命而 SMP 上不致命，仍未查明——两目标在这段代码上完全相同，
SMP 的差异只可能是探测之后的启动路径，而不是"另一核喂狗"。这一条留作
后续问题，不再挂到"探测超时"名下。

修复保留：进入时保留 CLKDIV + 退出时恢复 `csr0`，快速失败（20000）和
`plat_boot_stage()` 阶段喂狗都是合理的加固，只是不能再用 §104 那段话解释
它们为什么必要。板子已刷回修复版镜像，CDC COM27 正常。

## 106. 2026-11-22 RV32 单核数据点：QMI 探测的差异也不成立

接着对照 `rpi-pico2-rv32`（Pico 2 Hazard3 **单核**，UF2 `8eeafa33…`）：
CDC 正常、心跳 **6/6**（连 ARM 单核才有的 #46 截断都没有）、`cpus=1` /
`rv32imac` / uptime 12 s。

关键在于 RV32 的 `board/rp2350rv-generic/platform.c` 里的 JEDEC 探测与**修复前
的 ARM 完全一样**：进入写 `EN|ASSERT_CS0N`（不清 CLKDIV 字段的写法都没有）、
退出写 `QMI_DIRECT_CSR = 0`、`bound = qmi_spin_limit()`；`flash_enable_xip_via_boot2()`
两边也都是同一段 boot2 copyout 调用。也就是说 §105 说的"退出写 0 清 CLKDIV
是要害"同样不成立——RV32 单核带着这串写法跑得好好的。

现在能确定的只剩：

- 修复前 ARM 单核在今天的板上仍稳定复现，`dc393de` 确实让它能启动；
- 探测本身 47–108 µs、期间无人喂狗，超时说排除；
- **单核 ARM 专有**，与 QMI 探测代码、CLKDIV、bound、阶段喂狗都不是简单的
  一一对应关系；SMP ARM 与 RV32 单核都不受影响。

真正的差异得从 ARM 单核与其它三者（ARM SMP、RV32 单核、RV32 SMP）在
探测之后到 banner 之间的路径去找，尤其是 CPU 数相关的分支和 CDC 初始化。
本条不再猜测根因。

## 107. 2026-11-24 ATK ARM SMP `[STALL]`：MemManage 压在 SysTick 之上

拉取 `b0a4e04` 后常规验收全过（SMP `accept33` 21/21、heartbeat 6/6），但
`atk-dnr2350am-smp` 跑 `prot heap` + `deep 3` 的 hammer 仍间歇性 `[STALL]` 并复位
（一轮 20 次里 4 次）。把 `6fefed7` 的 `usb_rxq_fill` 顺序回退做对照，签名完全一样，
说明与本轮拉取无关，是既有竞态。

现象本身是矛盾的：`[STALL] live=1 dead=0`，`[STALL2]` 里死核 `seq0` +446k、
`i0` +22k，`tc0` 却只 +1——CPU0 在跑（空闲循环、掩码/解掩码），但收不到 tick；
空闲快照恒为 `q0=4`（MemManage）、`q1=11`（SVCall）。已排除：tick 源被关
（`cs0/cs1=7`）、静默 halt（无 `[HALT]`）、长关中断段（无 `[LONG]`）、SIO 门泄漏
（无 `[GATE]`）、USB 锁超时（无 `[ULK!]`）、CDC flush 自旋（源码无等待）。

关键证据来自受害核自己的采样（PRIMASK/ICSR/SHPR 都是 per-core PPB，另一个核读不到）：

```text
[SELF] c=0 ip=4 pm=0 ic=0440f804 sh1=40404000 sh3=20e00000
```

`ip=4` 说明空闲循环在 MemManage 里；`pm=0` 说明不是 PRIMASK 挡住；
`ic=0440f804` 的 PENDSTSET=1、VECTPENDING=15 说明 SysTick **一直 pending**；
`sh3=20e00000` 是 SysTick 0x20，而 `sh1=40404000` 的 MemManage 字节（`bits[7:0]`）
是 **0x00**。根因就在 `arm_exceptions_init()` 的 SHPR1 写入：三个故障优先级写成
`<<24 / <<16 / <<8`，其中 `<<8` 是 BusFault 的字节，MemManage 一直停在复位值
0x00，于是它比 SysTick（0x20）还高。

`run prot heap` 的 MemManage 处理器走 `process_exit() → sched_switch()`，没有可运行
任务时在 `sched_idle()` 里空转；此时 tick 永远抢不进来，而喂狗只在 boot 核的
`plat_timer_tick()` 里，约 2 s 后看门狗复位。这同时解释了 `q0=4`、`tc0` 冻结、
`seq0/i0` 照涨，以及 `mask=1` 只是采样点落在短临界区的假象。

修复（`05a0e18`）：SHPR1 写成 `0x00404040`，MemManage 回到 `bits[7:0]`；
`scs.h` 里写反的 SHPR1 位域注释一并更正。

验证：修复前 20 轮 1 次 STALL+复位；修复后带插桩 30/30 干净；清理插桩后的干净
构建 SMP 20/20、单核 10/10 干净（`heap_fault=True deep_ok=True stall=False`，
无 banner 即无复位），ATK 四镜像全部 `build ok`。验收卡见
`docs/acceptance/2026-11-24-atk-smp-memmanage-tick-starvation.md`。

同一修复的板级回归：RP2040 两镜像 `accept.py` 各 30/30；Pico 2 四镜像
heartbeat 6/6、CSC 3/3，两个 SMP 镜像 smptest 11/11、dd 200/200、
smpbench 2.05x / 2.00x、reboot 20/20，ARM 侧 `shpr1=0x00404040`。Pico 2 的
完整矩阵见 `docs/acceptance/2026-11-24-pico2-matrix-05a0e18.md`。

## 108. 2026-11-26 进程（资源）/线程（调度）模型：E1–E4 落地

分支 `exp/thread-sched` 用两表替换了旧任务模型：`procs[]` 只装资源（窗口/堆/brk、
fds、cwd、身份），`threads[]` 是唯一的调度单位，`current` 是线程，内核线程是
`proc == NULL` 的线程。设计依据与每个阶段的实测在
`docs/PROC-THREAD-MODEL.md`，每次运行的摘要和命令在 `docs/acceptance/`。

- **E1a** `2f8b49a`：窗口/堆/brk 搬进进程块；线程不再为资源付槽位。
- **E1b** `948d5b6` + `fd16196`：拆两表；身份（pid/name/parent/exit/live/stop/lag）
  搬进 `proc`；`wait()` 交给真正等待的线程；SIGSTOP/CONT 作用于进程；内核线程名
  进栈池。
- **E2** `9f41f18` + `f6949ab` + `35f0118`：ps 加 `tid` 与 `/proc/threads`；
  线程槽只留线程自己的东西（`wait_child`/`join_tid`、`proc->main`、删除
  `is_ktask`）；`proc->state` 换成 FREE/NEW/LIVE/DYING 状态机并加断言。
- **E3** `238d381` + `22ebd16` + `092b831`：ARM 内核线程跑在特权 Thread mode 与
  自己的 PSP 栈上（帧内 `priv` 位），SVC 路由到 ktask syscall，tick 不抢占；RP2350
  的 USB 泵迁到内核线程；栈按请求从 arena 分配（512 B 粒度）。
- **E4**：旧模型残留清扫（`leader`/`is_ktask`/`wait_pid`/`proc_res` 全部消失）；
  RP2350 板级默认 `kthreads + usb_pump`（`c33d897`，四镜像板测见
  `2026-11-26-kthreads-usb-pump-default-pico2-c33d897.md`）；`rp2350-generic`
  的 300 KiB 文件系统装不下三个线程测试程序，改为不打包（构建与测试同步）。

评审提的三个线程退出缺陷（SMP 管道死锁、double-join、退出中创建线程）在
`a957cbd` 修复；`#59 B` 的超长路径静默截断在 `a004448` 修复。

表空间的代价是实测的：默认 16 进程时 .bss 比 main 多 3.2–6.0 KiB（
`docs/PROC-THREAD-MODEL.md` §3），线程槽从 712/648 B 降到 256/192 B。
