# `ls /bin` 目录快照与 stat 缓存（2026-12-19）

```text
commit:            7f89998
change:            内核 ramdisk 的目录快照从仅根目录、仅名字泛化为按目录路径
                   缓存（DENT_MAX 20 -> 64），同时缓存 size/type；readdir 不再
                   每个 index 重扫 littlefs 元数据，stat 对快照目录的直接子项
                   直接命中；所有写/建/删/改名和 close 提交后丢弃快照
baseline:          edea7f1
target/config:     kernel/ramdisk.c（全目标共享）；QEMU rv32 / rv32smp / arm；
                   rpi-pico2-smp / rpi-pico2-rv32-smp 默认配置；rv32-fsro.conf
board/port/image:  QEMU virt；Pico 2（RP2350A 8 MiB 克隆板）native CDC COM10
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4；QEMU 11.1.3；
                   python 3.14.9
host:              Windows 11 / PowerShell
T0:                PASS：go build ./... / go vet ./... /
                   go test ./... -count=1 全绿（skip=5，环境项与基线一致）；
                   goc32 toscc hello 样例编译 896 -> 766 B
T1:                PASS：go run ./cmd/tos build all -> all 21 targets built；
                   configs/rv32-fsro.conf 构建通过
T2:                PASS：QEMU smoke rv32/rv32smp/arm SMOKE TEST OK；
                   arm/rv32 prot stack -expect 2/2 SMOKE TEST OK；
                   soak --cycles 3 -> 3/3 targets passed
T3:                PASS（功能项）：Pico 2 ARM SMP / RV32 SMP 刷机后
                   accept33 --no-flash -p COM10 --dtr --dd-rounds 100；
                   ARM 18/20、RV32 18/21，功能项均 18/18 PASS（含 dd+rm
                   100/100、prot/deep/stk/smpbench/toolchain）；
                   NOT RUN：启动 banner / [A]..[E] 标记项（当前台架只有
                   native CDC，重枚举后无法读取一次性启动日志，无 UART0 线）
T4:                NOT RUN
logs:              build/testlogs/lsbin-baseline*.txt、lsbin-after-*.txt、
                   lsbin-t0.txt、lsbin-t1.txt、lsbin-t2-smoke.txt、
                   lsbin-t2-soak.txt、lsbin-mutation-smoke.txt、
                   lsbin-t3-pico2-{arm,rv32}-*.txt（原始日志不入 git）
```

## 关键输出

```text
QEMU rv32，同一命令 "uptime, ls /bin, ls -l /bin, uptime"（host 日志）：
  edea7f1: uptime 0.731 s -> 4.274 s  （两条 ls 合计 3543 ms）
  7f89998: uptime 0.724 s -> 3.530 s  （两条 ls 合计 2806 ms，-737 ms / -20.8%）
  两条 ls 的 76 行输出逐字节一致

变更后写路径回归（rv32 smoke）：
  mkdir /zdir -> ls / 出现 zdir/；echo hi > /zfile -> ls -l / 显示 3 bytes
  mv /zfile /zren -> ls -l / 显示 zren 3 bytes；rm /zren; rmdir /zdir ->
  ls / 恢复原列表（快照失效无陈旧项）

Pico 2 CDC 验收（accept33，dd+rm 各 100 轮）：
  rpi-pico2-smp        18/20 PASS；仅 boot banner / [B]..[E] 无输出
  rpi-pico2-rv32-smp   18/21 PASS；仅 boot banner / [A]/[B]..[E] 无输出
  其余 D/E/F/G 功能项全部 PASS；rselftest 的既有 FAIL 属已知基线问题
```

阻塞说明见 [`docs/OPEN-ITEMS.md` §56](../OPEN-ITEMS.md)；C3 COM4 本轮未接入，
C3 上板 `NOT RUN`。

## 执行的命令

```sh
go build ./...
go vet ./...
go test ./... -count=1
cd goc32 && go run . ../user/hello.c -o ../build/toscc-hello.tos
go run ./cmd/tos build all
go run ./cmd/tos build -config configs/rv32-fsro.conf
go run ./cmd/tostest smoke -target rv32 -commands "ps, ls /bin | wc, cat /proc/execfmt, piperace, prot stack, deep 3, rselftest" -commandwait-ms 15000
go run ./cmd/tostest smoke -target rv32smp -commands "ps, ls /bin | wc, cat /proc/execfmt, piperace, prot stack, deep 3, rselftest" -commandwait-ms 15000
go run ./cmd/tostest smoke -target arm -commands "ps, ls /bin | wc, cat /proc/execfmt, piperace, prot stack, deep 3, rselftest" -commandwait-ms 15000
go run ./cmd/tostest smoke -target arm -commands "prot stack, echo after" -commandwait-ms 4000 -expect MemManage
go run ./cmd/tostest smoke -target rv32 -commands "prot stack, echo after" -commandwait-ms 4000 -expect "store access fault"
python scripts/soak.py --cycles 3 --targets rv32,rv32smp,arm
go run ./cmd/tos build -target rpi-pico2-smp
go run ./cmd/tos build -target rpi-pico2-rv32-smp
# 经 CDC Ctrl-D 进 BOOTSEL 后 scripts/rp2350/flash.py 刷入两镜像，
# 再各跑 accept33.py --image <image> --no-flash -p COM10 --dtr --dd-rounds 100
```

## 没做 / 说明

- T4 10 分钟硬件 soak：本轮未做（`NOT RUN`）。
- Pico 2 UART0 启动标记观察：无 UART0 USB-TTL 台架，native CDC 重枚举后
  启动日志已输出完，见 [`docs/OPEN-ITEMS.md` §56](../OPEN-ITEMS.md)。
- ESP32-C3 实板（COM4 未枚举）：`NOT RUN`。
