# toscc RV32 4 KiB 页内填充保留 RVC（ESP32-C6，2026-12-20）

```text
commit:            c0cf6e2
change:            在 RV32 链接器布局中插入页边界 c.nop（padRV32Pages），
                   遇到跨越 4 KiB 页的 32 位指令 / auipc+jalr 对时前移
                   2 字节并同步修正符号与重定位；esp32c6/rp2350rv 默认
                   保留 RVC，不再整程序回退 no-rvc（仅在异常残留时兜底）。
baseline:          18ba6b6（整程序 no-rvc 自动回退）
target/config:     esp32c6（默认页内填充）/ rp2350rv / rv32（默认行为不变，
                   -rvc-fallback 可选）；QEMU rv32/rv32smp/arm；
                   真板 ESP32-C6 esp32c6-generic COM11。
board/port/image:  ESP32-C6 COM11 CH343 UART0，不重刷；镜像
                   build/tinyos-esp32c6-generic.bin
                   SHA256 977238F413038FDF3758F23B82A6780A34AD149E7FEA44E26430DD511C833BCC。
                   RP2350 仍保持单核 ARM rpi-pico2 镜像，未重刷。
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4 / lld 23.1.4；
                   QEMU 11.1.3；python 3.14.9；esptool 5.6.0
host:              Windows 11 / PowerShell
T0:                PASS：go build/vet/test（root、goc32、native32）、
                   toscc-compile-all（rv32/arm 各 53/53 顶层+11/11 目录）、
                   toscc-diff --arch all、toscc-user、toscc-regress、
                   toscc-behavior --arch all；新增 Linker 页填充单测。
T1:                PASS：go run ./cmd/tos build all -> all 21 targets built。
T2:                PASS：QEMU smoke rv32/rv32smp/arm SMOKE TEST OK；kernel soak NOT RUN。
T3:                PASS：ESP32-C6 真板上 9 个 -target esp32c6 -O2 程序全部
                   保留 RVC、运行/校验通过（无整程序回退）；toscc 编译的
                   csc/rvm/rcc 在 C6 上跑通 state.c 链路；C6 accept.py
                   --no-reset 48/48 PASS。RP2040 Thumb-1 NOT RUN。
T4:                NOT RUN。
logs:              C6 页内填充结果（本地不提交）：
                   build/tmp-size/new-hw/c6-pad/{results.json,run.log}；
                   测试二进制 build/tmp-size/new-hw/auto/*.tos 与
                   pad-*.tos（csc/rcc/rvm）；原始日志保留本地。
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

# T1 / T2
go run ./cmd/tos build all
foreach ($t in @("rv32","rv32smp","arm")) {
  go run ./cmd/tostest smoke -target $t `
    -commands "ps, ls /bin | wc, cat /proc/execfmt, piperace, prot stack, deep 3, rselftest" `
    -commandwait-ms 25000
}

# C6 真板：默认 -target esp32c6（4 KiB 页内填充，保留 RVC）
python build/tmp-size/build_auto_rvc.py
python build/tmp-size/upload_auto_rvc.py
python build/tmp-size/measure_new_hw.py COM11 c6-pad auto
python scripts/esp-c6/accept.py -p COM11 --no-reset
```

## 实现细节

- `goc32/internal/ld/link.go`：
  - `Options.PadPages bool`；在 layout -> `relaxRV32Calls` -> 若未 shrink
    且 `PadPages && RVC`，调用 `padRV32Pages(text, resolve)`。
  - `padRV32Pages`：
    - 按每个 text piece（`SHF_EXECINSTR`）模拟实际布局地址，顺序扫描
      指令流；从 reloc 表识别 8 字节 `RVPCRel`/`RVCall` 对、4 字节
      `Abs32`/`RVJal`/`RVBranch`/`ARMBl`、2 字节 `RVCJ`/`RVCB`，避免
      在 8 字节 call 对中间插入；
    - 正常指令按低两位判断 16/32 位；若 `va/4096 != (va+size-1)/4096`，
      在指令前插入 `c.nop`（0x0001）并继续扫描（处理级联）；
    - 将同 section 的所有 `reloc.Off` 与 `sym.Value` 按插入点后移 2 的
      倍数，更新 `sec.Data`/`sec.Size`，返回 changed 让外层 layout
      重新计算后续 section 地址与分支重定位，最多迭代 256 轮。
  - 保留 `rv32CodeStraddle` 二次检查兜底：若极端情况下仍跨页则回退
    no-rvc（正常程序中不应触发）。
- `goc32/main.go`：链接时对 `esp32c6`/`rp2350rv` 或 `-rvc-fallback`
  传入 `PadPages: padPages`；`-target rv32` 默认不改，`-no-rvc` 仍强制关。
- 单测：`goc32/internal/ld/link_test.go:TestRV32PagePadding` 构造
  0xffe 处 32 位指令，验证插入 `c.nop`、指令/符号前移 2 字节。

## ESP32-C6 真板实测（`-target esp32c6 -O2`，全部保留 RVC）

| 程序 | 行为结果 | 页填充后 `.tos` | 旧 no-rvc `.tos` | 备注 |
|---|---|---:|---:|---|
| coremark | CRC `d340`，vs no-rvc 7977 ticks | 13523 | 15886 | 8050 ticks / 125 it/s |
| bench | sum=249 三阶段一致 | 2400 | 2921 | 83/24/83 ticks |
| mbench | selfcheck ok | 5624 | 6850 | 34/18/35 ms |
| floattest | fix16/float=1.0000 | 6353 | 7642 | 45/339 ms |
| benchk | 四个 sum 全一致 | 2061 | 2461 | 13/11/16/14 ms |
| smp | worker cpu 0 | 3613 | 4374 | 713–717 blocks/50 ms |
| smpbench | single 45 ms，single-core 正常 | 3200 | 3876 | dual 90-91 ms |
| piperace | 64/64 KiB ok | 3659 | 4482 | 93 ms |
| swcost | ~5.0k/27.0k ns | 1882 | 2357 | 与 no-rvc 一致 |

- **不再有整程序回退**：上一版 mbench/smpbench 会触发 no-rvc 回退；本版
  两者都保留 RVC（页内插入了 `c.nop`），9 个程序全部 RVC。
- 另外用同一 `-target esp32c6 -O2` 编译的 `csc`/`rvm`/`rcc`（48.4 KiB /
  15.4 KiB / 35.0 KiB `.tos`）在 C6 上执行：
  - `/bin/auto_csc /tests/state.c /tests/x.rir` 成功；
  - `/bin/auto_rvm /tests/x.rir` -> `turns=8 sum=10 readsum=405`；
  - `/bin/auto_rcc /tests/x.rir /bin/xtest` -> `/bin/xtest` 同结果；
  说明大程序经过页内填充后功能正确，没有 `instruction access fault`。
- 页面填充后主要程序 `.tos` 比旧 no-rvc 小 15%–18%，与未填充 RVC 版本
  几乎相同（仅每处跨页 +2 B）；C6 `accept.py --no-reset` **48/48 PASS**。
- **NOT RUN**：T4 真板 soak、RP2040 Thumb-1、RP2350 RV32 真板（本轮不涉及）；
  RP2350 ARM 板保持上一轮状态未重刷。
