# toscc ARM 第 73 轮：CRC-16 位循环 → 字节查表

- 日期：2026-12-24
- 提交：`0d33861`
- 目标：`arm`（Cortex-M33 / Thumb-2）。**真板数字 `NOT RUN`**，本轮只有 QEMU 功能对照

## 动机

同一个 `crcu8`（CoreMark，每元素经 `crcu16` 调两次）：

| | crcu8 指令数 | 每比特分支 |
|---|---|---|
| clang -O2（ARM） | 8 | 0（查表） |
| toscc 改前 | 57 | 3 |

clang 用的是 LLVM 的 CRC loop-idiom：位循环等价于
`crc = table[(data ^ crc) & 0xFF] ^ (crc >> 8)`，256 项半字表 512 B。RV32 后端早就这样做了
（`rv32_crc.go`），ARM 后端没有对应形状的识别器。

## 改动

- 新增 `goc32/internal/native32/arm_crc.go`：`armCrcTableIdiom` 识别 ARM 文本形状的位循环，
  整函数体替换成
  `eors/uxtb/ldr r3,=tbl/ldrh [r3,r2,lsl #1]/lsrs/uxtb/eors/bx lr`（8 条）；
  复用 `rv32EmitCrcTable()` 的同一张表（同一段 C 源码、同一恒等式）。
- `arm.go`：`emitFunc` 里在其它 peephole 之前调用（后续展开会改形状），文件级只发表一次。
- 门禁：无 `bl`/`blx`、序言不存 `lr`、尾声不 `pop {...,pc}`、常量
  `#16386` + `#32767` + `cmp #8` 全部命中才动；`TOSCC_NO_CRCTABLE` 沿用 RV32 的开关。

## 结果

| 指标 | 改前 `a2` | 改后 `a3` |
|---|---|---|
| `crcu8` | 57 | 8 |
| 整镜像指令数 | 11938 | 11889 |
| 镜像大小 | 12685 B | 13104 B |

镜像变大 419 B（512 B 表经 LZ4 压缩后的净值）。动态收益没法在 QEMU 上量，等真板。

## 测试

| 级别 | 命令 | 结果 |
|---|---|---|
| 单测 | `go test -count=1 ./...`（`goc32/`） | PASS（native32 新增 5 例 CRC 重写/门禁/开关） |
| 根 T0 | `go build ./...`、`go vet ./...`、`go test -count=1 ./...` | PASS，root test 仅既有 `TestPinnedToolchainSources` |
| ARM 功能对照（QEMU mps2） | `tos build -target arm` + `tostest smoke -target arm -commands "aimark 100"` | PASS：`seedcrc/crclist/crcmatrix/crcstate/crcfinal` = `0xe9f5/0xe714/0x1fd7/0x8e3a/0x988c`，与同镜像 clang 版逐位相同 |
| ARM 行为套件（QEMU mps2） | `python scripts\toscc-behavior.py --arch arm` | PASS 全绿 |
| 真板 T1/T2/T3 | ATK-DNRP2350AM ARM 镜像 | **NOT RUN**（换镜像需 BOOTSEL，本轮无可用引导路径） |

QEMU 的 `ticks` / `iterations/sec` 一律不作性能判据。
