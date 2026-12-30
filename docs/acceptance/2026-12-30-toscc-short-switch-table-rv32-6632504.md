# toscc RV32 size 模式 16 位 PC 相对 switch 跳转表（2026-12-30）

```text
commit:            6632504（toscc: use 16-bit pc-relative switch jump tables）
baseline:          2d38578（docs HEAD；代码基线 0a1e173；前置测试期望提交 435f8b2）
change:            - size 模式（Compressed && !Speed）的 RV32 `emitSwitch`
                     在分发点插入 `auipc t4, 0` 作为 PC 锚点，表项由
                     `.word target-table` 改为 `.short target-anchor`
                     （2 字节）；分发改为 `sh1add`（无 Zba 时 `slli t0,idx,1`
                     + `add`）取 `.lh`，`add t4,t4,t3` 后 `jr t4`；
                   - 每个表省 2*span 字节、分发多 4 B；含 inline asm/native 的
                     函数禁用短表；
                   - 新增 `asmUpperBoundTextBytes` 与 genOneSafe fallback：
                     函数 `.size` 前每条指令行按 8 B 估计，超过 30 KB 时重新
                     生成 `.word` 表，避免短表 16 位有符号偏移溢出；
                   - `-O2` 保持原 `.word` 表与 `sh2add` 分发；ARM 不受影响；
                   - 新增 `TestRV32ShortSwitchJumpTable`（size 断言
                     `_swtbl`/`auipc t4, 0`/`lh`/`.short` + 运行；O2 仅运行）；
                   - 前置 `435f8b2` 更新 `TestRV32ZbaShiftAdd`：size 短表期望
                     `sh1add`，O2 `.word` 表仍 `sh2add`。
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
                     toscc/internal/compiler ok 45.289s
                     toscc/internal/tinyos    ok 53.977s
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
                     `/tests/st_hprintf` -> hello_printf 正常输出
                       （pid=304 argc=1）
                     `/tests/st_ls /tests` -> 目录列表正常
                     `/tests/st_csc /tests/state.c /tests/st_state.rir`
                       -> `csc: /tests/state.c -> /tests/st_state.rir`
                     `/tests/st_rvm -s /tests/st_state.rir`
                       -> turns=8 sum=10 readsum=405 result=0 ir=161
                          reps=1 exec_ms=7 page_miss=2 chunk_miss=2
                     `/tests/st_rcc /tests/st_state.rir /tests/st_out.tos`
                       -> `rcc: 1964 text, 2224 elf, 2262 tos, 211 labels`
                     `run /tests/st_out.tos` -> turns=8 sum=10 readsum=405
T4:                NOT RUN
logs:              原始测试/构建/串口日志只在本地临时目录；以上为汇总
notes:             相对上一提交的实测变化（rp2350rv-generic；O2 全部不变）：
                     size raw/payload/span/pads：
                       hello        896/639/4096      不变
                       hello_printf 1424/1063/4096    不变
                       ls           2848/2261/4096     不变
                       stk          832/457/4096       不变
                       floattest    4044/3476/4096     不变
                       rvm          9760/8286/28672 ->
                                    9632/8103/28672
                                    （raw −128，payload −183，页修复 2→1）
                       csc          35184/28713/98304 ->
                                    34800/28560/98304
                                    （raw −384，payload −153，页修复 1→4）
                       rcc          29824/24384/126976 ->
                                    29312/24173/126976
                                    （raw −512，payload −211，页修复 0→1）
                     所有程序 raw/span 非增；O2 全部不变。
                   同 march 完整 RVC clang 对照（payload）：
                     size：小程 3.2%~12.3%，rvm +6.6%→+4.2%，
                           csc +2.6%→+2.0%，rcc +4.7%→+3.8%；
                           此时 csc raw 34,800 已低于 clang 34,864；
                     O2 ：全部不变。
                   根 go test 的 TestPinnedToolchainSources 失败在基线
                   4cc4a17 已存在（user/csc/csc.c、user/rvm/rvm.c、
                   user/rcc/rcc.c 与 tinyos-script/src 不同），本次未改这些
                   文件，按 pre-existing 记录。
```

## 复跑命令

```powershell
cd toscc
go test -count=1 ./internal/compiler -run \
  'TestRV32ShortSwitchJumpTable|TestRV32ZbaShiftAdd|TestRV32SwitchLookup' -v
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
