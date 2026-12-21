# toscc 第十九轮：热循环调用点内联 + 叶函数局部变量进驻 caller-saved（真板测量，2026-12-21）

```text
commit:            b415c2c（本轮全部效果，已推送）
change:            RV32 后端（goc32/internal/native32）与共享 IR：
                   - inline.go：热调用点内联。块在 CFG 环上时，一次调用每轮都要付
                     帧、callee-saved 保存和返回地址，尺寸预算的评价就反过来了：
                     被调方 ≤240 条、调用点 ≤4 处时无视常规尺寸预算内联。多点
                     内联上限放宽到 8 处 / 每份 32 条（ee_isdigit 就是这种谓词），
                     core_state_transition 因此变成叶函数：帧 48→16 B，序言里
                     没有 ra，也没有 s0-s3。
                   - ir.go：ReoptimizeAfterInline。内联发生在最后一次优化之后，
                     不重跑管道，内联体就还是栈机形状（拿不到 SSA/mem2reg）。
                   - allocas.go、rv32.go：叶函数的字变量放进 a2/a3/a6/a7，而不是
                     s 寄存器——不必保存，也不占帧槽。接收字参数的局部变量仍走
                     s 寄存器：它的序言拷贝会和参数寄存器自己打架。
                   - ssa_alloc.go：块内临时值不再抢占已经被函数级变量占住的寄存器。
                   - ir_ssa.go：SSA 提升跳过入口不可达的块。死块原来会得到一个随便
                     挑的 idom，支配前沿的行走顺着这个环永远转下去——user/edit.c
                     因此编译不出来（2 分钟无输出）；同时在死块里出现的单元不再
                     提升，因为 rename 永远走不到那里。
                   - inline.go：调用图分析改成每模块一次，而不是每内联一处算一次。
                   - peephole.go、rv32_loopacc.go、rv32_loopslot.go、rv32_zbits.go：
                     循环累加器提升、循环内槽位缓存、冗余字节掩码消除（在真板上
                     都在噪声内，保留是因为 CRC 与各套测试一致）。
baseline:          `4d94ac6`（`/bin/pr2`，另一次 boot 内 9345 ticks）
                   本轮同一次 boot 的对照：`/bin/pr4`（十八轮工作树）9277
target/config:     真板 ATK-DNRP2350AM，Hazard3 RV32 ×2 @150 MHz，tick Hz 1000，
                   `atk-dnr2350am-rv32-smp` 镜像，原生 USB CDC COM26，`-no-rvc`
board/port/image:  COM26（USB CDC），`/bin/pg` 由 tosput 经 LZ4TOS 推入
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4（板上 `/bin/coremark`）；
                   python 3.14.9 + pyserial（本机 `python` 是 sandbox 运行时，必须写全
                   `C:\Program Files\Python314\python.exe`）
host:              Windows 11 / PowerShell 7.6.4
T0:                PASS（goc32 与 goc32/internal/native32 两模块 go build/vet/
                   test -count=1；toscc-compile-all rv32 54/54 + 11/11、arm
                   54/54 + 11/11；toscc-regress rv32+arm ALL PASS；toscc-user
                   rv32+arm ALL PASS；新增 rv32_loopacc_test.go）
                   根模块：`go vet ./...` 干净，`go test ./...` 只剩既有的
                   `TestPinnedToolchainSources`（`user/rvm/rvm.c` 与 pinned 副本
                   不一致，OPEN-ITEMS §15，本轮未触碰这两个文件）
T1:                NOT RUN（`go run ./cmd/tos build all` 21 目标未跑）
T2:                NOT RUN（QEMU 不作判据：用户明令性能与正确性一律真板；单文件
                   QEMU 循环未跑）
T3:                PASS（RV32 真板 CoreMark 2000 迭代 ×3，`crcfinal 0x4983` 与
                   clang 逐位相同；`piperace`、`hello_printf`、`wheap` 用本轮编译器
                   重编后真板跑通）
T4:                NOT RUN（soak 未跑）
logs:              build/opt/{pG.tos,pH.tos,pr4.tos,pr5.tos}；串口原始输出不入库
```

## CoreMark 真板（2000 迭代，同一次 boot，`Total ticks` @1 kHz）

| 版本 | ticks | 相对 clang |
|---|---|---|
| clang -O2（`/bin/coremark`） | 4519 | 1.000× |
| `/bin/pr4`（十八轮工作树） | 9277 | 2.053× |
| `/bin/pr5`（十八轮 + 内联/叶寄存器，未修分配冲突） | 9271 | 2.052× |
| **`b415c2c`（`/bin/pg`）** | **9164 / 9165 / 9165** | **2.028×** |

本轮 −113 ticks（−1.22%）。四组 CRC（`0xe9f5 / 0xe714 / 0x1fd7 / 0x8e3a /
0x4983`）与 clang 逐位相同。这块板有偶发 +3% 抖动：`pg` 在连续复测里出现过一次
9466（同 bin、同 CRC），`pr2` 在更早的会话里也出现过 9653，取最小值比较。

`pH`（本轮树 + `TOSCC_NO_LOOPSLOT=1 TOSCC_NO_ZBITS=1`）= 9172 / 9172，
即那两个 pass 值 7 ticks，在噪声内。

## 编译时间：edit.c 从"永远编不完"到 0.02 s

`user/edit.c`（`main` 497 块 / 402 条 IR）在本轮中间态上编译不返回：`-S` 直接挂死，
`-tos` 两分钟无输出。原因是 SSA 提升里死块拿到了任意 idom，支配前沿行走成环。
修好后：

```text
edit.c -S    : 0 s（reopt 合计 22 ms，其中 ssa 两次 5 ms）
edit.c -tos  : 0 s（7401 B）
rvm.c        : 63 KB → 16377 B（此前报 "main: unknown local %t14"，不能编译）
```

## 如何复跑

```text
cd D:\projects\TinyOS\goc32 && go build -o ..\build\toscc.exe .
cd D:\projects\TinyOS
build\toscc.exe -target rv32 -no-rvc -tos . -o build\opt\pG.tos user\coremark
tools\tosput\tosput.exe COM26 build\opt\pG.tos /bin/pg
"C:\Program Files\Python314\python.exe" build\opt\ser_probe.py COM26 115200 "pg 2000" 100
```
