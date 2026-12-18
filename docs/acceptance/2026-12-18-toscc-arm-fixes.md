# toscc ARM 后端两处正确性缺陷修复（2026-12-18）

```text
commit:            988920e
baseline:          3f0721b
target/config:     toscc host，-target rp2350（Cortex-M33 Thumb-2）；内核镜像不变
board/port:        Raspberry Pi Pico 2 / RP2350 Cortex-M33 SMP @150 MHz，COM10 USB CDC
T0:                PASS（goc32、internal/native32、internal/as、internal/ld 全部 go test；
                   TinyOS go build/vet、tos build -target rv32；hello 单文件）
T1/T2/T4:          NOT RUN（仅 toscc ARM 后端代码生成/peephole 修复，内核镜像不变）
T3:                PASS（Pico 2 Cortex-M33 实机：diff_const/diff_misc/probe/fair）
NOT RUN 硬件:      其他平台未在本次重新刷写；Pico 2 测试后恢复 rpi-pico2-rv32-smp
```

## 修复 1：ARM signed 常量取模使用了错误结果

- `emitSignedConstDiv` 的 `srem` 在非 `2^a ± 2^b` 除数路径上执行：
  `mls r2, q, d, x`（此时 `r2` 已是 `x - q*d`）后又执行
  `subs r0, x, r2`，把结果变成了 `q*d`。
- 现在 MLS 路径直接写回 `r0`：`mls r0, r0, r1, x`，不再二次相减；
  `2^a ± 2^b` 路径保持 `rsb/adds r2` + `subs r0, x, r2`。
- 影响除数：`diff_const` 的 61；`diff_misc` 的 61、26、11 等。
- 新增 `TestArmSignedConstRemainderMls`（11/26/61）。

## 修复 2：函数调用参数被折叠到死栈存储

- `armReadBeforeWrite` 遇到 `bl/blx` 直接返回 false，把调用当成不读取
  `r0-r3`；`armFoldMoves` 因而把 `mov r0, r11`（字符串地址作为 `puts`
  参数）折叠进后面的栈 store，随后 `armPoolDSE` 把已无本地读取的 store
  删除，导致调用时 `r0` 不再是字符串地址，实机触发 MemManage。
- 现在 `bl/blx` 将 `r0-r3`（以及 `blx` 显式目标寄存器）视为读取，阻止
  该折叠。新增 `TestArmFoldMovesKeepsCallArgumentLive`。

## RP2350 Cortex-M33 实机验证（修复后）

- `arm_fix_diff`（`diff_const.c`）：输出
  `-985298610 / 2069347489 / -390901964` + `diff ok`，与 clang/基线一致。
- `arm_fix_misc`（`diff_misc.c`）：输出
  `7313 2368 -1043735301 124819 -1573866608 14165` + `misc ok`，一致。
- `arm_fix_probe`（原先第一行后 MemManage 崩溃的局部数组+循环 probe）：
  完整输出 7 行并正常返回 `tos>`，无异常。
- `arm_fix_probe2`（基础 signed div/rem probe）：输出正确。
- `arm_fix_fair` 3 轮校验和全部一致：
  fib 15、loop 370-371、array 344、div 1471-1472、chase 415、switch 376 ms
  （修复 srem 后 div 从 1494 降至 1471 ms，switch 382→376 ms）。

测试完成后 Pico 2 已恢复为当前构建的 `rpi-pico2-rv32-smp` 镜像，COM10 正常。
ESP32-C3 COM4 未受影响；ESP32-C6 COM11 仍为无 port 的 `NOT RUN` 状态且未改写。
