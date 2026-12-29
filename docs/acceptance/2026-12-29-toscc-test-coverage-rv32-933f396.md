# toscc 语义回归用例与 TinyOS 体积预算测试（2026-12-29）

```text
commit:            933f3963（新增 O2 语义用例 + TinyOS 体积预算测试）
baseline:          fae2eb77（仅测试/文档改动，无编译器行为变更）
change:            toscc 测试覆盖：
                   - internal/compiler/o2_correctness_test.go：
                     TestO2AndSizeSemanticsCases，9 个完整 C 用例在默认 size
                     与 -O2 两种模式下执行并核对独立期望值（嵌套循环/break/
                     continue、数组排序、结构体按值、函数指针、有/无符号
                     算术、700 字大全局、switch、volatile、字节数组）；
                    预期值由 Go 独立计算并写死。
                   - internal/tinyos/size_test.go：
                     TestTinyOSProgramSizeBudgets，对 hello / hello_printf /
                     ls / stk / floattest / rvm 编译 size 与 -O2 两套 .tos，
                     约束 raw ELF / LZ4TOS payload / span 上限，并断言 O2
                     span 不高于 size、payload 至多比 size 多 64 B；要求
                     rv32 目标不触发整程序 no-RVC 回退。
                   - internal/tinyos/codepage_test.go：现有 csc size 与 rcc
                     O2 集成测试增加 payload/span 预算断言（csc ≤30,760 B /
                     102,400 B，rcc O2 ≤27,450 B / 135,168 B）。
                   - README / TINYOS_INTEGRATION 记录新增测试与体积预算。
target/config:    toscc 模块；TinyOS 默认 rv32（qemu-virt, rv32imc）测试构建
board/port/image: 无真板（NOT RUN）；测试仅用内置 RV32 模拟器与
                  toscc/internal/tinyos 的 clang + ld.lld 构建
toolchain:        go1.27.3 windows/amd64；clang 23.1.4；QEMU 未使用
host:              Windows 11 / PowerShell 7
T0:                PASS
                   `cd toscc && go test -count=1 ./...`：
                     toscc/internal/compiler ok 25.665s
                     toscc/internal/tinyos   ok 31.301s
                   `go vet ./...`：PASS
                   TestO2AndSizeSemanticsCases：9/9 子用例 × size/O2 全 PASS
                   TestTinyOSProgramSizeBudgets：6/6 子用例 × size/O2 全 PASS
                   TestTinyOSRVCPageFixupKeepsRVC*：PASS（含预算断言）
T1:                NOT RUN（测试/文档改动，未重建内核目标）
T2:                NOT RUN
T3:                NOT RUN（本轮未上传板子/未刷写）
T4:                NOT RUN
logs:              未保留原始日志；测试结果见上述 go test 输出
notes:             复跑：
                   cd toscc; go test -count=1 ./...; go vet ./...
                   go test -count=1 ./internal/compiler -run \
                     'TestO2AndSizeSemanticsCases|TestO2HoistsLoopConstants|TestO2SignedPow2DivMod|TestRV32ImmediateCompareValues'
                   go test -count=1 ./internal/tinyos -run \
                     'TestTinyOSProgramSizeBudgets|TestTinyOSRVCPageFixup'
```

## 体积预算（默认 rv32，无 -rvc-fallback；raw / payload / span）

```text
程序          size 当前 / 上限                     O2 当前 / 上限
hello         1024/699/4096  / ≤1152/720/4096      1024/692/4096  / ≤1152/710/4096
hello_printf  1680/1239/4096 / ≤1808/1260/4096     1680/1238/4096 / ≤1808/1250/4096
ls            3232/2551/4096 / ≤3360/2570/4096     3232/2518/4096 / ≤3360/2540/4096
stk           832/520/4096   / ≤960/532/4096       832/522/4096   / ≤960/536/4096
floattest     4428/3774/4096 / ≤4556/3790/4096     4428/3759/4096 / ≤4556/3775/4096
rvm           10784/8713/28672 / ≤10912/8730/28672 11040/8755/28672 / ≤11168/8770/28672
csc（size fallback 测试）  payload 30716 ≤30760，span 102400 ≤102400
rcc（O2 fallback 测试）    payload 27368 ≤27450，span 135168 ≤135168
```

## 未运行

- T1/T2/T4：`NOT RUN`；本轮仅新增测试与文档，不涉及运行时/板级路径。
- 真板 T3：`NOT RUN`；新增回归全部是 host 内置模拟器与 TinyOS 用户构建测试。
