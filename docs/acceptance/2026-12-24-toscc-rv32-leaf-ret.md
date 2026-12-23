# toscc RV32 第 69–70 轮：叶子函数返回不再跳共享尾声（同类负结果与 `-Oz`/`-Os` 一并记录）

- commit:        `579720a`（代码与本文同一次 push）
- change:        `rv32InlineLeafRet`——`j .Lret_<fn>` 在尾声只有一条 `ret` 时直接改成
  `ret`，无引用的尾声整块删除（`goc32/internal/native32/rv32_leaflen.go`，
  挂载点在 `peephole.go` 的 `rv32DupJumpTail` 之后）
- build config:  toscc 自身 `go build`；被测镜像 `toscc -target rv32 -no-rvc -tos`
- host toolchain: Windows 11 / PowerShell 7.6.4 / Go（仓库 pin）、Python 3.14（串口脚本）
- target/board:  ATK-DNRP2350AM，Hazard3 RV32 SMP ×2 @150 MHz，tick 1 kHz，
  USB CDC `2e8a:000a` = COM26
- T0:            PASS（`go build ./...`、`go vet ./...`、`go test -count=1 ./...`；
  仅既有 `TestPinnedToolchainSources`；`goc32` 各包 + `native32` 全模块 PASS，
  新增 4 例单测 `TestInlineLeafRet*`）
- T2:            PASS（`scripts/toscc-behavior.py --arch rv32`，失败集合与基线逐行相同：
  仅既有 `rv32 rir` / `rv32 scripting` 的 `access fault` 与 `mbench selfcheck case 1`；
  日志 7202 B，与 `beh_t86.log` 长度一致）
- T3:            PASS（真板 CoreMark 2000 迭代，同一会话内交替 A/B 各 3 次）
- T1/T4/RP2040/ARM 真板:  `NOT RUN`（本轮只改 rv32 的 peephole；QEMU 按要求不采信）

## 结果

| 版本 | 整镜像指令 | `j .Lret_` 剩余 | 真板 ticks（交替，同一会话） | CRC |
|---|---|---|---|---|
| `t86`（`80d9792` 对照） | 9431 | 97 | 5580 / 5579 / 5579 | `e9f5,e714,1fd7,8e3a,4983` |
| `t90`（本轮） | 9431 | 90 | **5573 / 5573 / 5572** | 同上 |

`−6~7 ticks（−0.12%）`；对 clang -O2 真板 4495 从 1.241× 到 **1.240×**。静态条数不变
（`j`→`ret` 一比一），省下的是每次叶子函数返回的那条 taken 分支。

同轮负结果与旁证（详见 [`../OPEN-ITEMS.md`](../OPEN-ITEMS.md) §93）：

| 实验 | 结果 |
|---|---|
| 末尾重跑 `rv32DropDeadAlu`（`t87`，9428 条） | 5605 / 5789 —— 不回本，第二档慢 210，已回退 |
| `-Oz`（不展开，`t88`，13969 B） | 5746 / 5746 —— 慢 167 |
| `-Os`（≤4× 展开，`t89`，14254 B） | 5589 —— 慢 10 |

镜像：`build/opt/t90.tos`（板上 `/bin/t90`），对照 `build/opt/t86.tos`（`/bin/t86`）。复跑：

```
tosput COM26 build\opt\t90.tos /bin/t90
runline.py "t86 2000" 70      # RESULT t86 ticks=5580 crc=... ok=True
runline.py "t90 2000" 70      # RESULT t90 ticks=5573 crc=... ok=True
```

关键输出（真板，交替三轮）：

```
RESULT t86 ticks=5580 crc=e9f5,e714,1fd7,8e3a,4983 ok=True
RESULT t90 ticks=5573 crc=e9f5,e714,1fd7,8e3a,4983 ok=True
RESULT t86 ticks=5579 crc=e9f5,e714,1fd7,8e3a,4983 ok=True
RESULT t90 ticks=5573 crc=e9f5,e714,1fd7,8e3a,4983 ok=True
RESULT t86 ticks=5579 crc=e9f5,e714,1fd7,8e3a,4983 ok=True
RESULT t90 ticks=5572 crc=e9f5,e714,1fd7,8e3a,4983 ok=True
```

## 观测方法修正

紧跟 `tosput` 的第一次运行会偏快（`t90` 首跑 5573 之后曾出现 5757，`t87` 首跑 5605 之后
5789）。A/B 必须"同一会话内交替、各跑 3 次"，否则会把刷机后的第一跑当成稳态。
