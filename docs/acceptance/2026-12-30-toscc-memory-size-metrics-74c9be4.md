# toscc TinyOS 体积测试口径整理：内存镜像与窗口优先（2026-12-30）

```text
commit:            74c9be4（tests: budget TinyOS sizes by raw image and window）
baseline:          826d709（docs HEAD；代码基线 2f0651d）
change:            - 统一 toscc TinyOS 体积测试口径：以内存镜像 RawSize 和
                     任务窗口 Span 为主要判据，不再用 LZ4TOS payload 设上限；
                   - TestTinyOSProgramSizeBudgets 删除 size/O2 payload 预算字段
                     和 O2 payload+64 检查，保留并沿用 raw/span 上限；
                   - TestTinyOSRP2350UsesZcb / UsesZcmp / UsesZbbZbs 改为比较
                     RawSize（Zcb 因 ls 的 ELF 文件大小被对齐填充抵消，额外
                     比较可执行 PT_LOAD 的 p_filesz 总和，确保代码确实变小）；
                   - Zcb csc / Zcmp rcc / RVCPageFixup csc 的预算从
                     payload 上限改为 RawSize 上限（38800 / 32000 / 39000），
                     并保留 Span 上限；
                   - TINYOS_INTEGRATION 在体积对比开头写明 raw/span 是内存
                     主指标，payload 只是 LZ4TOS 传输体积；若追求镜像文件
                     大小应换 zlib 等，但会引入解压器与缓冲开销。
target/config:    toscc 测试模块；TinyOS 用户程序默认目标与 rp2350rv-generic；
                   march rv32imac_zba_zbb_zbs_zcb_zcmp / rv32imc
board/port/image: host 测试（无真板、无 QEMU 运行）
toolchain:        go1.27.3 windows/amd64；clang 23.1.4；LLD 23.1.4
host:              Windows 11 / PowerShell 7
T0:                PASS（测试/文档改动）
                   `cd toscc && go vet ./...` PASS
                   `go test -count=1 ./...`：
                     toscc/internal/compiler ok 41.745s
                     toscc/internal/tinyos    ok 52.383s
                   根 `go build ./... && go vet ./...` PASS
                   根 `go test -count=1 ./...` 仅既有 TestPinnedToolchainSources
                   FAIL（见 notes）；改动文件 gofmt 干净
T1/T2/T3/T4:       NOT RUN（仅调整测试预算口径与文档，不改变编译器/镜像/
                   硬件路径；代码产物与 2f0651d 相同）
logs:              原始测试日志只在本地临时目录；以上为汇总
notes:             当前受约束值（默认 rv32 目标，raw/payload/span）：
                     hello 1024/699/4096、1024/692/4096；
                     hello_printf 1680/1239/4096、1680/1238/4096；
                     ls 3232/2551/4096、3232/2518/4096；
                     stk 832/520/4096、832/522/4096；
                     floattest 4428/3774/4096、4428/3759/4096；
                     rvm 10784/8713/28672、11040/8755/28672；
                     Zcb csc raw=38256 span=102400；
                     Zcmp rcc raw=30976 span=126976；
                     RVCPageFixup csc raw=38512 span=102400；
                     RVCPageFixup O2 rcc raw=37632 payload=27466 span=135168。
                   Zcb ls 的 RawSize 在带/不带 Zcb 下均为 2976（对齐填充
                   抵消），但可执行 PT_LOAD p_filesz 确实缩小，故 Zcb 接线
                   测试改用该内存代码指标 + RawSize 不增长断言。
                   根 go test 的 TestPinnedToolchainSources 失败在基线
                   4cc4a17 已存在（user/csc/csc.c、user/rvm/rvm.c、
                   user/rcc/rcc.c 与 tinyos-script/src 不同），本次未改这些
                   文件，按 pre-existing 记录。
```

## 复跑命令

```powershell
cd toscc
go test -count=1 ./internal/tinyos -run \
  'TestTinyOSProgramSizeBudgets|TestTinyOSRP2350UsesZcb|TestTinyOSRP2350UsesZcmp|TestTinyOSRP2350UsesZbbZbs|TestTinyOSRP2350ZcbPageFixup|TestTinyOSRP2350ZcmpPageFixup|TestTinyOSRVCPageFixupKeepsRVC' -v
go test -count=1 ./...
go vet ./...
```

## 未运行

- T1/T2/T3/T4：`NOT RUN`（测试口径/文档整理，无编译器或镜像行为改动）。
