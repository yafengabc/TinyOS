# toscc IR/寄存器优化与 peephole 正确性修复（RV32/ARM，2026-12-20）

```text
commit:            c7a12d6
change:            IR：forwardDirectLoads must-analysis 从 bottom 改 top、
                   短路布尔线程化（threadBoolLoads）、RV32 LICM（按目标开关，
                   ARM 关闭避免 mbench/benchk 回退）、RV32 sextload 融合；
                   寄存器：热 alloca/参数循环加权、planSSARegs、RV32/ARM
                   参数与 SSA callee-saved 分配、ARM paramReg、subword
                   alloca/store 归一化；正确性：ARM 返回值存活保护修复
                   piperace（verified 0 KiB→64 KiB）、RV32 peephole call
                   隐式参数 q0/q1 别名修复（csc 生成 RIR8 越界）、ARM
                   trunc/loadAggWord 使用 paramReg、phi 输入不进块分配。
baseline:          473902d
target/config:     QEMU rv32/rv32smp/arm（差分、行为、smoke）；
                   真板 ARM：RP2350 Pico 2 单核 rpi-pico2（Cortex-M33 @150 MHz）；
                   真板 RV32：ESP32-C6 esp32c6-generic（160 MHz 单核）。
board/port/image:  RP2350 Pico 2 ARM：COM10 USB CDC；本次仅刷一次
                   build/tinyos-rpi-pico2.uf2（从旧 RV32 镜像切到单核 ARM），
                   之后只通过 tos deploy 上传测试 .tos；当前构建
                   SHA256 BF5508A838869312A6C6225ABEC50D6D60841DE7ABC87C8BF9F6FFF8AE282BA2。
                   ESP32-C6：COM11 CH343 UART0，未重刷；
                   build/tinyos-esp32c6-generic.bin
                   SHA256 977238F413038FDF3758F23B82A6780A34AD149E7FEA44E26430DD511C833BCC。
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4 / lld 23.1.4；
                   QEMU 11.1.3；python 3.14.9；esptool 5.6.0
host:              Windows 11 / PowerShell
T0:                PASS：go build/vet/test（root、goc32、native32）、
                   toscc-compile-all（rv32/arm 各 53/53 顶层+11/11 目录）、
                   toscc-diff --arch all、toscc-user、toscc-regress、
                   toscc-behavior --arch all 全部通过；修改文件 gofmt 干净。
T1:                PASS：go run ./cmd/tos build all -> all 21 targets built
                   （清理 deploy 留下的 build/user 对象缓存后）。
T2:                PASS：QEMU smoke rv32/rv32smp/arm SMOKE TEST OK；
                   toscc-behavior all PASS；kernel soak NOT RUN。
T3:                PASS（本卡范围）：RP2350 ARM 真板与 C6 真板上传
                   clang/toscc 的 -O2 二进制并完成 coremark/bench/mbench/
                   floattest/benchk/smpbench/piperace/smp/swcost 正确性与
                   计时；C6 scripts/esp-c6/accept.py -p COM11 --no-reset
                   48/48 PASS。RP2040 Thumb-1 真板 NOT RUN。
T4:                NOT RUN（未做 10/30 分钟真板 soak）。
logs:              RP2350/C6 原始日志与结果 JSON 本地：
                   build/tmp-size/new-hw/{arm-clang,arm-toscc,c6-clang,c6-toscc}/
                   {results.json,run.log}；构建日志 build/tmp-size/build-all.log；
                   体积 JSON build/tmp-size/toscc_sizes.json（旧值保存在
                   toscc_sizes_before.json）、clang_sizes.json；原始日志不提交。
```

## 复现命令

```powershell
# T0
go build ./...; go vet ./...; go test ./... -count=1
cd goc32; go test ./... -count=1
cd internal/native32; go test . -count=1; cd ../..
python scripts/toscc-compile-all.py --keep-log
python scripts/toscc-diff.py --arch all --keep-log
python scripts/toscc-user.py --keep-log
python scripts/toscc-regress.py --keep-log
python scripts/toscc-behavior.py --arch all --keep-log

# T1
go run ./cmd/tos build all

# T2
foreach ($t in @("rv32","rv32smp","arm")) {
  go run ./cmd/tostest smoke -target $t `
    -commands "ps, ls /bin | wc, cat /proc/execfmt, piperace, prot stack, deep 3, rselftest" `
    -commandwait-ms 25000
}

# T3：一次性刷 RP2350 为 ARM 单核镜像（之后不再反复刷板）
python scripts/rp2350/bootsel_poke.py COM10 20 --dtr
python scripts/rp2350/flash.py --uf2 build/tinyos-rpi-pico2.uf2 -p auto --timeout 30 --no-uart-tail

# 编译/上传/运行硬件测量（脚本在本地 build/tmp-size，不提交）
python build/tmp-size/build_new_hw.py
python scripts/deploy ... # 用 build/tmp-size/tos-new.exe deploy <tos> -port COM10/11 -remote /bin/...
python build/tmp-size/measure_new_hw.py COM10 arm-clang cl
python build/tmp-size/measure_new_hw.py COM10 arm-toscc tu
python build/tmp-size/measure_new_hw.py COM11 c6-clang cl
python build/tmp-size/measure_new_hw.py COM11 c6-toscc tu

# C6 板级全量验收
python scripts/esp-c6/accept.py -p COM11 --no-reset
```

