# toscc RV32 第二十二轮：环尾 copy 折叠 / 被蕴含掩码折叠 / 死常量

- 日期：2026-12-22
- 提交：`6c71d33`（已推送 `github.com:yafengabc/TinyOS.git` main）
- 基线：`97a32b3`（第二十一轮）/ 板载对照 `pF2`
- 目标：RV32 Hazard3（ATK-DNRP2350AM，`build/tinyos-atk-dnr2350am-rv32-smp.uf2`，COM26）

## 结论

| 项目 | 结果 |
|---|---|
| CoreMark 2000 迭代，本轮（`pf`，四次） | **9034 / 9034 / 9034 / 9035 ticks** |
| CoreMark 2000 迭代，`97a32b3`（`pF2`，同板六次） | 9045 / 9045 / 9045 / 9045 / 9045 / 9045 |
| clang -O2 参考（`cmkr`，同板 2000 迭代折算） | **4476 ticks** |
| 相对上一轮 | **−0.12 %** |
| 相对 clang | 2.021× → **2.019×** |
| CRC 校验（每次运行） | `e9f5 / e714 / 1fd7 / 8e3a / 4983` **全对** |

`core_bench_state` 字节内层由 9 条/元素降到 **8 条**（环尾 4→2 条）：

```asm
    lbu  a4, 0(a7)            .Lcore_bench_state_L9:
    xori a4, a4, 44               lbu  a4, 0(a7)
    beqz a4, .L12                 xori a4, a4, 44
    lbu  a4, 0(a7)                beqz a4, .L12
    xor  a4, a4, s7               lbu  a4, 0(a7)
    sb   a4, 0(a7)                xor  a4, a4, s7
    add  a7, a7, s5               sb   a4, 0(a7)
    mv   a7, a4                .L12:
    bgeu a4, s6, .L9_ls           add  a7, a7, s5
    j    .L9                      bltu a7, s6, .L9
```

## 本轮改动（`rv32_latch.go`，接在 late copy 折叠之后）

1. **`rv32FoldLatchCopies`**（`TOSCC_NO_LATCHCOPY`）
   `add t, iv, step; mv iv, t; b<cc> t, ...` → `add iv, iv, step; b<cc> iv, ...`。
   条件：生产者写 t、读 iv 且不读 t；分支读 t 不读 iv；t 在分支之后到块尾不可读
   （`rv32ReadBeforeWrite`）。这是两地址形式在环尾留下的形态。
2. **`rv32InvertBranchesLoose`**（`TOSCC_NO_LATCHINV`）
   与既有 `rv32InvertBranches` 相同，但把 `.balign` 等伪指令跳过再找目标标号。
   发射器给每个分支目标对齐，严格版在后期产物上永远不命中。
3. **`rv32FoldSubsumedMasks`**（`TOSCC_NO_MASKSUB`）
   `andi x,z,M1` 之后 `and d,x,c(=M2)` 且 `M1 & ~M2 == 0` 时 `d == x`；若紧跟的
   指令是 `sb/sh/sw` 且把 d 当值用，直接把存储的值改成 x（避免再产生 `mv`）。
   按寄存器跟踪掩码，三条链也能塌；第二个掩码更窄时保留交集。
4. **`rv32DropDeadLoadImms`**（`TOSCC_NO_DEADLI`）
   `li r,K` 之后 r 在被读之前就被重写则删除。块内直线分析：标号/跳转/分支终止分析
   并保留；遇 `call` 时 a0-a7 视为被读（可能是实参）而保留，其余寄存器视为已死。

## 已证伪（勿重复）

- **放宽 `callee.Private` 到热调用点内联**：`core_list_find` / `core_list_reverse`
  确实从 `core_bench_list` 的元素循环里消失（代码 14313 → 14916 B），但板上运行
  `pe2 2000` 输出乱码（`2[[[CTTIE[ICCMs[[[[E`），即内联非 static 被调用者会误编译。
  `git checkout -- inline.go` 已回退，`callee.Private` 门禁保持原样。
- 上一轮已否决的保持否决：叶函数参数下沉到 a2/a3（误编译）、全局放宽热内联（+4.3%）、
  冗余 load 消除（零收益）。

## 验证

| 项目 | 状态 |
|---|---|
| T0 root `go build ./...` / `go vet ./...` | PASS（rc=0） |
| T0 root `go test -count=1 ./...` | 仅 `TestPinnedToolchainSources` 既有 FAIL（OPEN-ITEMS §15） |
| T0 `goc32` build / vet / `go test -count=1 ./...` | PASS（rc=0） |
| 新增单测（`rv32_latch_test.go`，7 例） | PASS |
| 样例编译 `user/csc` rv32 46011 B / arm 52890 B、`user/sh` rv32 15173 B | PASS |
| 板上 smoke：`csc22`（打印 usage）、`sh22`（起 shell） | PASS |
| T3 真板 CoreMark 2000 迭代 ×4 | PASS，CRC 全对（见上表） |
| T3 真板 ARM（M33） | **NOT RUN**（本轮四个 pass 全在 `peepholeRV32` 流水线，ARM 产物 52890 B 与上轮一致） |
| T2 QEMU | **NOT RUN**（按要求 QEMU 不作判据） |
| T1 21 目标 / T4 soak / RP2040 行 / `toscc-behavior` / `toscc-diff` | **NOT RUN** |

## 复现

```powershell
cd D:\projects\TinyOS\goc32; go build -o ..\build\toscc.exe .
cd D:\projects\TinyOS
build\toscc.exe -target rv32 -no-rvc -tos . -o build\opt\pf.tos user\coremark
tools\tosput\tosput.exe COM26 build\opt\pf.tos /bin/pf
# 串口 115200，& "C:\Program Files\Python314\python.exe" runline.py "pf 2000" 200
```

对照：`TOSCC_NO_LATCHCOPY=1`、`TOSCC_NO_LATCHINV=1`、`TOSCC_NO_MASKSUB=1`、
`TOSCC_NO_DEADLI=1` 分别关掉四个 pass；四个全关 ≈ `97a32b3`（9045）。
