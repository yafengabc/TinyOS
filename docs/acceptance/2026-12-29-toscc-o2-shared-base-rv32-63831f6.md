# toscc `-O2` 共享 TinyOSPIE 基址 + 页修复松弛进展（QEMU + C3/C6/RP2350 真板，2026-12-29）

```text
commit:            63831f60（共享基址 + 页修复修复 + 测试）
                   前置：36249dab（-O2 基础）、fd60d300（验收记录）
change:            toscc：
                   - -O2 TinyOSPIE 共享 TU 数据基址（tinyosBaseSetup）：非导出
                     且地址未被取用的 static 函数继承调用者 tp/gp，不再每次
                     prologue/epilogue 保存恢复并 auipc 重载；导出函数/main/
                     地址被取用（OpAddrFunc、全局 pointer relocation）入口
                     按可达内部 helper 需要安装/保存基址；含原始 asm 时禁用共享。
                   - 页修复（codepage.go）：按真实指令边界找前一条指令，只有
                     前一条确为 16 位压缩指令才展开为 NC；用跨页指令机器字变化
                     识别链接器分支松弛导致的同地址换指令进展，避免 O2 rcc 被
                     误判无法修复而整程序回退 no-RVC。
                   - 新单测 TestTinyOSSharedStaticBaseO2、
                     TestTinyOSRVCPageFixupKeepsRVCWithRelaxation。
baseline:          fd60d300（纯 size 基线 682f7a11；首版 -O2）
target/config:    toscc 模块；TinyOS targets rv32 / esp32c3-generic /
                  esp32c6-generic / rpi-pico2-rv32；QEMU rv32 (virt, rv32imc,
                  build/kernel-rv32.elf) 与真板既有镜像
board/port/image: ESP32-C3 COM4（既有 esp32c3-generic 镜像）；
                  ESP32-C6 COM11（既有 esp32c6-generic 镜像）；
                  RP2350 Pico 2 Hazard3 RV32 COM10（既有
                  build/tinyos-rpi-pico2-rv32.uf2，未刷写）
toolchain:        go1.27.3 windows/amd64；clang 23.1.4；QEMU 11.1.3；
                  Python 3.14.9
host:              Windows 11 / PowerShell 7
T0:                PASS
                   `go test -count=1 ./...`：compiler ok 16.745s，
                   tinyos ok 10.573s；`go vet ./...` PASS
                   sample compile：5 程序 × 3 target（共 15 份 .tos）全部 PASS
T1:                NOT RUN（未全量重建 21 内核目标）
T2:                NOT RUN（未跑官方 QEMU smoke；同一 QEMU 镜像跑通 O2
                   hello + csc->rvm->rcc->原生 .tos 功能链）
T3:                PASS（C3 COM4 / C6 COM11 / RP2350RV COM10 各自上传最终 O2
                   的 hello/floattest/rvm/csc/rcc 并运行全链）
T4:                NOT RUN
logs:              未保留原始日志；本地临时目录 toscc/.tmp（不入 git）
notes:             复跑：
                   cd toscc; go test -count=1 ./...; go vet ./...
                   go run ./cmd/toscc -tos .. -target esp32c6-generic -O2 \
                     -rvc-fallback -o $env:TEMP/csc.tos ../user/csc/csc.c
                   真板：tos deploy ... -target ... -port COMx -remote /tests/...
                   QEMU：xfer put 后依次运行 csc/rvm/rcc/原生 .tos
```

## 体积变化（同一源码，`-target rv32`，默认不开 `-rvc-fallback`）

```text
程序      size raw / payload / span          O2 raw / payload / span
csc       39024 / 30696 / 102400             43488 / 32035 / 106496
rcc       32768 / 25927 / 126976             38144 / 27497 / 135168
rvm       10784 / 8713  / 28672              11040 / 8741  / 28672
hello     1024  / 699   / 4096               1024  / 692   / 4096
floattest 4428  / 3774  / 4096               4428  / 3757  / 4096
```

前置 `36249da` 的 O2 体积为 `csc 44512/32632/110592`、
`rcc 38784/28042/135168`；共享 static 基址后 csc payload −597 B、span −4 KiB，
rcc payload −545 B、raw −640 B（span 仍 132 KiB）。目标构建带
`-rvc-fallback` 时最终 O2 程序 `csc=43488/32043/106496`（3 处页修复，保留 RVC）、
`rcc=38144/27488/135168`（4 处页修复，保留 RVC）、`rvm=11040/8741/28672`。

## 页修复修复验证

```text
修复前 O2 rcc -rvc-fallback：
  toscc: rcc.c: 4-byte instruction at 0x00002ffe crossed a 4 KiB page;
         rebuilt without RVC
  built ... no-rvc (LZ4TOS 49920 -> 29993 bytes, hint 147456)
修复后：
  toscc: rcc.c: applied 4 4 KiB page fixup(s), keeping RVC
  built ... (LZ4TOS 38144 -> 27488 bytes, hint 135168)
回归：TestTinyOSRVCPageFixupKeepsRVCWithRelaxation PASS
      TestTinyOSSharedStaticBaseO2 PASS
```

## 真板 O2 全链（每块板使用对应 target 重新编译的最终镜像）

```text
ESP32-C3 COM4 / ESP32-C6 COM11 / RP2350RV COM10：
run /tests/o2hw_hello        -> hello from ring 3!
run /tests/o2hw_floattest    -> 全部数值正确
   fix16/float 耗时：C3 19/153 ms，C6 19/146 ms，RP2350 20/144 ms
run /tests/o2hw_csc /tests/state.c /tests/o2hw_state.rir
   -> csc: /tests/state.c -> /tests/o2hw_state.rir
run /tests/o2hw_rvm -s /tests/o2hw_state.rir
   -> turns=8 / sum=10 / readsum=405 / result=0 ir=161
run /tests/o2hw_rcc /tests/o2hw_state.rir /tests/o2hw_state.tos
   -> rcc: 1964 text, 2224 elf, 2262 tos, 211 labels
run /tests/o2hw_state.tos
   -> turns=8 / sum=10 / readsum=405
```

QEMU rv32 同一链路亦通过（O2 `hello`、`csc -> rvm(405) -> rcc -> 原生 .tos`）。

## QEMU icount 速度（1 指令 = 1 ns，15 次平均）

```text
csc 编译 state.c：size 5.200 ms/次 -> O2 5.067 ms/次（约 -2.6%）
rcc 编译 state.rir：size 5.800 ms/次 -> O2 5.867 ms/次（差 1 ms 总计时粒度，
                                                     基本持平）
```

## 未运行

- T1 全目标内核构建、T2 官方 smoke、T4 soak：`NOT RUN`；本轮未刷写任何板子。
- 真板只验证编译器生成的 `.tos` 与既有内核镜像；未测试 ARM toscc。
