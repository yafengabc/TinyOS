# RP2040 栈区重跑：T3 30/30 ×2，T4 10 分钟 PASS（2026-11-29）

```text
commit:            28c7eeb  docs: record the RP2350 Hazard3 4K/16K/32K
                            defaults（含 80e7e29 的栈区修复）
change:            无源码改动。用 28c7eeb 的镜像重跑 RP2040 栈区；
                   #88/#89 已关闭，#90 的栈区行为 PASS，console 交错另立
board/port/image:  RP2040 Pico，USB CDC COM29；rpi-pico / rpi-pico-smp
toolchain:         go 1.27.1 windows/amd64；arm-none-eabi（msys ucrt64）
T0:                PARTIAL — gofmt/go build/go vet PASS；go test 仅
                   TestPinnedToolchainSources（本地 pinned 源，pre-existing）
T1:                PASS — 清理 files.local 后 18/18
T2:                NOT RUN — RP2040 没有 QEMU 镜像
T3:                PASS — rpi-pico 30/30；rpi-pico-smp 30/30
T4:                PASS — 10 min，36 cycles，无 reboot，free 零漂移
logs:              build/accept92-rp2040-{up,smp}-console.log、
                   build/soak92-rp2040-smp.log、
                   build/verify92-rp2040-up-interactive.log（本地，不入库）
```

## T3 结果

| 镜像 | 命令 | 结果 |
|---|---|---|
| `rpi-pico` | `python scripts/rp2040/accept.py --uf2 build/tinyos-rpi-pico.uf2 -p COM29` | **30/30 PASS** |
| `rpi-pico-smp` | `python scripts/rp2040/accept.py --uf2 build/tinyos-rpi-pico-smp.uf2 -p COM29` | **30/30 PASS** |

两组都包含此前失败的三个板载工具链组：

- `cover` 9/9
- `state` 3/3
- `ready` 2/2，`rvm == native`

`exec: '/bin/csc' needs a 16 KiB stack; the stack area is full` 已消失；SMP 的
`process or thread table full` 也没有再出现。

交互复查（UP 镜像，`build/verify92-rp2040-up-interactive.log`）：

```text
free baseline:  stack area 16384 16 (live 8192, peak 16384)
sleep 4K:       ps -> wink 4, 0.3/4
sh:             wink 16
stk 16:         stack area 32768 32 (live 28672, peak 32768)
退出后:         stack area 16384 16 (live 8192, peak 32768)
deep 3:         declare TOS_STACK() + killing
kthreadtest:    all ok (0 failure(s))
                1000 mixed 4K/16K: live 8192 -> 8192, reserved 16384 -> 16384
prodcons:       32768 bytes, all bytes delivered
```

SMP 上同样确认了 `kthreadtest` 的 112 KiB 线程窗口、overflow 只杀 worker、200 次
create/join、concurrent sbrk；`prodcons` 也全量送达。

## T4 结果

```text
python scripts/rp2350/soak_board.py -p COM29 -m 10 --image rpi-pico-smp
PASS (10 min, 36 cycles, 6 commands)
```

- 无 reboot，`uptime 674.678 s` 连续；
- `free` 前后一致：`kernel heap 8192/8192/3104 -> 8192/8192/3360`，
  `tasks 196608/192`，`stack area 16384 16 (live 8192, peak 32768)`，
  `unused 14184/13`；
- pid 5 -> 1576，跨 36 cycles；
- `deep`/`piperace` 36/36。

## 关于 console 交错

`b64d9e2` 那轮抓到的 `killintos> g` 在本轮 **没有复现**：raw log 里 0 次
`killintos`，36/36 的 `declare TOS_STACK()` + `no room to grow it; killing`
行完整。

但 `28c7eeb` 没有固件侧的 console 串行化修复；`7a41337` 只把 verdict 匹配改成
去 prompt，raw 仍保留。因此这是 **“本轮未复现”**，不是“已修复”。栈区 T4 按
`deep`/`free`/reboot 判 PASS；console 交错另开 issue 跟踪，不再阻塞 #90。

## 没验证什么

- Ctrl-D / 软件进 BOOTSEL 仍未修好，见
  `2026-11-29-rp2040-ctrl-d-regression-check-28c7eeb.md` 和
  `2026-11-29-rp2040-bootsel-fix-attempts-28c7eeb.md`；它与栈区无关。
- RP2040 没有 QEMU 镜像，T2 只能 `NOT RUN`。
- PT/co 删除后的 `1ebc97a` 不在本卡范围内；RP2040 镜像若要覆盖 PT 变化，需要按
  #92 的评论重新构建再跑一次。
