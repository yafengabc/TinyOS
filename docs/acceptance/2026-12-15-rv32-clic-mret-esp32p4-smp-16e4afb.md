# rv32 CLIC mret 入口类型修复（ESP32-P4 SMP，2026-12-15）

```text
commit:            16e4afb（本次代码提交）
change:            P4 CLIC mret 强制 mcause.interrupt 与退出陷阱入口类型一致，
                   每 hart 嵌套栈记录入口类型；修复 piperace/soak tick 卡死
baseline:          6d57344（卡死 0/5）
target/config:     esp32p4-smp / defaults
board/port/image:  WT9932P4-TINY-1V2（ESP32-P4 rev v3.2，MAC 80:f1:b2:d8:34:a4）
                   / 刷机 COM35 USJ（303A:1001）+ 控制台 COM19 UART0（1A86:55D3）
                   / tinyos-esp32p4-smp.bin
toolchain:         go 1.27.1 / clang 23.1.4 / python 3.14.0 / esptool 5.3.1
host:              Windows 11 / PowerShell
T0:                PASS（go build/vet 干净；gofmt 仅本仓库原有未格式化文件；
                   go test 仅原有 TestPinnedToolchainSources 失败，OPEN-ITEMS §15）
T1:                PASS（build all 20/20）
T2:                PASS（smoke rv32/rv32smp/arm 3/3；两个 -expect 2/2；
                   soak.py --cycles 3 3/3）
T3:                PASS（esp32p4-smp：piperace 3 32 冷启动 5/5；4 32 3/3；
                   4 64 3/3；默认 piperace 3/3；accept.py UART0 34/34；
                   accept.py -p COM35 34/34。esp32p4-generic UP 补测：
                   accept.py 34/34，piperace 3 32 冷启动 3/3）
T4:                PASS（10 分钟 USJ 混合 soak：1318 轮，late=0，stalls=0，
                   bad=None；含 smpbench + 64 KiB dd 写/读/rm + ls/free/ps/uptime）
logs:              build/p4-accept-clicfix.log、build/p4-accept-usj-clicfix.log、
                   build/t2-smoke-*-clicfix.log、build/t2-soak-clicfix.log、
                   build/p4-soak-gate-clicfix2.log、build/p4-up-accept-clicfix.log
                   （本地日志，未提交）
notes:             其余板 T3/T4 未跑（板不在本机）：Pico 2 ×4、RP2040 ×2、
                   C3、ATK-DNRP2350AM SMP → NOT RUN，记 OPEN-ITEMS §50。
```

## 执行的命令

```sh
go run ./cmd/tos build -target esp32p4-smp
python scripts/esp32p4/flash.py --target esp32p4-smp --fs
python scripts/esp32p4/accept.py
python scripts/esp32p4/accept.py -p COM35
python build/tmp-coldboot.py "piperace 3 32" 5
python build/tmp-coldboot.py "piperace 4 32" 3
python build/tmp-coldboot.py "piperace 4 64" 3
python build/tmp-coldboot.py "piperace" 3
python scripts/soak.py --cycles 3 --targets rv32,rv32smp,arm
# 10 分钟 USJ soak（本地 helper，rotate smpbench/dd/ls/free/ps/uptime）：
P4_SOAK_SECS=600 P4_PORT=COM35 python scripts/tmp-p4soak.py
```

## 关键证据

```text
修复前：piperace 3 32: ok = 0 / 5（冷启动每次在 ~6 s 后一个 hart tick 停止）
修复后：piperace 3 32: ok = 5 / 5（约 66 ms，1454/1432 KiB/s，piperace: ok）
piperace 4 32: ok = 3 / 3
piperace 4 64: ok = 3 / 3
piperace      : ok = 3 / 3
accept.py (UART0): 34/34 passed
accept.py (USJ)  : 34/34 passed
T2 soak: rv32/rv32smp/arm 3/3 targets passed
T4 USJ soak (10 min): rounds=1318 late=0 stalls=0 bad=None
```

根因：P4 CLIC 的 `mret` 只在 `mcause[31]=1` 时用 `mcause[23:16]`
（MPIL）恢复 `mintstatus.MIL`，且 bit31 与当前退出陷阱入口类型不匹配会
破坏 CLIC 状态。旧 `.Lrestore` 照抄保存帧的 bit31：tick 抢占后恢复 ecall
保存的帧（bit31=0）时，MIL 留在 tick 的级别（31），之后同级的 SYSTIMER
line 22 不再投递，hart 的 tick 停死。修复在 `TOS_RV32_CLIC` 下用每 hart
的嵌套栈记录入口类型，并按入口类型/当前 MIL 构造 `mcause`；非 CLIC RV32
板保持原路径。详见 `docs/OPEN-ITEMS.md` §50。

## 没跑

- Pico 2 ×4、RP2040 ×2、C3、ATK-DNRP2350AM 的 T3/T4：`NOT RUN`（板不在
  本机）；0.9.0 full-board gate 仍未关闭。
- `go test ./...` 的 `TestPinnedToolchainSources`：既有失败（OPEN-ITEMS §15）。
