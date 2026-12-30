# toscc RV32 热循环、选择与分支优化（2026-12-30）

```text
commit:            e96915a0（toscc: fold hot loop, select, and control-flow
                   patterns）
                   + 57284c5c（test: adjust fixtures for small-switch and
                   inline policy）
baseline:          5f8e83b3（上一已验收 docs HEAD；代码 49c0b743）
change:            - 循环累加器提升（loopacc.go）：在严格别名（TBAA）下把
                     单 preheader 常量 store + 两基本块循环的 c[i]+=... 提升
                     为 SSA phi，退出时一次写回；允许从结构体字段读出的声明
                     指针类型；拒绝同类型别名、未知/字符指针、call/asm。
                   - knownbits.go：前向 must 已知位分析，phi 乐观不动点（支持
                     循环状态范围）、窄 unsigned char/short/bool 参数零扩展
                     种子；折叠冗余 &/| 掩码、已知 0/1 比较和多余移位扩展。
                   - selectfold.go：bool 条件菱形选择 x op C / x 改为无分支
                     移位/掩码算术（crcu8 的两个条件分支消除）。
                   - licm.go：只读纯函数中，用支配循环头的既有同地址 load 复用
                     循环内不变 load。
                   - loopcount.go：识别窄 unsigned 计数器的冗余位宽掩码，
                     在循环不溢出时转成倒计数（去掉 andi 255 与常量比较）。
                   - threadcmp.go：利用源边已证明的比较关系直接跳过后继重复
                     比较分支（merge 循环少一次热分支）。
                   - rv32.go/rv32_schedule.go：小 switch（<=8 例）发直接
                     比较链，省跳转表/间接 jr；已知位证明索引在范围时省
                     switch 越界检查；<=4 B memset 改短字节 store 展开。
                     纯 ALU 下沉跨越独立 ALU/访存并计 phi 边为 copy-use，
                     改善循环 phi 合并；循环计数器掩码折叠。
                   - 测试：新增 TestKnownBitsOptimisticLoopPhiAndNarrowSeeds、
                     TestBoolSelectCrcLoopAndNarrowParam、
                     TestReadOnlyLoopLoadReuse、TestThreadImpliedCompareBranches、
                     TestRV32SmallSwitchCompareChain、
                     TestLoopAccumulatorPromotion；fixture 更新单独提交
                     57284c5c（小 switch 比较链/静态 helper 不再单块内联/Zba
                     探针改直接缩放索引）。
target/config:    RP2350 Hazard3 RV32 目标 rp2350rv-generic，march
                   rv32imac_zba_zbb_zbs_zcb_zcmp；[user] rvc = auto
board/port/image: RP2350（Raspberry Pi Pico 2，Hazard3，COM10，现有镜像
                   isa=rv32imac、cpus=1、memprot on）；仅上传用户 .tos，
                   未刷写内核镜像
toolchain:        go1.27.3 windows/amd64；clang 23.1.4；LLD 23.1.4；
                   QEMU 系统模拟器
host:             Windows 11 / PowerShell 7
T0:               PASS（改动相关；root 既有 pinned FAIL 见 notes）
                   gofmt（git ls-files '*.go'）干净
                   `cd toscc && go vet ./...` PASS
                   `cd toscc && go test -count=1 ./...` PASS（总 66.56 s；
                     compiler/tinyos 等全部 ok）
                   `go build ./... && go vet ./...` PASS
                   root `go test -count=1 ./...` 仅既有
                   TestPinnedToolchainSources FAIL（见 notes）
T1:               PASS
                   `go run ./cmd/tos build all`：all 21 targets built
                   （82.03 s）
T2:               PASS
                   `go run ./cmd/tostest smoke -target rv32/rv32smp/arm`：
                     3/3 `SMOKE TEST OK`
                   arm/rv32 `-expect`（MemManage / store access fault）2/2 PASS
T3:               PASS（用户 .tos，现有镜像；未刷写内核）
                   RP2350 Pico 2 Hazard3 COM10：
                     `/tests/f3_hprintf alpha beta` -> hello from ring 3!,
                       pid/argc/uptime/argv 正常
                     `/tests/f3_ls /tests` -> 目录列表正常
                     `/tests/f3_float` -> 全表正常；bench 50000:
                       fix16 18 ms result 1.0000；float 137 ms result 1.0000
                     `/tests/f3_csc /tests/state.c /tests/f3_state.rir`
                       -> csc -> f3_state.rir
                     `/tests/f3_rvm -s /tests/f3_state.rir`
                       -> turns=8 sum=10 readsum=405 result=0 ir=161
                          reps=1 exec_ms=6 page_miss=2 chunk_miss=2
                     `/tests/f3_rcc /tests/f3_state.rir /tests/f3_out.tos`
                       -> 1964 text, 2224 elf, 2262 tos, 211 labels
                     `run /tests/f3_out.tos` -> turns=8 sum=10 readsum=405
                     `/tests/f3_cm_fs 2000`（最终 size coremark）
                       -> ticks 6834, 292 iter/s；crclist 0xe714
                          crcmatrix 0x1fd7 crcstate 0x8e3a crcfinal 0x4983
                     `/tests/f3_cm_fo2 2000`（最终 O2 coremark）
                       -> ticks 6665, 300 iter/s；同四组 CRC
                     `/tests/f3_cm_fs 3000`
                       -> ticks 10250, 10 s, [tos] 292 iter/s；同前三 CRC，
                          crcfinal 0xcc42；`Correct operation validated.`
                     `/tests/f3_cm_fo2 3500`
                       -> ticks 11665, 11 s, [tos] 300 iter/s；同前三 CRC，
                          crcfinal 0x382f；`Correct operation validated.`
T4:               NOT RUN
logs:             原始测试/构建/串口日志只在本地临时目录；以上为摘要
notes:            coremark 速度（COM10 同板固定 2000 次迭代；上一验收
                   49c0b743 与当前 e96915a0 同 target/编译配置）：
                     size：244 -> 292 iter/s（ticks 8172 -> 6834，
                           +19.6% 速度 / -16.4% ticks）
                     O2：  253 -> 300 iter/s（ticks 7895 -> 6665，
                           +18.5% 速度 / -15.6% ticks）
                   同板既有 clang 部署参考（因 4 KiB 页规则回退 no-RVC）：
                     clang -Oz 312 iter/s、-O2 464 iter/s；
                     最终 size 约为 clang -Oz 的 93.6%（约 1.07x 慢），
                     O2 约为 clang -O2 的 64.7%（约 1.55x 慢）。
                   体积（rp2350rv-generic，raw / payload / span；基线
                   49c0b743 -> 当前 e96915a0）：
                     size：
                       hello        896/636  -> 896/629   (4096)
                       hello_printf 1424/1079 -> 1424/1060 (4096)
                       ls           2848/2258 -> 2720/2228 (4096)
                       stk          832/457   -> 832/448    (4096)
                       floattest    4044/3449 -> 4044/3461 (4096)
                       rvm          9504/8009/28672 -> 9376/7982/28672
                       csc          34800/28854/98304 -> 34800/28783/98304
                       rcc          29056/24378/126976 -> 28928/24270/126976
                       coremark     9312/7700/12288 -> 9184/7589/12288
                     O2：
                       hello        896/626  -> 896/619   (4096)
                       hello_printf 1424/1114 -> 1424/1106 (4096)
                       ls           2848/2296 -> 2848/2277 (4096)
                       stk          832/460   -> 832/445    (4096)
                       floattest    4044/3464 -> 4044/3479 (4096)
                       rvm          10144/8472/28672 -> 10016/8413/28672
                       csc          39776/31456/106496 -> 39648/31411/106496
                       rcc          34560/26999/131072 -> 34432/26931/131072
                       coremark     9568/7876/12288 -> 9440/7737/12288
                   所有 9 个程序 span 不变，raw 全部不变或 -128；payload 除
                   floattest size +12/O2 +15（布局高熵，仅诊断）外均下降。
                   `TestTinyOSProgramSizeBudgets` 6 程序和
                   `TestTinyOSRVCPageFixupKeepsRVCWithRelaxation`、
                   `TestTinyOSRP2350UsesZba` 均通过；csc/rcc 页修复分别 1/2
                   （size）与 2/3（O2），均保留 RVC。
                   root `TestPinnedToolchainSources` 失败在基线已存在
                   （user/csc/csc.c、user/rvm/rvm.c、user/rcc/rcc.c 与
                   tinyos-script/src 不同），本次未改这些文件。
                   T4 未运行。
```

## 复跑命令

```powershell
cd toscc
go test -count=1 ./...
go vet ./...

cd ..
go build ./...
go vet ./...
go test -count=1 ./...
go run ./cmd/tos build all
go run ./cmd/tostest smoke -target rv32
go run ./cmd/tostest smoke -target rv32smp
go run ./cmd/tostest smoke -target arm
go run ./cmd/tostest smoke -target arm -commands "prot stack, echo after" -commandwait-ms 4000 -expect MemManage
go run ./cmd/tostest smoke -target rv32 -commands "prot stack, echo after" -commandwait-ms 4000 -expect "store access fault"
```

## 未运行
- T4：`NOT RUN`。
- 新 march 内核镜像真机启动：`NOT RUN`（T1 已构建；COM10 仅上传用户
  `.tos`，未刷写内核）。
