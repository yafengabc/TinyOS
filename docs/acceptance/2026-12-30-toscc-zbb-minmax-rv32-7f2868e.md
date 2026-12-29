# toscc Zbb min/max 折叠（RP2350）（2026-12-30）

```text
commit:            7f2868e7（toscc: fold select diamonds into Zbb min/max）
baseline:          19c11ac0（toscc Zbb/Zbs extra 验收文档）
change:            Zbb 补齐 min/max/minu/maxu：
                   - IR 新增晚期 OpMin/OpMax（带 Unsigned），只由 RV32
                     EmitRV32Opts 在 opts.Zbb 时生成，其他后端不受影响；
                     同步加到 writesVReg/isPure/eachUse/eachUseRO/DumpIR；
                   - 新增 zbb_fold.go：在 phi 消除后的 CFG 上识别
                     `cmp + br + 两个仅含 mov+jmp 的边块 + 共同 join` 的三元
                     选择菱形；核对 mov 源与 cmp 两操作数及条件方向，改写为
                     OpMin/OpMax + jmp join（必要时保留仍被其他用途引用的
                     cmp），随后删除不可达边块；支持 signed/unsigned 的
                     lt/le/gt/ge，包括常量操作数；
                   - RV32 emitBin 发 min/minu/max/maxu；内置模拟器解码 Zbb
                     min/minu/max/maxu（f7=0x05,f3=4/5/6/7）；
                   - 新测试 TestRV32ZbbMinMaxCodegen：volatile 无符号/有符号
                     最小/最大值四组三元表达式，size/O2、Zbb 开关对照，执行
                     结果 18 且助记符仅开关开启时出现；扩展
                     TestTinyOSRP2350UsesZbbZbs 的 C 源与助记符控制检查；
                   - README / TINYOS_INTEGRATION 更新 Zbb 覆盖与当前体积。
target/config:    TinyOS RP2350 Hazard3 RV32 目标，march 保持
                   rv32imac_zba_zbb_zbs_zcb_zcmp（无 target conf 改动）
board/port/image: RP2350（Raspberry Pi Pico 2，Hazard3，COM10，现有镜像
                  isa=rv32imac、cpus=1、memprot on）；仅上传用户 .tos，
                  未刷写内核镜像
toolchain:        go1.27.3 windows/amd64；clang 23.1.4；ld.lld；QEMU 系统模拟器
host:              Windows 11 / PowerShell 7
T0:                PASS（改动相关；root 既有 pinned FAIL 见 notes）
                   `cd toscc && go test -count=1 ./...`：
                     toscc/internal/compiler ok 36.419s
                     toscc/internal/tinyos   ok 51.370s
                   `go vet ./...` PASS
                   根 `go build ./...` PASS；`go vet ./...` PASS
                   根 `go test -count=1 ./...` 仅既有 TestPinnedToolchainSources
                   FAIL（见 notes）
T1:                PASS
                   `go run ./cmd/tos build all`：all 21 targets built
T2:                PASS
                   `go run ./cmd/tostest smoke` rv32 / rv32smp / arm：
                   `SMOKE TEST OK`；arm/rv32 `-expect` 断言 PASS
T3:                PASS（用户 .tos，现有镜像；未刷写内核）
                   RP2350 Pico 2 Hazard3 COM10：
                     `/tests/zbb3_csc /tests/state.c /tests/zbb3_state.rir`
                       -> `csc: /tests/state.c -> /tests/zbb3_state.rir`
                     `/tests/zbb3_rvm -s /tests/zbb3_state.rir`
                       -> turns=8 sum=10 readsum=405 result=0 ir=161
                          reps=1 exec_ms=6 page_miss=2 chunk_miss=2
                     `/tests/zbb3_rcc /tests/zbb3_state.rir /tests/zbb3_out.tos`
                       -> `rcc: 1964 text, 2224 elf, 2262 tos, 211 labels`
                     `run /tests/zbb3_out.tos`
                       -> turns=8 sum=10 readsum=405
                   host 构建（rp2350rv-generic，size，页修复保留 RVC）：
                     ls  2976/2407/4096
                     rvm 10144/8441/28672
                     csc 37616/29750/102400，1 处页修复
                     rcc 31616/24998/126976，1 处页修复
                   host 构建（rp2350rv-generic，-O2）：
                     csc 40800/31456/106496，2 处页修复
                     rcc 36224/26811/131072，3 处页修复
T4:                NOT RUN
logs:              原始 go/Build/serial 日志只在本地临时目录；以上为汇总
notes:             根 `go test -count=1 ./...` 的 TestPinnedToolchainSources
                   失败在基线 19c11ac0 已存在（user/csc/csc.c、user/rvm/rvm.c、
                   user/rcc/rcc.c 与 tinyos-script/src 对应文件不同），本提交
                   未改这些文件，按 pre-existing 记录。
                   min/max 生成量（全部 .s 合计）：ls min/minu/max/maxu =
                   21/3/4/1，rvm 27/3/6/1，csc 22/3/4/1，rcc 25/3/5/1。
                   Zbb 仍未实现 clz/ctz/cpop/rol/ror/rori/rev8/orc.b；
                   Zbkb 未启用；min/max 菱形折叠要求边块严格只有 mov+jmp，
                   含额外边复制的菱形回退原分支实现。
```

## 体积实测（rp2350rv-generic，相对上一阶段）

```text
模式  程序   之前 raw/payload/span             现在 raw/payload/span             变化
size  ls      2976 / 2411 / 4096               2976 / 2407 / 4096                payload −4
size  rvm    10144 / 8474 / 28672              10144 / 8441 / 28672              payload −33
size  csc    37616 / 29748 / 102400            37616 / 29750 / 102400            payload +2（页填充）
size  rcc    31872 / 25080 / 126976            31616 / 24998 / 126976            raw −256, payload −82
O2    csc    40800 / 31456 / 106496            40800 / 31456 / 106496            无
O2    rcc    36224 / 26849 / 131072            36224 / 26811 / 131072            payload −38
```

## 复跑命令

```powershell
cd toscc
go test -count=1 ./...
go vet ./...
go test -count=1 ./internal/compiler -run 'TestRV32ZbbMinMaxCodegen|TestRV32ZbbZbsCodegen|TestRV32EmulatorZbbZbs' -v
go test -count=1 ./internal/tinyos -run TestTinyOSRP2350UsesZbbZbs -v

cd ..
go test ./internal/build -run TestTargets
go build ./...
go vet ./...
go run ./cmd/tos build all
```

## 未运行

- T4：`NOT RUN`。
- 新 march 内核镜像真机启动：`NOT RUN`（T1 已构建；COM10 仅上传用户
  `.tos`，未刷写内核）。
- Zbb 剩余 clz/ctz/cpop/rol/ror/rori/rev8/orc.b、Zbkb、Zcmt 未实现；
  Zcmp gap > 2 / frameless 叶子策略保持原样。
