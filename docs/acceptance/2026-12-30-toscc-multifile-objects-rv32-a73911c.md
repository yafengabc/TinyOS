# toscc TinyOS 多文件/多对象链接与 coremark 修复（2026-12-30）

```text
commit:            02c6d90（toscc: fix nested mask folding and recursive struct tags）
                   a73911c（toscc: build and link multiple TinyOS translation units）
baseline:          5a508bcb（docs HEAD；代码基线 4537d48）
change:            - TinyOS 构建支持多文件：Options.Sources 与 CLI 位置参数
                     接受多个 .c、目录（按文件名排序展开 *.c）及预编译 .o；
                     每个 C TU 独立编译为 .s 后汇编成自己的 .o，与运行时
                     对象一起交给 ld.lld 链接（与 clang 多对象链接流程一致）。
                     单个输入仍保留 userprog.s 名称；多 C TU 编译允许各 TU
                     无 main，随后检查 main 唯一性；多 .o 输入直接进入链接
                     列表。heap note 扫描合并所有 C TU 结果。
                   - 修复 coremark 暴露的两个编译器缺陷：
                     * foldSimplify 合并嵌套掩码 (x & m1) & m2 且 m2 覆盖
                       m1 时，错误地把结果替换成内层掩码的输入 x；现改为
                       引用内层掩码结果，保留 &1 等内层语义。
                     * patchIncompleteTagType 处理指向已完成自引用结构体的
                       字段时会无限递归；加入 visiting tag 集合避免栈溢出。
                   - 新增 TestNestedMaskFoldingKeepsInnerMask、
                     TestSelfReferentialStructInAnotherStruct、
                     TestTinyOSMultiFileBuild（目录编译 + 多 .o 直接链接）、
                     TestExpandUserInputsOrderingAndObjects、
                     TestTinyOSMultiFileCoremarkBuild。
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
                     toscc/internal/compiler ok 45.584s
                     toscc/internal/tinyos    ok 61.577s
                   `go build ./... && go vet ./...` PASS
                   `go test -count=1 ./...` 仅既有 TestPinnedToolchainSources
                   FAIL（见 notes）；改动文件 gofmt 干净
T1:                PASS
                   `go run ./cmd/tos build all`：all 21 targets built
T2:                PASS
                   `go run ./cmd/tostest smoke -target rv32/rv32smp/arm`：
                     三者均 `SMOKE TEST OK`
                   arm/rv32 `-expect` 断言（MemManage / store access fault）PASS
T3:                PASS（用户 .tos，现有镜像；未刷写内核）
                   RP2350 Pico 2 Hazard3 COM10：
                     `/tests/mfo_hprintf` -> hello_printf 正常输出
                     `/tests/mfo_ls /tests` -> 目录列表正常
                     `/tests/mfo_float` -> floattest 正常：
                       fix16 20 ms result 1.0000；float 137 ms result 1.0000
                     `/tests/mfo_csc /tests/state.c /tests/mfo_state.rir`
                       -> `csc: /tests/state.c -> /tests/mfo_state.rir`
                     `/tests/mfo_rvm -s /tests/mfo_state.rir`
                       -> turns=8 sum=10 readsum=405 result=0 ir=161
                          reps=1 exec_ms=6 page_miss=2 chunk_miss=2
                     `/tests/mfo_rcc /tests/mfo_state.rir /tests/mfo_out.tos`
                       -> `rcc: 1964 text, 2224 elf, 2262 tos, 211 labels`
                     `run /tests/mfo_out.tos` -> turns=8 sum=10 readsum=405
                     `/tests/mfo_cm 2000`（多 TU coremark，7 个 .o 链接）
                       -> CoreMark Size 666, Total ticks 10090, 198 iter/s
                       -> crclist 0xe714 crcmatrix 0x1fd7 crcstate 0x8e3a
                          crcfinal 0x4983
                       -> `Correct operation validated.`
T4:                NOT RUN
logs:              原始测试/构建/串口日志只在本地临时目录；以上为摘要
notes:             构建体积（rp2350rv-generic，默认 size；相对上一提交）：
                     coremark 新增可构建：
                       raw/payload/span 9440 / 7813 / 12288（0 页修复）
                       -O2 9568 / 8002 / 12288
                     hello / hello_printf / ls / stk / floattest / rvm / csc
                       全部不变
                     rcc raw/payload 29056/24144 -> 29184/24198（+128/+54；
                       页修复 2 不变），-O2 raw/payload 34944/26711 ->
                       34944/26746（raw 不变，payload +35）。
                       rcc 的 +128 来自修复嵌套掩码折叠后恢复被错误删除的
                       &1/掩码指令（正确性修复，不是优化回退）。
                   多文件/对象测试覆盖：
                     TestTinyOSMultiFileBuild：目录展开的两个 C TU 分别生成
                       userprog_0_helper.s/.o 与 userprog_1_main.s/.o，main
                       调用跨 TU add_shared；再用这两个 .o 直接 Build 链接，
                       raw 与目录构建一致。
                     TestExpandUserInputsOrderingAndObjects：目录按 a.c,b.c
                       排序并收集显式 extra.o。
                     TestTinyOSMultiFileCoremarkBuild：user/coremark 目录
                       生成 7 个 user TU 且满足 raw<=11000、span<=16384。
                   `go test` 的 TestPinnedToolchainSources 失败在基线
                   4cc4a17 已存在（user/csc/csc.c、user/rvm/rvm.c、
                   user/rcc/rcc.c 与 tinyos-script/src 不同），本次未改这些
                   文件，按 pre-existing 记录。
```

## 复跑命令

```powershell
cd toscc
go test -count=1 ./internal/compiler -run \
  'TestNestedMaskFoldingKeepsInnerMask|TestSelfReferentialStructInAnotherStruct' -v
go test -count=1 ./internal/tinyos -run \
  'TestTinyOSMultiFileBuild|TestExpandUserInputsOrderingAndObjects|TestTinyOSMultiFileCoremarkBuild' -v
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
