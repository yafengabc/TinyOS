# toscc RV32 第六十八轮：把 CRC 表的包装函数展成直排字节步

- commit:        `80d9792`（代码与本文同一次 push）
- change:        `rv32CrcUnrollWrappers`——`crcu16` / `crcu32` 不再调用表查叶子，
  整个函数体换成 N 段直排字节步（`goc32/internal/native32/rv32_crc.go`）
- build config:  toscc 自身 `go build`；被测镜像 `toscc -target rv32 -no-rvc -tos`
- host toolchain: Windows 11 / PowerShell 7.6.4 / Go（仓库 pin）、Python 3.14（串口脚本）
- target/board:  ATK-DNRP2350AM，Hazard3 RV32 SMP ×2 @150 MHz，tick 1 kHz，
  USB CDC `2e8a:000a` = COM26
- T0:            PASS（`go build ./...`、`go vet ./...`、`go test -count=1 ./...`；
  仅既有 `TestPinnedToolchainSources`；`goc32` 各包 + `native32` 全模块 PASS，
  新增 2 例单测）
- T2:            PASS（`scripts/toscc-behavior.py --arch rv32`，失败集合与基线逐行相同：
  仅既有 `rv32 rir` / `rv32 scripting` 的 `access fault` 与 `mbench selfcheck case 1`）
- T3:            PASS（真板 CoreMark 2000 迭代，交替 A/B）
- T1/T4/RP2040/ARM 真板:  `NOT RUN`（本轮只改 rv32 的 peephole；QEMU 按要求不采信）

## 结果

| 版本 | 整镜像指令 | `crcu16` | `crcu32` | 真板 ticks（交替） | CRC |
|---|---|---|---|---|---|
| `t63`（`b83a962` 对照） | 9405 | 15 | 17 | 5690 / 5690 | `e9f5,e714,1fd7,8e3a,4983` |
| `t86`（本轮） | 9431 | 21 | 37 | **5579 / 5579** | 同上 |

`−111 ticks（−1.95%）`；对 clang -O2 真板 4495 从 1.266× 到 **1.241×**。

镜像：`build/opt/t86.tos`（板上 `/bin/t86`）。复跑：

```
tosput COM26 build\opt\t86.tos /bin/t86
runline.py "t86 2000" 70      # RESULT t86 ticks=5579 crc=... ok=True
runline.py "t63 2000" 70      # RESULT t63 ticks=5690 crc=... ok=True
```

关键输出（真板）：

```
RESULT t86 ticks=5579 crc=e9f5,e714,1fd7,8e3a,4983 ok=True
RESULT t63 ticks=5690 crc=e9f5,e714,1fd7,8e3a,4983 ok=True
RESULT t86 ticks=5579 crc=e9f5,e714,1fd7,8e3a,4983 ok=True
```

推理与踩坑记录见 [`../OPEN-ITEMS.md`](../OPEN-ITEMS.md) §92。
