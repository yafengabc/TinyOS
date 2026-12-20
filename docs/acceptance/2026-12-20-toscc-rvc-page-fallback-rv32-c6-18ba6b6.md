# toscc RV32 自动 RVC / 4 KiB 跨页回退（ESP32-C6，2026-12-20）

```text
commit:            18ba6b6
change:            toscc RV32 链接后检测执行段是否跨 4 KiB 页；对
                   esp32c6 / rp2350rv 目标默认重新以 -no-rvc 编译，
                   其他 RV32 目标可用 -rvc-fallback 显式启用；
                   新增目标 rp2350rv 与 goc32/rvc_test.go；
                   ParseModuleWithLICM 仍保留（RV32 RVC 默认路径不变）。
baseline:          c7a12d6（本改变更前）
target/config:     esp32c6（默认自动回退）/ rv32（默认保留 RVC，
                   可加 -rvc-fallback）；QEMU rv32/rv32smp/arm；
                   真板 ESP32-C6 esp32c6-generic COM11。
board/port/image:  ESP32-C6 COM11 CH343 UART0，不重刷；镜像
                   build/tinyos-esp32c6-generic.bin
                   SHA256 977238F413038FDF3758F23B82A6780A34AD149E7FEA44E26430DD511C833BCC。
                   RP2350 仍保持上一轮单核 ARM rpi-pico2 镜像，未做变更/刷写。
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4 / lld 23.1.4；
                   QEMU 11.1.3；python 3.14.9；esptool 5.6.0
host:              Windows 11 / PowerShell
T0:                PASS：go build/vet/test（root、goc32、native32）、
                   toscc-compile-all（rv32/arm 各 53/53 顶层+11/11 目录）、
                   toscc-diff --arch all、toscc-user、toscc-regress、
                   toscc-behavior --arch all；新增 rvc_test.go。
T1:                PASS：go run ./cmd/tos build all -> all 21 targets built。
T2:                PASS：QEMU smoke rv32/rv32smp/arm SMOKE TEST OK；kernel soak NOT RUN。
T3:                PASS：ESP32-C6 真板上传 -target esp32c6 默认编译的 9 个
                   -O2 程序全部运行/校验通过；C6 accept.py --no-reset 48/48 PASS。
                   RP2040 / RP2350 RV32 本轮 NOT RUN（RP2350 本卡不涉及）。
T4:                NOT RUN。
logs:              C6 自动 RVC 结果与日志（本地不提交）：
                   build/tmp-size/new-hw/c6-auto/{results.json,run.log}；
                   自动 RVC 二进制 build/tmp-size/new-hw/auto/*.tos；
                   测试脚本 build/tmp-size/build_auto_rvc.py / upload_auto_rvc.py。
```

## 复现命令

```powershell
# T0
go build ./...; go vet ./...; go test ./... -count=1
cd goc32; go test ./... -count=1; cd ..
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

# RV32 默认/强制回退差异
python build/tmp-size/build_auto_rvc.py   # -target esp32c6，默认自动回退
python build/tmp-size/upload_auto_rvc.py   # tos deploy 到 COM11 /bin/auto_*
python build/tmp-size/measure_new_hw.py COM11 c6-auto auto
python scripts/esp-c6/accept.py -p COM11 --no-reset
```

## 实现说明

- `goc32/rvc.go`：
  - `rv32CodeStraddle(image)` 解析 ELF PT_LOAD 中 PF_X 执行段，按
    16/32 位指令长度（指令低两位 `0b11` 为 32 位，否则 16 位）检查
    是否有指令跨 4 KiB 页（`addr/4096 != (addr+size-1)/4096`）。
  - 等价于 `internal/build/codepage.go` 的页检查，但只针对 toscc
    独立链接输出，不改变原有 clang 构建。
- `goc32/main.go`：
  - 编译/链接步骤提取为 `compileImage(rvc bool)`，每次尝试前重置
    `native32.ResetFrames()`、`heapUsed`、`heapNoteSeen`。
  - 对 `-target esp32c6` 或新增 `-target rp2350rv` 默认在检测到
    跨页时输出：
    `... N-byte instruction at 0x... crosses a 4 KiB page; rebuilding without RVC`
    然后以 `rvc=false` 重编译整个程序（crt0/shim/runtime/user 全部
    `-no-rvc`）。
  - 其他 RV32 目标（含 `-target rv32`）默认不改变原有 RVC 行为，
    可用 `-rvc-fallback` 显式启用；`-target rv32nc` 仍默认无 RVC。
  - 新增 `TestInstructionStraddle` 和 `TestRVCFallbackTargets`。
- 已知限制（后续 P0-4 优化项）：当前回退是整个程序改 `-no-rvc`，
  会让 rcc/csc/rvm/py/sh/csa/pvm 等大程序体积接近 no-rvc 值；后续
  需要在汇编/链接器做页边界 2 字节对齐（保留 RVC），已写入 roadmap。

## ESP32-C6 真板实测（COM11，默认 `-target esp32c6`，`-O2`）

9 个程序全部通过运行/校验（与 `-target rv32 -no-rvc` 基线对比）：

| 程序 | 行为 | `.tos` 字节（自动 RVC） | 旧 no-rvc `.tos` | 备注 |
|---|---|---:|---:|---|
| coremark | RVC 保留，CRC `d340`，vs no-rvc 7977 ticks | 13547 | 15886 | 8050 ticks / 125 it/s |
| bench | RVC 保留，sum=249 三阶段一致 | 2400 | 2921 | 83/24/83 ticks |
| floattest | RVC 保留，fix16/float=1.0000 | 6353 | 7642 | 45/339 ms |
| benchk | RVC 保留，四个 sum 全一致 | 2047 | 2461 | 13/11/16/14 ms |
| smp | RVC 保留，worker cpu 0 | 3654 | 4374 | 725 blocks/50 ms |
| piperace | RVC 保留，64/64 KiB ok | 3706 | 4482 | 93 ms（比 no-rvc 79 ms 慢） |
| swcost | RVC 保留，约 5.0k/27.1k ns | 1930 | 2357 | 与 no-rvc 一致 |
| mbench | 触发跨页回退（no-rvc），selfcheck ok | 6821 | 6850 | 35/19/33 ms |
| smpbench | 触发跨页回退（no-rvc），single 45 ms | 3910 | 3876 | single-core 正常 |

- 回退触发情况：`mbench`、`smpbench` 在 4 KiB 页边界出现 32 位指令
  跨页，自动重编译为 `-no-rvc`；其余 7 个保留 RVC，`.tos` 体积下降
  约 15%–18%。
- RVC 计时总体与 no-rvc 基本持平，个别略慢（coremark 8050 vs 7977
  ticks，piperace 93 vs 79 ms）；是否默认优先 RVC 体积或速度可按目标
  再调，但硬件结构安全门禁已具备。
- C6 `scripts/esp-c6/accept.py -p COM11 --no-reset` 复跑 **48/48 PASS**。
- RP2350 ARM 板未受本改变影响，保持上一轮结果（未重复刷写）。
- **NOT RUN**：T4 真板 soak、RP2040 Thumb-1、RP2350 RV32 真板（本卡未涉及）。
