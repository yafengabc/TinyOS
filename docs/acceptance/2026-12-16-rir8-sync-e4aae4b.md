# RIR8 工具链优化同步（tinyos-script 7b782c1） 2026-12-16

```text
commit:            e4aae4b
change:            同步 tinyos-script main 7b782c1 的 csc/rcc 优化更新
                   （csc 符号表 128 + while 循环整数上界外提；rcc 提高板级
                   指令/标签上限、压缩标签/函数表、精简 RV32 立即数/div/mod/
                   调用/返回、只保存用到的 callee-saved 寄存器）；
                   rvm/rir8.h 与上一版相同
baseline:          7f8df0c（binfmt + RIR8 首次同步）
target/config:     QEMU rv32/arm（configs/rv32-rir.conf、configs/arm-rir.conf）；
                   ESP32-C3 默认镜像；build all 20 目标
board/port/image:  ESP32-C3 双口板 UART0 CH340K COM12（115200）；
                   build/tinyos-esp32c3-generic-full.bin
toolchain:         tinyos-script main 7b782c1；go 1.27.x / clang 23.1.x /
                   python 3.14 / QEMU
host:              Windows 11 / PowerShell
T0:                PASS（go build/vet/test；pinned PASS；4 项既有 skip）
T1:                PASS（build all 20/20）
T2:                PASS（smoke rv32/rv32smp/arm 3/3；arm/rv32 -expect 2/2；
                   soak --cycles 3 3/3；rvm-cover rv32 与 --target arm 均 PASS）
T3:                PASS（C3 UART0 accept.py 43/43；C3 直接执行 RIR8 带参、
                   #! 脚本带参 PASS；QEMU arm Thumb-2 rcc 原生 argv 参数 PASS）
T4:                NOT RUN（仅工具链同步，不涉及调度/flash 压力路径）
logs:              build/rir8-host-test-7b782c1.log、
                   build/t0-*-7b782c1.log、build/testlogs/go-test-7b782c1.log、
                   build/t1-build-all-7b782c1.log、build/t2-*-7b782c1.log、
                   build/rvm-cover-7b782c1*.log、
                   build/arm-native-args-7b782c1.log、
                   build/c3-accept-7b782c1.log、build/c3-direct-7b782c1.log
                   （原始日志本地，不入库）
```

## 验证结果

```text
tinyos-script tools/test.py: ALL TESTS PASS (rv32 + thumb1 + thumb2 ELF checks)
T0: go build/vet/test PASS；TestPinnedToolchainSources PASS
T1: build all 20/20
T2: smoke rv32 / rv32smp / arm -> SMOKE TEST OK
    expect arm/rv32 -> PASS
    soak --cycles 3 --targets rv32,rv32smp,arm -> 3/3 PASS
    rvm-cover rv32 + --target arm -> cover/state/ready + binfmt direct PASS
QEMU arm:
    csc /tests/args.c /ar.rir; rcc /ar.rir /bin/ar; /bin/ar -l foo bar
      -> arg=-l / arg=foo / arg=bar / argc=4 / LONG
    ./ar.rir one two -> arg=one / arg=two / argc=3
ESP32-C3 COM12:
    accept.py -> 43/43 passed
    csc /tests/args.c /ar.rir; ./ar.rir -l foo bar -> 正确参数输出
    /tests/shebang.sh -> shebang-ok
    /tests/shebang_arg.sh one two -> 正确参数输出
```

## 没跑 / 说明

- 只重刷了 C3；Pico 2 / P4 / RP2040 本轮未接板，未重刷。
- Thumb-1（RP2040）仍只在 `tinyos-script` 宿主 ELF 检查中验证，板级运行
  `NOT RUN`。
- 0.9.0 tag `v0.9.0`（`eed39ec`）不变；本提交是 main 后续更新。
