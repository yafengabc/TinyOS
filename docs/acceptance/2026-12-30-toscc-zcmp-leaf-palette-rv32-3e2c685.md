# toscc Zcmp 叶子寄存器调色板选择（RP2350）（2026-12-30）

```text
commit:            3e2c685（toscc: pick smaller Zcmp leaf register palette）
baseline:          34fbaf0（docs HEAD；代码基线 d861e38）
change:            针对公共运行时 tos_vsnprintf 等高压叶子函数的体积差距：
                   - 旧叶子调色板只有 9 个 caller-saved 寄存器 a0-a7/t6，
                     超出即溢出到栈；Zcmp 本来可以用 2B cm.push/cm.popret
                     保存 s0-s11，但叶子没有机会使用它们；
                   - 旧叶子在 Zcmp 下尝试混合调色板：允许 s0-s11，仍优先
                     使用 caller-saved；若基线有 spill，则生成旧/混合两个
                     函数体并按 estimateBodyBytes 选较小者（每个函数克隆
                     IR，避免生成过程互相污染）；无 spill 的叶子只生成
                     一个版本并保持无帧；
                   - decideCompressedBase 在混合叶子中检查 s0/s1 是否已被
                     分配器占用，占用时不把它们用作压缩数据基址/地址暂存；
                   - 抽出 cloneFunc 复用 cloneModule 的深拷贝逻辑；
                   - 新增 TestRV32ZcmpLeafMixedPalette：高压力叶子必须用
                     cm.push {..., s} 且无栈溢出，简单叶子仍无帧，size/O2、
                     有/无 Zcmp 均核对执行结果。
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
                   `go test -count=1 ./...`（含新叶子测试）：
                     toscc/internal/compiler ok 40.092s
                     toscc/internal/tinyos    ok 51.664s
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
                     `/tests/lm_hprintf` -> hello_printf 正常输出
                     `/tests/lm_ls /tests` -> 目录列表正常
                     `/tests/lm_float` -> floattest 正常，bench：
                       fix16 20 ms result 1.0000；float 137 ms result 1.0000
                     `/tests/lm_csc /tests/state.c /tests/lm_state.rir`
                       -> `csc: /tests/state.c -> /tests/lm_state.rir`
                     `/tests/lm_rvm -s /tests/lm_state.rir`
                       -> turns=8 sum=10 readsum=405 result=0 ir=161
                          reps=1 exec_ms=6 page_miss=2 chunk_miss=2
                     `/tests/lm_rcc /tests/lm_state.rir /tests/lm_out.tos`
                       -> `rcc: 1964 text, 2224 elf, 2262 tos, 211 labels`
                     `run /tests/lm_out.tos` -> turns=8 sum=10 readsum=405
T4:                NOT RUN
logs:              原始测试/构建/串口日志只在本地临时目录；以上为汇总
notes:             相对上一提交的实测变化（rp2350rv-generic，span 均不变）：
                     size：hello_printf 1186→1126（−60），
                           ls 2407→2343（−64；tos_vsnprintf 646→584）；
                           hello/stk/floattest/rvm/csc/rcc 不变
                           （payload 分别 644/460/3485/8396/29736/24947）；
                     -O2 ：hello_printf 1172→1160（−12），
                           ls 2375→2354（−21）；其余不变；
                     raw 与页修复数均不变（hello_printf 1552，ls 2976）。
                   同 march 完整 RVC clang 对照（payload）：
                     size：hello_printf +19.7%→+13.6%，ls +12.0%→+9.0%；
                     -O2 ：hello_printf +9.3%→+8.2%，ls +2.7%→+1.8%；
                     其余程序与上一阶段相同。
                   研究记录：最初无条件给所有高压叶子启用混合调色板时，
                     ls/hello_printf 分别降到 2354/1126，但部分函数因
                     s2..s11 不可压缩反而变大（csc parse_stmt +48B、
                     rcc emit_helpers +70B，floattest/csc/rcc 整包 +33/+45/+14B）；
                     因此改为仅在基线有 spill 时生成两版并按估算大小选小者，
                     最终只保留净缩小的函数，其余程序与之前逐字节一致。
                   根 go test 的 TestPinnedToolchainSources 失败在基线
                   4cc4a17 已存在（user/csc/csc.c、user/rvm/rvm.c、
                   user/rcc/rcc.c 与 tinyos-script/src 不同），本次未改这些
                   文件，按 pre-existing 记录。
```

## 复跑命令

```powershell
cd toscc
go test -count=1 ./internal/compiler -run \
  'TestRV32ZcmpLeafMixedPalette|TestRV32Zcmp.*|TestRV32ZbbZbsConstHoistKeepsImmediateForms' -v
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
