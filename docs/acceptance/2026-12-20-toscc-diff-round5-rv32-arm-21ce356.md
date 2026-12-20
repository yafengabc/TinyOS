# toscc vs clang 差分对拍第五轮（RV32/ARM，2026-12-20）

```text
commit:            21ce356
change:            新增 4 个差分样例（总计 29）：int64_data 覆盖 64 位
                   全局/静态数组与结构体初始化、指针、循环和一元/复合/比较
                   运算；scope 覆盖参数/全局/块/循环遮蔽、重复 static 局部
                   名和窄整型/_Bool 自增自减；tail 覆盖栈/寄存器/64 位/
                   指针参数尾调用与递归；varargs_copy 覆盖 va_copy 独立
                   游标与混合 va_arg。未发现新的编译器差异
baseline:          13054cb
target/config:     rv32（-O2/-Oz/-no-rvc）与 arm（-O2/-Oz）；
                   configs/rv32-rir.conf、configs/arm-rir.conf
board/port/image:  QEMU rv32 / arm（无硬件路径改动，不需要烧录）
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4；QEMU 11.1.3；
                   python 3.14.9
host:              Windows 11 / PowerShell
T0:                PASS：go build ./...；go vet ./...；go test ./... -count=1；
                   goc32 go build/vet/test ./...；internal/ir 与 native32
                   go vet/test ./...；scripts/toscc-regress.py 11/11；
                   scripts/toscc-diff.py --arch all（RV32 29 样例 145 产物
                   87 对；ARM 29 样例 116 产物 58 对）全部 PASS
T1:                PASS：go run ./cmd/tos build all（21/21 目标）成功
T2:                NOT RUN（未重跑完整 smoke/expect/soak；diff 内 QEMU
                   rv32/arm 单文件循环 PASS）
T3:                NOT RUN（无硬件路径改动；0.9.1 实机验收见 15b8c37 卡）
T4:                NOT RUN（无硬件路径改动；10 分钟 soak 见 15b8c37 卡）
logs:              build/toscc-diff/{rv32,arm}.log 本地保留，不入库
```

## 对拍结果

```text
rv32: 29 samples, 145 artifacts, 87 pairs PASS
arm:  29 samples, 116 artifacts, 58 pairs PASS
samples: abi agg_sizes arith bits control div_const funcs globals
         init_edge int64 int64_data large_frame loops_opt misc_expr mul_const
         opt_edge pointers promo scope shifts static_init strings structs
         switch_edges tail text varargs varargs64 varargs_copy
```

本轮新增覆盖：

- `int64_data.c`：64 位全局数组/结构体按偏移 padding 初始化、静态局部
  64 位数组/结构体持久状态、全局指针到 64 位元素、64 位循环与开关/
  三元返回值、一元 `-`/`~`/`!`、自增自减、复合赋值与混合宽度比较。
- `scope.c`：同名 static 局部在不同函数与同一函数兄弟作用域中的独立
  对象、循环内 static 声明、无长度 static 数组、参数/全局/块/for 作用
  域遮蔽，以及 unsigned char/short/int/uint64_t 与 `_Bool` 的自增自减
  边界。
- `tail.c`：寄存器与栈参数（4/8 参数）尾递归、64 位与指针参数尾调用、
  参数轮换、间接调用返回位置、互递归以及 sret 聚合返回递归。
- `varargs_copy.c`：`va_copy` 在混合 int/字符串/uint64_t 列表中途复制、
  独立推进与转发、重复 `va_copy`，以及 64 位变参的复制遍历。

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
