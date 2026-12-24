# toscc ARM 第 74 轮：槽地址临时折叠（load+store）与死存储逃逸漏洞

- 日期：2026-12-24
- 改动：`goc32/internal/native32/arm_spaddr.go`（新）、`peepholethumb.go`（`armSlotForward` 逃逸标记）
- 板子：ATK-DNRP2350AM（Cortex-M33×2），ARM SMP 镜像，CoreMark 2000 迭代

## 做了什么

1. **`armSpAddrFold`**：把 `add rT, sp, #K` 紧跟的 `ldr/str [rT]` 折成 `[sp, #K]`。要求
   rT 是易失寄存器（r0-r3/r12）、偏移可用窄编码（word `%4==0 && ≤1020`、byte `≤31`、
   half `≤62`）、且 rT 在后续指令里没有被先读。
2. **`armSlotForward` 的逃逸标记**：这是本轮真正的收获。该 pass 在 `.size` 处执行死存储
   消除，判据是"这个槽在本函数内没有任何 load"（`used[off]`）。它从来没考虑过**地址被
   取走**的情况：`add r1, sp, #4` 把槽地址传给了被调函数，读发生在被调函数里，于是本函数
   看不到 load。以前这个漏洞不发作只因那条 store 走的是 `add + str [r1]` 形状、压根没被
   记录；一旦折叠成 `str r0, [sp, #4]`，它就被记成"没人读"，整条 store 被删，`crcfinal`
   变成 `0xcc42`。

   修法：`add rX, sp, #off`（X 非 r4）出现即 `used[off] = true`；r4 窗口同理，凡是出现
   r4 但又不是被跟踪的 `[r4]` 访问的行（且排除 `adds r4, #k` 这类窗口内重定基），一律
   标记 `used[r4Off]`。
3. **三处试插的结果**，据此确定了落点：

   | 形态 | CRC | ticks |
   |---|---|---|
   | 早插 + 含 store（逃逸漏洞未修） | `0xcc42` ✗ | 12310 |
   | 晚插（所有 peephole 之后） | 正确 | 8276（喂不到下游传递） |
   | 早插 + 只折 load（a8） | 正确 | 8199 |
   | 早插 + load/store + 逃逸修复（a9） | 正确 | 8197 |

## 真板数字（CoreMark 2000，tick 1 kHz）

| 镜像 | 内容 | ticks | 相对 a3 |
|---|---|---|---|
| a3 | 第 73 轮基线（CRC 查表） | 8226 | — |
| a8 | + 槽地址折叠（只 load） | 8199 | −0.33% |
| a9/a11 | + 槽地址折叠（含 store）+ 逃逸修复 | 8197 | −0.35% |

三轮 `crcfinal` 全为 `0x4983`，与 clang -O2 逐位相同。`8326`/`8396` 是中间被否掉的形态：
`a10` 是"latch 复制测试"实验，比 a9 慢 2.4%，已整段删除（见下）。

## 被否掉的实验：latch 测试复制

`.Lhdr: ldr/ldrb/cbz Lexit` + `.Lbody … b .Lhdr` 这种形状，把测试复制到回边之前换掉那个
无条件 `b`：

- 生成：热循环 13→13 条，但回边从 `b`（1 条）变成 `ldr+ldrb+cmp+bne`（4 条），只省掉
  header 守卫的重复执行——测试本身是访存时，两者打平；
- 真板：8197 → **8396**（+2.4%，访存延迟进了依赖链）。

结论：只有测试是寄存器 `cmp` 时复制才净赚，而这正是 `armRotateLoops` 已经在做的形状，
所以新 pass 整段回退，不留代码。

## 回归

| 级别 | 命令 | 结果 |
|---|---|---|
| T0 | `go build ./...` / `go vet ./...`（根）+ `go vet ./...`（goc32） | PASS |
| T0 | `go test -count=1 ./...`（根；goc32 内 `internal/native32` 是独立 module，需在该目录跑） | 仅既有 `TestPinnedToolchainSources` 失败 |
| 单测 | `native32` 全包（含 8 例 `armSpAddrFold` 新单测） | PASS |
| T2 | `scripts/toscc-behavior.py --arch arm` | `ALL TESTS PASS` |
| T3 | ATK-DNRP2350AM 真板 a3/a8/a9/a11 | PASS（CRC 一致） |

## 遗留（下一轮的落点）

真板 8197 vs clang 4086 仍 2.006×，差距是均匀的。本轮量到的结构差（`core_bench_state`
热循环，14 条 vs clang 11 条）：

```
.L6: add r0, sp, #4        ← &p，每次迭代重算
     add r1, sp, #84       ← &stat
     bl core_state_transition
     mov r10, r0           ← 状态结果先落到变量寄存器
     add r0, sp, #48       ← stat 数组基址，每次迭代重算
     adds r4, r0, r10, lsl #2
     ldr r0, [r4] / adds r0, #1 / str r0, [r4]
```

clang 把 `stat` 数组基址提到寄存器（`ldr.w r2, [r7, r0, lsl #2]` 一条访问），并且直接用
`r0` 做索引，省掉 `mov`。我们不行的原因是**8 个被调保存寄存器全被变量占满，没有余量放
一个帧内数组基址**——这一点指向两件事：让 r0-r3 参与"不跨调用"的短活区间分配，或让
帧内数组基址参与 hoist 竞争。两者都还没做。
