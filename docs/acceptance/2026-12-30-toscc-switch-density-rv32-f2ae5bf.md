# toscc RV32 稀疏 switch 保留比较链（2026-12-30）

```text
commit:            f2ae5bf（toscc: keep sparse RV32 switches as compare chains）
baseline:          3758425（docs HEAD；代码基线 da09d0f）
change:            - `foldSwitchChainsRatio` 参数化 switch 密度门限；
                     ARM 仍调用旧 `foldSwitchChains`（ratio 4）保持行为不变；
                   - RV32 使用 ratio 3（span <= cases*3）：jump table 需
                     4*span 字节 .rodata 加分发代码，稀疏 switch（如 printf
                     格式分发）保留比较链，避免表体积大于比较链；
                   - 新增 `TestRV32SparseSwitchStaysCompareChain`：稀疏
                     switch 无 `_swtbl`/`_lut`，稠密副作用 switch 仍保留
                     `_swtbl`，size/O2 运行结果一致。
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
                     toscc/internal/compiler ok 44.515s
                     toscc/internal/tinyos    ok 51.199s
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
                     `/tests/sw_hprintf` -> hello_printf 正常输出
                       （pid=271 argc=1）
                     `/tests/sw_ls /tests` -> 目录列表正常
                     `/tests/sw_csc /tests/state.c /tests/sw_state.rir`
                       -> `csc: /tests/state.c -> /tests/sw_state.rir`
                     `/tests/sw_rvm -s /tests/sw_state.rir`
                       -> turns=8 sum=10 readsum=405 result=0 ir=161
                          reps=1 exec_ms=6 page_miss=2 chunk_miss=2
                     `/tests/sw_rcc /tests/sw_state.rir /tests/sw_out.tos`
                       -> `rcc: 1964 text, 2224 elf, 2262 tos, 211 labels`
                     `run /tests/sw_out.tos` -> turns=8 sum=10 readsum=405
T4:                NOT RUN
logs:              原始测试/构建/串口日志只在本地临时目录；以上为汇总
notes:             相对上一提交的实测变化（rp2350rv-generic，span 均不变，
                   所有程序 raw 非增）：
                     size raw/payload/pads：
                       hello        896/639     不变
                       hello_printf 1552/1107 -> 1424/1063（−128/−44）
                       ls           2848/2301 -> 2848/2287（0/−14）
                       stk          832/457     不变
                       floattest    4044/3476   不变
                       rvm          10016/8352 -> 9888/8376
                                    （−128/+24）
                       csc          36464/29302 -> 36080/29326
                                    （−384/+24，页修复 2→3）
                       rcc          30848/24826 -> 30336/24735
                                    （−512/−91，页修复 2→1）
                     O2 raw/payload/pads：
                       hello        896/629     不变
                       hello_printf 1552/1157 -> 1424/1110（−128/−47）
                       ls           2976/2331 -> 2848/2315
                                    （−128/−16）
                       stk          832/463     不变
                       floattest    4044/3462   不变
                       rvm          10272/8441 -> 10144/8469
                                    （−128/+28）
                       csc          40032/31078 -> 39648/31132
                                    （−384/+54）
                       rcc          35200/26614 -> 34944/26696
                                    （−256/+82）
                     LZ4 payload 混合变化：跳转表重复数据压缩率高，删除稀疏表后
                     部分程序传输 payload 略增，但内存镜像 raw 全部下降/不变、
                     span 全部不变；按内存优先口径接受并在文档记录。
                   同 march 完整 RVC clang 对照（payload）：
                     size：小程 3.2%~12.3%，rvm +7.4%→+7.7%，
                           csc +4.7%→+4.8%，rcc +6.6%→+6.2%；
                     O2 ：小程 -0.9%~+5.0%，rvm/csc/rcc 小 4.8%/32.8%/33.7%。
                   根 go test 的 TestPinnedToolchainSources 失败在基线
                   4cc4a17 已存在（user/csc/csc.c、user/rvm/rvm.c、
                   user/rcc/rcc.c 与 tinyos-script/src 不同），本次未改这些
                   文件，按 pre-existing 记录。
```

## 复跑命令

```powershell
cd toscc
go test -count=1 ./internal/compiler -run \
  'TestRV32SparseSwitchStaysCompareChain|TestRV32SwitchLookup' -v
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
