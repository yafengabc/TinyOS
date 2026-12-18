# RV32 尾调用优化与栈逃逸分析（2026-12-18）

```text
commit:            547b6e8
baseline:          18edb75
target/config:     toscc host，-target esp32c3（默认 RVC 与 -no-rvc 对照）；内核镜像不变
board/port:        ESP32-C3-MINI-1 COM4 CH343 UART0（115200）
T0:                PASS（goc32、goc32/internal/native32、internal/as、internal/ld 等全部 go test；
                   TinyOS go build/vet、tos build -target rv32；hello 单文件 1233 -> 993 B）
T1/T2/T4:          NOT RUN（仅 toscc 后端/汇编器改动，内核镜像不变）
T3:                PASS（C3 COM4：默认 RVC fair 3 轮 + `-no-rvc` 1 轮 + diff_const/diff_misc）
NOT RUN 硬件:      RP2350 / RP2040 / ESP32-P4 / ATK 未接
```

- 在 `EmitRV32` 入口新增尾调用 pass：把立即返回结果的直接 `call`（或 void 返回后忽略结果的 call）
  改为尾调用；发射器先恢复当前栈帧与 callee-saved 寄存器，再 `j callee`，
  由被调函数直接返回给当前函数的调用者。
- 为保证正确性，pass 做保守的栈逃逸分析：
  - 标记所有 `alloca` 派生的值（含 GEP、cast、phi/select、运算传播）；
  - 跟踪存入局部指针 alloca 的栈指针，对经由本地内存 load 出的值保守标记；
  - 若栈指针被存入非局部位置或传给任何函数，则整个函数不做尾调用；
  - 有栈参数调用、间接调用、`llvm.*` intrinsic、可变参数函数均跳过。
- 当函数所有返回路径都变成尾调用时，不再发射不可达的 epilogue 标签和
  `ret` 序列。
- 汇编器允许未定义的 `j`/`jal` 目标生成 `RVJal` 重定位，支持跨翻译单元尾调用；
  链接器继续解析并做 call 松弛。
- 单测：`TestRV32TailCallDirectReturn`、`TestRV32TailCallVoidWrapper`、
  `TestRV32TailCallRejectsStackPointerArg`、`TestRV32TailCallRejectsNonReturnedResult`
  （含不可达 epilogue 检查）。

## 体积（`bench_fair.c`）

| 组合 | raw ELF | LZ4TOS payload | `.tos` 文件 |
|---|---:|---:|---:|
| 上一提交默认 RVC | 3277 B | 1998 B | 2026 B |
| 当前默认 RVC | **3229 B** | **1960 B** | **1988 B** |
| 上一提交 `-no-rvc` | 3997 B | 2284 B | 2312 B |
| 当前 `-no-rvc` | **3901 B** | **2239 B** | **2267 B** |

差分程序：`diff_const.c` raw 3737→3705 B / LZ4TOS 2581→2549 B；
`diff_misc.c` raw 3001→2953 B / LZ4TOS 2184→2148 B。
`user/hello.c` 单文件 `.tos` raw 1297→1233 B / LZ4TOS 1030→993 B。

## C3 COM4 实测（校验和一致）

- 默认 RVC 3 轮：fib 13-14、loop 106-107、array 241-242、div 657、
  chase 215-216、switch 230 ms。
- `-no-rvc` 对照 1 轮：fib 17、loop 107、array 257、div 657、chase 216、
  switch 230 ms；校验和一致。
- `diff_const.c` 输出 `-985298610 / 2069347489 / -390901964` + `diff ok`；
  `diff_misc.c` 输出 `7313 2368 -1043735301 124819 -1573866608 14165` + `misc ok`。
