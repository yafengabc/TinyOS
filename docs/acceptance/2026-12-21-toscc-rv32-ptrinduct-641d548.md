# toscc 第十五轮：RV32 参数基址数组循环指针化 + 指针步进折进偏移（真板测量，2026-12-21）

```text
commit:            641d548（本轮全部效果，已推送）
change:            RV32 后端（goc32/internal/native32）两个新 pass：
                   - rv32_ptridx.go：rv32PointerizeInducedLoops。既有
                     rv32PointerizeLoops 只认 `la base, sym` 起头的地址序言，而
                     CoreMark 的 core_matrix.c 全是"基址是函数参数"的形状：
                         add  x, b, i      ; b 循环不变量，i 归纳变量
                         slli y, x, K
                         add  addr, c, y    ; c 循环不变量
                         lh   v, 0(addr)
                     新 pass 把这三条提到 preheader 里算进一个指针，循环内按
                     1<<K 前进。head add 只在"它的所有使用都被改写"时才删——两路
                     数组共用一个索引表达式时就是这种情况。循环条件与归纳变量
                     一律不动，退出时的寄存器状态因此不变。同样要求旋转守卫形状、
                     直线 body、本函数内未出现的 t 寄存器。
                   - rv32_delta.go：rv32FoldBlockDeltas。循环展开会把指针步进复制成
                     每元素一条 `addi p, p, step`，这个 pass 把同一基本块内的步进
                     吸收进后续访存的偏移：8 份 lh+addi 变成 0/2/…/14 偏移的 lh
                     加一条 `addi p, p, 16`。待写回的 delta 在任何其它使用之前、
                     调用之前、分支之前落地——第一版把 flush 放在分支之后，合并出来
                     的 addi 落在 j 的阴影里成了死代码，循环指针根本不动。
baseline:          `64434a7`（第十二轮基线，同一次 boot 内重测 11276 ticks / 2.494x）
target/config:     真板 ATK-DNRP2350AM，Hazard3 RV32 ×2 @150 MHz，tick Hz 1000，
                   `atk-dnr2350am-rv32-smp` 镜像，原生 USB CDC COM26；
                   QEMU rv32（virt, rv32imc）作交叉核对；T1 全目标；T2 smoke rv32/arm
board/port/image:  COM26（USB CDC），`/bin/cm_tu` 由 tosput 经 xfer 推入，未重烧 fs
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4（板上 `/bin/coremark`）；
                   QEMU 11.1.3；python 3.14.9；pyserial 3.5
host:              Windows 11 / PowerShell 7.6.4
T0:                PASS（goc32 与 goc32/internal/native32 两个模块 go build/vet/
                   test -count=1；toscc-compile-all rv32/arm 各 54/54 + 11/11 目录；
                   toscc-behavior rv32 三个阶段全 PASS；toscc-user rv32+arm PASS；
                   toscc-regress PASS；root 仅既有 `TestPinnedToolchainSources`
                   漂移，见 OPEN-ITEMS §15；toscc-diff `NOT RUN`：本检出里
                   `tests/toscc_diff` 是空的）
T1:                PASS：`go run ./cmd/tos build all` -> all 21 targets built
T2:                PASS：QEMU smoke rv32/arm 均 `SMOKE TEST OK`
T3:                PASS（RV32 真板 CoreMark 2000 迭代 valid，crcfinal 0x4983
                   与 clang 逐位相同）；ARM 侧本轮未重烧，代码核对为逐字节等同
T4:                NOT RUN（soak 未跑）
logs:              build/opt/{mx_now.s,mx_ptr.s,mx_delta2.s,fncmp.py,fdump.py,
                   board_ab.log,board_delta2.log,beh_ok.log}；本机工具与产物，不入库
```

## CoreMark 真板（2000 迭代，同一次 boot 内交替跑，`Total ticks` @1 kHz）

