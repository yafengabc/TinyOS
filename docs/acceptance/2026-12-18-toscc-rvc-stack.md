# RV32C 栈访问压缩：c.lwsp/c.swsp（2026-12-18）

```text
commit:            05da89b
baseline:          4705573（RVC 起步验收卡）
target/config:     toscc host，-target esp32c3（RV32IMC）；内核镜像不变
board/port:        ESP32-C3-MINI-1 COM4 CH343 UART0（115200）
T0:                goc32/internal/as 与 goc32 go test PASS
T1/T2/T4:          NOT RUN（仅编译器/汇编器改动）
T3:                PASS（C3 COM4：fair 3 轮 + diff_const/diff_misc 校验）
NOT RUN 硬件:      RP2350 / RP2040 / ESP32-P4 / ATK 未接
```

新增 `c.lwsp`/`c.swsp`（`lw/sw rd, off(sp)`，off 为 4 的倍数且
0..252），压缩函数 prologue/epilogue 与栈 spill；单测覆盖已知 clang 编码
`sw ra,12(sp)=0xc606`、`lw ra,12(sp)=0x40b2`、`lw ra,28(sp)=0x40f2`。

| `bench_fair.c` | raw ELF | LZ4TOS payload | .tos 文件 |
|---|---:|---:|---:|
| 上一版 RVC 起步 | 3741 B | 2205 B | 2233 B |
| 本提交 | **3549 B** | **2049 B** | **2077 B** |

相对原始 `e0129bc`（4221 / 2286 / 2314 B）：raw -672 B（-15.9%），
LZ4TOS payload -237 B（-10.4%）。`diff_const.c` raw 3865 / LZ4TOS 2622；
`diff_misc.c` raw 3177 / LZ4TOS 2222。

C3 3 轮（校验和与 clang/基线一致）：fib 14-15 ms、loop 108-109 ms、
array 241 ms、div 676-677 ms、chase 216 ms、switch 267-268 ms。
switch 在 RVC 下的性能回退仍待后续处理（与压缩后取指/布局相关）；
完整 P1-1 跨块分配、P1-2 phi 版 mem2reg、P1-3 IR LICM 与更多 RVC 形状
仍为后续项。
