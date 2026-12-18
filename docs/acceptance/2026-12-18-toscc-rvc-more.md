# RV32C 扩展 ALU/移位/栈地址压缩（2026-12-18）

```text
commit:            95fbdf3
baseline:          8bbb4ee
target/config:     toscc host，-target esp32c3（RV32IMC）；内核镜像不变
board/port:        ESP32-C3-MINI-1 COM4 CH343 UART0（115200）
T0:                internal/as 与 goc32 go test PASS
T1/T2/T4:          NOT RUN（仅汇编器改动）
T3:                PASS（C3 COM4：fair 3 轮 + diff_const/diff_misc）
```

新增 RVC 编码（经 `riscv32-unknown-elf-as` 对拍字节）：
`c.addi16sp`、`c.addi4spn`、`c.sub`/`c.xor`/`c.or`/`c.and`、
`c.slli`/`c.srli`/`c.srai`、`c.andi`。

体积：`bench_fair.c` raw 3629→3597 B，LZ4TOS 2096→2080 B；
`diff_const` 3897/2639，`diff_misc` 3193/2259。

C3 3 轮（校验和一致）：fib 14、loop 106-107、array 241-242、
div 657、chase 215-216、switch 243 ms。差分输出与 clang/基线一致。
