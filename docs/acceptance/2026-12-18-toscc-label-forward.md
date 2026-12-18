# RV32 跨 fallthrough label 的槽转发（2026-12-18）

```text
commit:            acf76df
baseline:          48e5484
target/config:     toscc host，-target esp32c3（默认 RVC 与 -no-rvc 对照）；内核镜像不变
board/port:        ESP32-C3-MINI-1 COM4 CH343 UART0（115200）
T0:                PASS（goc32、goc32/internal/native32、internal/as、internal/ld 全部 go test；
                   TinyOS go build/vet、tos build -target rv32；hello 单文件 1233->1201 raw）
T1/T2/T4:          NOT RUN（仅 toscc 后端 peephole 改动，内核镜像不变）
T3:                PASS（C3 COM4：默认 RVC fair 3 轮 + `-no-rvc` 1 轮 + diff_const/diff_misc）
NOT RUN 硬件:      RP2350 / RP2040 / ESP32-P4 / ATK 未接
```

- RV32 peephole 的槽缓存（frame offset <-> register）过去在每个 label 都清空；
  现在只在被 branch/jump 引用（或 `.word` 引用）的 label 以及无条件控制转移
  （`j` / `ret` / `jr` / `call` 等）之后清空。
- 未被引用的 label 只能由 fallthrough 到达，可以保留直线状态：包装函数（如
  `tos_sys0`）的入口 label 之后参数 `sw/lw` 可以完全转发，死 store 被删除，
  无剩余栈访问时 `rv32ShrinkFrameSpace` 连栈帧调整一起去掉。
- 新增 `TestPeepholeForwardsAcrossUntargetedLabel`、
  `TestPeepholeClearsStateAtBranchTargetLabel`、
  `TestPeepholeClearsStateAfterJumpAtLabel`。

## 体积（`bench_fair.c`）

| 组合 | raw ELF | LZ4TOS payload | `.tos` 文件 |
|---|---:|---:|---:|
| 上一提交默认 RVC | 3229 B | 1960 B | 1988 B |
| 当前默认 RVC | **3197 B** | **1942 B** | **1970 B** |
| 上一提交 `-no-rvc` | 3901 B | 2239 B | 2267 B |
| 当前 `-no-rvc` | **3805 B** | **2200 B** | **2228 B** |

差分程序：`diff_const.c` raw 3705→3657 B / LZ4TOS 2549→2522 B；
`diff_misc.c` raw 2953→2921 B / LZ4TOS 2148→2133 B。
`user/hello.c` 单文件 raw 1233→1201 B / LZ4TOS 993→974 B。

## C3 COM4 实测（校验和一致）

- 默认 RVC 3 轮：fib 13-14、loop 106-107、array 241、div 657、chase 216、
  switch 230-231 ms。
- `-no-rvc` 对照 1 轮：fib 17、loop 107、array 258、div 657、chase 216、
  switch 230 ms；校验和一致。
- `diff_const.c` 输出 `-985298610 / 2069347489 / -390901964` + `diff ok`；
  `diff_misc.c` 输出 `7313 2368 -1043735301 124819 -1573866608 14165` + `misc ok`。
