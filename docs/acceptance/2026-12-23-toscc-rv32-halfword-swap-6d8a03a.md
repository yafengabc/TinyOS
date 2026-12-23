# toscc RV32 第五十一轮：16 位半字合并折成一次字节搬移，真板 5753 → 5730

- **commit**: `6d8a03a`
- **环境**: 真板 ATK-DNRP2350AM（Hazard3 RV32 ×2 @150 MHz，tick 1 kHz），USB CDC COM26
- **镜像**: `build/opt/sw9.tos`（LZ4 信封 14326 B，裸文本 22796 B）／基线 `build/opt/da5.tos`（14340 B，裸文本 22812 B）

## 变更

按分项基准找 `core_bench_list` 的差距（5783 ms 里占绝对主导）时，逐函数静态对照 clang
发现 `cmp_idx` 是 17 条对 clang 9 条。它的 C 是

```c
a->data16 = (a->data16 & 0xff00) | (0x00ff & (a->data16 >> 8));
```

后端把它发成 5 条：

```
lhu  a4, 0(a3)
srli a1, a4, 8
andi a4, a4, -256
or   a4, a4, a1
sh   a4, 0(a3)
```

而 `(v & 0xff00) | (v >> 8)` 的高字节原地保留、把它复制进低字节，等价于"读偏移 1 的字节、
写偏移 0 的字节"：

```
lbu  a4, 1(a3)
sb   a4, 0(a3)
```

新增 `rv32FoldHalfwordSwap`（`goc32/internal/native32/rv32_swap16.go`，门禁 `TOSCC_NO_SWAP16`），
挂在 peephole 末尾 `rv32DropDeadAlu` 之后——掩码类 pass 是把这个形态造出来的那一层，所以
只能在最终形态上找。`cmp_idx` 由 17 条降到 9 条，与 clang 相同。

**配套：汇编级活跃性分析**（`rv32_liveness.go`，`rv32LiveAfter`）。旧 peephole 判断"值是否还
活着"是向文本前扫到最近标号就停，`cmp_idx` 里被改写的寄存器在 4 行之后（跨一个跳转目标）
才被重新定义，于是被判成活的，折叠一次都不触发。新 pass 按"标号起块 + 末条分支定后继"建
出文本自带的 CFG，做标准后向数据流到定点（`ret` 读 `ra/a0/a1`，call 视作 clobber 全部
caller-saved，未知助记符读写全集）。第一个版本因为只在前缀上做死值检查、后续行还没拼进去，
所有折叠都被否决；改成先拼出完整候选再判活，才真正命中。这个工具是后面几个 fold 的公共
基础，本轮先用它解锁半字折叠。

## 真板结果

| 镜像 | 内容 | ticks |
|---|---|---|
| `da5` | 第四十八轮基线 | 5753（另一次 5943，慢档） |
| `sw9` | 半字合并折叠 −6 条 | **5729 / 5730 / 5731** |

交替 A/B 各两次，CRC `e9f5,e714,1fd7,8e3a,4983` 逐位相同。**−23 ticks（−0.40%）**，
对 clang -O2 1.282× → **1.275×**。指令 9417 → 9411，镜像 14340 → 14326 B。折叠点：
`cmp_idx` 两处（每处 5→2）、`ee_printf`、`lib`，共 13 处匹配里其余为原生字节读取，未改动。

## 层级

| 层级 | 结果 |
|---|---|
| T0 | PASS：`native32` 模块 `go test -count=1 ./...` PASS（新增 4 例半字折叠 + 3 例活跃性），`goc32` 的 `abi`/`internal/as`/`internal/ld`/`cmd/rcc` PASS，root `go build ./...` / `go vet ./...` PASS，root `go test ./...` 仅既有 `TestPinnedToolchainSources` |
| T1（三架构 release 镜像） | NOT RUN |
| T2（QEMU） | NOT RUN（不作判据） |
| T3 | PASS：上表，真板 `coremark 2000` ×3 新镜像 + ×2 基线，CRC 逐位相同 |
| T4（soak） | NOT RUN |
| RP2040 / ARM 真板 | NOT RUN |

## 结论

差距的主因是**寄存器分配**（上一轮已证：`core_bench_state` 的 `xori`+`beqz` 折叠要一个空闲
caller-saved 寄存器，函数里一个都没有），但这条路上还夹着几个真·指令选择缺口，`cmp_idx`
的半字合并就是第一个：它把最热的比较函数从 17 条压到 clang 的 9 条。下一轮继续用新加的
活跃性分析解锁被"扫到标号就停"挡住的折叠（先看 `core_init_state` 的 203 条 vs clang 48 条，
那是一个 switch 链 + 16 倍展开的字节拷贝循环，与 clang 的查表形态差得更多）。
