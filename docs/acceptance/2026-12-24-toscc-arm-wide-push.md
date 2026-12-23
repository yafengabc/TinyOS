# toscc ARM 第 72 轮：宽 PUSH/POP 序言（Thumb-2 T2 编码）

- 日期：2026-12-24
- 提交：`3158051`
- 目标：`arm`（Cortex-M33 / Thumb-2，`thumbv8m.main-none-eabi`）
- 板子：ATK-DNRP2350AM（Cortex-M33×2）—— **本轮真板 `NOT RUN`**，见文末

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
| T1/T2/T3 真板 | ATK-DNRP2350AM ARM 镜像 | **NOT RUN** |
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

## 为什么真板 NOT RUN

ARM 数字只能在 ARM 镜像上取，而板子当前跑 RV32 镜像。RP2350 换镜像必须
BOOTSEL（固件没有 1200-baud touch、没有 bootsel 命令，板上也没有 SWD 探针）。
本轮这一侧没有可用的引导路径，等待人工把
`build/tinyos-atk-dnr2350am-smp.uf2`（用户程序 clang `-O2`，`/bin/coremark` 即基线）
拖进 RP2350 盘后，用 `tosput` 推 `build/opt/a2.tos` 到 `/tests/a2`，同一会话交替 A/B。
