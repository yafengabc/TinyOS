# toscc vs clang 差分对拍第三轮（RV32/ARM，2026-12-20）

```text
commit:            449611b
change:            对拍样例从 22 扩到 24（新增 shifts/agg_sizes），
                   覆盖 32/64 位变长/常量移位、旋转、奇数字节结构体/
                   联合体、按值聚合参数/返回、标量与多聚合体混合调用；
                   修复对拍发现的 RV32 ≤4 字节聚合返回值错误复用 a0
                   别名导致聚合 store 读取未初始化 SSA 槽，以及 frame
                   槽位/聚合 alloca/参数/phi 尺寸未按 4 字节向上取整
                   导致字拷贝聚合写入越界覆盖相邻槽位或局部对象
                   （ARM mixed 输出偏差）；新增对应 native32 单元测试
baseline:          ec180d2
target/config:     rv32（-O2/-Oz/-no-rvc）与 arm（-O2/-Oz）；
                   configs/rv32-rir.conf、configs/arm-rir.conf
board/port/image:  QEMU rv32 / arm（无硬件路径改动，不需要烧录）
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4；QEMU 11.1.3；
                   python 3.14.9
host:              Windows 11 / PowerShell
T0:                PASS：go build ./...；go vet ./...；go test ./... -count=1；
                   goc32 go build/vet/test ./...；native32 go vet/test ./...；
                   scripts/toscc-regress.py 11/11；
                   scripts/toscc-diff.py --arch all（RV32 24 样例 120 产物
                   72 对；ARM 24 样例 96 产物 48 对）全部 PASS
T1:                PASS：go run ./cmd/tos build all（21/21 目标）成功
T2:                NOT RUN（未重跑完整 smoke/expect/soak；diff 内 QEMU
                   rv32/arm 单文件循环 PASS）
T3:                NOT RUN（无硬件路径改动；0.9.1 实机验收见 15b8c37 卡）
T4:                NOT RUN（无硬件路径改动；10 分钟 soak 见 15b8c37 卡）
logs:              build/toscc-diff/{rv32,arm}.log 本地保留，不入库
```

## 对拍结果

```text
rv32: 24 samples, 120 artifacts, 72 pairs PASS
arm:  24 samples,  96 artifacts, 48 pairs PASS
samples: abi agg_sizes arith bits control div_const funcs globals
         init_edge int64 large_frame loops_opt misc_expr mul_const opt_edge
         pointers shifts static_init strings structs switch_edges text
         varargs varargs64
```

本轮修复的差异类别：

- RV32 小聚合返回值别名：≤4 字节 struct/array 的调用结果不能只留在
  `a0` 供 `regAlias` 使用，因为聚合 store/参数路径直接按 SSA 槽读取；
  现排除 `KStruct`/`KArray`，保证返回值先落入槽位再按字拷贝。
- 帧槽位字取整：`layoutSlots` 对 alloca、永久槽、参数和 phi 临时区的
  尺寸统一按 4 字节向上取整。此前 9 字节聚合返回槽占 9 字节，写 3 个
  字时会覆盖下一个 3 字节局部结构体；ARM 上 `make9` 返回临时区覆盖
  局部 `a3`，进而使 `mixed` 输出与 clang 不同。
- 样例覆盖：`shifts.c` 验证 32/64 位全移位计数、旋转与组合移位；
  `agg_sizes.c` 验证 1..16 字节奇数尺寸 struct/union、按值与混合参数
  调用、数组与复合初始化；`make_u9` 显式初始化联合体第 9 字节，避免
  读取未初始化字节导致测试本身不确定。

## 复现命令

```sh
go build ./...
go vet ./...
go test ./... -count=1
(cd goc32 && go build ./... && go vet ./... && go test ./... -count=1)
(cd goc32/internal/native32 && go vet ./... && go test ./... -count=1)
python scripts/toscc-regress.py --keep-log
python scripts/toscc-diff.py --arch all --keep-log --verbose
go run ./cmd/tos build all
```
