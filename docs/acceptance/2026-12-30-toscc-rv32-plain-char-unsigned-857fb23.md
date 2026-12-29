# toscc RV32 默认无符号 plain char（2026-12-30）

```text
commit:            857fb23（toscc: make plain char unsigned on RV32）
baseline:          b2ce634（docs HEAD；代码基线 fb7bcc1）
change:            - parser 增加目标 ABI 的 plain-char 符号性（charUnsigned）；
                     RV32 目标解析为 unsigned，匹配 clang RISC-V 默认
                     __CHAR_UNSIGNED__；RIR8/ARM 保持原 signed char 行为；
                   - 显式 signed char / unsigned char 仍覆盖默认值；
                   - Program 记录 CharUnsigned；字符串字面量、hidden argv、
                     csc argv/print 等合成 char/char * 类型统一走目标
                     plainCharType，使索引/解引用按 RV32 unsigned 生成 lbu；
                   - 新增 TestRV32PlainCharUnsigned（rv32 load1z/lbu 与
                     rir8/arm load1s 对比）与
                     TestRV32PlainCharUnsignedRuntime（赋值/cast/数组/全局/
                     指针/字符串执行语义）。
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
                     toscc/internal/compiler ok 42.800s
                     toscc/internal/tinyos    ok 51.656s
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
                     `/tests/cu_hprintf` -> hello_printf 正常输出
                     `/tests/cu_ls /tests` -> 目录列表正常
                     `/tests/cu_csc /tests/state.c /tests/cu_state.rir`
                       -> `csc: /tests/state.c -> /tests/cu_state.rir`
                     `/tests/cu_rvm -s /tests/cu_state.rir`
                       -> turns=8 sum=10 readsum=405 result=0 ir=161
                          reps=1 exec_ms=7 page_miss=2 chunk_miss=2
                     `/tests/cu_rcc /tests/cu_state.rir /tests/cu_out.tos`
                       -> `rcc: 1964 text, 2224 elf, 2262 tos, 211 labels`
                     `run /tests/cu_out.tos` -> turns=8 sum=10 readsum=405
T4:                NOT RUN
logs:              原始测试/构建/串口日志只在本地临时目录；以上为汇总
notes:             相对上一提交的实测变化（rp2350rv-generic，span 均不变）：
                     size raw/payload：
                       hello        896/644  -> 896/639
                       hello_printf 1552/1121 -> 1552/1108
                       ls           2976/2340 -> 2848/2304（raw −128）
                       stk          832/460   -> 832/457
                       floattest    4044/3485 -> 4044/3476
                       rvm          10144/8395 -> 10144/8369
                       csc          36464/29355 -> 36464/29325
                       rcc          30848/24868 -> 30848/24856
                       （除 ls 外 raw 因对齐不变；span 均不变）
                     O2 raw/payload：
                       hello        896/634  -> 896/629
                       hello_printf 1552/1160 -> 1552/1160
                       ls           2976/2354 -> 2976/2345
                       stk          832/467   -> 832/463
                       floattest    4044/3478 -> 4044/3462
                       rvm          10400/8486 -> 10400/8469
                       csc          40032/31162 -> 40032/31127
                       rcc          35328/26650 -> 35328/26643
                       （raw/span 均不变）
                   同 march 完整 RVC clang 对照（payload）：
                     size：小程高 3.2%~12.3%（原 3.4%~13.1%），
                           rvm +7.6%（原 +8.0%）、csc +4.8%（原 +4.9%）、
                           rcc +6.7% 不变；
                     O2 ：小程 -0.9%~+8.2%（原 -0.5%~+8.2%），
                           rvm/csc/rcc 小 4.8%/32.8%/33.9%
                           （原 4.6%/32.7%/33.9%）。
                   根 go test 的 TestPinnedToolchainSources 失败在基线
                   4cc4a17 已存在（user/csc/csc.c、user/rvm/rvm.c、
                   user/rcc/rcc.c 与 tinyos-script/src 不同），本次未改这些
                   文件，按 pre-existing 记录。
```

## 复跑命令

```powershell
cd toscc
go test -count=1 ./internal/compiler -run \
  'TestRV32PlainCharUnsigned|TestRV32PlainCharUnsignedRuntime' -v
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
