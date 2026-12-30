# toscc RV32 循环与代码生成速度优化（2026-12-30）

```text
commit:            49c0b743（toscc: speed up loops and codegen without growing size）
baseline:          45063d21（docs HEAD；代码基线 a73911c）
change:            - LICM（licm.go）：纯 ALU/比较/移位/乘加等循环不变指令
                     提升到唯一 preheader；不提升地址物化，避免大函数寄存
                     器压力与 spill。嵌套循环多轮向外汇总。
                   - LSR 扩展（lsr.go）：支持运行期步长 iv*N（如矩阵
                     B[k*N+j]）、带寄存器初值的偏移归纳变量、多地址共享
                     派生索引，以及把不变偏移折进归纳指针初值
                     （foldInvariantPointerOffsets）；地址结果保留原类型。
                   - 通用地址偏移折叠（foldAddressOffsets）：同一字段地址
                     被多个 load/store（读改写）消费时也折进访存偏移，去掉
                     地址临时寄存器与 addi。
                   - 范围检查/布尔选择折叠：识别
                     (x>=lo)&(x<=hi) 为无符号范围测试，collapse
                     cond?1:0 菱形为比较值本身，布尔值 & 掩码按低位化简；
                     isdigit 从分支菱形降为 addi+sltiu。
                   - 死循环归纳消除：DCE 改为从有副作用/终止指令反向标记
                     活跃纯指令，去掉旧 use-count 扫不到的 phi 自循环死环。
                   - RV32 约束优化：零/一比较用压缩零寄存器分支；间接调用
                     目标已在 callee-saved s 寄存器时直接 jalr，不再先复制
                     到 t3；小范围窄化扩展折叠（掩码约束下省略多余
                     sext.h/zext.h）；线性化 a-b 直接 OpSub。
                   - 布局速度：布局评分加入按循环嵌套加权的动态控制转移
                     代价；size 仍以精确字节成本为第一排序，O2 用 3 B/权重
                     动态分支代价；对最佳布局尝试整体/贪心单循环旋转
                     （header 移到 latch 后、exit 紧随 header），减少每轮
                     无条件 j 且不复制 test。
                   - O2 专用取舍：Zcmp 叶子在高压力且原调色板有 spill 时
                     可选混合 s 寄存器变体（限制体积增量）；小函数（<=64
                     块且<=256 条指令）中重复>=2 次的 c.li 小常量按循环加权
                     提升，大解释器/编译器函数禁用以免 spill 膨胀。
                   - 测试：新增 TestLoopRuntimeStrideStrengthReduction、
                     TestDigitRangeSelectAndAddressOffsets（size/O2 运行 +
                     结构断言）。更新 TestTinyOSRVCPageFixupKeepsRVCWith
                     Relaxation fixture：O2 rcc 现只需 1 处页修复，改用
                     rp2350rv-generic O2 csc（仍需 2 处），仍断言 PagePads>=2
                     且保留 RVC/无跨页，预算随该 fixture 改为 raw<=40500、
                     span<=110592。
target/config:    RP2350 Hazard3 RV32 目标 rp2350rv-generic，march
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
                     toscc/internal/compiler ok 48.472s
                     toscc/internal/tinyos    ok 49.882s
                   `go build ./... && go vet ./...` PASS
                   `go test -count=1 ./...` 仅既有
                   TestPinnedToolchainSources FAIL（见 notes）；改动文件
                   gofmt 干净
T1:                PASS
                   `go run ./cmd/tos build all`：all 21 targets built
T2:                PASS
                   `go run ./cmd/tostest smoke -target rv32/rv32smp/arm`：
                     三者均 `SMOKE TEST OK`
                   arm/rv32 `-expect` 断言（MemManage / store access fault）
                   PASS
T3:                PASS（用户 .tos，现有镜像；未刷写内核）
                   RP2350 Pico 2 Hazard3 COM10：
                     `/tests/op2_hprintf`（最终 size）-> hello from ring 3!,
                       pid/argc/uptime/argv 正常
                     `/tests/op2_ls /tests` -> 目录列表正常
                     `/tests/op2_float` -> floattest 全表正常；
                       bench 50000 x (v*1.0001 - 0.0001)：
                       fix16 18 ms result 1.0000；float 137 ms
                       result 1.0000
                     `/tests/op2_csc /tests/state.c /tests/op2_state.rir`
                       -> `csc: /tests/state.c -> /tests/op2_state.rir`
                     `/tests/op2_rvm -s /tests/op2_state.rir`
                       -> turns=8 sum=10 readsum=405 result=0 ir=161
                          reps=1 exec_ms=6 page_miss=2 chunk_miss=2
                     `/tests/op2_rcc /tests/op2_state.rir /tests/op2_out.tos`
                       -> `rcc: 1964 text, 2224 elf, 2262 tos, 211 labels`
                     `run /tests/op2_out.tos` -> turns=8 sum=10 readsum=405
                     `/tests/mfo_cm_fs 2000`（最终 size coremark）
                       -> CoreMark Size 666, Total ticks 8172,
                          244 iter/s（2000 次<10 s，CoreMark 打印 10 s
                          门槛提示；CRCs 与基线一致：
                          crclist 0xe714 crcmatrix 0x1fd7 crcstate 0x8e3a
                          crcfinal 0x4983）
                     `/tests/mfo_cm_fo2 2000`（最终 O2 coremark）
                       -> Total ticks 7895, 253 iter/s；同四组 CRC
                     `/tests/mfo_cm_fo2 3000`
                       -> Total ticks 11842, 11 s, [tos] 253 iter/s,
                          crclist 0xe714 crcmatrix 0x1fd7 crcstate 0x8e3a
                          crcfinal 0xcc42（3000 次）
                          `Correct operation validated.`
T4:                NOT RUN
logs:              原始测试/构建/串口日志只在本地临时目录；以上为摘要
notes:             coremark 速度（COM10 同板固定 2000 次迭代；基线
                   45063d2 与最终 49c0b74 同一 target/编译配置）：
                     size：198 -> 244 iter/s（ticks 10090 -> 8172，
                           +23.2% 速度 / -19.0% ticks）
                     O2：  203 -> 253 iter/s（ticks 9817 -> 7895，
                           +24.6% 速度 / -19.6% ticks）
                     对照同板实际部署 clang（因 4 KiB 页规则回退 no-RVC）：
                       clang -Oz：312 iter/s（ticks 6396）
                       clang -O2：464 iter/s（ticks 4308）
                     最终 size 约为 clang -Oz 速度的 78%（约慢 1.28x），
                     最终 O2 约为 clang -O2 的 55%（约慢 1.83x）；基线分别
                     约为 63%（1.58x 慢）与 44%（2.30x 慢）。
                     体积（rp2350rv-generic，raw / payload / span；相对
                     45063d2 同配置构建）：
                       size（基线 -> 最终）：
                         hello        896/637  -> 896/636   (span 4096)
                         hello_printf 1424/1063 -> 1424/1079 (4096)
                         ls           2848/2261 -> 2848/2258 (4096)
                         stk          832/457   -> 832/457   (4096)
                         floattest    4044/3472 -> 4044/3449 (4096)
                         rvm          9632/8091 -> 9504/8009 (28672)
                         csc          34672/28509 -> 34800/28854 (98304)
                         rcc          29184/24198 -> 29056/24378 (126976)
                         coremark     9440/7813 -> 9312/7700 (12288)
                       O2：
                         hello        896/627   -> 896/626   (4096)
                         hello_printf 1424/1110 -> 1424/1114 (4096)
                         ls           2848/2315 -> 2848/2296 (4096)
                         stk          832/463   -> 832/460   (4096)
                         floattest    4044/3468 -> 4044/3464 (4096)
                         rvm          10144/8469 -> 10144/8472 (28672)
                         csc          39520/31139 -> 39776/31456 (106496)
                         rcc          34944/26746 -> 34560/26999 (131072)
                         coremark     9568/8002 -> 9568/7876 (12288)
                     所有 9 个程序 span 均不变；除 csc size raw +128（0.37%）
                     与 csc O2 raw +256（0.65%）外 raw 均不变或下降；
                     O2 rcc raw -384、rvm raw 不变、coremark raw 不变且
                     payload -126；size ls/rvm/rcc/coremark raw 均 -128。
                     csc size raw +128 为对齐/页填充桶变化（该 TU 总汇编
                     字符数约 -10），内存窗口不变。LZ4 payload 仅诊断，
                     部分程序（hello_printf/rcc/csc）因高熵增加，不作为门限。
                     `TestTinyOSProgramSizeBudgets` 6 程序与
                     `TestTinyOSRVCPageFixupKeepsRVCWithRelaxation` 均通过。
                   `go test` 的 TestPinnedToolchainSources 失败在基线已存在
                   （user/csc/csc.c、user/rvm/rvm.c、user/rcc/rcc.c 与
                   tinyos-script/src 不同），本次未改这些文件，按
                   pre-existing 记录。
```

## 复跑命令

```powershell
cd toscc
go test -count=1 ./internal/compiler -run \
  'TestLoopRuntimeStrideStrengthReduction|TestDigitRangeSelectAndAddressOffsets' -v
go test -count=1 ./internal/tinyos -run \
  'TestTinyOSProgramSizeBudgets|TestTinyOSRVCPageFixupKeepsRVCWithRelaxation' -v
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