## 真板结果摘要（同板、同源码、同为 -O2）

### ARM：RP2350 Pico 2 单核 rpi-pico2（Cortex-M33 @150 MHz）

| 项目 | clang | toscc 本轮 | toscc 旧基线* | 本轮/clang |
|---|---:|---:|---:|---:|
| CoreMark 1000 | 2005 ticks / 500 it/s | 23797 / 43 | 25081 / 39 | 11.9× 慢 |
| bench a1/b/a2 | 31 / 7 / 31 ticks | 80 / 19 / 80 | 138 / 35 / 137 | 2.6 / 2.7 / 2.6× |
| mbench memcpy/memset/memmove | 21 / 11 / 21 ms | 69 / 37 / 67 | 72 / 34 / 67 | 3.3 / 3.4 / 3.2× |
| floattest fix16/float | 19 / 112 ms | 60 / 416 | 59 / 436 | 3.2 / 3.7× |
| benchk fib/loop/array/div | 13 / 9 / 9 / 33 ms | 16 / 20 / 38 / 16 | 15 / 19 / 37 / 17 | 1.2 / 2.2 / 4.2 / 0.48× |
| smp -w 0 50 blocks | 823 | 735 | 724 | 0.89× |
| smpbench single | 29 ms | 29 ms | 99 ms | 1.00× |
| piperace 1×64 KiB | 64 ms / ok | 65 ms / ok | 85 ms / **FAIL verified 0** | 约 1.02× / 修复 |
| swcost getpid/yield | 5.2k / 43.0k ns | 5.4k / 43.4k | 5.4k / 43.4k | ~1.0× |

\* 旧基线为历史 SMP 镜像 `rpi-pico2-smp` 的日志（同一 Cortex-M33 150 MHz）；
本轮按新要求改为单核 `rpi-pico2` 镜像。

### RV32：ESP32-C6（160 MHz 单核，esp32c6-generic）

toscc 为 `-O2 -no-rvc`（未实现自动 RVC 跨页回退，见路线图 P0-4），
clang 为 `-O2 rv32imac`。

| 项目 | clang | toscc 本轮 | 旧 toscc 基线* | 本轮/clang |
|---|---:|---:|---:|---:|
| CoreMark 1000 | 2163 ticks / 500 it/s | 7977 / 142 | 13325 / 75 | 3.69× 慢 |
| bench a1/b/a2 | 44 / 8.7 / 44 ticks | 83 / 24 / 83 | 151 / 41 / 151 | 1.9 / 2.7 / 1.9× |
| mbench memcpy/memset/memmove | 25 / 12 / 26 ms | 35 / 19 / 32 | 32 / 35 / 28 | 1.40 / 1.60 / 1.24× |
| floattest fix16/float | 14 / 108 ms | 45 / 332 | 48 / 332 | 3.2 / 3.1× |
| benchk fib/loop/array/div | 13 / 14 / 14 / 19 ms | 12 / 11 / 17 / 14 | 13 / 13 / 16 / 14 | 0.92 / 0.81 / 1.19 / 0.72× |
| smp -w 0 50 blocks | 667 | 725 | 503 | 1.09× |
| smpbench single | 45 ms | 45 ms | 38 ms | 1.00× |
| piperace 1×64 KiB | 80 ms / ok | 79 ms / ok | 81 ms / ok | ~0.99× |
| swcost getpid/yield | 4.94k / 26.9k ns | 4.99k / 27.1k | 6.9k / 38.5k | ~1.0× |

\* 旧 RV32 基线为 RP2350 Hazard3 @150 MHz 的历史日志；跨板绝对 ms 不作
直接结论，主要看相对同板 clang 的比值。

## 64 个用户程序完整体积（-O2，.tos / raw ELF 字节）

| 汇总 | toscc 旧 | toscc 本轮 | clang 同模式 | 本轮/clang |
|---|---:|---:|---:|---:|
| RV32 .tos | 341,148 | 338,665 (−0.7%) | 301,323 | +12.4% |
| RV32 raw ELF | 542,944 | 527,432 (−2.9%) | 410,672 | +28.4% |
| ARM .tos | 375,577 | 361,395 (−3.8%) | 357,366 | +1.1% |
| ARM raw ELF | 614,872 | 586,600 (−4.6%) | 470,560 | +24.7% |

逐程序 64 行表见 `docs/TOSCC-OPT-ROADMAP.md` §6；数据来自本轮最终
toscc 对同一批 53 顶层 + 11 目录程序的实际编译（RV32/ARM、-O2/-Oz），
clang 列来自同树既有 `clang_sizes.json`（clang 工具链与源码本轮未改）。

## 未运行 / 说明

- T4 真板 soak（10/30 分钟）**NOT RUN**。
- RP2040 Thumb-1 真板与 `scripts/rp2040/accept.py` **NOT RUN**。
- C6 的完整 `accept.py` 已跑（48/48 PASS），但 RP2350 板级
  `heartbeat`/长 soak 未跑；本卡只登记已执行的检查。
- 没有跳过或削弱任何测试；本轮新增/修正的回归单测随代码提交，
  `ssa_alloc_test.go` 保持 baseline 期望（全量重分配实验已回退）。
- 硬件端口 COM10/COM11 为本次实测端口，后续换机时需按实际端口调整。
