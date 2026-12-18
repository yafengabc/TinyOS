# RV32C 完整编码与前进分支/跳转压缩（2026-12-18）

```text
commit:            3eb5654
baseline:          2568613
target/config:     toscc host，-target esp32c3（默认 RVC 与 -no-rvc 对照）；内核镜像不变
board/port:        ESP32-C3-MINI-1 COM4 CH343 UART0（115200）
T0:                PASS（goc32、goc32/internal/native32、internal/as、internal/ld 全部 go test；
                   TinyOS go build/vet、tos build -target rv32；hello 单文件 1169 -> 953 B）
T1/T2/T4:          NOT RUN（仅 toscc 汇编器/链接器/CLI 选项接线，内核镜像不变）
T3:                PASS（C3 COM4：默认 RVC fair 3 轮 + `-no-rvc` 1 轮 + diff_const/diff_misc）
NOT RUN 硬件:      RP2350 / RP2040 / ESP32-P4 / ATK 未接
```

## 补齐的 RV32C 基础指令

排除 FP（F/D）与 RV64C 专用编码后，RV32C 基础集合已全部覆盖：

- 新增：`c.jal`（同 section `call` / `jal ra`，±2 KiB）、`c.lui`（`li` 高位
  常量，支持 `c.lui + c.addi` 组合）、`c.jr` / `c.jalr`（`jalr` 零偏移）、
  `c.nop`、`c.ebreak`。
- 扩展：`c.add` 使用完整 32 个寄存器（不再限制低寄存器），`mv rd, zero` /
  `add rd, zero, rs` / `add rd, rs, zero` 折叠为 `c.li` / `c.mv`。
- 新增编码已用 `riscv32-unknown-elf-as` 对拍字节并写入 `TestRV32RVCEncodings`。

## 前进分支/跳转压缩

- `as.Assemble` 的布局迭代新增 `short` line 集合（与 Thumb 的 `widen` 对称）：
  - 首次 sizing 对前向标签保持 32-bit；
  - emit 阶段发现前向 `j` / `jal` / `beqz` / `bnez` 在最终布局范围内可压缩时，
    请求下一轮以 2-byte 形式重排；
  - 压缩只会缩短距离，布局单调收敛（最多 32 轮），并生成 `RVCJ` / `RVCB`
    重定位交给链接器在 call 松弛后修正最终偏移。
- 同 section 的 `call` 现在可直接编码为 `c.jal`；跨 section `call` 仍由链接器
  松弛为 4 字节 `jal`。
- 链接器在启用 RVC 时写入 `EF_RISCV_RVC`（`e_flags = 1`），与 GNU as 及工具链
  约定一致；新增 `TestRVCElfFlag`。
- 新单测覆盖前进 `beqz`/`bnez`/`j`/`jal` 压缩、高寄存器分支不压缩、
  `c.jal` 自调用以及新增编码。

## 体积（`bench_fair.c`）

| 组合 | raw ELF | LZ4TOS payload | `.tos` 文件 |
|---|---:|---:|---:|
| 上一提交默认 RVC | 3197 B | 1942 B | 1970 B |
| 当前默认 RVC | **3101 B** | **1900 B** | **1928 B** |
| 上一提交 `-no-rvc` | 3805 B | 2200 B | 2228 B |
| 当前 `-no-rvc` | 3805 B | 2200 B | 2228 B |

默认 RVC raw 再减 96 B。其他程序：
- `diff_const.c`：raw 3657→3609 B，LZ4TOS 2522→2496 B
- `diff_misc.c`：raw 2921→2809 B，LZ4TOS 2133→2045 B
- `user/hello.c`：raw 1201→1169 B，LZ4TOS 974→953 B

## C3 COM4 实测（校验和一致）

| 内核 | 上一提交 | 当前 |
|---|---:|---:|
| fib | 13-14 ms | 14 ms |
| loop | 106-107 ms | 107 ms |
| array | 241 ms | 241 ms |
| div | 657 ms | 656-657 ms |
| chase | 216 ms | **190 ms** |
| switch | 230-231 ms | 230 ms |

`-no-rvc` 对照 1 轮：fib 17、loop 107、array 258、div 657、chase 216、
switch 230 ms；校验和一致。

`diff_const.c` 输出 `-985298610 / 2069347489 / -390901964` + `diff ok`；
`diff_misc.c` 输出 `7313 2368 -1043735301 124819 -1573866608 14165` + `misc ok`。
