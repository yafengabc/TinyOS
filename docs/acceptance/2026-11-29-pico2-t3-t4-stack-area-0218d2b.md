# 栈区 T3/T4 收尾：Pico 2 四镜像 T3 + 两个 SMP 的 10 分钟 soak

```text
commit:            0218d2b  arm: drop the SVCall a dying task latched instead of
                            handing it to the next（代码；本卡片随后入库）
change:            栈区 T3（#86/#87/#84）与 T4 soak（#83/#85）在同一轮里跑完：
                   三个镜像重新构建、刷机、accept33 + kthreadtest + free/stk，
                   两个 SMP 镜像各跑一次 10 分钟 soak_board。
target/board:      Raspberry Pi Pico 2（COM19 UART0）：rpi-pico2、
                   rpi-pico2-rv32、rpi-pico2-rv32-smp、rpi-pico2-smp
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4；LLD 23.1.4
T0:                PARTIAL：go vet PASS；go test ./... 只有
                   TestPinnedToolchainSources 失败（pre-existing）
T1:                PASS 四目标（本轮重新构建）
T2:                NOT RUN（本轮只做 T3/T4 上板，见 docs/OPEN-ITEMS.md）
T3:                #86 rpi-pico2 accept33 19/19；#87 rpi-pico2-rv32 20/20；
                   #84 rpi-pico2-rv32-smp 22/22（smpbench 1.95x）
T4:                #83 rpi-pico2-smp PASS（10 min，63 cycles）；
                   #85 rpi-pico2-rv32-smp PASS（10 min，66 cycles）
logs:              本地 temp，不入库
```

## T3 实测

```text
rpi-pico2（M33 UP，#86）accept33 19/19，first byte 0.00s：
  [mpu] type=800 win=20020000..20080000 wx=20022840 brk=20024000
        stk=2007e000..2007f000 regions=3
  D prot rodata/heap/stack/null/dev 0x40070000  全 PASS
  E deep 3 is killed at the guard；E stk 3 loads a 16 KiB stack hint
  kthreadtest -> all ok ×2（含 1000 mixed / 栈区回基线）
  prodcons -> 32768 bytes in 13 ms，sent/received sum 4177920
  threadbench ×2 -> ratio 109% / 100%，sleep() 时 sibling 继续跑
  free -> 16384 16 (live 8192)；stk 4 3000 & -> 32768 32 (live 24576)，
          ps 8.3/16 sleep；退出后回 16384 16

rpi-pico2-rv32（Hazard3 UP，#87）accept33 20/20，first byte 0.23s：
  33.4 clock snapshot sys/ref/xosc=1/1/0；sh wink 32
  D prot rodata/null 在 RV32 上 survives，其余照常 fault
  E deep 3 is killed at the guard；E stk 3 loads a 16 KiB stack hint
  kthreadtest -> all ok（栈区回基线）
  free -> 16384 -> 32768 (live 24576) -> 16384
  无 [pmp] / degraded 行

rpi-pico2-rv32-smp（Hazard3 SMP，#84）accept33 22/22，first byte 0.23s：
  F smpbench >= 1.8x (1.95x)；F smp -s two workers
  kthreadtest -> all ok ×3（含 threadbench ×2 之后再跑一次）
  prodcons -> 32768 bytes in 20 ms，sum 4177920
  threadbench ×2 -> ratio 58% / 54%
  free -> 16384 -> 32768 (live 24576) -> 16384
  无 [pmp] / degraded 行
```

## T4 实测（soak_board.py -m 10，free 前后对比）

```text
rpi-pico2-smp（#83）：
  rpi-pico2-smp  PASS  (10 min, 63 cycles, 10 commands)
  free before/after：stack area 16384 16 (live 8192, peak 16384) 一致
  uptime 612.564 s  tick=1000 Hz  cpus=2；无重启 / HardFault

rpi-pico2-rv32-smp（#85）：
  rpi-pico2-rv32-smp  PASS  (10 min, 66 cycles, 10 commands)
  free before/after：stack area 16384 16 (live 8192, peak 16384) 一致
  uptime 619.531 s  tick=1000 Hz  cpus=2；无重启 / HardFault
```

soak 每轮覆盖 `deep 3`（kill）、`prot heap/stack`、`mem`、`wheap`、`piperace`、
`ls | wc`、`ps`；`peak` 行按脚本设计不参与漂移判定。

## 重跑

```text
go run ./cmd/tos build -target <rpi-pico2|rpi-pico2-rv32|rpi-pico2-rv32-smp|rpi-pico2-smp>
python scripts/rp2350/accept33.py --image <target> -p COM19 \
    --uf2 build/tinyos-<target>.uf2 --dd-rounds 100
python scripts/rp2350/kthread_accept.py --uf2 build/tinyos-<target>.uf2 \
    --no-flash --port COM19 --commands \
    "kthreadtest@150,free@20,stk 4 3000 &@20,free@20,ps@20,sleep 4000@60,free@20,ps@20"
python scripts/rp2350/soak_board.py -p COM19 -m 10 --image <target>
```

`accept33` 必须带 `--uf2`（启动 banner 与 flash-then-boot 项才可判）；
`soak_board.py` 不刷机，先 `flash.py --uf2 ... --no-uart-tail` 再跑。
