# toscc RV32 Full-C 压缩全局基址（2026-12-30）

```text
commit:            0a1e173（toscc: use shifted s0 base for compressed globals）
baseline:          885a266（docs HEAD；代码基线 8b75af9）
change:            - 新增 `decideCompressedFullCBase`：扫描 Full-C 中可融合的
                     tp/gp word 全局 load/store，仅统计值寄存器已分配到可压缩
                     寄存器的访问；在 tp/gp 中选取 124 字节窗口（base+shift），
                     使 c.lw/c.sw 收益最大；保守扣除 4 B setup 与 8 B s0
                     保存/恢复后仍须净省才启用；
                   - `compBaseFor` 按 `s0 = compBaseSrc + compBaseShift` 重写
                     偏移；prologue 发 `addi s0, gp, shift` 或 `mv s0, tp`；
                     `emitLoad`/`emitStore` 与全局邻接 fusion 都走该映射；
                   - 非叶 Full-C 函数额外生成一个保留 s0（调色板去掉 s0）的
                     候选版本，与基线按实际函数体估算大小取小，门限仅对
                     全局引用 >=8 的函数触发；
                   - 新增 `TestRV32ShiftedCompressedGlobalBase`：结构断言
                     `addi s0, gp, -2048` + `sw a0, 0..28(s0)`，并在 TinyOSPIE
                     模拟执行核对全局值/返回值。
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
                     toscc/internal/compiler ok 43.965s
                     toscc/internal/tinyos    ok 53.266s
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
                     `/tests/cb_hprintf` -> hello_printf 正常输出
                       （pid=293 argc=1）
                     `/tests/cb_ls /tests` -> 目录列表正常
                     `/tests/cb_csc /tests/state.c /tests/cb_state.rir`
                       -> `csc: /tests/state.c -> /tests/cb_state.rir`
                     `/tests/cb_rvm -s /tests/cb_state.rir`
                       -> turns=8 sum=10 readsum=405 result=0 ir=161
                          reps=1 exec_ms=6 page_miss=2 chunk_miss=2
                     `/tests/cb_rcc /tests/cb_state.rir /tests/cb_out.tos`
                       -> `rcc: 1964 text, 2224 elf, 2262 tos, 211 labels`
                     `run /tests/cb_out.tos` -> turns=8 sum=10 readsum=405
T4:                NOT RUN
logs:              原始测试/构建/串口日志只在本地临时目录；以上为汇总
notes:             相对上一提交的实测变化（rp2350rv-generic；O2 全部不变）：
                     size raw/payload/span/pads：
                       hello        896/639/4096     不变
                       hello_printf 1424/1063/4096   不变
                       ls           2848/2262/4096 -> 2848/2261/4096
                                    （payload −1）
                       stk          832/457/4096      不变
                       floattest    4044/3476/4096    不变
                       rvm          9760/8302/28672 -> 9760/8286/28672
                                    （payload −16，页修复 0→2；raw/span 不变）
                       csc          35312/28752/98304 ->
                                    35184/28713/98304
                                    （raw −128，payload −39，页修复 2→1）
                       rcc          29824/24390/126976 ->
                                    29824/24384/126976（payload −6）
                     所有程序 raw/span 非增；除 csc raw −128 外其余 raw 不变。
                   同 march 完整 RVC clang 对照（payload）：
                     size：小程 3.2%~12.3%，rvm +6.8%→+6.6%，
                           csc +2.7%→+2.6%，rcc +4.7% 不变；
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
  'TestRV32ShiftedCompressedGlobalBase' -v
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
