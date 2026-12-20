# toscc 内联汇编子集：RV32/ARM（2026-12-20）

```text
commit:            716b680
change:            toscc 支持无操作数内联汇编子集：GNU __asm__/asm basic
                   语句与 MSVC __asm { ... } 块经 @llvm.goc.inlineasm 传到
                   native32，在 RV32/ARM 函数体内原样发射；含 asm 的函数跳过
                   汇编 peephole/缩小帧/内联，模板不被改写；空模板屏障继续
                   按旧行为丢弃以兼容现有 user/deep.c、stk.c、softfloat32.c
baseline:          c3d2f53
target/config:     rv32/arm 的 configs/*-rir.conf；QEMU 单文件循环与
                   scripts/toscc-user.py 的用户程序镜像
board/port/image:  QEMU rv32 / arm（无硬件路径改动）
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4；QEMU 11.1.3；
                   python 3.14.9
host:              Windows 11 / PowerShell
T0:                PASS：root/goc32/common/frontend/goa/ir/native32 build/vet/
                   test；toscc-regress 11/11；toscc-diff RV32 30 样例 90 对、
                   ARM 30 样例 60 对全 PASS；toscc-user RV32/ARM 各 11 文件
T1:                PASS：go run ./cmd/tos build all（21/21 目标）
T2:                NOT RUN（未重跑完整 smoke/expect/soak；QEMU 单文件对拍与
                   用户程序 smoke 见上）
T3:                NOT RUN（无硬件路径改动）
T4:                NOT RUN（无硬件路径改动）
logs:              build/toscc-diff/{rv32,arm}.log、
                   build/toscc-user/{rv32,arm}.log 本地保留，不入库
```

## 执行的命令与结果

```sh
go build ./... && go vet ./... && go test ./... -count=1
# root PASS

(cd goc32 && go build ./... && go vet ./... && go test ./... -count=1)
# PASS
(cd goc32/internal/common && go vet ./... && go test ./... -count=1)
(cd goc32/internal/frontend && go vet ./... && go test ./... -count=1)
(cd goc32/internal/goa && go vet ./... && go test ./... -count=1)
(cd goc32/internal/ir && go vet ./... && go test ./... -count=1)
(cd goc32/internal/native32 && go vet ./... && go test ./... -count=1)
# 全部 PASS

python scripts/toscc-regress.py --keep-log
# PASS rv32 8 artifacts + arm 3 artifacts

python scripts/toscc-diff.py --arch all --keep-log --verbose
# PASS RV32 30 samples, 150 artifacts, 90 pairs
# PASS ARM  30 samples, 120 artifacts, 60 pairs

python scripts/toscc-user.py --keep-log
# PASS RV32 11 files + ARM 11 files

go run ./cmd/tos build all
# all 21 targets built
```

## 关键输出

```text
PASS: rv32 toscc == clang (30 samples, 150 artifact(s), 90 pair(s))
PASS: arm toscc == clang (30 samples, 120 artifact(s), 60 pair(s))
PASS: rv32 toscc user programs, 11 files, 11 checked command pair(s)
PASS: arm toscc user programs, 11 files, 11 checked command pair(s)
ALL TESTS PASS: toscc runtime regression
all 21 targets built
```

新增/覆盖：

- `tests/toscc_diff/inline_asm.c`：RV32/ARM 的 `nop` 单行/多行模板与
  `"memory"` clobber、循环内 asm 屏障、周围算术与全局状态对拍。
- `goc32/inlineasm_test.go`：rewriteAsm 基本模板保留、clobber/空屏障、
  操作数/寄存器 clobber 拒绝、trap/寄存器绑定、file-scope asm。
- `goc32/internal/ir/inlineasm_test.go`：MSVC `__asm { }` 块降到
  `@llvm.goc.inlineasm` 且保留字节。
- `goc32/internal/native32/inlineasm_test.go`：RV32/ARM 模板原样发射与
  标记保护、含 asm 的 helper 不被内联、缺模板报错。

## 限制与说明

- 目前仅支持**非空、无输入/输出操作数**的模板；寄存器 clobber、`%0`
  等操作数约束仍明确报错，后续扩展。
- 现有用户程序里 `__asm__("" : : "r"(frame) : "memory")` / `"+r"` 这类
  空模板仍按旧行为作为编译器屏障丢弃（保持 `deep.c`、`stk.c`、
  `softfloat32.c` 行为不变）。
- 旧验收卡中把 `user/csc` 编译失败归因于“内联汇编”不准确，实际拒绝
  原因是位域（bit-fields）；按 README 只追加规则未改旧卡，本轮也未让它
  通过。
