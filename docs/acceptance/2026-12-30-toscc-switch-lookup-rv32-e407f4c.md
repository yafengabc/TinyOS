# toscc 常量返回 switch 查表（RP2350）（2026-12-30）

```text
commit:            e407f4c（toscc: lower constant-return switches to table lookups）
baseline:          a6d940a（docs HEAD；代码基线 3e2c685）
change:            针对密集常量返回 switch（如 csc arith_op）的跳转表开销：
                   - 在 foldSwitchChains 之后新增 foldSwitchLookup：识别每个
                     arm（含 default）都是私有常量返回块的 OpSwitch（直接
                     OpRet imm，或 mov imm + jmp 到单指令 OpRet 块）；
                   - 若全部返回常量落在 signed/unsigned 8/16-bit 范围，改写
                     为新的 IR 操作 OpLookup + OpRet：越界跳到默认值，表内
                     用最小宽度 .byte/.short 表，对应 lb/lbu/lh/lhu 加载；
                   - IR 增加 OpLookup（writesVReg/isPure/eachUse/eachUseRO/
                     DumpIR/cloneFunc）与 LookupMin/LookupDefault/LookupVals；
                   - 仅在完整 RP2350 ISA/ABI（Compressed+Zba+Zbb+Zbs+Zcmp）
                     启用：普通 rv32imc O2 rcc 上 raw 虽 −640 B，但高熵表 +
                     页布局使压缩 payload +98 B（27368→27466，超既有预算），
                     故不改变其他目标基线；
                   - 新增 TestRV32SwitchLookup：覆盖 signed byte、unsigned
                     halfword、空洞/默认值、越界值，size/O2 执行并断言表指令
                     出现且不使用 _swtbl。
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
                   `go test -count=1 ./...`（首次 run 发现 rv32 O2 rcc
                   payload 预算 FAIL，按上文限制到 RP2350 完整 ISA 后重跑）：
                     toscc/internal/compiler ok 40.892s
                     toscc/internal/tinyos    ok 52.002s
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
                     `/tests/lut_lut_hw` -> `lut=39872`
                       （map8(vx=3) = -128，map16(vx+10=13) = 40000）
                     `/tests/lut_csc /tests/state.c /tests/lut_state.rir`
                       -> `csc: /tests/state.c -> /tests/lut_state.rir`
                     `/tests/lut_rvm -s /tests/lut_state.rir`
                       -> turns=8 sum=10 readsum=405 result=0 ir=161
                          reps=1 exec_ms=6 page_miss=2 chunk_miss=2
                     `/tests/lut_rcc /tests/lut_state.rir /tests/lut_out.tos`
                       -> `rcc: 1964 text, 2224 elf, 2262 tos, 211 labels`
                     `run /tests/lut_out.tos` -> turns=8 sum=10 readsum=405
T4:                NOT RUN
logs:              原始测试/构建/串口日志只在本地临时目录；以上为汇总
notes:             相对上一提交的实测变化（rp2350rv-generic，span 均不变）：
                     size：csc raw/payload 37616/29736→36976/29575
                           （−640/−161，页修复 2→1）；
                           rcc 31616/24947→30976/24852
                           （−640/−95，页修复 3→2）；
                           hello/hello_printf/ls/stk/floattest/rvm 不变；
                     -O2 ：csc 40800/31447→40288/31317（−512/−130）；
                           rcc 35968/26723→35328/26650（−640/−73）；
                           其余不变。
                   同 march 完整 RVC clang 对照（payload）：
                     size：csc +6.2%→+5.7%，rcc +7.1%→+6.7%；
                           rvm +8.0%、hello_printf +13.6%、ls +9.0%、
                           floattest +3.4% 等不变；
                     -O2 ：csc −32.1%→−32.4%，rcc −33.7%→−33.9%；
                           rvm −4.6%、hello_printf +8.2%、ls +1.8% 等不变。
                   arith_op 从 4B 跳转表（12 表项）+ 12 个 li/ret 返回块
                   变为 11 字节 .byte 查表 + 约 30B 分发代码。
                   普通 rv32imc O2 rcc 对照：raw 38272→37632（−640），
                   但 payload 27368→27466（+98，页修复 2→3），因此把该优化
                   限制在完整 RP2350 ISA/ABI，保留现有 rv32 预算。
                   根 go test 的 TestPinnedToolchainSources 失败在基线
                   4cc4a17 已存在（user/csc/csc.c、user/rvm/rvm.c、
                   user/rcc/rcc.c 与 tinyos-script/src 不同），本次未改这些
                   文件，按 pre-existing 记录。
```

## 复跑命令

```powershell
cd toscc
go test -count=1 ./internal/compiler -run \
  'TestRV32SwitchLookup|TestRV32ZcmpLeafMixedPalette|TestRV32ZbbZbsConstHoistKeepsImmediateForms' -v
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
