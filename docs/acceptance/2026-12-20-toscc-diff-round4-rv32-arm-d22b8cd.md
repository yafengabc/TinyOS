# toscc vs clang 差分对拍第四轮（RV32/ARM，2026-12-20）

```text
commit:            d22b8cd
change:            新增 promo 差分样例（总计 25），覆盖整数提升、常规算术
                   转换、混合宽度有/无符号比较、条件运算结果类型、复合赋值
                   与窄整型移位/一元运算；修复 IR 前端对一元 +/-/~、移位
                   两侧操作数、移位结果类型和复合移位缺少 C 整数提升，
                   以及 RV32/ARM 后端的跨块 phi 多字值只复制低 32 位；
                   新增 gocl 提升测试与 native32 宽 phi 单元测试
baseline:          515e866
target/config:     rv32（-O2/-Oz/-no-rvc）与 arm（-O2/-Oz）；
                   configs/rv32-rir.conf、configs/arm-rir.conf
board/port/image:  QEMU rv32 / arm（无硬件路径改动，不需要烧录）
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4；QEMU 11.1.3；
                   python 3.14.9
host:              Windows 11 / PowerShell
T0:                PASS：go build ./...；go vet ./...；go test ./... -count=1；
                   goc32 go build/vet/test ./...；internal/common/frontend/goa
                   no test files；internal/ir go vet/test ./...；native32
                   go vet/test ./...；scripts/toscc-regress.py 11/11；
                   scripts/toscc-diff.py --arch all（RV32 25 样例 125 产物
                   75 对；ARM 25 样例 100 产物 50 对）全部 PASS
T1:                PASS：go run ./cmd/tos build all（21/21 目标）成功
T2:                NOT RUN（未重跑完整 smoke/expect/soak；diff 内 QEMU
                   rv32/arm 单文件循环 PASS）
T3:                NOT RUN（无硬件路径改动；0.9.1 实机验收见 15b8c37 卡）
T4:                NOT RUN（无硬件路径改动；10 分钟 soak 见 15b8c37 卡）
logs:              build/toscc-diff/{rv32,arm}.log 本地保留，不入库
```

## 对拍结果

```text
rv32: 25 samples, 125 artifacts, 75 pairs PASS
arm:  25 samples, 100 artifacts, 50 pairs PASS
samples: abi agg_sizes arith bits control div_const funcs globals
         init_edge int64 large_frame loops_opt misc_expr mul_const opt_edge
         pointers promo shifts static_init strings structs switch_edges text
         varargs varargs64
```

本轮修复的差异类别：

- 一元 `+`/`-`/`~` 的 C 整数提升：窄操作数先按 signed/unsigned 做
  `sext`/`zext` 到 `int` 再运算，修复 `-((signed char)-128)` 得到 -128、
  `-((short)-32768)` 得到 -32768 以及 `~(unsigned char)` 宽度为 i8 等
  问题；exprType 同步返回提升后的类型，`sizeof(+uc)` 等为 4。
- 移位提升：`<<`/`>>` 两侧分别按 C 整数提升，结果类型取提升后的左操作
  数；`signed char`/`short` 负数右移现在先符号扩展到 i32 再做 `ashr`
  （此前按零扩展窄值逻辑右移，`-1 >> 1` 得 127）；`uc << 8` 保留超过
  8 位的结果；复合移位 `sc >>= 1` 同样提升后再写回。
- 跨块宽 phi：RV32/ARM 的 `emitPhiCopies` 按 `words(Ty)` 复制全部字到
  phi 临时区及目标槽；修复三元/分支产生的 i64 phi 高 32 位未初始化
  （读取到 0xcccccccc，`sel_s64` 等返回值高字错误）。
- 样例覆盖：`promo.c` 增加普适转换、混合宽度比较、条件表达式结果值/
  类型、_Bool 转换、复合赋值、窄整型移位/一元提升及静态常量初始化。

## 复现命令

```sh
go build ./...
go vet ./...
go test ./... -count=1
(cd goc32 && go build ./... && go vet ./... && go test ./... -count=1)
(cd goc32/internal/ir && go vet ./... && go test ./... -count=1)
(cd goc32/internal/native32 && go vet ./... && go test ./... -count=1)
python scripts/toscc-regress.py --keep-log
python scripts/toscc-diff.py --arch all --keep-log --verbose
go run ./cmd/tos build all
```
