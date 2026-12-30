# toscc 内置预处理/汇编/链接替换外部 clang/lld（2026-12-30）

```text
commit:            4d47444a（toscc: use goc32 builtin preprocessor,
                   assembler, and linker）
change:            toscc TinyOS 构建、独立 -pp 预处理以及编译测试预处理改用
                   goc32 仓内实现：
                     - goc32/toolchain：公开包装 goc32/internal/common 预处理、
                       goc32/internal/as RV32 汇编、goc32/internal/ld 链接，
                       并增加 toscc 对象序列化（work/*.o 可再次链接）
                     - goc32/internal/as：补齐 Zba/Zbb/Zbs/Zcmp/Zcb、
                       .pushsection/.popsection、.option rvc/norvc、.2byte、
                       auipc %pcrel_hi/%pcrel_lo、.short/.word 符号差重定位，
                       修复 RVC 松弛回退、section 对齐、pcrel_lo 装载/存储
                     - goc32/internal/ld：处理 %pcrel_hi/lo 成对修补、
                       16/32 位符号差、.rvdata/.rvbss2 归类和页填充计数；
                       增加 toscc 所需的 RelaxUnaligned/RelaxJalToCJ 选项
                     - goc32/internal/common：SerializeTokens 保留整数字面量
                       的 U/L/LL/float/long double 后缀
                     - toscc：TinyOS Build/Preprocess/compiler 预处理改用内置
                       实现；页修复改为内置链接器 c.nop 填充；删除依赖 clang
                       DWARF/重汇编的旧页修复代码；-clang/-lld 参数保留但忽略
                     - 新增回归：RV32 扩展编码、段/选项伪指令、pcrel/符号差
                       重定位、对象往返、预处理后缀保留、无外部工具构建测试
baseline:          5a505b26
target/config:     TinyOS rv32（qemu-virt, rv32imc）与 rp2350rv-generic
                   （march rv32imac_zba_zbb_zbs_zcb_zcmp, rvc=auto）；
                   无 build-config 改动
board/port/image:  host only (QEMU rv32/rv32smp/arm)；未连接/刷写真板
toolchain:         go1.27.3 windows/amd64；clang 23.1.4；LLD 23.1.4；
                   QEMU 11.1.3；Python 3.14.9
host:              Windows 11 / PowerShell
T0:                PASS
                   - gofmt（git ls-files '*.go'）干净
                   - toscc: go build ./... PASS；go vet ./... PASS；
                     go test ./... -count=1 PASS（compiler 48.932s、
                     tinyos 47.931s；3 个既有 tinyos-script skip 不变）
                   - goc32: go test ./... -count=1 PASS；goc/common PASS；
                     goc/frontend（无测试）；native32 PASS
                   - root: go build ./... PASS；go vet ./... PASS；
                     go test ./... -count=1 仅既有 TestPinnedToolchainSources
                     FAIL（tinyos-script 源差异，见 notes）
                   - 单文件循环: cd goc32 && go run . ../user/hello.c
                     -o ../build/toscc-hello.tos -> 864 -> 718 bytes PASS
T1:                PASS
                   `go run ./cmd/tos build all`：all 21 targets built
                   （build/tinyos-*.uf2/.bin、kernel-*.elf、build-config.txt）
T2:                PASS
                   - smoke rv32/rv32smp/arm：3/3 SMOKE TEST OK
                   - expect：arm MemManage、rv32 store access fault 2/2 PASS
                   - `python scripts/toscc-regress.py --keep-log`：
                     PASS rv32 8 artifacts（-O2/-Os/-Oz/-no-rvc/-Oz-no-rvc/
                     rv32nc/esp32c3/esp32c6）+ arm 3（-O2/-Os/-Oz）
                     `ALL TESTS PASS: toscc runtime regression`
                   - 用本提交 toscc 构建的 TinyOS 用户程序放进
                     configs/rv32-rir.conf 镜像在 QEMU 运行并对照 clang
                     基线：PASS rv32 11 files / 11 pairs（hello、hello_printf、
                     ls、help、reloc、rselftest、wheap、prot、sleep、fsbench、
                     tools）
T3:                NOT RUN（当前未连接/未刷写真板；仅 host/QEMU 验证）
T4:                NOT RUN（未运行 10/30 分钟 soak）
logs:              本地临时目录：toscc_final_test.log、goc32_final_test.log、
                   t1_build_all.log、toscc_regress.log、toscc_user_ours.log；
                   原始日志未入库
notes:             - 重新跑 root go test 的 TestPinnedToolchainSources 仍因
                     既有 user/csc/csc.c、user/rvm/rvm.c、user/rcc/rcc.c 与 tinyos-script/src
                     不同而 FAIL；本提交未改这些文件（基线已知）。
                   - 预处理器此前丢弃 1ULL/1.5f 后缀，会改变源程序语义；
                     已修复并用 TestPreprocessPreservesNumericLiteralSuffixes
                     覆盖。预处理后的 C 文本 token 与 clang 基线一致（属性
                     由 toscc parser 忽略，symbol-name 驱动 note/layout）。
                   - 为保持现有页修复集成测试（rcc 至少 1 处、O2 csc 至少
                     2 处页修复），内置链接器在 toscc 路径采用与 lld 相同的
                     explicit j 不压缩策略并允许不等长对齐的 call 松弛；
                     goc32 自身默认行为保持不变（新增选项默认关闭）。
                   - 新测试 TestTinyOSBuildDoesNotInvokeExternalTools 清空
                     PATH 且传入不存在的 clang/ld.lld 名称仍构建成功。
                   - 未改既有测试期望；仅新增测试与文档。
```

