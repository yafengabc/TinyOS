# toscc vs clang 差分对拍第二轮（RV32/ARM，2026-12-20）

```text
commit:            13eb353
change:            对拍样例从 10 扩到 22（新增 int64/varargs/varargs64/
                   static_init/switch_edges/misc_expr/large_frame/div_const/
                   loops_opt/text/init_edge/mul_const）；修复对拍发现并定位的
                   RV32/ARM 64 位算术与常量加载、64 位/变参 ABI 对齐与变参
                   save area 连续性、负值/64 位 switch、ARM peephole 合成分支
                   活跃性、初始化器零填充/padding/designator/compound literal、
                   字符串数组边界与 sizeof 字符串字面量、forwardLoads 常量
                   store 失效、ARM addImm 汇编形式；user/aeabi.c 补 64 位移位
                   助手
baseline:          52af5fb
target/config:     rv32（-O2/-Oz/-no-rvc）与 arm（-O2/-Oz）；
                   configs/rv32-rir.conf、configs/arm-rir.conf
board/port/image:  QEMU rv32 / arm（无硬件路径改动，不需要烧录）
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4；QEMU 11.1.3；
                   python 3.14.9
host:              Windows 11 / PowerShell
T0:                PASS：go build ./...；go vet ./...；go test ./... -count=1；
                   goc32 go build/vet/test ./...；native32 go vet/test ./...；
                   scripts/toscc-regress.py 11/11；
                   scripts/toscc-diff.py --arch all（RV32 22 样例 110 产物
                   66 对；ARM 22 样例 88 产物 44 对）全部 PASS
T1:                PASS：go run ./cmd/tos build all（21/21 目标）成功
T2:                NOT RUN（未重跑完整 smoke/expect/soak；diff 内 QEMU
                   rv32/arm 单文件循环 PASS）
T3:                NOT RUN（无硬件路径改动；0.9.1 实机验收见 15b8c37 卡）
T4:                NOT RUN（无硬件路径改动；10 分钟 soak 见 15b8c37 卡）
logs:              build/toscc-diff/{rv32,arm}.log 本地保留，不入库
```

## 对拍结果

```text
rv32: 22 samples, 110 artifacts, 66 pairs PASS
arm:  22 samples,  88 artifacts, 44 pairs PASS
samples: abi arith bits control div_const funcs globals init_edge int64
         large_frame loops_opt misc_expr mul_const opt_edge pointers
         static_init strings structs switch_edges text varargs varargs64
```

本轮修复的差异类别：

- RV32/ARM 64 位整数：常量/装载/存储、加减借位、完整乘法、64 位移位、
  有/无符号比较、64 位 switch；ARM 通过 `__aeabi_lmul` 且正确保存 lr/r4/r12。
- ABI：64 位参数/返回/变参按偶寄存器与 8 字节栈对齐；RV32 变参 save area
  紧贴 caller 栈参数（修正 frame 16 字节对齐产生的间隙）。
- IR/前端：switch 负值 case 与 default 区分、64 位控制表达式；string literal
  的 `sizeof` 与恰好填满 char 数组；局部聚合初始化零填充与 designator 游标；
  全局结构体初始化器字段间 padding；compound literal 的 rvalue/lvalue 语义。
- 后端：ARM `armReadBeforeWrite` 穿越合成 `condBranch`、`addImm` 三操作数
  汇编形式、forwardLoads 遇常量 store 清除旧转发值。
- 运行时：`user/aeabi.c` 增加 `__(lshrdi3|ashldi3|ashrdi3)` 与 ARM EABI 别名，
  供 clang 路径的 64 位移位调用链接。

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
