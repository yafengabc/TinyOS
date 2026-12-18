# toscc ELF 去 section header 精简（2026-12-18）

```text
commit:            43a7cbb
baseline:          49bf197
target/config:     toscc host，-target esp32c3（默认 / -Os / -Oz）；内核镜像不变
board/port:        ESP32-C3-MINI-1 COM4 CH343 UART0（115200）
T0:                PASS（goc32、internal/native32、internal/as、internal/ld 全部 go test；
                   TinyOS go build/vet、tos build -target rv32；hello 单文件 944 -> 813 B）
T1/T2/T4:          NOT RUN（仅 toscc ELF 输出/打包改动，内核镜像不变）
T3:                PASS（C3 COM4：默认 fair 3 轮 + -Oz 1 轮 + diff_const/diff_misc）
NOT RUN 硬件:      RP2350 / RP2040 / ESP32-P4 / ATK 未接
```

- 新增 `ld.Options.Trim`：在链接完成后按所有 file-backed `PT_LOAD` 的最大结束位置
  截断文件，清零 `e_shoff/e_shentsize/e_shnum/e_shstrndx`，去掉 `.text/.data/.bss`
  section header 和 `.shstrtab`（与 clang build 路径的 `TrimELFSections` 一致）。
- TinyOS 加载器只使用 program header 表；`toscc` 打包 `.tos` 时始终启用 Trim。
- 新增 `TestTrimSections`，验证裁剪后文件变小、`e_shoff == 0` 且 `debug/elf` 仍可解析。

## 体积（`bench_fair.c`）

| 编译方式 | raw ELF | LZ4TOS payload | `.tos` 文件 |
|---|---:|---:|---:|
| toscc 默认（trim 前） | 3101 B | 1900 B | 1928 B |
| toscc 默认（trim 后） | **2836 B** | **1745 B** | **1773 B** |
| toscc `-Os`（trim 后） | 2196 B | 1714 B | 1742 B |
| toscc `-Oz`（trim 后） | **1812 B** | **1587 B** | **1615 B** |
| clang `-O2`（对照） | 1926 B | 1528 B | 1556 B |
| clang `-Oz`（对照） | 1734 B | 1347 B | 1375 B |

- 默认 `.tos` 文件减少 **155 B（-8.0%）**，raw 减少 265 B。
- `-Oz` 现在 raw 1812 B 已小于 clang `-O2` 的 1926 B；`.tos` 文件 1615 B 仅比 clang O2 多 59 B。
- `diff_const.c`：raw 3344 B / LZ4TOS payload 2336 B / `.tos` 2364 B；
  `diff_misc.c`：raw 2544 B / LZ4TOS payload 1890 B / `.tos` 1918 B。
- `user/hello.c` 单文件：raw 1169→944 B，`.tos` 文件 981→813 B。

## C3 COM4 实测（校验和一致）

- 默认 RVC 3 轮：fib 13-14、loop 107、array 241-242、div 656-657、chase 190、
  switch 230-231 ms（与 trim 前相同，验证裁剪 ELF 可正常加载执行）。
- `-Oz` 1 轮：fib 13、loop 193、array 429、div 657、chase 283、switch 230 ms；
  校验和一致。
- `diff_const.c` 输出 `-985298610 / 2069347489 / -390901964` + `diff ok`；
  `diff_misc.c` 输出 `7313 2368 -1043735301 124819 -1573866608 14165` + `misc ok`。
