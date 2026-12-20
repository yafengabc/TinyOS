# toscc 栈帧优化（RV32/ARM，2026-12-20）

```text
commit:            161afc2（sibling tinyos-script a3dcd8b）
change:            GEP 结果槽按 4 字节指针分配，而不是按被索引的
                   结构体/数组大小；RV32 也启用块内活跃池；跨块标量
                   永久槽按 CFG 活跃性着色复用；direct alloca 不再
                   保留无用指针槽；提升到寄存器的 alloca 不占栈存储；
                   字节/半字标量 alloca 按真实大小紧密排列。
                   恢复 user/rvm/rvm.c 与 sibling 的 TOS_STACK(8 * 1024)，
                   行为测试脚本不再对源码副本做栈声明 padding。
baseline:          f562c07
target/config:     QEMU rv32 / arm；configs/{rv32,arm}-rir.conf，
                   csa/pvm 使用临时 scripting=true, rir=false 配置；
                   toscc -target rv32 / arm
board/port/image:  QEMU rv32 / arm 用户镜像；未刷写任何硬件
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4；
                   QEMU 11.1.3；python 3.14.9
host:              Windows 11 / PowerShell
T0:                PASS（root/goc32/common/frontend/goa/ir/native32
                   build/vet/test；gofmt；pinned source 两侧同步；
                   toscc-compile-all、toscc-diff、toscc-user、
                   toscc-regress、toscc-behavior）
T1:                PASS（go run ./cmd/tos build all，21/21 目标）
T2:                PASS（QEMU 用户程序行为 smoke / 差分 / 回归；
                   kernel soak NOT RUN）
T3:                NOT RUN（未刷写硬件）
T4:                NOT RUN
logs:              build/toscc-compile/{rv32,arm}.log
                   build/toscc-diff/{rv32,arm}.log
                   build/toscc-user/{rv32,arm}.log
                   build/toscc-regress-{rv32,arm}.log
                   build/toscc-behavior/{rv32,arm}-{rir,scripting}.log
                   （原始日志留在本地，不入库）
```

## 执行的命令

```sh
# T0
gofmt -l <modified .go files>
go build ./... && go vet ./... && go test ./... -count=1
cd goc32 && go build ./... && go vet ./... && go test ./... -count=1
cd goc32/internal/common   && go vet ./... && go test ./... -count=1
cd goc32/internal/frontend && go vet ./... && go test ./... -count=1
cd goc32/internal/goa      && go vet ./... && go test ./... -count=1
cd goc32/internal/ir       && go vet ./... && go test ./... -count=1
cd goc32/internal/native32 && go vet ./... && go test ./... -count=1

python scripts/toscc-compile-all.py --keep-log
python scripts/toscc-diff.py --arch all --keep-log --verbose
python scripts/toscc-user.py --keep-log
python scripts/toscc-regress.py --keep-log
python scripts/toscc-behavior.py --arch all --keep-log

# T1
go run ./cmd/tos build all
```

## 结果

```text
rv32: PASS 53/53 top-level programs, 11/11 directories
arm:  PASS 53/53 top-level programs, 11/11 directories
PASS: rv32 toscc == clang (33 samples, 165 artifact(s), 99 pair(s))
PASS: arm  toscc == clang (33 samples, 132 artifact(s), 66 pair(s))
PASS: rv32 toscc user programs, 11 files, 11 checked command pair(s)
PASS: arm  toscc user programs, 11 files, 11 checked command pair(s)
PASS: rv32 toscc runtime, 8 artifact(s)
PASS: arm  toscc runtime, 3 artifact(s)
PASS: rv32 csc/rvm/rcc chains (cover, state, ready, small, args)
PASS: rv32 coremark, floattest, mbench, smp
PASS: rv32 csa/pvm chains (clang/toscc x amx producers)
PASS: arm csc/rvm/rcc chains (cover, state, ready, small, args)
PASS: arm coremark, floattest, mbench, smp
PASS: arm csa/pvm chains (clang/toscc x amx producers)
ALL TESTS PASS: toscc user program behavior
all 21 targets built
```

## 主要改动与效果

- **GEP 结果槽类型修正**：`getelementptr` 的 `in.Ty` 是用于缩放的
  元素类型，但槽布局原先按该类型大小分配结果槽，导致对结构体/数组
  的每次取址都占用几十到几百字节。现在 GEP 结果固定按 4 字节指针
  分配，也能进入寄存器分配/块池。
- **RV32 统一使用块内活跃池**：不再在 2 KiB 以下函数为每个临时值
  保留独立槽。
- **跨块标量永久槽按 CFG 活跃性复用**：非 phi、非 alloca 的 4 字节
  标量值计算活跃区间并做 DSATUR 着色，不重叠的值共享栈槽；phi
  操作数保持独立以隔离边拷贝语义。
- **减少无效栈存储**：direct alloca 跨块时不再预留无用指针槽；
  提升到 callee-saved 寄存器的 alloca 不再同时占栈槽；`_Bool`/
  `char`/`short` 标量 alloca 按真实大小排列，不再每个占 4 字节。
- **实测栈帧**：`rvm` 的 `main` 完整编译栈帧从 RV32 9632 / ARM 9640
  字节降到 RV32 7088 / ARM 7096 字节，`TOS_STACK` 恢复为 8 KiB
  并在 RV32/ARM 上运行 `cover`/`state`/`ready`/`args` 通过。
  `csc`、`csa`、`coremark` 也使用原始声明的 `TOS_STACK`
  在 RV32/ARM 上编译并运行通过（行为脚本已移除所有私有副本 padding）。
- 新增 `goc32/internal/native32/slots_opt_test.go`，覆盖 GEP 槽大小、
  direct alloca 无死槽、子字标量排列、寄存器提升 alloca 不占栈、
  永久槽不重叠复用/重叠不复用。

## 未完成

- 硬件 T3 / soak T4：**NOT RUN**；未刷写任何板子。
