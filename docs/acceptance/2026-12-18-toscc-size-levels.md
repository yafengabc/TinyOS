# toscc `-Os` / `-Oz` 循环展开体积档位（2026-12-18）

```text
commit:            aa28ef6
baseline:          5bf1beb
target/config:     toscc host，-target esp32c3；分别测试默认/O2、-Os、-Oz；内核镜像不变
board/port:        ESP32-C3-MINI-1 COM4 CH343 UART0（115200）
T0:                PASS（goc32、internal/native32、internal/as、internal/ld 全部 go test；
                   TinyOS go build/vet、tos build -target rv32；hello 单文件）
T1/T2/T4:          NOT RUN（仅 toscc CLI/后端选项改动，内核镜像不变）
T3:                PASS（C3 COM4：默认镜像与原 3eb5654 逐字节相同；-Os 2 轮、-Oz 3 轮；
                   -Oz diff_const/diff_misc 校验）
NOT RUN 硬件:      RP2350 / RP2040 / ESP32-P4 / ATK 未接
```

- `toscc` 新增 `-O2`（默认）、`-Os`、`-Oz`：
  - `EmitOptions.SizeLevel` 经 `EmitRV32Opt` 传入 RV32 peephole；
  - `-Os` 将循环展开因子上限限制为 **4x**（`rv32UnrollLoopsLimit`）；
  - `-Oz` 完全关闭 RV32 循环展开，保持 rolled loop；
  - 默认输出逐字节不变，`-O2` 等价于默认。
- 新增 `TestRV32UnrollSizeLevels`，验证默认 16x、`-Os` 4x、`-Oz` rolled loop。

## 体积（`bench_fair.c`）

| 编译方式 | raw ELF | LZ4TOS payload | `.tos` 文件 |
|---|---:|---:|---:|
| toscc 默认（`-O2`） | 3101 B | 1900 B | 1928 B |
| toscc `-Os` | 2461 B | 1871 B | 1899 B |
| toscc `-Oz` | **2077 B** | **1742 B** | **1770 B** |
| clang `-O2`（对照） | 1926 B | 1528 B | 1556 B |
| clang `-Oz`（对照） | 1734 B | 1347 B | 1375 B |

`-Oz` 相比默认：raw **-1024 B（-33.0%）**，`.tos` 文件 **-158 B（-8.2%）**。
`-Oz` 下 `diff_const.c` raw 3369 / `.tos` 2502 B；`diff_misc.c` raw 2265 / `.tos` 1996 B。

## C3 COM4 实测（校验和一致）

| 内核 | 默认（同 3eb5654 镜像） | `-Os` | `-Oz` | clang `-O2` 参考 |
|---|---:|---:|---:|---:|
| fib | 14 ms | 13-14 ms | 13-14 ms | 15 ms |
| loop | 107 ms | 137 ms | 193 ms | 290 ms |
| array | 241 ms | 266 ms | 429 ms | 396 ms |
| div | 657 ms | 656-657 ms | 657 ms | 734 ms |
| chase | 190 ms | 239 ms | 283 ms | 232 ms |
| switch | 230 ms | 230-231 ms | 230-231 ms | 248 ms |

- 默认镜像与上一提交 `3eb5654` 的 `fair_rvcfinal.tos` SHA-256 完全相同，默认 C3 3 轮结果直接适用。
- `-Oz` 3 轮校验和一致；`-Os` 2 轮校验和一致。
- `-Oz` `diff_const.c` 输出 `-985298610 / 2069347489 / -390901964` + `diff ok`；
  `diff_misc.c` 输出 `7313 2368 -1043735301 124819 -1573866608 14165` + `misc ok`。
