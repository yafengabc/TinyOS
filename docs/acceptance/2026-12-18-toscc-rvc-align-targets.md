# RV32C 仅对齐分支目标，消除 fallthrough NOP（2026-12-18）

```text
commit:            d235d3b
baseline:          2abd378
target/config:     toscc host，-target esp32c3（RV32IMC）；内核镜像不变
board/port:        ESP32-C3-MINI-1 COM4 CH343 UART0（115200）
T0:                goc32/internal/native32 与 internal/as 测试 PASS
T1/T2/T4:          NOT RUN（仅后端对齐 pass 改动）
T3:                PASS（C3 COM4：fair 3 轮 + diff_const/diff_misc）
```

对齐逻辑从“所有 label”改为“被 branch/jump 引用的目标 + 无条件控制转移后的 label”；
避免在非目标 fallthrough label 前执行 `c.nop` 填充。

- `bench_fair.c` raw 3581→3533 B，LZ4TOS 2061→2037 B。
- `diff_const` 3833/2618，`diff_misc` 3129/2218。
- C3 3 轮：fib 14、loop 107、array 241、div 657、chase 215、switch 230-231 ms
  （switch 从 243 恢复到未压缩基线水平）；校验和与 clang/基线一致。
