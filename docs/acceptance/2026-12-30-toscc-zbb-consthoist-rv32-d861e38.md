# toscc Zbb/Zbs 常量提升修复（RP2350）（2026-12-30）

```text
commit:            d861e38（toscc: keep Zbb/Zbs immediates out of constant hoisting）
baseline:          4cc4a17（docs HEAD；代码基线 b167e978）
change:            同 march clang 对比后定位剩余 Z 扩展差距的一部分：
                   - constSlotCost 只建模了 fits12 立即数，未识别 Zbb/Zbs
                     可直接消费的立即数形式；函数内重复出现 `& 0xffff`、
                     `| (1<<k)`、`^ (1<<k)`、`& ~(1<<k)` 时，常量提升会把
                     常量 hoist 为入口 li + 寄存器，随后只能发 4B `and/or/xor`，
                     丢掉可压缩/单指令的 zext.h/bseti/binvi/bclri；
                   - 为 consthoist 成本模型增加 constSlotOpts{zbb,zbs}：
                     `OpAnd imm=0xffff`（Zbb）、单比特 `OpOr/OpXor`
                     （Zbs）、单比特清零 `OpAnd`（Zbs 且非 fits12 andi 形状）
                     记为直接消费，不参与常量提升；
                   - ARM 与无 Zbb/Zbs 的 RV32 保持原成本模型不变；
                   - 新增 TestRV32ZbbZbsConstHoistKeepsImmediateForms：
                     重复掩码在 size/O2、有/无 Zbb/Zbs 下执行并核对结果和
                     zext.h/bseti/bclri/binvi 出现次数（>=3，无扩展时为 0）。
target/config:    TinyOS RP2350 Hazard3 RV32 目标 rp2350rv-generic，march
                   rv32imac_zba_zbb_zbs_zcb_zcmp；[user] rvc = auto
board/port/image: RP2350（Raspberry Pi Pico 2，Hazard3，COM10，现有镜像
                   isa=rv32imac、cpus=1、memprot on）；仅上传用户 .tos，
                   未刷写内核镜像
toolchain:         go1.27.3 windows/amd64；clang 23.1.4；LLD 23.1.4；
                   QEMU 系统模拟器
host:              Windows 11 / PowerShell 7
T0:                PASS（改动相关；root 既有 pinned FAIL 见 notes）
                   `cd toscc && go build ./... && go vet ./...` PASS
                   `go test -count=1 ./...`：
                     toscc/internal/compiler ok 38.704s
                     toscc/internal/tinyos    ok 51.303s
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
                     `/tests/ch_hw` -> `ch=-9874196`
                       （重复 &0xffff / |1<<20 / ^1<<20 / &~(1<<20) 的
                        zext.h/bseti/binvi/bclri 结果）
                     `/tests/ch_float` -> floattest 正常输出，bench：
                       fix16 19 ms result 1.0000；float 137 ms result 1.0000
                     `/tests/ch_csc /tests/state.c /tests/ch_state.rir`
                       -> `csc: /tests/state.c -> /tests/ch_state.rir`
                     `/tests/ch_rvm -s /tests/ch_state.rir`
                       -> turns=8 sum=10 readsum=405 result=0 ir=161
                          reps=1 exec_ms=6 page_miss=2 chunk_miss=2
                     `/tests/ch_rcc /tests/ch_state.rir /tests/ch_out.tos`
                       -> `rcc: 1964 text, 2224 elf, 2262 tos, 211 labels`
                     `run /tests/ch_out.tos` -> turns=8 sum=10 readsum=405
T4:                NOT RUN
logs:              原始测试/构建/串口日志只在本地临时目录；以上为汇总
notes:             基线对比（rp2350rv-generic，raw/payload，span 均不变）：
                     size：floattest 4172/3565→4044/3485（−128/−80），
                           rvm 8441→8396（−45），csc 29750→29736（−14），
                           rcc 24998→24947（−51）；
                           rvm/csc/rcc 页修复 0/1/1→1/2/3，raw 因页填充不变；
                     O2  ：floattest 4172/3558→4044/3478（−128/−80），
                           rvm 8516→8486（−30），csc 31456→31447（−9），
                           rcc raw/payload 36224/26811→35968/26723
                           （−256/−88；页修复 3→4）。
                   同 march 完整 RVC clang 对照改善（payload）：
                     size：floattest +5.8%→+3.4%，rvm +8.6%→+8.0%，
                           csc +6.3%→+6.2%，rcc +7.3%→+7.1%；
                     O2  ：floattest +1.8%→−0.5%，rvm −4.3%→−4.6%，
                           csc −32.1%→−32.1%，rcc −33.5%→−33.7%。
                   其余 4 个小程序 payload/raw/span 不变（hello、
                   hello_printf、ls、stk）。
                   根 go test 的 TestPinnedToolchainSources 失败在基线
                   4cc4a17 已存在（user/csc/csc.c、user/rvm/rvm.c、
                   user/rcc/rcc.c 与 tinyos-script/src 不同），本次未改这些
                   文件，按 pre-existing 记录。
                   研究记录：解析 clang/toscc 反汇编及每函数 Z 助记符后可见，
                   toscc 的剩余差距主要在通用代码生成（j/mv/jal/lw/sw 与
                   prologue outliner 对 Zcmp 的交互、clang 的循环 max 归一化）；
                   Zbb/Zbs 立即数因常量提升丢失是本次定位并修复的一处
                   确定性大小回归；修复后 toscc 的 zext.h/bseti/bclri 使用
                   已不少于 clang。
```

## 复跑命令

```powershell
cd toscc
go test -count=1 ./internal/compiler -run \
  'TestRV32ZbbZbsConstHoistKeepsImmediateForms|TestRV32ZbbMinMaxCodegen|TestRV32ZbbZbsCodegen' -v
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
