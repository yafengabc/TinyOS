# toscc Zbb 逻辑与 Zbs 寄存器位操作补齐（RP2350）（2026-12-29）

```text
commit:            fe0d1fe8（toscc: add Zbb logic and Zbs register bit ops）
baseline:          1b8d1dd4（toscc Zcmp 移动对验收文档）
change:            补齐 Zbb/Zbs 中剩余的高命中模式：
                   - Zbb：单次使用的 `~y`（xor y,-1）被 `&`/`|`/`^` 消费时融合为
                     `andn`/`orn`/`xnor`（要求 not 结果单次使用、消费者另一操作数
                     为寄存器；语义分别为 x&~y / x|~y / ~(x^y)）；
                   - Zbs：寄存器形式
                     * `(1<<k) | x` -> `bset d, x, k`
                     * `(1<<k) ^ x` -> `binv d, x, k`
                     * `x & ~(1<<k)` -> `bclr d, x, k`（融合 shl1 + xor -1 + and）
                     要求 shl 结果单次使用且消费者另一操作数为寄存器；k 可为寄存器；
                   - 内置模拟器补齐 Zbb `andn/orn/xnor` 解码（f7=0x20,f3=4/6/7），
                     不干扰基础 `sub/sra`；
                   - 测试：TestRV32EmulatorZbbZbs 增加 andn/orn/xnor 直接执行；
                     TestRV32ZbbZbsCodegen 增加 `(1<<k)|/^/&~`、`&~vb`/`|~vb`/`^~vb`
                     的完整 C 执行与助记符断言；TestTinyOSRP2350UsesZbbZbs 扩展
                     C 源并断言新助记符出现（控制组不出现）；
                   - README / TINYOS_INTEGRATION 记录 Zbs 全部 8 条指令已接入、
                     Zbb 逻辑指令补齐，并更新当前体积。
target/config:    TinyOS RP2350 Hazard3 RV32 目标，march 保持
                   rv32imac_zba_zbb_zbs_zcb_zcmp（无 target conf 改动）
board/port/image: RP2350（Raspberry Pi Pico 2，Hazard3，COM10，现有镜像
                  isa=rv32imac、cpus=1、memprot on）；仅上传用户 .tos，
                  未刷写内核镜像
toolchain:        go1.27.3 windows/amd64；clang 23.1.4；ld.lld；QEMU 系统模拟器
host:              Windows 11 / PowerShell 7
T0:                PASS（改动相关；root 既有 pinned FAIL 见 notes）
                   `cd toscc && go test -count=1 ./...`：
                     toscc/internal/compiler ok 34.892s
                     toscc/internal/tinyos   ok 51.734s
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
                     `/tests/zbb2_csc /tests/state.c /tests/zbb2_state.rir`
                       -> `csc: /tests/state.c -> /tests/zbb2_state.rir`
                     `/tests/zbb2_rvm -s /tests/zbb2_state.rir`
                       -> turns=8 sum=10 readsum=405 result=0 ir=161
                          reps=1 exec_ms=6 page_miss=2 chunk_miss=2
                     `/tests/zbb2_rcc /tests/zbb2_state.rir /tests/zbb2_out.tos`
                       -> `rcc: 1964 text, 2224 elf, 2262 tos, 211 labels`
                     `run /tests/zbb2_out.tos`
                       -> turns=8 sum=10 readsum=405
                   host 构建（rp2350rv-generic，size，页修复保留 RVC）：
                     ls  2976/2411/4096
                     rvm 10144/8474/28672，1 处页修复
                     csc 37616/29748/102400，1 处页修复
                     rcc 31872/25080/126976，2 处页修复
                   host 构建（rp2350rv-generic，-O2）：
                     csc 40800/31456/106496，4 处页修复
                     rcc 36224/26849/131072，2 处页修复
T4:                NOT RUN
logs:              原始 go/Build/serial 日志只在本地临时目录；以上为汇总
notes:             根 `go test -count=1 ./...` 的 TestPinnedToolchainSources
                   失败在基线 1b8d1dd4 已存在（user/csc/csc.c、user/rvm/rvm.c、
                   user/rcc/rcc.c 与 tinyos-script/src 对应文件不同），本提交
                   未改这些文件，按 pre-existing 记录。
                   实际 TinyOS 文件命中：csc bset=11、bclr=0、binv=0、orn=0、
                   andn=0（运行时大量 `~x` 多用途，单次使用融合命中少）；
                   该批主要补齐指令覆盖，TinyOS 大程序体积变化为数字节/页填充
                   级别（raw 全部不变，payload 见下表）。
                   Zbs 八条指令（bset/bseti/bclr/bclri/binv/binvi/bext/bexti）
                   均已能由 toscc 发射；Zbb 仍未实现 min/max/clz/ctz/cpop/
                   rol/ror/rori/rev8/orc.b；Zbkb 未启用。
```

## 体积实测（rp2350rv-generic，相对 Zcmp 移动对阶段）

```text
模式  程序   之前 raw/payload/span             现在 raw/payload/span             变化
size  ls      2976 / 2411 / 4096               2976 / 2411 / 4096                无
size  rvm    10144 / 8478 / 28672              10144 / 8474 / 28672              payload −4
size  csc    37616 / 29747 / 102400            37616 / 29748 / 102400            payload +1（页修复 0→1）
size  rcc    31872 / 25080 / 126976            31872 / 25080 / 126976            无
O2    csc    40800 / 31455 / 106496            40800 / 31456 / 106496            payload +1
O2    rcc    36224 / 26852 / 131072            36224 / 26849 / 131072            payload −3
```

## 复跑命令

```powershell
cd toscc
go test -count=1 ./...
go vet ./...
go test -count=1 ./internal/compiler -run 'TestRV32EmulatorZbbZbs|TestRV32ZbbZbsCodegen' -v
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
- Zbb 的 min/max/clz/ctz/cpop/rol/ror/rori/rev8/orc.b、Zbkb 的
  pack/brev8/zip/unzip 等、Zcmt 仍未实现；多用途 `~x` 尚未做全局分发。
