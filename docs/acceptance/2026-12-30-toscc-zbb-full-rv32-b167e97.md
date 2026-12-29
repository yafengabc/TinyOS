# toscc Zbb 指令覆盖补全（RP2350）（2026-12-30）

```text
commit:            b167e978（toscc: complete Zbb instruction coverage）
baseline:          8f56023e（toscc Zbb min/max 验收文档）
change:            Zbb RV32 指令全覆盖：
                   - IR 新增 OpClz/OpCtz/OpCpop/OpRev8/OpOrcB/OpRol/OpRor；
                     同步支持 writesVReg/isPure/eachUse/eachUseRO 与 DumpIR；
                   - 前端内建（zbb_lower.go）：
                     * __builtin_clz / __builtin_ctz / __builtin_popcount
                       -> clz / ctz / cpop（返回 int）
                     * __builtin_bswap32 -> rev8（unsigned int）
                     * __builtin_orcb / __builtin_riscv_orc_b -> orc.b
                     * __builtin_rotateleft32 / __builtin_rotateright32
                       -> rol / ror 或常量 rori
                     上述内建目前要求目标启用 Zbb，否则 RV32 后端报错；
                   - foldZbbRotates（zbb_fold.go）：在基本块内识别
                     `(x<<k)|(x>>(32-k))` 及其反方向（两个移位单次使用、同源、
                     立即数和 32），折叠为 OpRor 立即数形式，发 `rori`；
                   - RV32 后端发 clz/ctz/cpop/rev8/orc.b/rol/ror/rori
                     （立即数 rol 用 rori 转换，变量用 rol/ror）；
                   - 模拟器补齐全部新指令解码：clz/ctz/cpop/rev8/orc.b/
                     rol/ror/rori（含 ORC.B 每字节非零转 0xff、旋转低 5 位）；
                   - 新测试 TestRV32ZbbFullCoverage：使用内建 + 常量旋转模式，
                     size/O2 在内置模拟器执行并核对独立期望值 192，断言
                     clz/ctz/cpop/rev8/orc.b/rol/ror/rori 八种助记符全部出现；
                   - README/TINYOS_INTEGRATION 记录全 Zbb 覆盖、内建要求与真板。
target/config:    TinyOS RP2350 Hazard3 RV32 目标，march 保持
                   rv32imac_zba_zbb_zbs_zcb_zcmp（无 target conf 改动）
board/port/image: RP2350（Raspberry Pi Pico 2，Hazard3，COM10，现有镜像
                  isa=rv32imac、cpus=1、memprot on）；仅上传用户 .tos，
                  未刷写内核镜像
toolchain:        go1.27.3 windows/amd64；clang 23.1.4；ld.lld；QEMU 系统模拟器
host:              Windows 11 / PowerShell 7
T0:                PASS（改动相关；root 既有 pinned FAIL 见 notes）
                   `cd toscc && go test -count=1 ./...`：
                     toscc/internal/compiler ok 37.326s
                     toscc/internal/tinyos   ok 50.944s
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
                     `/tests/zbb_full` -> `zbbfull=192`
                       （生成并执行 clz/ctz/cpop/rev8/orc.b/rol/ror/rori，
                        8 种助记符均已确认出现在汇编）
                     `/tests/zbb4_csc /tests/state.c /tests/zbb4_state.rir`
                       -> `csc: /tests/state.c -> /tests/zbb4_state.rir`
                     `/tests/zbb4_rvm -s /tests/zbb4_state.rir`
                       -> turns=8 sum=10 readsum=405 result=0 ir=161
                          reps=1 exec_ms=6 page_miss=2 chunk_miss=2
                     `/tests/zbb4_rcc /tests/zbb4_state.rir /tests/zbb4_out.tos`
                       -> `rcc: 1964 text, 2224 elf, 2262 tos, 211 labels`
                     `run /tests/zbb4_out.tos`
                       -> turns=8 sum=10 readsum=405
                   host 构建（rp2350rv-generic，与上一阶段完全一致）：
                     size ls 2976/2407/4096，rvm 10144/8441/28672，
                          csc 37616/29750/102400，rcc 31616/24998/126976
                     O2   csc 40800/31456/106496，rcc 36224/26811/131072
T4:                NOT RUN
logs:              原始 go/Build/serial 日志只在本地临时目录；以上为汇总
notes:             根 `go test -count=1 ./...` 的 TestPinnedToolchainSources
                   失败在基线 8f56023e 已存在（user/csc/csc.c、user/rvm/rvm.c、
                   user/rcc/rcc.c 与 tinyos-script/src 对应文件不同），本提交
                   未改这些文件，按 pre-existing 记录。
                   Zbb 18 条 RV32 指令均已具备代码生成路径：andn/orn/xnor、
                   clz/ctz/cpop、max/maxu/min/minu、orc.b、rev8、rol/ror/rori、
                   sext.b/sext.h/zext.h；Zbs 八条也均已覆盖。
                   普通 TinyOS 大程序未用这些内建/旋转模式，体积与上一阶段相同。
                   非 Zbb 目标使用这些内建目前会报编译错误（未实现软件回退）；
                   Zbkb（pack/brev8/zip/unzip 等）与 Zcmt 未接入。
```

## 复跑命令

```powershell
cd toscc
go test -count=1 ./...
go vet ./...
go test -count=1 ./internal/compiler -run \
  'TestRV32ZbbFullCoverage|TestRV32ZbbMinMaxCodegen|TestRV32ZbbZbsCodegen|TestRV32EmulatorZbbZbs' -v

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
- Zbkb（pack/brev8/zip/unzip 等）与 Zcmt 未实现；非 Zbb 目标的这些内建
  暂无软件回退。
