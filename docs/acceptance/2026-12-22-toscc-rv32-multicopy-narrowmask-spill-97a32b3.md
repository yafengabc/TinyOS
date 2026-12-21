# toscc RV32 第二十一轮：多用途 copy 折叠 / 窄掩码扩展折叠 / 池槽 store→load 前递

- 日期：2026-12-22
- 提交：`97a32b3`（已推送 `github.com:yafengabc/TinyOS.git` main）
- 基线：`32d7f61`（第十九轮验收卡）/ 代码 `b415c2c`
- 目标：RV32 Hazard3（ATK-DNRP2350AM，`rpi`-class SMP 镜像 `build/tinyos-atk-dnr2350am-rv32-smp.uf2`）

## 结论

| 项目 | 结果 |
|---|---|
| CoreMark 2000 迭代，本轮（`pF2`，三次） | **9045 / 9045 / 9045 ticks** |
| CoreMark 2000 迭代，基线 `b415c2c`（`pA`，同一次 boot） | 9165 / 9465(抖动) / 9165 ticks |
| clang -O2 参考（`cmkr`，同一板，2000 迭代折算） | **4476 ticks** |
| 相对基线 | **−1.31 %** |
| 相对 clang | 2.048× → **2.021×** |
| CRC 校验（五次运行，全部） | `e9f5 / e714 / 1fd7 / 8e3a / 4983` **全对** |

## 本轮改动

1. **`rv32FoldMultiUseCopies`**（`peephole.go`，开关 `TOSCC_NO_MULTICOPY`）
   单块内 `mv d, s` 的全部读者改名成 `s` 后删除该 `mv`。发射器在每次访存前
   都会把已经躺在寄存器里的指针再拷一份，`core_bench_state` 的字节循环因此每
   元素多出 3 条指令。判定要求：块内 s 未被重写、d 在块边界处已死（`t0-t6`、
   `a0-a7`、`q0/q1` 属块内临时）、中途遇分支/调用即放弃。同时放宽
   `rv32SubRegRead`：读者自身也写 `d` 时（`lbu a4, 0(a4)`）只要求源操作数出现一次。

   `core_bench_state` 内层由 12 条降到 9 条：

   ```asm
   .Lcore_bench_state_L9:
        lbu a4, 0(a7)          # was: mv a4,a7 ; lbu a4,0(a4)
        xori a4, a4, 44
        beqz a4, .Lcore_bench_state_L12
   .Lcore_bench_state_L11:
        lbu a4, 0(a7)          # was: mv a0,a7 ; lbu a4,0(a0) ... sb a4,0(a0)
        xor a4, a4, s7
        sb a4, 0(a7)
   .Lcore_bench_state_L12:
        add a4, a7, s5         # was: mv a4,a7 ; add a4,a4,s5 ; mv a7,a4
        mv a7, a4
        bgeu a4, s6, .Lcore_bench_state_L9_ls
   ```

   池/环槽/溢出 pass 在流水线后段会重新造出同形状的 `mv`，因此在
   `rv32ShrinkFrameSpace` 之前再跑一遍三种 copy 折叠。

2. **`rv32FoldMaskBeforeZext`**（`rv32_zextmask.go`，开关 `TOSCC_NO_ZEXTMASK`）
   - 新规则：`slli d,s,N` + `srli|srai d,d,N` 只喂一个更窄的掩码时，扩展对掩码
     无影响（扩展保留低 32−N 位），把掩码源改回 `s`，`d` 无其他读者时删掉这对
     移位。`core_bench_list` 逐元素循环因此从 `slli/srai/andi` 三条变一条
     （`andi a3, s4, 255`）。
   - 原规则保留：`and s,c(=0xffff)` 紧接该移位对时掩码是死的，`li` 只在全函数
     唯一读时删除。
   - 上一版里「zext→sext 合并」规则语义错误（`srai y,x,16` 取的是高半字），
     已删除；本卡的 CRC 全对即为该 bug 的回归确认。

3. **`rv32ForwardSpillSlots`**（`rv32_spillslot.go`，开关 `TOSCC_NO_SPILLSLOT`）
   多块循环里提不进寄存器的帧槽做 store→load 前递；`# goc32keep` 标记的
   varargs 保存区既不前递也不参与 DSE（曾误删 `ee_printf.s` 的 `a0..a7` 保存区）。

## 验证

| 项目 | 状态 |
|---|---|
| T0 root `go build ./...` / `go vet ./...` | PASS |
| T0 root `go test -count=1 ./...` | PASS，仅 `TestPinnedToolchainSources` 既有 FAIL（OPEN-ITEMS §15） |
| T0 `goc32` build/vet + `native32` `go test -count=1` | PASS（新增 8 例：窄掩码 4 例、死掩码 1 例、多用途 copy 3 例） |
| 样例编译 `user/csc`（rv32 + arm）、`user/sh`（rv32）、`user/coremark`（rv32 + arm） | PASS |
| T2 QEMU | **NOT RUN**（按用户要求：QEMU 不作性能/正确性判据） |
| T3 真板 RV32 CoreMark 2000 迭代 ×5 | PASS，CRC 全对（见上表） |
| T3 真板 ARM（M33，`build/tinyos-atk-dnr2350am-smp.uf2`）CoreMark 2000 迭代 | PASS，**10843 ticks**，CRC 全对；第十轮同口径 `6b29e82` 为 10696 → **+1.37 %，在漂移内，无回归**（本轮三个 pass 全在 `peepholeRV32` 流水线，ARM 不受影响）。镜像自带 `/bin/coremark` 同板为 4086 ticks，是另一份构建（非 toscc 本轮产物），不作为对照 |
| T4 soak / RP2040 行 / T1 21 目标 / `toscc-behavior` rv32 全表 / `toscc-diff` | **NOT RUN** |

## 复现

```powershell
cd D:\projects\TinyOS\goc32; go build -o ..\build\toscc.exe .
cd D:\projects\TinyOS
build\toscc.exe -target rv32 -no-rvc -tos . -o build\opt\pF2.tos user\coremark
tools\tosput\tosput.exe COM26 build\opt\pF2.tos /bin/pF2
# 串口 115200，& "C:\Program Files\Python314\python.exe" runline.py "pF2 2000" 200
```

对照：`pA` = 三个开关全开（等价 `b415c2c`）；`pB`/`pC`/`pD` 分别只开
`TOSCC_NO_*` 的组合，用于本轮逐个定位。clang 参考二进制由 `user/coremark`
的 unity 源以 `-O2` 编译后 `tos deploy` 生成（CRCs 打印路径在 clang 构建下
会异常，只用 ticks 对照）。
