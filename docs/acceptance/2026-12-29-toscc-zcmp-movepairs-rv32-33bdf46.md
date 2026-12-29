# toscc Zcmp s/a 寄存器移动对折叠（RP2350）（2026-12-29）

```text
commit:            33bdf46c（toscc: fold Zcmp s/a register move pairs）
baseline:          e7c1035c（toscc Zcmp 大帧/叶子验收文档）
change:            Zcmp 新增 cm.mvsa01 / cm.mva01s 指令选择：
                   - 每个函数代码生成后（opts.Zcmp && opts.Compressed）扫描相邻
                     的普通 `mv` 对：
                     * `mv sX, a0/a1` 相邻两对（X 在 s0-s7 且目标互异）折成
                       `cm.mvsa01 sA0, sA1`（sA0=a0, sA1=a1）；
                     * `mv a0/a1, sX` 相邻两对（X 在 s0-s7 且源互异）折成
                       `cm.mva01s sA0, sA1`（a0=sA0, a1=sA1）；
                     * 两种顺序（a0/a1 先后）均支持；s8-s11 或同寄存器不折；
                   - 内置模拟器解码 `cm.mvsa01/cm.mva01s`（0xac02 掩码，含
                     s0-s7 到 x8/x9/x18..x23 映射与重复寄存器拒绝）；
                   - 新测试 TestRV32ZcmpMovePairCodegen：两次间接调用确保参数
                     进入 s 寄存器并回传 a0/a1，验证 size/O2 下两种助记符均
                     生成、关闭 Zcmp 时不生成且结果 95 一致；
                     TestRV32EmulatorZcmp 增加两类指令及 s2/s7 映射直接测试；
                   - TinyOS 测试维护：Zcb 页修复测试将 MArch 固定为
                     rv32imac_zba_zcb 以隔离布局变量；Zcmp 页修复测试改用
                     rcc（当前布局下 csc 已无跨页，rcc 仍有 2 处页修复），
                     断言 rcc 保留 RVC、页修复 >0、预算 raw≤32000/payload≤25100；
                     TestTinyOSRP2350UsesZcmp 额外断言 ls 含 cm.mvsa01/mva01s。
target/config:    TinyOS RP2350 Hazard3 RV32 目标，march 保持
                   rv32imac_zba_zbb_zbs_zcb_zcmp（无 target conf 改动）
board/port/image: RP2350（Raspberry Pi Pico 2，Hazard3，COM10，现有镜像
                  isa=rv32imac、cpus=1、memprot on）；仅上传用户 .tos，
                  未刷写内核镜像
toolchain:        go1.27.3 windows/amd64；clang 23.1.4；ld.lld；QEMU 系统模拟器
host:              Windows 11 / PowerShell 7
T0:                PASS（改动相关；root 既有 pinned FAIL 见 notes）
                   `cd toscc && go test -count=1 ./...`：
                     toscc/internal/compiler ok 34.605s
                     toscc/internal/tinyos   ok 51.376s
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
                     `/tests/zcmp3_csc /tests/state.c /tests/zcmp3_state.rir`
                       -> `csc: /tests/state.c -> /tests/zcmp3_state.rir`
                     `/tests/zcmp3_rvm -s /tests/zcmp3_state.rir`
                       -> turns=8 sum=10 readsum=405 result=0 ir=161
                          reps=1 exec_ms=6 page_miss=2 chunk_miss=2
                     `/tests/zcmp3_rcc /tests/zcmp3_state.rir /tests/zcmp3_out.tos`
                       -> `rcc: 1964 text, 2224 elf, 2262 tos, 211 labels`
                     `run /tests/zcmp3_out.tos`
                       -> turns=8 sum=10 readsum=405
                   host 构建（rp2350rv-generic，size，页修复保留 RVC）：
                     ls  2976/2411/4096
                     rvm 10144/8478/28672，1 处页修复
                     csc 37616/29747/102400，0 处页修复
                     rcc 31872/25080/126976，2 处页修复
                   host 构建（rp2350rv-generic，-O2）：
                     csc 40800/31455/106496，4 处页修复
                     rcc 36224/26852/131072，4 处页修复
T4:                NOT RUN
logs:              原始 go/Build/serial 日志只在本地临时目录；以上为汇总
notes:             根 `go test -count=1 ./...` 的 TestPinnedToolchainSources
                   失败在基线 e7c1035c 已存在（user/csc/csc.c、user/rvm/rvm.c、
                   user/rcc/rcc.c 与 tinyos-script/src 对应文件不同），本提交
                   未改这些文件，按 pre-existing 记录。
                   各 runtime/用户文件实际折出：csc 58 mvsa01 + 139 mva01s、
                   rcc 57 + 149、rvm 46 + 83、ls 46 + 88（含 runtime 文件）；
                   单独 `mv` 原为 16 位 c.mv，折叠后每对省 2 B 指令，另有布局/
                   页填充效应。O2 rcc 页修复 2→4、raw 不变、payload +17 B（已如实
                   记录）；size 模式四项 payload 全部下降。
                   Zcmp 其余约束未变；大帧/叶子已支持，frameless 叶子仍 ret。
```

## 体积实测（rp2350rv-generic，相对 Zcmp 大帧/叶子阶段）

```text
模式  程序   之前 raw/payload/span             现在 raw/payload/span             变化
size  ls      2976 / 2420 / 4096               2976 / 2411 / 4096                payload −9
size  rvm    10144 / 8479 / 28672              10144 / 8478 / 28672              payload −1
size  csc    37744 / 29790 / 102400            37616 / 29747 / 102400            raw −128, payload −43
size  rcc    32000 / 25222 / 126976            31872 / 25080 / 126976            raw −128, payload −142
O2    csc    40928 / 31490 / 106496            40800 / 31455 / 106496            raw −128, payload −35
O2    rcc    36224 / 26835 / 131072            36224 / 26852 / 131072            payload +17（页修复 2→4）
```

## 复跑命令

```powershell
cd toscc
go test -count=1 ./...
go vet ./...
go test -count=1 ./internal/compiler -run 'TestRV32Zcmp|TestRV32EmulatorZcmp' -v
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
- Zbb 其余指令、Zbs 寄存器 bset/bclr/binv、Zcmt 仍未实现；Zcmp 的
  gap > 2 回退与 frameless 叶子直返策略保持不变。
