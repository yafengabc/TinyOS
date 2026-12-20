# toscc 编译全部 user/ 程序：RV32/ARM（2026-12-20）

```text
commit:            3aecd3d（tinyos-script 同步 7a1cda0）
change:            修完 toscc 编译 user/ 全部程序的剩余失败：bit-field
                   lowering、软件浮点运算/比较/字面量常量、64 位除法/取余
                   helper、const sizeof(expr)/unsigned 常量、tentative
                   definition 去重、Thumb 高位寄存器 add 与分支松弛重排、
                   inliner phi 前驱标签修正；user/rvm 声明 16 KiB 栈、
                   coremark 声明 8 KiB 栈、smp 的 ARM SVC probe 改为
                   file-scope 汇编 helper；toscc 链接完整数值运行时
baseline:          b7206e9
target/config:     rv32/arm 的 configs/*-rir.conf；toscc -target rv32/arm
                   全量编译 user/ 顶层程序与目录程序；QEMU 单文件对拍、
                   scripts/toscc-user.py 用户程序镜像
board/port/image:  QEMU rv32 / arm（无硬件路径改动）
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4；QEMU 11.1.3；
                   python 3.14.9
host:              Windows 11 / PowerShell
T0:                PASS：root/goc32/common/frontend/goa/ir/native32、
                   internal/as build/vet/test（含 pinned sibling 源同步）；
                   toscc-regress RV32 8 + ARM 3 artifact；
                   toscc-diff RV32 31 样例 93 对、ARM 31 样例 62 对；
                   toscc-user RV32/ARM 各 11 文件；
                   toscc-compile-all RV32 53/53 程序 + 11/11 目录、
                   ARM 53/53 + 11/11
T1:                PASS：go run ./cmd/tos build all（21/21 目标）
T2:                NOT RUN（未重跑完整 smoke/expect/soak；QEMU 单文件对拍与
                   用户程序 smoke 见上）
T3:                NOT RUN（无硬件路径改动）
T4:                NOT RUN（无硬件路径改动）
logs:              build/toscc-compile/{rv32,arm}.log、
                   build/toscc-diff/{rv32,arm}.log、
                   build/toscc-user/{rv32,arm}.log 本地保留，不入库
```

## 执行的命令与结果

```sh
python scripts/toscc-compile-all.py --keep-log
# rv32: PASS 53/53 top-level programs, 11/11 directories
# arm:  PASS 53/53 top-level programs, 11/11 directories

python scripts/toscc-diff.py --arch all --keep-log --verbose
# PASS RV32 31 samples, 155 artifacts, 93 pairs
# PASS ARM  31 samples, 124 artifacts, 62 pairs

python scripts/toscc-user.py --keep-log
# PASS RV32 11 files + ARM 11 files

python scripts/toscc-regress.py --keep-log
# PASS rv32 8 artifacts + arm 3 artifacts

go build ./... && go vet ./... && go test ./... -count=1
# root PASS（internal/build 含 TestPinnedToolchainSources PASS）

(cd goc32 && go build ./... && go vet ./... && go test ./... -count=1)
# PASS（含 internal/as、internal/ir、internal/native32 独立模块测试）
(cd goc32/internal/common && go vet ./... && go test ./... -count=1)
(cd goc32/internal/frontend && go vet ./... && go test ./... -count=1)
(cd goc32/internal/goa && go vet ./... && go test ./... -count=1)
(cd goc32/internal/ir && go vet ./... && go test ./... -count=1)
(cd goc32/internal/native32 && go vet ./... && go test ./... -count=1)
# 全部 PASS

go run ./cmd/tos build all
# all 21 targets built
```

## 关键输出

```text
rv32: PASS 53/53 top-level programs, 11/11 directories
arm:  PASS 53/53 top-level programs, 11/11 directories
PASS: rv32 toscc == clang (31 samples, 155 artifact(s), 93 pair(s))
PASS: arm  toscc == clang (31 samples, 124 artifact(s), 62 pair(s))
PASS: rv32 toscc user programs, 11 files, 11 checked command pair(s)
PASS: arm  toscc user programs, 11 files, 11 checked command pair(s)
ALL TESTS PASS: toscc runtime regression
all 21 targets built
```

## 覆盖与回归说明

- 之前仍失败的程序现已全部编译通过：`floattest`（float 运算）、
  `mbench` / `coremark`（64 位 sdiv/udiv）、`csc`（bit-field）、
  `rvm`（栈帧）、`pvm`（`sizeof(*expr)` / unsigned 常量）、ARM
  `smp`（SVC probe）以及 ARM 目录 `rcc`（tentative definition 重复）、
  `csa` / `rvm` / `coremark`（Thumb 分支松弛后的字面量地址）。
- `tests/toscc_diff/extended_ops.c` 新增 bit-field、64 位有/无符号除余、
  浮点运算/比较/全局初始化及 tentative definition 的 QEMU 差分覆盖。
- 单元测试：`goc32/internal/as/as_test.go`（`add r4, sp`、分支松弛）、
  `goc32/internal/ir/features_test.go`（去重、bit-field IR、const
  `sizeof`/unsigned、float 全局初始化）、
  `goc32/internal/native32/{lower_test.go,inline_phi_test.go}`（lowering、
  浮点常量、inliner phi 前驱）。
- `user/rvm/rvm.c` 与 sibling `tinyos-script/src/rvm.c` 同步为
  `TOS_STACK(16 * 1024)`，sibling 提交 `7a1cda0` 已推送。
