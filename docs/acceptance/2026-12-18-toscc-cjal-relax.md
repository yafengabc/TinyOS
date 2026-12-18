# RV32 链接期 `c.jal` / `c.j` 松弛（2026-12-18）

```text
commit:            6673a90
baseline:          4e38d30（文档 HEAD；代码基线 43a7cbb）
target/config:     toscc host，-target esp32c3（默认 / -Oz / -no-rvc 对照）；内核镜像不变
board/port:        ESP32-C3-MINI-1 COM4 CH343 UART0（115200）
T0:                PASS（goc32、internal/native32、internal/as、internal/ld 全部 go test；
                   TinyOS go build/vet、tos build -target rv32；hello 单文件 896 -> 766 B）
T1/T2/T4:          NOT RUN（仅 toscc 链接器松弛改动，内核镜像不变）
T3:                PASS（C3 COM4：默认 fair 3 轮 + -Oz fair 3 轮 + diff_const/diff_misc）
NOT RUN 硬件:      RP2350 / RP2040 / ESP32-P4 / ATK 未接
```

- 链接器松弛扩展：
  - 启用 RVC 时，`RVCall`（8 B）在 ±2 KiB 内直接变成 2 B `c.jal`；
  - 4 B `RVJal`（`rd=0/1`，含跨 section `call` 先松弛成的 `jal` 和尾部 `j`）
    在 ±2 KiB 内变成 2 B `c.j` / `c.jal`（`RVCJ` 重定位保留 funct3）；
  - 超范围时保持 `jal`（4 B）。
- **对齐保护**：2-byte 缩短会改变后续分支目标的对齐，因此收集 section 内被
  `RVCall`/`RVJal`/`RVBranch`/`RVCJ`/`RVCB` 引用的 4 字节对齐符号作为 anchor，
  每两个 anchor 之间只允许偶数次 2-byte 缩短；奇数时保留一个 4-byte `jal`。
  这恢复了 switch/chase 的取指对齐，避免此前无约束 `c.jal` 松弛导致的
  switch 230→267 / div 657→676 ms 回退。
- 新增测试：`TestRV32CallRelaxToCJal`、`TestRV32CJalKeepsAlignedBranchTarget`、
  `TestRV32CJalPairsBeforeAlignedTarget`。

## 体积（`bench_fair.c`）

| 编译方式 | raw ELF | LZ4TOS payload | `.tos` 文件 |
|---|---:|---:|---:|
| trim 基线默认 | 2836 B | 1745 B | 1773 B |
| 当前默认 | **2756 B** | **1678 B** | **1706 B** |
| trim 基线 `-Oz` | 1812 B | 1587 B | 1615 B |
| 当前 `-Oz` | **1716 B** | **1510 B** | **1538 B** |
| 当前 `-no-rvc` | 3540 B | 2047 B | 2075 B |
| clang `-O2` 对照 | 1926 B | 1528 B | 1556 B |
| clang `-Oz` 对照 | 1734 B | 1347 B | 1375 B |

- 默认 `.tos` 再减 67 B（-3.8%），相对 clang O2 只差 150 B（+9.6%）。
- `-Oz` raw 1716 B 已小于 clang `-Oz` 的 1734 B；`.tos` 1538 B 已小于 clang
  `-O2` 的 1556 B（仍大于 clang `-Oz` 1375 B）。
- 差分程序默认：`diff_const.c` raw 3328 / LZ4TOS payload 2322 / `.tos` 2350 B；
  `diff_misc.c` raw 2496 / LZ4TOS payload 1851 / `.tos` 1879 B。
- `user/hello.c`：raw 944→896 B，`.tos` 813→766 B。

## C3 COM4 实测（校验和一致）

| 内核 | 默认（3 轮） | `-Oz`（3 轮） | clang `-O2` 参考 |
|---|---:|---:|---:|
| fib | 13-14 ms | 13 ms | 15 ms |
| loop | 106-107 ms | 193-194 ms | 290 ms |
| array | 241-242 ms | 429-430 ms | 396 ms |
| div | 657 ms | 657 ms | 734 ms |
| chase | 190 ms | 283-284 ms | 232 ms |
| switch | 230 ms | 230 ms | 248 ms |

`diff_const.c` 输出 `-985298610 / 2069347489 / -390901964` + `diff ok`；
`diff_misc.c` 输出 `7313 2368 -1043735301 124819 -1573866608 14165` + `misc ok`。
