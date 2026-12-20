# toscc 用户程序行为回归（RV32/ARM，2026-12-20）

```text
commit:            407af59
change:            修复 RV32 `x == 1` 分支 peephole 误编译和 ARM
                   armFoldReload pattern 2 活跃寄存器交换；新增
                   native32 单元测试、branch_call/libc_copy 差分样例
                   和 scripts/toscc-behavior.py 行为测试。
baseline:          79ef473（代码基线 3aecd3d）
target/config:     QEMU rv32 / arm；configs/{rv32,arm}-rir.conf，
                   csa/pvm 使用临时 scripting=true, rir=false 配置；
                   toscc -target rv32 / arm
board/port/image:  QEMU rv32 / arm 用户镜像；未刷写任何硬件
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4；
                   QEMU 11.1.3；python 3.14.9
host:              Windows 11 / PowerShell
T0:                PASS（root/goc32/common/frontend/goa/ir/native32
                   build/vet/test；gofmt；pinned source 未变更；
                   toscc-compile-all、toscc-diff、toscc-user、
                   toscc-regress、toscc-behavior）
T1:                PASS（go run ./cmd/tos build all，21/21 目标）
T2:                PASS（QEMU 用户程序行为 smoke / 差分 / 回归；
                   kernel soak NOT RUN）
T3:                NOT RUN（未刷写硬件；硬件路径未改动）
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
# T0：格式/构建/静态检查/单元测试
git ls-files '*.go' | ForEach-Object { gofmt -l $_ }   # 编译修改文件无输出
go build ./... && go vet ./... && go test ./... -count=1
cd goc32 && go build ./... && go vet ./... && go test ./... -count=1
cd goc32/internal/common   && go vet ./... && go test ./... -count=1
cd goc32/internal/frontend && go vet ./... && go test ./... -count=1
cd goc32/internal/goa      && go vet ./... && go test ./... -count=1
cd goc32/internal/ir       && go vet ./... && go test ./... -count=1
cd goc32/internal/native32 && go vet ./... && go test ./... -count=1

# T0：toscc 全量编译与 QEMU 差分/运行时/用户程序行为
python scripts/toscc-compile-all.py --keep-log
python scripts/toscc-diff.py --arch all --keep-log --verbose
python scripts/toscc-user.py --keep-log
python scripts/toscc-regress.py --keep-log
python scripts/toscc-behavior.py --arch all --keep-log

# T1：全部可构建目标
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

## 发现并修复的问题

- **RV32 `x == 1` 分支误编译**（`goc32/internal/native32/peephole.go`）：
  `rv32FoldImmInto` 把 `li 1; xor` 折叠为 `xori rd, rd, 1`，随后
  `rv32FuseSetcc` 把裸 `xori rd, rd, 1` 当成布尔 NOT，结果 `if (x == 1)`
  被编成测试 `x != 0`。toscc 编译的 `csc` 因此报
  `function table mismatch`，toscc 编译的 `rcc` 产出截断的 `.tos`
  （文件 2059 字节，应为 2451）。现在不对 1 做 `xor -> xori` 折叠，
  让 `xor + seqz + branch` 直接比较两个寄存器；最小用例覆盖 0/1/2/负值。
- **ARM armFoldReload pattern 2 丢失活跃寄存器**（`goc32/internal/native32/peepholethumb.go`）：
  该改写交换 `rA`/`rT` 中哪个保存加载值、哪个保存旧值，却没有检查
  非 adds 目的寄存器后续是否仍被读取。toscc 编译的 ARM `rcc` 将
  `(text_final + da - 1) & ~(da - 1)` 编译成使用 `text_final` 代替
  `da`，得到 `data_off=288`（应 2528），输出不可加载。现在仅当
  发生交换的非目的寄存器在后续使用前已死才改写。
- 新增单元测试：`peephole_fuse_test.go`、`peephole_thumb_test.go`。
- 新增差分样例：`tests/toscc_diff/branch_call.c`、`libc_copy.c`。
- 新增行为测试脚本：`scripts/toscc-behavior.py`。

## 行为验证覆盖

- `csc -> rvm -> rcc -> native`：`cover`、`state`、`ready`、`small`
  四脚本以及 `args`（`argc/argv`）在 RV32/ARM 上均通过；
  `rvm` 与 `rcc` 的 toscc 版本分别消费 clang/toscc 产出的 RIR，
  输出与 `tests/onboard/*.expected` 一致。
- `csa + pvm`：clang/toscc 生成的 `.amx` 分别由 clang/toscc 的 `pvm`
  运行，四种组合输出一致（fib/loop/array/div/elapsed）。
- `coremark 1`：`CoreMark Size`、`seedcrc=0xe9f5`、`crclist=0xe714`、
  `crcmatrix=0x1fd7`、`crcstate=0x8e3a`、`crcfinal=0xe714` 与 clang
  一致（仅忽略编译器标识和计时/速率行）。
- `floattest`：浮点/定点表值和两个 bench 的 `result` 逐字一致，
  仅规范化 ms 计时字段。
- `mbench`：`selfcheck ok` 及三阶段 KiB 数一致，仅规范化 ms/速率。
- `smp`：单核输出逐字一致；`smp -w 0 50` 校验 `cpu 0`、block/call
  计数关系（`calls=blocks+1`、`blocks>0`）。

## 未解决/限制

- **栈帧分配仍是后续优化项**：toscc 的栈机 lowering 对 `csc`、
  `csa`、`coremark` 占用比 clang 更大的栈帧；当前原始
  `TOS_STACK` 声明下 RV32 会触发 stack overflow（ARM 的 `csc` 也会）。
  `scripts/toscc-behavior.py` 只在私有构建副本中把 `csc`/`csa`
  padding 到 64 KiB、`coremark` padding 到 32 KiB，以隔离验证代码
  生成/行为正确性；仓库源码声明未改动。后续优化栈分配时再收紧这些
  声明并移除脚本的 padding。
- 硬件路径（T3）与 soak/压力（T4）**NOT RUN**；未刷写任何板子。
