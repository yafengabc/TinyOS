# toscc Zcmp 大帧/叶子函数扩展（RP2350）（2026-12-29）

```text
commit:            a7913b5c（toscc: extend Zcmp to large frames and leaf functions）
baseline:          93beff82（toscc Zbb/Zbs RP2350 验收文档；代码基线 075d92c4）
change:            扩展 Zcmp 适用范围：
                   - 帧超过 rlist 对应的 stack_adj 上限（RV32 最大 112 B）时，
                     仍使用 cm.push {rl}, -maxAdj，随后单独 `addi sp, sp, -extra`
                     （emitSpAdjust，超过 12 位立即数时用 t0 辅助）；尾声先恢复
                     tp/gp，再 `addi sp, sp, extra`，最后 `cm.popret {rl}, maxAdj`；
                     尾调用同样恢复 extra 后 `cm.pop` + `j`；
                   - 叶子函数有局部对象/溢出/压缩基址状态时也允许 Zcmp：
                     带 useCompBase/needAddrTmp 的叶子把 s0/s1 纳入寄存器列表，
                     不再单独 sw/lw s0/s1；无任何状态/frame 的叶子仍直接 `ret`；
                     savedColors + 压缩基址保存作为 gap 计数，仍限制最多补 2 个
                     空位寄存器，避免为大编号 s 寄存器撑大帧；
                   - 保存区偏移始终按完整帧顶计算（ra 在 frame-nreg*4），
                     与分两次 sp 调整后的实际栈顶一致；
                   - 新测试 TestRV32ZcmpLargeFrameAndLeaf：覆盖 >112 B 大帧
                     （额外 sp 调整 + cm.push/popret）与带局部数组的叶子函数，
                     size/O2 两种模式在内置模拟器执行并核对结果 195 / 33；
                   - README / TINYOS_INTEGRATION 更新 Zcmp 限制、当前体积与测试。
target/config:    TinyOS RP2350 Hazard3 RV32 目标，march 保持
                   rv32imac_zba_zbb_zbs_zcb_zcmp（本轮不改 target conf）
board/port/image: RP2350（Raspberry Pi Pico 2，Hazard3，COM10，现有镜像
                  isa=rv32imac、cpus=1、memprot on）；仅上传用户 .tos，
                  未刷写内核镜像
toolchain:        go1.27.3 windows/amd64；clang 23.1.4；ld.lld；QEMU 系统模拟器
host:              Windows 11 / PowerShell 7
T0:                PASS（改动相关；root 既有 pinned FAIL 见 notes）
                   `cd toscc && go test -count=1 ./...`：
                     toscc/internal/compiler ok 33.535s
                     toscc/internal/tinyos   ok 51.297s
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
                     `/tests/zcmp2_csc /tests/state.c /tests/zcmp2_state.rir`
                       -> `csc: /tests/state.c -> /tests/zcmp2_state.rir`
                     `/tests/zcmp2_rvm -s /tests/zcmp2_state.rir`
                       -> turns=8 sum=10 readsum=405 result=0 ir=161
                          reps=1 exec_ms=6 page_miss=2 chunk_miss=2
                     `/tests/zcmp2_rcc /tests/zcmp2_state.rir /tests/zcmp2_out.tos`
                       -> `rcc: 1964 text, 2224 elf, 2262 tos, 211 labels`
                     `run /tests/zcmp2_out.tos`
                       -> turns=8 sum=10 readsum=405
                   host 构建（rp2350rv-generic，size，页修复保留 RVC）：
                     ls  2976/2420/4096
                     rvm 10144/8479/28672
                     csc 37744/29790/102400，1 处页修复
                     rcc 32000/25222/126976，2 处页修复
                   host 构建（rp2350rv-generic，-O2）：
                     csc 40928/31490/106496，3 处页修复
                     rcc 36224/26835/131072，2 处页修复
T4:                NOT RUN
logs:              原始 go/Build/serial 日志只在本地临时目录；以上为汇总
notes:             根 `go test -count=1 ./...` 的 TestPinnedToolchainSources
                   失败在基线 93beff82 已存在（user/csc/csc.c、user/rvm/rvm.c、
                   user/rcc/rcc.c 与 tinyos-script/src 对应文件不同），本提交
                   未改这些文件，按 pre-existing 记录。
                   仍保留的 Zcmp 限制：保存列表超过 2 个空位 s 寄存器时不补位；
                   frameless 叶子直接 ret；QEMU 默认目标未启用 zcmp。
```

## Zcmp 大帧/叶子扩展体积实测（rp2350rv-generic，相对 Zbb/Zbs 阶段）

```text
模式  程序   之前 raw/payload/span             现在 raw/payload/span             变化
size  ls      3104 / 2483 / 4096               2976 / 2420 / 4096                raw −128, payload −63
size  rvm    10272 / 8542 / 28672              10144 / 8479 / 28672               raw −128, payload −63
size  csc    38000 / 29985 / 102400            37744 / 29790 / 102400             raw −256, payload −195
size  rcc    32128 / 25307 / 126976            32000 / 25222 / 126976             raw −128, payload −85
O2    csc    41568 / 31615 / 106496            40928 / 31490 / 106496             raw −640, payload −125
O2    rcc    36608 / 26954 / 131072            36224 / 26835 / 131072             raw −384, payload −119
```

## 复跑命令

```powershell
cd toscc
go test -count=1 ./...
go vet ./...
go test -count=1 ./internal/compiler -run 'TestRV32Zcmp' -v
go test -count=1 ./internal/tinyos -run 'TestTinyOSRP2350' -v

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
- Zbb 其余指令（andn/orn/xnor/min/max/clz/ctz/cpop/rol/ror/rev8/orc.b）、
  Zbs 寄存器形式 bset/bclr/binv、Zcmt 仍未实现；Zcmp 仍在 gap > 2 时回退。