| 版本 | ticks | iter/s | 相对 clang |
|---|---|---|---|
| clang -O2（`/bin/coremark`） | 4520 | 442 | 1.000× |
| toscc `64434a7` 基线 | 11276 | 177 | 2.494× |
| toscc `641d548`（本轮） | **10388** | **192** | **2.298×** |

同一 boot 内各跑两遍：clang 4520/4519、本轮 10388/10389，抖动 <0.05%。四组 CRC
（`0xe714 / 0x1fd7 / 0x8e3a / 0x4983`）三者完全一致，`Correct operation validated`。

跨 boot 有约 8% 的整体漂移（今天早些时候同一 image 上 clang 是 4899、基线是
12215），但**比值稳定**：基线在两次 boot 里都是 2.494×（4899↔12215、4520↔11276）。
所以比值可用，绝对 ticks 只做同一 boot 内的比较。

QEMU icount 交叉核对：2.423× -> 2.385×，方向一致但幅度偏小（-1.6% vs 真板 -8.5%）。

## 静态指令数（`user/coremark/core_matrix.c` 真实 per-TU 产物）

| 函数 | `64434a7` | 本轮 | 变化 |
|---|---|---|---|
| matrix_mul_const | 116 | **74** | -36% |
| matrix_add_const | 105 | **76** | -28% |
| matrix_mul_vect | 51 | 52 | 静态 +1，循环内每元素 -2 |
| matrix_mul_matrix | 68 | 69 | 同上 |
| matrix_mul_matrix_bitextract | 77 | 78 | 同上 |
| 合计 | 770 | **702** | -8.8% |

`matrix_mul_const` 的 8× 展开内层从 **9.5 条/元素** 降到 **3.9 条/元素**（clang 约
6 条），形状也与 clang 一致了：

```asm
	lh a4, 0(t0)
	mul a4, a4, s6
	sw a4, 0(t1)
	lh a4, 2(t0)
	...
	lh a4, 14(t0)
	mul a4, a4, s6
	sw a4, 28(t1)
	addi s0, s0, 8
	addi t0, t0, 16
	addi t1, t1, 32
	j .Lmatrix_mul_const_L6
```

## ARM（M33）侧

本轮 pass 只挂在 RV32 流水线里。核对方式：`user/coremark/*.c` 7 个 TU 用本轮编译器
重新出 ARM 汇编，与 `64434a7` 的产物比较——只有 `core_list_join` 差两行，是
`ldr r1, [sp, #32]` 与 `[sp, #28]` 的栈槽编号不同，属于已知的槽分配非确定性
（同一份源码连编两次也会变），不是本轮引入的代码差异。

## 一个工具链坑（下次别再踩）

`scripts/toscc-behavior.py` 的 smoke 阶段我先跑超时两次，现象是"每条命令都等不到
提示符"、QEMU 单核 100% 空转。根因不是编译器：上一个被中断的 run 把暂存二进制留在
`files.local/bin/tu_*`，再加上新一轮的暂存，逼近 **524288 字节的 fs 分区上限**，
`go run ./cmd/tos build -config configs/rv32-rir.conf` 直接失败（"image already at
the 524288-byte partition"），smoke 于是跑在**旧镜像**上，`tu_*` 根本不存在。
清空 `files.local/bin` 后三个阶段全 PASS。以后启动 behavior 前先确认镜像这一次构建
是成功的。

## 复跑命令

```powershell
cd D:\projects\TinyOS\goc32; go build -o ..\build\toscc.exe .
build\toscc.exe -target rv32 -no-build-defines -O2 -S -o build\opt\mx_delta.s user\coremark\core_matrix.c
build\toscc.exe -target rv32 -tos . -o build\opt\tu_coremark_board.tos user\coremark
C:\Program Files\Python314\python.exe build\opt\board_measure.py COM26 `
  --put build\opt\tu_coremark_board.tos /bin/cm_tu "coremark 2000" "cm_tu 2000"
```
