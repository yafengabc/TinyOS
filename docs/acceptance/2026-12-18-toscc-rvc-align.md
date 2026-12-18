# RV32C 标签对齐与 NOP 填充（2026-12-18）

```text
commit:            524aff7
baseline:          c685b9f
target/config:     toscc host，-target esp32c3（RV32IMC）；内核镜像不变
board/port:        ESP32-C3-MINI-1 COM4 CH343 UART0（115200）
T0:                internal/as 与 goc32 go test PASS
T1/T2/T4:          NOT RUN（仅汇编器/后端改动）
T3:                PASS（C3 COM4：fair 3 轮 + diff_const/diff_misc 校验）
```

- 后端在基本块标签前插 `.balign 4`；汇编器执行段对齐填充从零字节改为
  NOP（RVC 用 `c.nop`，非 RVC 用 4 字节 `nop`），避免执行到填充字节。
- 修复了大部分 RVC switch 性能回退：switch 267→244 ms；当前 C3：
  fib 14、loop 107、array 241、div 657、chase 216、switch 244 ms。
- 体积：`bench_fair.c` raw 3629 B / LZ4TOS 2096 B（对齐前 3549/2049，
  原始 `e0129bc` 4221/2286）；`diff_const` 3945/2679，`diff_misc` 3273/2301；
  差分输出与 clang/基线一致。
- 单测覆盖 RVC `.balign 4` 用 `c.nop` 填充编码。
