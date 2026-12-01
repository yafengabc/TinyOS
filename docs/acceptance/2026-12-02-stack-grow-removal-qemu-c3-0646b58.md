# 清理：删除栈自动增长的死代码（2026-12-02）

```text
commit:            0646b58（测试期望单独一条：7a9651c）
change:            删除 process_stack_grow() / plat_window_grow_reserve() 与 exec 窗口里的
                   grow 项；溢出统一打印 "declare TOS_STACK() for the depth you need;
                   killing"；/proc/stack 去掉 ", grown on a fault"
baseline:          bebc47e（MSP 修复复查卡，main）
target/config:     build all 默认镜像（18/18）；C3 默认镜像；Go rv32emu（C3 ELF）
board/port/image:  ESP32-C3 CH343 COM4（T3）；QEMU x86/rv32/rv32smp/arm（T2）
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4；QEMU 11.1.3；python 3.14.9
host:              Windows / PowerShell
T0:                PASS — vet 无输出；go test -count=1 ./... 全绿
T1:                PASS — build all 18/18
T2:                PASS — smoke x86/rv32/rv32smp/arm + soak 3/3
T3:                PASS — C3 accept 42/42；tostest emutest 0 missing
                   ATK / Pico 2 / RP2040 `NOT RUN`（板不在本机）
T4:                NOT RUN
```

## 为什么是死代码

`60cee31`（2026-11-28，"no implicit stack growth; declare TOS_STACK
instead"）把每块板的 `plat_window_grow_reserve()` 都改回 0，`exec` 也只在
`hint.stack_ask == 0` 时才加 reserve。从那以后：

- 栈区端口（C3 / RP2350 / RP2040）的 `process_stack_grow()` 第一段就命中
  "块在栈区里" 的分支，只打印 "… declare TOS_STACK() …" 并返回 0；
- `plat_window_grow_reserve()` 的 `weak` 默认值也是 0，六块板的同名片返回值
  同样是 0——三处实现全在返回常量。

唯一还带逻辑的是 `PLAT_STACK_AREA == 0` 的窗口端口（x86、QEMU rv32/arm）：
如果窗口向上取整后 `brk + HEAP_GUARD` 仍低于 `stack_top - 2*stack_size`，
增长会真的发生。但那些板默认栈是 **32 KiB**，树内没有任何程序递归到
32 KiB 以上（`deep` 最多 12 KiB），所以这条分支在本仓库不可达。

## 改了什么

- `kernel/process.c`：删 `process_stack_grow()` 与
  `plat_window_grow_reserve()`；`process_stack_guard()` 溢出直接返回 0；
  exec 不再算 `grow`；注释改为 "栈 = 默认值或 `TOS_STACK()`"。
- `kernel/process.h`：只保留 `process_stack_overflow_at()`。
- `arch/arm/platform.c`、`arch/rv32/platform.c`：故障路径只查 overflow，
  消息统一成 "declare TOS_STACK() for the depth you need; killing"
  （RV32 不再有 mtval/sp 的 "能不能长" 判断）。
- 四块板 + `kernel/procfs.c`：删同名的 0 返回值与过时注释；
  `/proc/stack` 的 "default N KiB, or what the image asks, grown on a fault"
  改为 "default N KiB, or what the image asks"。
- `user/lib.h`、`user/deep.c`、`user/stk.c`、`user/py/py_mem.c`：注释跟着改
  （deep 不再说自己会被 "grown"，stk 说明没有 growth 可退）。

`cmd/tostest/emutest.go` 的期望值改动放在单独一条（`7a9651c`）：deep 现在
在 4 KiB 默认栈上被杀，同时顺手修了 4 个在本改动之前就已经过期的 cell
（窗口分档 / 栈区 / 线程名 / sleep 消息），原因写在提交说明里。

## 命令与结果

```sh
go vet ./...                                          # 无输出
go test -count=1 ./...                                # 全 PASS
go run ./cmd/tos build all                            # all 18 targets built
go run ./cmd/tostest smoke -target x86   ...          # SMOKE TEST OK
go run ./cmd/tostest smoke -target rv32  ...          # SMOKE TEST OK
go run ./cmd/tostest smoke -target rv32smp ...        # SMOKE TEST OK
go run ./cmd/tostest smoke -target arm   ...          # SMOKE TEST OK
python scripts/soak.py --cycles 3 --targets rv32,rv32smp,arm   # 3/3
python scripts/esp-c3/flash.py --full -p COM4         # flash ok
python scripts/esp-c3/accept.py -p COM4               # 42/42 passed
go run ./cmd/tostest emutest                          # EMU TEST OK, 0 missing
```

C3 实机 `/proc/stack`：

```text
stack high-water mark
  peak      0.0 KiB  by -
  default   4 KiB, or what the image asks
```

C3 实机溢出（Deep 已不再是增长路径）：

```text
[pid 22] stack overflow (sp 0x403d9ea0 left the stack);
         declare TOS_STACK() for the depth you need; killing
```

## 结论

- 硬件行为不变：四块板在 `60cee31` 之后就已经只拒绝，这次只是把死代码和
  错误文案清掉；
- x86/QEMU 上 "窗口有富余就翻倍" 也不再存在，与 "栈大小 = 声明值" 的模型一致；
- 删除后 `kernel/process.c` 少 125 行，`git grep process_stack_grow` 为 0。

## 没跑的

- **ATK M33 / Pico 2 / RP2040**：`NOT RUN`，板不在本机。改动是删除不可达路径
  与文案，仍应在下次上板时按 T3 过一遍 `deep 3` / `stk` / `prot stack`。
- **T4 soak**：`NOT RUN`。
