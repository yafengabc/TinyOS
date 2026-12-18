# RV32C 回边分支/跳转压缩（2026-12-18）

```text
commit:            00cb94a
baseline:          9661b0e
target/config:     toscc host，-target esp32c3（RV32IMC）；内核镜像不变
board/port:        ESP32-C3-MINI-1 COM4 CH343 UART0（115200）
T0:                internal/as go test PASS
T1/T2/T4:          NOT RUN（仅汇编器改动）
T3:                PASS（C3 COM4：fair 3 轮 + diff_const/diff_misc）
```

对已在当前 section 前面定义的目标（回边，sizing pass 可确定）压缩：
`beqz/bnez` -> `c.beqz/c.bnez`（低寄存器、±256 范围），`j` -> `c.j`
（±2048 范围）；前向标签继续 4 字节重定位，保证两遍汇编大小一致。
编码经 `riscv32-unknown-elf-as` 对拍。

`bench_fair.c` raw 3597→3581 B，LZ4TOS 2080→2061 B；
`diff_const` 3881/2622，`diff_misc` 3177/2239。

C3 3 轮：fib 14-15、loop 107、array 241-242、div 657、chase 215-216、
switch 243 ms；校验和与 clang/基线一致。
