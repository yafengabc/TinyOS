# toscc 与同 march clang 体积对比（RP2350 Hazard3）（2026-12-30）

```text
commit:            b167e978（toscc: complete Zbb instruction coverage；本次仅文档对比）
baseline:          56f6635d（toscc Zbb full 验收文档，工作树干净）
change:            无编译器/配置改动；在 rp2350rv-generic 上用同一 march
                   rv32imac_zba_zbb_zbs_zcb_zcmp 对比 toscc 与 clang 生成体积
target/config:     rp2350rv-generic；march = rv32imac_zba_zbb_zbs_zcb_zcmp；
                   [user] rvc = auto；TOS_APP_GRAIN=4096；kthreads 开启
toolchain:         go1.27.3 windows/amd64；clang 23.1.4；LLD 23.1.4；
                   clang/ld.lld 路径 C:\msys64\ucrt64\bin
host:              Windows 11 / PowerShell 7
T0:                PASS（docs only）
                   toscc: go build ./... PASS；go vet ./... PASS；
                          go test -count=1 ./...：
                            internal/compiler ok 38.780s
                            internal/tinyos   ok 51.472s
                   根：go build ./... PASS；go vet ./... PASS；
                       go test -count=1 ./... 仅既有 TestPinnedToolchainSources
                       FAIL（user/csc/csc.c、user/rvm/rvm.c、user/rcc/rcc.c
                       与 tinyos-script/src 不同，见 notes）
T1/T2/T3/T4:       NOT RUN（无代码/配置改动；仅 host 体积对比）
march check:       两侧 ELF 的 Tag_RISCV_arch 相同：
                   rv32i2p1_m2p0_a2p1_c2p0_b1p0_zmmul1p0_zaamo1p0_zalrsc1p0_
                   zca1p0_zcb1p0_zcmp1p0_zba1p0_zbb1p0_zbs1p0
commands:          toscc (size / -O2):
                     toscc\bin\toscc-next.exe -tos . -target rp2350rv-generic \
                       [-O2] -o <out>.tos user\<prog>.c
                     （rcc 追加 -I user/rcc）
                   clang (同 target；实际部署产物):
                     build\tos.exe deploy user\<prog>.c \
                       -target rp2350rv-generic -opt <-Oz|-O2> -name <prog> ...
size 模式（toscc 默认 vs clang -Oz；raw/payload/span，payload 不含 28 B 头）：
  program       toscc raw/pay/span   pads  clang-FullRVC raw/pay/span   T/C pay
  hello          896 /  644 /  4096    0    960 /  603 /  4096          1.068x
  hello_printf  1552 / 1186 /  4096    0   1344 /  991 /  4096          1.197x
  ls            2976 / 2407 /  4096    0   2736 / 2150 /  4096          1.120x
  stk            832 /  460 /  4096    0    704 /  407 /  4096          1.130x
  floattest     4172 / 3565 /  4096    0   3872 / 3369 /  4096          1.058x
  rvm          10144 / 8441 / 28672    0   9040 / 7776 / 28672          1.086x
  csc          37616 /29750 /102400    1  34864 /27992 / 98304          1.063x
  rcc          31616 /24998 /126976    1  29008 /23299 /126976          1.073x
-O2 模式（toscc -O2 vs clang -O2；raw/payload/span）：
  program       toscc raw/pay/span   pads  clang-FullRVC raw/pay/span   T/C pay
  hello          896 /  634 /  4096    0    960 /  624 /  4096          1.016x
  hello_printf  1552 / 1172 /  4096    0   1472 / 1072 /  4096          1.093x
  ls            2976 / 2375 /  4096    0   2880 / 2313 /  4096          1.027x
  stk            832 /  467 /  4096    0    832 /  441 /  4096          1.059x
  floattest     4172 / 3558 /  4096    0   4032 / 3495 /  4096          1.018x
  rvm          10400 / 8516 / 28672    0  10704 / 8897 / 28672          0.957x
  csc          40800 /31456 /106496    2  61360 /46330 /126976          0.679x
  rcc          36224 /26811 /131072    3  64464 /40292 /159744          0.665x
logs:              原始 go/构建/deploy 日志与 .tos/.elf 在本地
                   %TEMP%\size_cmp_same_march_clean 与
                   %TEMP%\clang_fullrvc_same_march；未入 git
notes:             * clang 列（FullRVC）：clang 构建器在 [user] rvc=auto 下
                     对 rvm/csc/rcc 检测到 4 KiB 页跨界 RVC 指令后，会自动
                     重建为无 C/Zc（rv32ima_zba_zbb_zbs）。其实际可部署
                     payload（span）为：
                       size：rvm 9669(32768)、csc 33715(110592)、rcc 28039(135168)
                       O2  ：rvm 10602(32768)、csc 51984(143360)、rcc 45409(180224)
                     表中 clang 列是同一批 RVC 对象按相同 ld.lld 命令重链、
                     TrimELFSections 后再 pack 的完整 RVC 结果（ELF Flags 含
                     RVC），仅作同 march 纯体积对照；这些完整 RVC 镜像未做
                     页修复，不能直接当作 Hazard3 真机可运行产物。
                     未回退的 5 个程序重链结果与 deploy 输出逐字节一致（校验
                     了重链/裁剪/打包口径）。
             * toscc 保留 RVC，页修复 csc/rcc 各 1 处（O2 为 2/3 处）。
             * 同一 march 完整 RVC 对照下：size 模式 toscc 小程序的 payload
               高 5.8%~19.7%，大工具高 8.6%/6.3%/7.3%（rvm/csc/rcc）；
               -O2 模式小程序高 1.6%~9.3%，大工具分别小 4.3%/32.1%/33.5%，
               csc/rcc span 分别低 20 KiB/28 KiB。
             * 根 go test 的 TestPinnedToolchainSources 失败在基线 56f6635d
               已存在（三个 user 源与 tinyos-script/src 不同），本次未改这些
               文件，按 pre-existing 记录。
             * toscc 的 payload 为其 CompSize（不含 28 B 头）；clang deploy
               输出为 HeaderSize+CompSize，本表统一换算为不含头的 payload。
```

## 复跑命令

```powershell
# toscc（示例：hello；rcc 加 -I user/rcc）
.\toscc\bin\toscc-next.exe -tos . -target rp2350rv-generic `
  -o .\hello.tos .\user\hello.c
.\toscc\bin\toscc-next.exe -tos . -target rp2350rv-generic -O2 `
  -o .\hello-o2.tos .\user\hello.c

# clang（构建器实际产物；同 target、同 march）
go run ./cmd/tos deploy user\hello.c -target rp2350rv-generic `
  -opt -Oz -out .\clang-oz
go run ./cmd/tos deploy user\hello.c -target rp2350rv-generic `
  -opt -O2 -out .\clang-o2

# T0
cd toscc
go build ./...; go vet ./...; go test -count=1 ./...
cd ..
go build ./...; go vet ./...; go test -count=1 ./...
```

## 未运行

- T1/T2/T3/T4：`NOT RUN`（仅文档与 host 体积对比，无代码/配置/硬件路径改动）。
