# toscc Zcmp push/pop 序言尾声（RP2350 Zba+Zcb+Zcmp）（2026-12-29）

```text
commit:            c4fc5c1e（toscc: emit Zcmp push/pop prologues on RP2350）
baseline:          383fb029（toscc Zcb RP2350 验收文档）
change:            第三阶段 Zcmp：
                   - RV32Options.Zcmp + RV32MarchHasZcmp（识别 `_zcmp`/`_zce`）；
                     cmd/toscc 增加 `-zcmp`；cmd/aot、cmd/bench 按 march 自动启用；
                     五个 RP2350 RV32 目标 conf march 追加 `_zcmp`
                     （rv32imac_zba_zcb_zcmp）；无 RVC 回退时 zcmp 随 zc* 一起被
                     withoutRVC 删除，因此 NoRVC 路径不会发 cm.*；
                   - toscc 自建帧布局：非叶子函数、未用压缩基址、保存寄存器可
                     编码为 {ra,s0..} 且帧 16B 对齐落在 Zcmp stack_adj 范围
                     （RV32 最大 112B）时，发射 `cm.push`；局部/溢出/对象放低
                     地址，Zcmp 保存区放高地址（ra 最低，s0.. 依次向上）；最多
                     为 0..2 个 s 寄存器空位补存，避免为高编号寄存器撑大帧；
                     不满足条件回退原手写序言/尾声；
                   - 正常返回用 `cm.popret`，尾调用用 `cm.pop` + `j`；TinyOSPIE
                     的 tp/gp 先按普通局部槽保存/恢复，`cm.pop(ret)` 前恢复；
                   - 内置模拟器补齐 cm.push/cm.pop/cm.popret/cm.popretz 解码与
                     保存区布局（含 rlist=15）；页修复在 Zcmp 下继续保留 RVC；
                   - 新测试：TestRV32EmulatorZcmp、TestRV32ZcmpWithLocalObjects、
                     TestRV32ZcmpPrologueAndExecution、TestRV32MarchHasZcmp、
                     TestTinyOSRP2350UsesZcmp、TestTinyOSRP2350ZcmpPageFixup；
                     targets_test 更新 RP2350 march 期望；README/TINYOS_INTEGRATION
                     记录 Zcmp 限制、体积与真板结果。
target/config:    TinyOS RP2350 Hazard3 RV32 目标（rv32imac_zba_zcb_zcmp）；
                   C3/C6/QEMU 目标 march 不变
board/port/image: RP2350（Raspberry Pi Pico 2，Hazard3，COM10，现有镜像
                  isa=rv32imac、cpus=1、memprot on）；仅上传用户 .tos，
                  未刷写内核镜像
toolchain:        go1.27.3 windows/amd64；clang 23.1.4；ld.lld；QEMU 系统模拟器
host:              Windows 11 / PowerShell 7
T0:                PASS（改动相关；root 既有 pinned FAIL 见 notes）
                   `cd toscc && go test -count=1 ./...`：
                     toscc/internal/compiler ok 30.459s
                     toscc/internal/tinyos   ok 48.994s
                   `go vet ./...` PASS
                   根 `go build ./...` PASS；`go vet ./...` PASS
                   根 `go test -count=1 ./...` 仅既有 TestPinnedToolchainSources
                   FAIL（见 notes）
T1:                PASS
                   `go run ./cmd/tos build all`：all 21 targets built
                   （5 个 RP2350 RV32 目标 clang 使用 rv32imac_zba_zcb_zcmp）
T2:                PASS
                   `go run ./cmd/tostest smoke` rv32 / rv32smp / arm：
                   `SMOKE TEST OK`；arm/rv32 `-expect` 断言 PASS
T3:                PASS（用户 .tos，现有镜像；未刷写新 march 内核）
                   RP2350 Pico 2 Hazard3 COM10：
                     `/tests/zcmp_csc /tests/state.c /tests/zcmp_state.rir`
                       -> `csc: /tests/state.c -> /tests/zcmp_state.rir`
                     `/tests/zcmp_rvm -s /tests/zcmp_state.rir`
                       -> turns=8 sum=10 readsum=405 result=0 ir=161
                          reps=1 exec_ms=6 page_miss=2 chunk_miss=2
                     `/tests/zcmp_rcc /tests/zcmp_state.rir /tests/zcmp_out.tos`
                       -> `rcc: 1964 text, 2224 elf, 2262 tos, 211 labels`
                     `run /tests/zcmp_out.tos`
                       -> turns=8 sum=10 readsum=405
                   host 构建（rp2350rv-generic，size，页修复保留 RVC）：
                     csc 38128/30032/102400，4 处页修复
                     rvm 10272/8562/28672，1 处页修复
                     rcc 32000/25350/126976，1 处页修复
                     ls  3104/2494/4096
                   host 构建（rp2350rv-generic，-O2）：
                     csc 41824/31700/106496，2 处页修复
                     rcc 36736/27005/131072，2 处页修复
T4:                NOT RUN
logs:              原始 go/Build/serial 日志只在本地临时目录；以上为汇总
notes:             根 `go test -count=1 ./...` 的 TestPinnedToolchainSources
                   失败在基线 383fb029 已存在（user/csc/csc.c、user/rvm/rvm.c、
                   user/rcc/rcc.c 与 tinyos-script/src 对应文件不同），本提交
                   未改这些文件，按 pre-existing 记录。
                   本轮只接入 Zcmp；Zbb/Zbs 未接入；Zcmt 在 RP2350 上无硬件
                   支持。Zcmp 目前只用于满足约束的非叶子函数（帧 ≤112 B），
                   大帧/叶子函数仍走原手写序言；QEMU 默认目标未启用 zcmp。
```

## Zcmp 体积实测（rp2350rv-generic，相对 Zba+Zcb）

```text
模式  程序   Zba+Zcb raw/payload/span     Zba+Zcb+Zcmp raw/payload/span    变化
size  ls     3232 / 2527 / 4096           3104 / 2494 / 4096                payload −33, raw −128
size  rvm    10528 / 8609 / 28672         10272 / 8562 / 28672              payload −47, raw −256
size  csc    38768 / 30547 / 102400       38128 / 30032 / 102400            payload −515, raw −640
size  rcc    32384 / 25723 / 126976       32000 / 25350 / 126976            payload −373, raw −384
O2    csc    43104 / 31808 / 106496       41824 / 31700 / 106496            payload −108, raw −1280
O2    rcc    37760 / 27185 / 135168       36736 / 27005 / 131072            payload −180, span −4096
```

## 复跑命令

```powershell
cd toscc
go test -count=1 ./...
go vet ./...
go test -count=1 ./internal/compiler -run \
  'TestRV32EmulatorZcmp|TestRV32Zcmp|TestRV32MarchHasZcmp' -v
go test -count=1 ./internal/tinyos -run \
  'TestTinyOSRP2350(UsesZcmp|ZcmpPageFixup|NoRVCStripsZcb)' -v

cd ..
go test ./internal/build -run TestTargets
go build ./...
go vet ./...
go run ./cmd/tos build all
```

## 未运行

- T4：`NOT RUN`（本轮只做编译器/目标 march 与用户程序验证）。
- 新 march 内核镜像真机启动：`NOT RUN`（T1 已构建；COM10 仅上传用户
  `.tos`，未刷写内核）。
- Zbb、Zbs：未接入；Zcmt RP2350 无硬件支持。
- Zcmp 对超过 112 B 帧的非叶子函数和叶子函数未启用。
