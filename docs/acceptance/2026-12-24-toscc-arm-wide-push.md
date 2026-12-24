# toscc ARM 第 72 轮：宽 PUSH/POP 序言（Thumb-2 T2 编码）

- 日期：2026-12-24
- 提交：`3158051`
- 目标：`arm`（Cortex-M33 / Thumb-2，`thumbv8m.main-none-eabi`）
- 板子：ATK-DNRP2350AM（Cortex-M33×2，ARM SMP 镜像），COM26 USB CDC —— 真板已测，见文末

## 改了什么

1. `goc32/internal/native32/arm.go`：PUSH 序言路径（`e.pushRegs`）原来只接受 r4-r7
   （`r < "r4" || r > "r7"` 是字符串比较，`r10 < r4` 成立，必然回退到"每寄存器一条
   STR/LDR"）。新增 `armPushReg` 放行 r4-r11，清单按 r4→r11 升序后接 `lr`；
   `r12` 仍排除（调用者保存，调用后重载）。
2. `goc32/internal/as/thumb.go`：`push`/`pop` 原来只有 T1 编码（r0-r7 + lr/pc），
   遇 r8 直接报 `push cannot move r8`。补 T2：`push` = `0xE92D`，`pop` = `0xE8BD`，
   16 位清单字段，`lr` 落 bit14、`pc` 落 bit15；非 Thumb2 架构仍报错。

文本层仍然输出 `push {…}` / `pop {…}`，所以 `arm_frame`、`arm_shrinkwrap` 这些按
文本解析的 pass 不需要改。

## 编码对照（clang 为真源）

`clang --target=thumbv8m.main-none-eabi -mcpu=cortex-m33 -mthumb -c pushchk.s`，
读 `.text` 原始字节：

```
push {r4,r5,r6,r7,r8,r9,r10,r11,lr}  2d e9 f0 4f
pop  {r4,r5,r6,r7,r8,r9,r10,r11,pc}  bd e8 f0 8f
push {r4,r5,r6,r7,lr}                f0 b5
pop  {r4,r5,r6,r7,pc}                f0 bd
```

带上编译器产出的同样是 `2de9f04f` / `bde8f08f`。

## 测试

| 级别 | 命令 | 结果 |
|---|---|---|
| T0 build | `go build ./...`（仓库根） | PASS |
| T0 vet | `go vet ./...` | PASS |
| T0 test | `go test -count=1 ./...`（仓库根） | 仅既有 `TestPinnedToolchainSources` 失败（与 baseline 相同） |
| goc32 单测 | `go test -count=1 ./...`（`goc32/`） | `goc32/internal/as` PASS（含新增 7 条 PUSH/POP 编码例）、`goc32/internal/native32` PASS |
| 大程序冒烟 | `toscc -target arm -tos . -o out.tos user\sh`、`user\py` | PASS（16595 B / 38455 B；py 是最大用户程序，宽 PUSH 大量命中） |
| T3 真板 | ATK-DNRP2350AM ARM 镜像，`/tests/a1 2000` vs `/tests/a2 2000`，同一会话交替 3 轮 | PASS，见下表（`usbpump` 全程 slot 0 / used 240 未变） |
| ARM 功能对照（QEMU mps2，非性能） | `tos build -target arm` + `tostest smoke -target arm -commands "aimark 100"` | PASS：CRC 与同镜像 clang 版逐位相同（`0xe9f5/0xe714/0x1fd7/0x8e3a/0x988c`） |
| ARM 行为套件（QEMU mps2，非性能） | `python scripts\toscc-behavior.py --arch arm` | PASS：csc/rvm/rcc、coremark、floattest、mbench、smp、csa/pvm 全绿 |

静态效果（`user\coremark`，ARM）：

| 函数 | 改前 | 改后 |
|---|---|---|
| `calc_func` | 110 | 94 |
| `core_list_mergesort` | 194 | 176 |
| `core_bench_list` | 187 | 169 |
| `matrix_test` | 88 | 76 |
| `crcu8` | 65 | 57 |

镜像 `build/opt/a1.tos` 13283 B → `a2.tos` 12685 B。

## 真板数字（2026-12-24，CoreMark 2000 迭代，tick 1 kHz）

ARM SMP 镜像 `build/tinyos-atk-dnr2350am-smp.uf2`（用户程序 clang `-O2`），
`/bin/coremark` 是 clang 基线，`/tests/a1`（本改动之前）、`/tests/a2`（本改动之后）
同会话交替各 3 轮：

| 版本 | 3 轮 ticks | 取用 | vs clang |
|---|---|---|---|
| clang -O2 `/bin/coremark` | 4086 / 4085 / 4086 | 4086 | 1.000× |
| `a1` 宽 PUSH 之前 | 10842 / 10847 / 10846 | 10846 | 2.654× |
| `a2` 宽 PUSH 之后 | 10811 / 10812 / 10812 | 10812 | 2.646× |

**结论：−34 ticks（−0.31%），基本是零收益。** 序言/尾声只占 CoreMark 的极小部分，
这又一次印证"静态指令数不是判据"（`calc_func` 110→94、`core_bench_list` 187→169
只换来 0.3%）。改动本身保留，因为它在别处成立（大程序 `user/py` 38 KB 的帧更宽）。

三轮 CRC 全部 `e9f5,e714,1fd7,8e3a,4983`，与 clang 逐位相同；`cat /proc/ktask`
每轮前后都是 `0 4096 240 240 usbpump`，USB 泵未被这批镜像干扰。

## 怎么上的板

板上 RV32 镜像里串口发 `0x04`（`%TEMP%\bootsel.py`）→ 出现 `F:` 卷 `RP2350`
（134 MB）→ 拷 `build\tinyos-atk-dnr2350am-smp.uf2`（3,146,240 B）→ 盘符消失即刷完
→ `serping.py` 见 `tos>` 确认启动。之后 `tosput` 推镜像、`runline.py` 跑。

取数过程中有好几次"串口突然 `Access denied`"，当时记成了"kill 掉持有 COM26 的进程会拖挂
CDC"，**这个结论是错的**：真因是 `runline.py` 超时收尾会发 `0x03`（^C），而 ^C 的目标
回退到"优先级最高的可运行任务"时命中了内核线程 `usbpump`，泵被杀、USB CDC 就死了。
修在 `docs/acceptance/2026-12-24-ctrl-c-kernel-thread.md`（`kernel/process.c`）。
刷机进 BOOTSEL 走串口 `0x04`，不需要人工按 BOOTSEL。
