# toscc `-rvc` / `-no-rvc` 编译选项（2026-12-18）

```text
commit:            638f42e
baseline:          2889d88
target/config:     toscc host，-target esp32c3 / rv32 / rv32nc / arm；内核镜像不变
board/port:        ESP32-C3-MINI-1 COM4 CH343 UART0（115200）
T0:                PASS（goc32、goc32/internal/native32、goc32/internal/as go test；
                   TinyOS go build/vet、tos build -target rv32；hello 单文件）
T1/T2/T4:          NOT RUN（仅 toscc CLI 与汇编选项接线改动，内核镜像不变）
T3:                PASS（C3 COM4：fair 3 轮 + diff_const/diff_misc；另跑 -no-rvc 对照）
NOT RUN 硬件:      RP2350 / RP2040 / ESP32-P4 / ATK 未接
```

- 新增 `-rvc` / `-no-rvc` 覆盖 target 默认值；目标默认不变：
  `rv32`/`esp32c3` 默认开，`rv32nc` 默认关；`rv32nc -rvc` 可显式强制开，
  `rv32 -no-rvc` / `esp32c3 -no-rvc` 强制关。非 RV32 目标显式传任一选项会报错退出。
- 解析后的值同时传给 C 编译对象和 `.S` 汇编（crt0/syscall/默认 heap note）。
  默认 ESP32-C3 下 crt0/syscall 也开始压缩，fair raw 再减 16 B。
- 单测 `TestResolveRVC` 覆盖目标默认与覆盖/错误组合；`TestBuildAsmRVC`
  验证 `.S` 输入在 RVC 开/关时的编码长度。

## 选项与体积（`bench_fair.c`）

| 组合 | raw ELF | LZ4TOS payload | `.tos` 文件 |
|---|---:|---:|---:|
| `-target esp32c3` 默认（RVC 开） | **3517 B** | **2022 B** | **2050 B** |
| `-target esp32c3 -no-rvc` | 4221 B | 2286 B | 2314 B |
| `-target rv32nc` 默认 | 4221 B | 2286 B | 2314 B |
| `-target rv32nc -rvc` | 3517 B | 2022 B | 2050 B |

`-no-rvc` 与 `rv32nc` 默认输出一致，回到原始 32-bit 基线体积；
`rv32nc -rvc` 与默认 RVC 输出一致。差分程序默认 RVC：
`diff_const.c` raw 3817 / LZ4TOS 2604 B，`diff_misc.c` raw 3113 / LZ4TOS 2203 B。

## C3 COM4 实测（校验和与 clang/基线一致）

- 默认 RVC 3 轮：fib 14、loop 107、array 241-242、div 657、chase 216、
  switch 230-231 ms。
- `-no-rvc` 对照 1 轮：fib 17、loop 107、array 258、div 657、chase 216、
  switch 231 ms；校验和一致，确认关闭压缩路径可正常运行。
- `diff_const.c` 输出 `-985298610 / 2069347489 / -390901964` + `diff ok`；
  `diff_misc.c` 输出 `7313 2368 -1043735301 124819 -1573866608 14165` + `misc ok`。
