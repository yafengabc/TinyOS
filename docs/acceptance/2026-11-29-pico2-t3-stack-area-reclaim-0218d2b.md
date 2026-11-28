# 栈区 T3 收尾（Pico 2 四镜像）：M33 SMP 退出回收竞态修复

```text
commit:            0218d2b  arm: drop the SVCall a dying task latched instead of
                            handing it to the next（4945413 已回退）
change:            三处：arm_svc 丢弃不属于当前帧的 SVCall；fault 处理时把
                   SVC 提到 fault 之上；slot/栈只能由“已离开 CPU”的核回收。
                   M33 landing（21c90a8）不变。
target/board:      Raspberry Pi Pico 2（COM19 UART0）：rpi-pico2-smp、
                   rpi-pico2、rpi-pico2-rv32、rpi-pico2-rv32-smp
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4；LLD 23.1.4
T0:                PARTIAL：go vet PASS；go test ./... 只有
                   TestPinnedToolchainSources 失败（user/csc|rvm|rcc 与同级
                   tinyos-script 不一致，pre-existing）
T1:                PASS 四目标（0218d2b 构建）
T2:                NOT RUN（本轮只做 T3，见 docs/OPEN-ITEMS.md）
T3:                M33 SMP accept33 21/21（smpbench 2.01x）+ kthreadtest
                   all ok ×4；M33 UP / Hazard3 UP / Hazard3 SMP kthreadtest
                   all ok
T4:                NOT RUN
logs:              本地 temp，不入库
```

## 修复

`docs/OPEN-ITEMS.md` §32 / issue #91 的机制：任务在 `svc` 边界被更高优先级的
tick 抢先，SVCall 被锁存；溢出栈上 tick 压帧失败（MSTKERR）→ 任务被杀，但
锁存的 SVCall 还在；`sched_switch` 换到另一帧后的异常返回把它交给该帧，
`syscall_dispatch` 把帧里的 `r0` 当调用号（cwd 两项失败 / leader 退出）。

- `arch/arm/start.S` `arm_svc`：Handler 模式进入（真实 SVC 只从 Thread 发出）
  或栈上 pc 为奇数（准备帧，硬件 pc 恒偶）→ 直接 `tail_resume` 丢弃。
- `arch/arm/platform.c` `arm_handle_fault()`：user 帧时临时把 SVC 优先级提到 0，
  让垂死任务锁存的调用落在内核栈上并被上一条丢弃，而不是交给下一个任务。
- `kernel/process.c`：worker 只置 `ST_THREAD_ZOMBIE` 并记 cpu，由本核
  `sched_switch` 退休；`finish_group_locked` 在有 slot 占核时推迟；
  `process_exit`/`retire_and_reap` 跳过在核 sibling；`join` 只收已离核
  zombie；`task_kill_prepare` 同理推迟；`process_pending_owned` 拒绝残留
  pending-start。

## 实测（0218d2b，同一镜像 build\tinyos-rpi-pico2-smp.uf2）

```text
rpi-pico2-smp  accept33 21/21：
  0 flash-then-boot without RESET (0s)（first byte 0.00s）
  [mpu] type=800 win=20024000..20080000 brk=20028000 stk=2007e000..2007f000 regions=3
  D prot rodata/heap/stack/null/dev 0x40070000  全 PASS
  E deep 3 is killed at the guard；E stk 3 loads a 16 KiB stack hint
  F smpbench >= 1.8x (2.01x)；F smp -s two workers
  G csc / rvm 9/9 / rcc / native 9/9 / rvm == native；G dd+rm 100 rounds

rpi-pico2-smp  kthreadtest（同一次启动，--no-flash）×1：
  [pid 226] stack overflow (exception frame could not be stacked) ... killing
  ok  thread stack overflow killed only the thread
  ok  leader survived the thread stack overflow
  ok  thread saw the leader's cwd and moved it
  ok  thread chdir moved the whole process
  ok  1000 mixed create/join cycles complete
     1000 mixed 4K/16K create/join, live 8192 -> 8192, reserved 16384 -> 16384
  ok  the stack area shrank back to its baseline
  kthreadtest: all ok (0 failure(s))

rpi-pico2-smp  free/stk grow-shrink（同一次启动）：
  free          -> stack area 16384 16 (live 8192, peak 32768)
  stk 4 3000 &  -> free: stack area 32768 32 (live 24576, peak 32768)
                   ps: 1479 ... sleep ... 8.3/16  stk
  sleep 4000；退出后 free -> stack area 16384 16 (live 8192, peak 32768)，ps 只剩 sh

rpi-pico2（M33 UP）          kthreadtest all ok (0 failure(s))
rpi-pico2-rv32（Hazard3 UP） kthreadtest all ok (0 failure(s))
rpi-pico2-rv32-smp（Hazard3 SMP） kthreadtest all ok (0 failure(s))
```

## 重跑

```text
go run ./cmd/tos build -target rpi-pico2-smp
python scripts/rp2350/accept33.py --image rpi-pico2-smp -p COM19 \
    --uf2 build/tinyos-rpi-pico2-smp.uf2 --dd-rounds 100
python scripts/rp2350/kthread_accept.py --uf2 build/tinyos-rpi-pico2-smp.uf2 \
    --no-flash --port COM19 --commands \
    "kthreadtest@150,free@20,stk 4 3000 &@20,free@20,ps@20,sleep 4000@60,free@20,ps@20"
```

`accept33` 必须用 `--uf2` 自己刷机，启动 banner 与 `flash-then-boot` 项才可判；
`kthreadtest` 走同一 UART0 控制台。其余三个镜像同命令换 `--image`/`--uf2`。
