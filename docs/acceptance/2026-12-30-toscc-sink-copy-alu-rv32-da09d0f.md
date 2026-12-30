# toscc RV32 copy-fed ALU 下沉以合并 phi-copy（2026-12-30）

```text
commit:            da09d0f（toscc: sink copy-fed ALU past memory ops for phi coalescing）
baseline:          1495664（docs HEAD；代码基线 857fb23）
change:            - 新增 RV32 后端寄存器分配前调度 pass `sinkPureALU`
                     （`internal/compiler/rv32_schedule.go`）：phi 消除后、
                     allocRegisters 前，把结果只被 `OpMov` 消费的纯 ALU
                     指令在同一基本块内下沉越过独立的完整 C `OpLoad`/
                     `OpStore`；
                   - 限制只移动 copy-fed 值（避免把普通 ALU 靠近远距离使用，
                     拉长操作数 live range 导致大函数 spill 回归）；从块尾
                     向前处理以保持可下沉 ALU 相对顺序；不跨调用/内联汇编/
                     print/字符串内建/mov/其他 ALU/终止符，并检查寄存器
                     读写依赖；
                   - 效果：循环里 `p++` 的纯加法不再与旧指针同时活跃，寄存器
                     分配合并 phi-copy 后删除每轮 `mv` 与回跳 `j`（如
                     `strcpy` 从带 `mv a2,a4; mv a1,a3; j` 的循环变为直接
                     自增 + 条件回跳）；
                   - 新增 `TestRV32SinkPostfixIncrementForPhiCoalescing`，
                     size/O2 都检查结构（无回跳 j、最多入口一个 mv）并执行
                     验证；pass 仅用于 Full-C RV32，RIR8/ARM 不受影响。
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
                     toscc/internal/compiler ok 43.468s
                     toscc/internal/tinyos    ok 50.700s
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
                     `/tests/sk_hprintf` -> hello_printf 正常输出
                       （pid=260 argc=1）
                     `/tests/sk_ls /tests` -> 目录列表正常
                     `/tests/sk_csc /tests/state.c /tests/sk_state.rir`
                       -> `csc: /tests/state.c -> /tests/sk_state.rir`
                     `/tests/sk_rvm -s /tests/sk_state.rir`
                       -> turns=8 sum=10 readsum=405 result=0 ir=161
                          reps=1 exec_ms=6 page_miss=2 chunk_miss=2
                     `/tests/sk_rcc /tests/sk_state.rir /tests/sk_out.tos`
                       -> `rcc: 1964 text, 2224 elf, 2262 tos, 211 labels`
                     `run /tests/sk_out.tos` -> turns=8 sum=10 readsum=405
T4:                NOT RUN
logs:              原始测试/构建/串口日志只在本地临时目录；以上为汇总
notes:             相对上一提交的实测变化（rp2350rv-generic，span 均不变）：
                     size raw/payload：
                       hello        896/639   -> 896/639
                       hello_printf 1552/1108 -> 1552/1107
                       ls           2848/2304 -> 2848/2301
                       stk          832/457   -> 832/457
                       floattest    4044/3476 -> 4044/3476
                       rvm          10144/8369 -> 10016/8352
                                    （raw −128，payload −17）
                       csc          36464/29325 -> 36464/29302（payload −23）
                       rcc          30848/24856 -> 30848/24826（payload −30）
                     O2 raw/payload：
                       hello        896/629   -> 896/629
                       hello_printf 1552/1160 -> 1552/1157
                       ls           2976/2345 -> 2976/2331（payload −14）
                       stk          832/463   -> 832/463
                       floattest    4044/3462 -> 4044/3462
                       rvm          10400/8469 -> 10272/8441
                                    （raw −128，payload −28）
                       csc          40032/31127 -> 40032/31078（payload −49）
                       rcc          35328/26643 -> 35200/26614
                                    （raw −128，payload −29）
                       （所有程序 raw 非增，span 均不变）
                   同 march 完整 RVC clang 对照（payload）：
                     size：小程 3.2%~12.3% 不变，rvm +7.6%→+7.4%，
                           csc +4.8%→+4.7%，rcc +6.7%→+6.6%；
                     O2 ：小程 -0.9%~+7.9%，rvm/csc/rcc 小 5.1%/32.9%/33.9%
                           （原 4.8%/32.8%/33.9%）。
                   根 go test 的 TestPinnedToolchainSources 失败在基线
                   4cc4a17 已存在（user/csc/csc.c、user/rvm/rvm.c、
                   user/rcc/rcc.c 与 tinyos-script/src 不同），本次未改这些
                   文件，按 pre-existing 记录。
```

## 复跑命令

```powershell
cd toscc
go test -count=1 ./internal/compiler -run \
  'TestRV32SinkPostfixIncrementForPhiCoalescing' -v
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
