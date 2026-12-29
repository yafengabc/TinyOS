# toscc switch 查表对所有 RV32 目标启用（2026-12-30）

```text
commit:            2f0651d（toscc: enable switch lookup on all RV32 targets）
baseline:          f11d362（docs HEAD；代码基线 e407f4c）
change:            - 移除常量返回 switch 查表只在完整 RP2350 ISA 启用的限制，
                     所有 RV32 Full-C 目标（含普通 rv32imc）启用；
                   - 普通 rv32imc O2 rcc：raw 38272→37632（−640 B）、span 不变
                     135168，LZ4 payload 27368→27466（+98 B，查表字节熵更高）；
                     体积目标以内存镜像/窗口为主，不因 payload 回退放弃该优化；
                   - TestTinyOSRVCPageFixupKeepsRVCWithRelaxation 的 O2 rcc
                     预算从 payload<=27450 改为 raw<=38000 + span<=135168，
                     并在测试注释说明 payload 不是内存窗口指标；
                   - TestRV32SwitchLookup 增加 plain rv32imc 配置（size/O2），
                     不再只覆盖 full-z；
                   - 文档同步说明所有 RV32 目标启用与预算口径。
target/config:    TinyOS RP2350 Hazard3 RV32 目标 rp2350rv-generic，march
                   rv32imac_zba_zbb_zbs_zcb_zcmp；普通 rv32imc 对照同样启用；
                   [user] rvc = auto
board/port/image: RP2350（Raspberry Pi Pico 2，Hazard3，COM10，现有镜像
                   isa=rv32imac、cpus=1、memprot on）；仅上传用户 .tos，
                   未刷写内核镜像
toolchain:        go1.27.3 windows/amd64；clang 23.1.4；LLD 23.1.4；
                   QEMU 系统模拟器
host:              Windows 11 / PowerShell 7
T0:                PASS（改动相关；root 既有 pinned FAIL 见 notes）
                   `cd toscc && go vet ./...` PASS
                   `go test -count=1 ./...`：
                     toscc/internal/compiler ok 41.810s
                     toscc/internal/tinyos    ok 52.598s
                   根 `go build ./... && go vet ./...` PASS
                   根 `go test -count=1 ./...` 仅既有 TestPinnedToolchainSources
                   FAIL（见 notes）；改动文件 gofmt 干净
T1:                PASS
                   `go run ./cmd/tos build all`：all 21 targets built
T2:                PASS
                   `go run ./cmd/tostest smoke -target rv32/rv32smp/arm`：
                     三者均 `SMOKE TEST OK`
                   arm/rv32 `-expect` 断言（MemManage / store access fault）PASS
T3:                PASS（复用上一提交的 RP2350 真机结果；本次 RP2350 生成物
                   与已上传文件 SHA-256 完全相同，未重复上传）
                   RP2350 Pico 2 Hazard3 COM10：
                     `/tests/lut_lut_hw` -> `lut=39872`
                     `/tests/lut_csc -> lut_rvm(405) -> lut_rcc -> run`
                       全链 PASS；当前 toscc 重建的 lut_csc/lut_rcc
                       .tos SHA-256 与已上传文件相同
T4:                NOT RUN
logs:              原始测试/构建/串口日志只在本地临时目录；以上为汇总
notes:             本次是 e407f4c 的后续修正：e407f4c 因普通 rv32imc O2 rcc
                   的 payload 预算失败而将查表 restrict 到 RP2350 full-z；
                   按“减少体积主要为了缩小内存窗口而非 LZ4TOS 大小”的口径，
                   raw/span 均改善时应保留查表，故放开并更新预算测试。
                   普通 rv32imc O2 rcc 实测：raw=37632，payload=27466，
                   span=135168，页修复 3 处、保留 RVC。
                   RP2350 上体积与上一提交一致：size `csc` 37616/29736→
                   36976/29575（raw/payload），`rcc` 31616/24947→30976/24852；
                   `-O2` `csc` 40800/31447→40288/31317，`rcc`
                   35968/26723→35328/26650；span 均不变。
                   根 go test 的 TestPinnedToolchainSources 失败在基线
                   4cc4a17 已存在（user/csc/csc.c、user/rvm/rvm.c、
                   user/rcc/rcc.c 与 tinyos-script/src 不同），本次未改这些
                   文件，按 pre-existing 记录。
```

## 复跑命令

```powershell
cd toscc
go test -count=1 ./internal/compiler -run TestRV32SwitchLookup -v
go test -count=1 ./internal/tinyos -run TestTinyOSRVCPageFixupKeepsRVCWithRelaxation -v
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