## 执行的命令与结果

```sh
cd toscc
gofmt -l <modified files>          # empty
go build ./...                     # PASS
go vet ./...                       # PASS
go test ./... -count=1             # PASS (compiler 48.932s, tinyos 47.931s)

cd ../goc32
go test ./... -count=1             # PASS (toolchain/as/ld/root)
go test goc/common -count=1        # PASS
go test goc/frontend -count=1      # no test files
cd internal/native32 && go test ./... -count=1  # PASS

cd ../..
go build ./...                     # PASS
go vet ./...                       # PASS
go test ./... -count=1             # only pre-existing pinned fixture FAIL
go run ./cmd/tos build all         # PASS, all 21 targets built

go run ./cmd/tostest smoke -target rv32   -commands "ps, ls /bin | wc, cat /proc/execfmt, piperace, prot stack, deep 3, rselftest" -commandwait-ms 15000
go run ./cmd/tostest smoke -target rv32smp -commands "..." -commandwait-ms 15000
go run ./cmd/tostest smoke -target arm     -commands "..." -commandwait-ms 15000
go run ./cmd/tostest smoke -target arm     -commands "prot stack, echo after" -commandwait-ms 4000 -expect MemManage
go run ./cmd/tostest smoke -target rv32    -commands "prot stack, echo after" -commandwait-ms 4000 -expect "store access fault"

python scripts/toscc-regress.py --keep-log  # PASS (rv32 8, arm 3)
# 临时复制 scripts/toscc-user.py，把 build_toscc() 指向本提交
# toscc/bin/toscc-exp.exe；运行后删除临时脚本（不提交）
python scripts/tmp-toscc-user-ours.py --arch rv32 --keep-log  # PASS 11/11
```

## 关键输出

```text
ok  toscc/internal/compiler  48.932s
ok  toscc/internal/tinyos    47.931s
ok  goc32/toolchain          0.473s
ok  goc32/internal/as        0.407s
ok  goc32/internal/ld        0.431s
ok  native32                 0.918s
all 21 targets built
SMOKE TEST OK
PASS: rv32 toscc runtime, 8 artifact(s)
PASS: arm toscc runtime, 3 artifact(s)
ALL TESTS PASS: toscc runtime regression
PASS: rv32 toscc user programs, 11 files, 11 checked command pair(s)
ALL TESTS PASS: toscc user programs
../build/toscc-hello.tos: 864 -> 718 bytes (LZ4TOS, hint 4096/0/0)
```

## 未运行

- T3 真机验证：`NOT RUN`（未连接/未刷写真板；本次仅验证 host 构建与 QEMU）。
- T4 soak：`NOT RUN`。
- 外部预编译 ELF `.o` 直接链接：`NOT SUPPORTED`（保留 toscc 自身序列化 `.o` 的多文件/对象重链测试；外部 ELF `.o` 会给出明确错误）。
