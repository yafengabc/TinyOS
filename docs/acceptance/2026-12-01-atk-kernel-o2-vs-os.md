# ATK 内核 `-Os` vs `-O2` 对照（2026-12-01）

```text
commit:            0c32ffe（源码不变，只改 targets/atk-dnr2350am-smp.conf 的 opt）
change:            内核 opt = -Os → -O2；user_opt 两版都是 -O2
baseline:          0c32ffe 默认镜像（内核 -Os）
target/config:     atk-dnr2350am-smp，build all 默认镜像
board/port/image:  ATK-DNRP2350AM；CDC COM26（2E8A:000A）
toolchain:         go 1.27.1；clang 23.1.4（thumbv8m.main）
```

## 为什么要试

上一轮基准里 M33 的 `memcpy` 只有 RV32 的 38%（157 vs 409 MB/s）。第一反应是内核
`-Os` 把拷贝循环压小了，但查编译命令发现 **`user/mbench.c` 一直是 `-O2`**
（命令行里 `-O2 -O2`），所以「用户程序被 `-Os` 拖慢」这个假设不成立。这轮直接把
内核也换成 `-O2`，看综合指标怎么动。

## 结果

| 指标 | 内核 `-Os` | 内核 `-O2` | 变化 |
|---|---|---|---|
| CoreMark（M33 SMP） | 469 iter/s | **491** | **+4.7%** |
| smpbench single | 153 ms | **146 ms** | −4.6% |
| smpbench speedup | 1.96x | 1.98x | — |
| `piperace 1 256` | 165 ms / 1551 KiB/s | **119 ms / 2151 KiB/s** | **−28% / +38.7%** |
| `mbench pipe` 1 MiB | 89 ms / 11505 KiB/s | **41 ms / 24380 KiB/s** | **−54% / +112%** |
| `mbench` memcpy 2 MiB | 13 ms / 157538 KiB/s | 14 ms / 146285 KiB/s | 噪声内 |
| `mbench` memset 2 MiB | 9 ms / 227555 KiB/s | 10 ms / 204800 KiB/s | 噪声内 |
| `mbench` memmove | 12 ms / 170333 KiB/s | 12 ms / 170333 KiB/s | 不变 |
| `fsbench` 512 KiB | 97 ms / 5278 KiB/s | **82 ms / 6243 KiB/s** | **−15% / +18%** |
| `hello`（host exec） | 61 ms | 61 ms | 不变 |
| **内核 text** | **105694 B** | **146740 B** | **+41 KB（+38.8%）** |
| 内核 bss | 137768 B | 137768 B | 不变 |

## 结论

1. **内核 `-O2` 的收益集中在走内核代码的路径**：pipe 一次拷贝翻倍（89→41 ms），
   `piperace` 少 28%，`fsbench` 少 15%，CoreMark +4.7%，smpbench 单核少 7 ms。
   这些是 `kernel/pipe.c`、镜像层、调度/系统调用被 `-O2` 展开的结果。
2. **`memcpy`/`memset` 完全不受影响**（13→14 ms、9→10 ms，属噪声波动）——它们是
   用户态 `user/lib.c` 的函数，两版都是 `-O2`。所以 **M33 的拷贝慢不是 `-Os` 造成的**，
   M33(157 MB/s) 与 RV32(409 MB/s) 的 2.6× 差距要往 ISA/代码生成或其他地方找，
   不是这个开关能解决的。
3. **代价是内核 text +41 KB（+38.8%）**。ATK 的 flash 是 4 MiB、内核只有 100–150 KB，
   空间上完全放得下；但如果目标是压 `-Oz`/小镜像，`-O2` 会明显反向。
4. 真正的取舍：**pipe/fs 类是常走路径，2 倍值得那 41 KB；拷贝本身没变**。要不要改
   target 默认值属于策略决定，我没有动仓库里的 `targets/*.conf`（实验后已恢复
   `opt = -Os`，工作区干净）。

## 复现

```sh
sed -i 's/^opt = -Os$/opt = -O2/' targets/atk-dnr2350am-smp.conf
go run ./cmd/tos build -target atk-dnr2350am-smp -v      # -v 可确认 mbench 是 -O2
python build/bench_atk.py -p COM26 --runs 5 --label kernelO2
git checkout targets/atk-dnr2350am-smp.conf && go run ./cmd/tos build all
```
