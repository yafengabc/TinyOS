# toscc RV32 64 位乘法改用 mul/mulhu（2026-12-30）

```text
commit:            afa5e11（toscc: lower 64-bit multiply with mul/mulhu on RV32）
baseline:          0b67587（docs HEAD；代码基线 2f0651d，测试口径 74c9be4）
change:            - Program 增加 RV32 标志（!rir8 && !armOpt）；
                   - TIR 增加 OpMulHigh（无符号 32x32 乘积高 32 位，RV32 发
                     mulhu），同步 writesVReg/isPure/eachUse/eachUseRO/DumpIR；
                   - full_lower 新增 mul64Wide32：
                       lo = a.lo * b.lo
                       hi = mulhu(a.lo,b.lo) + a.lo*b.hi + a.hi*b.lo
                     RV32 的 mul64Const 与 mul64Var 都走该路径（忽略为 0 的
                     交叉项），替代原 16-bit 分块宽乘法；RIR8/ARM 保持旧路径；
                   - 新增 TestRV32Uint64MulUsesMulhu：常量、变量、32x32 乘法
                     在 size/O2 模拟器执行并核对 8 个高低字异或值，断言汇编
                     含 mulhu；
                   - csc 变小后默认 rv32 的 csc 不再跨页，TestTinyOSRVCPageFixupKeepsRVC
                     改用 rcc（仍 3 处页修复）验证 RVC 页修复，预算按 raw/span。
target/config:    TinyOS RP2350 Hazard3 RV32 目标 rp2350rv-generic，march
                   rv32imac_zba_zbb_zbs_zcb_zcmp；普通 rv32imc 页修复测试同步；
board/port/image: RP2350（Raspberry Pi Pico 2，Hazard3，COM10，现有镜像
                   isa=rv32imac、cpus=1、memprot on）；仅上传用户 .tos，
                   未刷写内核镜像
toolchain:        go1.27.3 windows/amd64；clang 23.1.4；LLD 23.1.4；
                   QEMU 系统模拟器
host:              Windows 11 / PowerShell 7
T0:                PASS（改动相关；root 既有 pinned FAIL 见 notes）
                   `cd toscc && go vet ./...` PASS
                   `go test -count=1 ./...`：
                     toscc/internal/compiler ok 42.295s
                     toscc/internal/tinyos    ok 51.181s
                   根 `go build ./... && go vet ./...` PASS
                   根 `go test -count=1 ./...` 仅既有 TestPinnedToolchainSources
                   FAIL（见 notes）；改动文件 gofmt 干净
T1:                PASS
                   `go run ./cmd/tos build all`：all 21 targets built
T2:                PASS
                   `go run ./cmd/tostest smoke -target rv32/rv32smp/arm`：
                     三者均 `SMOKE TEST OK`
                   arm/rv32 `-expect` 断言（MemManage / store access fault）PASS
T3:                PASS（用户 .tos，现有镜像；未刷写内核）
                   RP2350 Pico 2 Hazard3 COM10：
                     `/tests/m64_csc /tests/state.c /tests/m64_state.rir`
                       -> `csc: /tests/state.c -> /tests/m64_state.rir`
                     `/tests/m64_rvm -s /tests/m64_state.rir`
                       -> turns=8 sum=10 readsum=405 result=0 ir=161
                          reps=1 exec_ms=6 page_miss=2 chunk_miss=2
                     `/tests/m64_rcc /tests/m64_state.rir /tests/m64_out.tos`
                       -> `rcc: 1964 text, 2224 elf, 2262 tos, 211 labels`
                     `run /tests/m64_out.tos` -> turns=8 sum=10 readsum=405
T4:                NOT RUN
logs:              原始测试/构建/串口日志只在本地临时目录；以上为汇总
notes:             相对上一提交的实测变化（rp2350rv-generic，span 均不变）：
                     size：csc raw/payload 36976/29575→36848/29433
                           （−128/−142，页修复 1→2）；其余 7 程序不变；
                     -O2 ：csc 40288/31317→40032/31162
                           （−256/−155，页修复 3→2）；其余 7 程序不变。
                   同 march 完整 RVC clang 对照（payload）：
                     size：csc +5.7%→+5.2%；
                     -O2 ：csc −32.4%→−32.7%；
                     rcc、rvm、ls、hello_printf 等其余程序不变。
                   csc 的 FNV-1a str_hash 从 16-bit 分块乘法改为两次 32 位
                   mul/mulhu 组合；默认 rv32 下 csc 缩小后不再出现跨页指令
                   （PagePads=0），故把非松弛页修复集成测试的样本从 csc
                   换成 rcc（PagePads>=1、raw<=33000、span<=126976）。
                   根 go test 的 TestPinnedToolchainSources 失败在基线
                   4cc4a17 已存在（user/csc/csc.c、user/rvm/rvm.c、
                   user/rcc/rcc.c 与 tinyos-script/src 不同），本次未改这些
                   文件，按 pre-existing 记录。
```

## 复跑命令

```powershell
cd toscc
go test -count=1 ./internal/compiler -run \
  'TestRV32Uint64MulUsesMulhu|TestFullCUint64|TestRV32SwitchLookup' -v
go test -count=1 ./...
go vet ./...

cd ..
go build ./...
go vet ./...
go run ./cmd/tos build all
go run ./cmd/tostest smoke -target rv32
go run ./cmd/tostest smoke -target rv32smp
go run ./cmd/tostest smoke -target arm
```

## 未运行

- T4：`NOT RUN`。
- 新 march 内核镜像真机启动：`NOT RUN`（T1 已构建；COM10 仅上传用户
  `.tos`，未刷写内核）。
