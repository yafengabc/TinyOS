# ATK 上板基准：性能批次前后对比（2026-12-01）

```text
commit:            0c32ffe（批次 e6e26d5..7b13109：bench 工具、libc 字宽拷贝、
                   pipe 掩码/整段拷贝、C3 heap）
baseline:          1f5de2c（同板、同镜像配置，无 mbench/fsbench 的旧树）
target/config:     build all 默认镜像（18/18，config = target defaults）
board/port/image:  ATK-DNRP2350AM；CDC COM26（2E8A:000A）+ UART0 COM14（CH343）
toolchain:         go 1.27.1 windows/amd64；arm-none-eabi-gcc 16.2.0；python 3.13.12
host:              Windows / Git Bash
```

## 可 A/B 的指标（新旧树都有的程序）

| 指标 | 旧树 `1f5de2c` | 新树 `0c32ffe` | 变化 |
|---|---|---|---|
| CoreMark（M33 SMP） | 466 iter/s | **469 iter/s** | +0.6%（噪声内） |
| smpbench（M33 SMP） | 1.96x | **1.96x** | 不变 |
| T4 10 分钟（M33 SMP） | 58 cycles | **58 cycles** | 不变 |
| xfer CDC get 64 KiB | 34.7 KiB/s | **35.2 KiB/s** | 不变（USB/协议限，不在 memcpy 上） |

旧树的 `piperace` 不打印板端耗时（计时是 `user/piperace.c` 本批次新加的），
所以 pipe 吞吐只能给新树的绝对值，不能算提升倍数。

## 新树 ATK 基准（`bench.py` 的 workloads，5 次取中位）

| workload | M33 SMP 板端 | RV32 SMP 板端 |
|---|---|---|
| `piperace 1 256`（pipe 双向） | 165 ms → 1551 KiB/s | **103 ms → 2485 KiB/s** |
| `mbench pipe`（1024 KiB） | 89 ms → 11505 KiB/s | **19 ms → 53894 KiB/s** |
| `mbench` memcpy（2048 KiB） | 13 ms → 157538 KiB/s | **5 ms → 409600 KiB/s** |
| `mbench` memset（2048 KiB） | 9 ms → 227555 KiB/s | **4 ms → 512000 KiB/s** |
| `mbench` memmove（2044 KiB） | 12 ms → 170333 KiB/s | **5 ms → 408800 KiB/s** |
| `fsbench` 512 KiB | 97 ms → 5278 KiB/s | **56 ms → 9142 KiB/s** |
| `hello`（exec + teardown，host） | 61 ms | 41 ms |

`mbench: selfcheck ok (4 offsets x 4 offsets x 0..96 bytes)` 两个镜像都打印，
说明字宽拷贝在非对齐组合上没有破坏语义。

## 观察

1. **CPU 侧没有被这次优化改变**：CoreMark 466→469、smpbench 1.96x 都在噪声内。
   字宽 memcpy/memset 只影响显式调用它的路径，CoreMark 的核心循环不吃这个。
2. **data path 收益明显但缺旧基线**：`mbench` 是本批次新增的，旧树没有同名程序，
   无法给出「提升 N 倍」的硬数字，只能给新树的绝对值（M33 154 MB/s memcpy、
   RV32 400 MB/s）。
3. **RV32 全面快于 M33**：memcpy 409.6 vs 157.5 MB/s（2.6×），memset 512 vs 227.6
   （2.25×），pipe 53.9 vs 11.5（4.7×）。这是两套 ISA/编译器（`-Os` 内核 + `-O2`
   用户态）的既有差异，不是本批次引入的；但 M33 侧只有 RV32 的 38% 说明还有
   余量，值得后续单独看（是否该给 M33 的 memcpy 换展开策略）。
4. **xfer 不受影响**：GET 34.7→35.2 KiB/s，瓶颈在 USB 全速 + stop-and-wait 协议，
   memcpy 再快也不会改变这一条。

## 复现

```sh
go run ./cmd/tos build all
python build/bench_atk.py -p COM26 --runs 5      # ATK 版包装，改 DTR/RTS 与提示符探测
python scripts/esp-c3/transtest.py COM26 --dtr --no-reset --sizes 65536
python scripts/rp2350/soak_board.py -p COM26 -m 10 --image atk-dnr2350am-smp
```

`bench_atk.py` 是本地包装（不入库）：`bench.py` 的 `Board` 按 ESP32-C3 devkit 接法
复位（RTS→EN、DTR→IO9），ATK 是原生 USB CDC，需 DTR 断言并用换行唤醒提示符。
