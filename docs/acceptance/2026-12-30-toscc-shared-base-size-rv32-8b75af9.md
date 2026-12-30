# toscc TinyOSPIE 共享基址扩展到 size 模式（2026-12-30）

```text
commit:            8b75af9（toscc: share TinyOSPIE bases in size mode）
baseline:          a6eff0f（docs HEAD；代码基线 f2ae5bf；前置测试 fixture 提交 ced0e19）
change:            - `tinyosBaseSetup` 不再只在 -O2 启用共享：静态非导出且
                     地址未取用的 helper 继承调用者 TU 的 tp/gp 基址，仅入口
                     函数（导出/main/地址取用）安装、保存、恢复基址，且仅在
                     自身或可达 helper 需要时安装；含 raw 顶层 asm 的 TU 保
                     留逐函数独立设置；
                   - 新增 `TestTinyOSSharedStaticBaseSize`：size 模式下静态
                     helper 使用继承基址且不安装/保存、main 入口安装基址、
                     地址取用静态回调自行安装基址；
                   - 前置测试 fixture 提交 `ced0e19`：共享基址后 rcc size 不再
                     跨 4 KiB 页，`TestTinyOSRP2350ZcmpPageFixup` 改用仍跨页且
                     使用 cm.push/cm.popret 的 csc，保持 Zcmp 页修复路径覆盖。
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
                     toscc/internal/compiler ok 44.192s
                     toscc/internal/tinyos    ok 52.574s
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
                     `/tests/sb_hprintf` -> hello_printf 正常输出
                       （pid=282 argc=1）
                     `/tests/sb_ls /tests` -> 目录列表正常
                     `/tests/sb_csc /tests/state.c /tests/sb_state.rir`
                       -> `csc: /tests/state.c -> /tests/sb_state.rir`
                     `/tests/sb_rvm -s /tests/sb_state.rir`
                       -> turns=8 sum=10 readsum=405 result=0 ir=161
                          reps=1 exec_ms=6 page_miss=2 chunk_miss=2
                     `/tests/sb_rcc /tests/sb_state.rir /tests/sb_out.tos`
                       -> `rcc: 1964 text, 2224 elf, 2262 tos, 211 labels`
                     `run /tests/sb_out.tos` -> turns=8 sum=10 readsum=405
T4:                NOT RUN
logs:              原始测试/构建/串口日志只在本地临时目录；以上为汇总
notes:             相对上一提交的实测变化（rp2350rv-generic；O2 全部不变）：
                     size raw/payload/span（span 非增、raw 均非降）：
                       hello        896/639/4096       不变
                       hello_printf 1424/1063/4096     不变
                       ls           2848/2287/4096 -> 2848/2262/4096
                                    （payload −25）
                       stk          832/457/4096        不变
                       floattest    4044/3476/4096      不变
                       rvm          9888/8376/28672 -> 9760/8302/28672
                                    （raw −128，payload −74）
                       csc          36080/29326/102400 ->
                                    35312/28752/98304
                                    （raw −768，payload −574，span −4096，
                                      页修复 3→2）
                       rcc          30336/24735/126976 ->
                                    29824/24390/126976
                                    （raw −512，payload −345，页修复 1→0）
                     O2 raw/payload/span 全部与基线一致。
                   同 march 完整 RVC clang 对照（payload）：
                     size：小程 3.2%~12.3%，rvm +7.7%→+6.8%，
                           csc +4.8%→+2.7%，rcc +6.2%→+4.7%；
                     O2 ：不变（小程 -0.9%~+5.0%，大工具小 4.8%/32.8%/33.7%）。
                   `ced0e19` fixture 变更说明：rcc size 共享基址后不再跨页，
                   Zcmp 页修复测试改用 csc 继续覆盖修复循环与 RVC 保留。
                   根 go test 的 TestPinnedToolchainSources 失败在基线
                   4cc4a17 已存在（user/csc/csc.c、user/rvm/rvm.c、
                   user/rcc/rcc.c 与 tinyos-script/src 不同），本次未改这些
                   文件，按 pre-existing 记录。
```

## 复跑命令

```powershell
cd toscc
go test -count=1 ./internal/compiler -run \
  'TestTinyOSSharedStaticBaseSize|TestTinyOSSharedStaticBaseO2|TestTinyOSDirectGlobalBase' -v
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
