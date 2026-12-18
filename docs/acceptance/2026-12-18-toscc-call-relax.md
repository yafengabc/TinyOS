# RV32 链接期 call 松弛（auipc+jalr → jal）（2026-12-18）

```text
commit:            5e1e341
baseline:          95fa38b
target/config:     toscc host，-target esp32c3（默认 RVC 与 -no-rvc 对照）；内核镜像不变
board/port:        ESP32-C3-MINI-1 COM4 CH343 UART0（115200）
T0:                PASS（goc32、goc32/internal/native32、goc32/internal/as、goc32/internal/ld
                   go test；TinyOS go build/vet、tos build -target rv32；hello 单文件）
T1/T2/T4:          NOT RUN（仅 toscc 汇编器/链接器改动，内核镜像不变）
T3:                PASS（C3 COM4：默认 RVC fair 3 轮 + `-no-rvc` 1 轮 + diff_const/diff_misc）
NOT RUN 硬件:      RP2350 / RP2040 / ESP32-P4 / ATK 未接
```

- 链接器在布局后把 `RVCall`（auipc+jalr，8 字节）改写为单条 4 字节
  `jal ra, S+A`，目标不在 ±1 MiB 范围时保留原双指令。每次缩放 4 字节不破坏
  指令/标签对齐；多轮布局直到没有新的 call 进入范围。
- 所有 RV32 分支/跳转（含压缩 `c.j`、`c.beqz`、`c.bnez`）现在都通过重定位
  记录目标：新增 `RVCJ`/`RVCB`，链接器在 call 缩小后按最终地址重新编码。
  `TestRV32CallRelaxation` 与 `TestRV32RVCBranchRelaxation` 覆盖 call 缩小
  后的内部 jal/j、c.j、c.beqz 目标修正和后续符号偏移。

## 体积（`bench_fair.c`）

| 组合 | raw ELF | LZ4TOS payload | `.tos` 文件 | span hint |
|---|---:|---:|---:|---:|
| 上一提交（`95fa38b`）默认 RVC | 3517 B | 2022 B | 2050 B | 12288 |
| 当前默认 RVC | **3277 B** | **1998 B** | **2026 B** | **8192** |
| 上一提交 `-no-rvc` | 4221 B | 2286 B | 2314 B | 12288 |
| 当前 `-no-rvc` | **3997 B** | **2284 B** | **2312 B** | 12288 |

默认 RVC raw 减少 240 B（-6.8%），并且窗口 hint 从 12 KiB 降到 8 KiB。
差分程序：`diff_const.c` raw 3737 / LZ4TOS 2581 B（`.tos` 2609 B），
`diff_misc.c` raw 3001 / LZ4TOS 2184 B（`.tos` 2212 B）。

## C3 COM4 实测（校验和一致）

- 默认 RVC 3 轮：fib 13-14、loop 106-107、array 241、div 657、chase 216、
  switch 230 ms；与基线校验和完全一致。
- `-no-rvc` 对照 1 轮：fib 17、loop 107、array 258、div 657、chase 216、
  switch 230 ms；校验和一致。
- `diff_const.c` 输出 `-985298610 / 2069347489 / -390901964` + `diff ok`；
  `diff_misc.c` 输出 `7313 2368 -1043735301 124819 -1573866608 14165` + `misc ok`。
