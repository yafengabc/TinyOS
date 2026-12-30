# toscc RV32 压缩基址分配与精确体积估算（2026-12-30）

```text
commit:            4537d48（toscc: improve compressed base allocation and size estimates）
baseline:          dc4fdafa（docs HEAD；代码基线 6632504）
change:            - 修复 compressBenefit 后处理无视调色板、把 reserve-s0 候选
                     保留的 s0 仍分给普通值的问题；需要腾出 s0/s1 时，被顶替的
                     低收益邻居可改分配到任意允许的空闲调色板颜色（不限于候选
                     旧寄存器），使多个热指针基址同时落入 s0/s1。
                   - reserve-s0 候选仅在确实启用压缩全局基址时参与比较，避免
                     只损失 s0 的候选参与并按估算大小被选中。
                   - estimateBodyBytes 增加精确 RVC/Zcb 宽度模式：lw/sw/lbu/sb、
                     li/mv/addi/add/slli/srli/srai/andi 以及 sp/压缩寄存器条件；
                     size 模式的布局与候选选择使用精确模式；-O2 布局与 outliner
                     继续使用旧 3 字节均值模型，避免 O2 布局回退。
                   - 新增 TestRV32NonLeafReservedCompressedGlobalBase（非叶函数
                     addi s0, gp, -2048 + sw s1, 0..60(s0) + 模拟执行）与
                     TestRV32EstimateBodyBytesPrecise。
target/config:    TinyOS RP2350 Hazard3 RV32 目标 rp2350rv-generic，march
                   rv32imac_zba_zbb_zbs_zcb_zcmp；[user] rvc = auto
board/port/image: RP2350（Raspberry Pi Pico 2，Hazard3，COM10，现有镜像
                   isa=rv32imac、cpus=1、memprot on）；仅上传用户 .tos，
                   未刷写内核镜像
toolchain:        go1.27.3 windows/amd64；clang 23.1.4；LLD 23.1.4；
                   QEMU 系统模拟器
host:              Windows 11 / PowerShell 7
T0:                PASS（改动相关；root 既有 pinned FAIL 见 notes）
                   `cd toscc && go vet ./...` PASS
                   `go test -count=1 ./...`：
                     toscc/internal/compiler ok 45.675s
                     toscc/internal/tinyos    ok 55.775s
                   `go build ./... && go vet ./...` PASS
                   `go test -count=1 ./...` 仅既有 TestPinnedToolchainSources
                   FAIL（见 notes）；改动文件 gofmt 干净
T1:                PASS
                   `go run ./cmd/tos build all`：all 21 targets built
T2:                PASS
                   `go run ./cmd/tostest smoke -target rv32/rv32smp/arm`：
                     三者均 `SMOKE TEST OK`
                   arm/rv32 `-expect` 断言（MemManage / store access fault）PASS
T3:                PASS（用户 .tos，现有镜像；未刷写内核）
                   RP2350 Pico 2 Hazard3 COM10：
                     `/tests/cg_hprintf` -> hello_printf 正常输出（pid=316
                       argc=1）
                     `/tests/cg_ls /tests` -> 目录列表正常（含 cg_*）
                     `/tests/cg_float` -> floattest 正常，bench：
                       fix16 20 ms result 1.0000；float 137 ms result 1.0000
                     `/tests/cg_csc /tests/state.c /tests/cg_state.rir`
                       -> `csc: /tests/state.c -> /tests/cg_state.rir`
                     `/tests/cg_rvm -s /tests/cg_state.rir`
                       -> turns=8 sum=10 readsum=405 result=0 ir=161
                          reps=1 exec_ms=6 page_miss=2 chunk_miss=2
                     `/tests/cg_rcc /tests/cg_state.rir /tests/cg_out.tos`
                       -> `rcc: 1964 text, 2224 elf, 2262 tos, 211 labels`
                     `run /tests/cg_out.tos` -> turns=8 sum=10 readsum=405
T4:                NOT RUN
logs:              原始测试/构建/串口日志只在本地临时目录；以上为摘要
notes:             相对上一提交的实测变化（rp2350rv-generic，span 均不变）：
                     size raw/payload/span/pads：
                       hello        896/639/4096/0 -> 896/637/4096/0
                       hello_printf 1424/1063/4096/0 -> 不变
                       ls           2848/2261/4096/0 -> 不变
                       stk          832/457/4096/0 -> 不变
                       floattest    4044/3476/4096/0 -> 4044/3472/4096/0
                       rvm          9632/8103/28672/1 ->
                                    9632/8091/28672/0
                       csc          34800/28560/98304/4 ->
                                    34672/28509/98304/6
                       rcc          29312/24173/126976/1 ->
                                    29056/24144/126976/2
                     -O2 raw/payload/span/pads：
                       hello        896/629 -> 896/627
                       hello_printf 1424/1110 -> 不变
                       ls           2848/2315 -> 不变
                       stk          832/463 -> 不变
                       floattest    4044/3462 -> 4044/3468（raw 不变）
                       rvm          10144/8469 -> 不变（pads 1）
                       csc          39648/31132/106496 ->
                                    39520/31139/106496（raw −128）
                       rcc          34944/26696/131072 ->
                                    34944/26711/131072（raw 不变）
                     所有程序 raw/span 非增；-O2 payload 的 +6/+7/+15 为布局
                     重排后的传输诊断变化，不增加内存镜像。
                   同 march 完整 RVC clang 对照（payload）：size
                     rvm/rcc 差距 +4.2%/+3.8% -> +4.1%/+3.6%；
                     csc 保持 +2.0%，csc raw 34,672 低于 clang 34,864。
                   修复前 HEAD 的 rvm/rcc 体积有一部分来自 compressBenefit
                   忽略调色板后的偶然分配；本次用显式空闲色重分配与精确估算
                   取代偶然行为，净体积仍优于 HEAD。
                   `go test` 的 TestPinnedToolchainSources 失败在基线
                   4cc4a17 已存在（user/csc/csc.c、user/rvm/rvm.c、
                   user/rcc/rcc.c 与 tinyos-script/src 不同），本次未改这些
                   文件，按 pre-existing 记录。
```

## 复跑命令

```powershell
cd toscc
go test -count=1 ./internal/compiler -run \
  'TestRV32NonLeafReservedCompressedGlobalBase|TestRV32EstimateBodyBytesPrecise|TestRV32ShiftedCompressedGlobalBase' -v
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
