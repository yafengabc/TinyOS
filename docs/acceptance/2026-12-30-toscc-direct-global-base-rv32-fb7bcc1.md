# toscc TinyOSPIE 少全局访问函数直连 PC 相对（2026-12-30）

```text
commit:            fb7bcc1（toscc: use direct PC-relative globals for low-use functions）
baseline:          7a3e384（docs HEAD；代码基线 afa5e11）
change:            - size 模式 TinyOSPIE（!speed && FullC）统计函数对 tp/gp
                     的 OpAddrGlobal 引用数；若某基址 <=2 次引用，则不保存/
                     安装/恢复该基址（省约 12B），改用直接 PC 相对访问；
                   - 单次使用的全局地址+load/store 融合直接发
                     `auipc t3,%pcrel_hi(sym); lw/sw/lb/lbu/lh/lhu/sb/sh
                     ...,%pcrel_lo(label)(t3)`（8B 成对，取代原先 addi+访问）；
                   - buildFusedGlobals / buildRematTable 跳过直连符号（避免
                     依赖未安装的 tp/gp）；含旧式 LoadGlobal/StoreGlobal/
                     ArrayLoad/ArrayStore 的函数保持原基址路径；
                   - -O2 的共享基址（helper 继承 entry 基址）路径不变；
                   - 新增 TestTinyOSDirectGlobalBase（1/2 次引用直连、3+ 次
                     保留基址）；TinyOSPIE notes fixture 增加 g2/g3 使 tp
                     引用达 3 次，继续覆盖基址设置路径。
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
                     toscc/internal/compiler ok 42.012s
                     toscc/internal/tinyos    ok 51.272s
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
                     `/tests/dg_hprintf` -> hello_printf 正常输出
                     `/tests/dg_ls /tests` -> 目录列表正常
                     `/tests/dg_csc /tests/state.c /tests/dg_state.rir`
                       -> `csc: /tests/state.c -> /tests/dg_state.rir`
                     `/tests/dg_rvm -s /tests/dg_state.rir`
                       -> turns=8 sum=10 readsum=405 result=0 ir=161
                          reps=1 exec_ms=6 page_miss=2 chunk_miss=2
                     `/tests/dg_rcc /tests/dg_state.rir /tests/dg_out.tos`
                       -> `rcc: 1964 text, 2224 elf, 2262 tos, 211 labels`
                     `run /tests/dg_out.tos` -> turns=8 sum=10 readsum=405
T4:                NOT RUN
logs:              原始测试/构建/串口日志只在本地临时目录；以上为汇总
notes:             相对上一提交的实测变化（rp2350rv-generic，span 均不变）：
                     size：csc raw/payload 36848/29433→36464/29355
                           （−384/−78，页修复 2→1）；
                           rcc raw/payload 30976/24852→30848/24868
                           （−128/+16；payload 增加但 raw 内存镜像变小，
                           按内存优先口径保留）；
                           hello_printf payload 1126→1121（−5），
                           ls 2343→2340（−3），rvm 8396→8395（−1），
                           三者 raw 因对齐不变；hello/stk/floattest 不变；
                     -O2 ：全部程序不变（共享基址路径不动）。
                   同 march 完整 RVC clang 对照（payload）：
                     size：csc +5.2%→+4.9%，hello_printf +13.6%→+13.1%，
                           ls +9.0%→+8.8%（rvm +8.0%、rcc +6.7% 四舍五入不变）；
                     -O2 ：不变。
                   根 go test 的 TestPinnedToolchainSources 失败在基线
                   4cc4a17 已存在（user/csc/csc.c、user/rvm/rvm.c、
                   user/rcc/rcc.c 与 tinyos-script/src 不同），本次未改这些
                   文件，按 pre-existing 记录。
```

## 复跑命令

```powershell
cd toscc
go test -count=1 ./internal/compiler -run \
  'TestTinyOSDirectGlobalBase|TestTinyOSSharedStaticBaseO2|TestFullCTinyOSPIEAndNotesEmit' -v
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
