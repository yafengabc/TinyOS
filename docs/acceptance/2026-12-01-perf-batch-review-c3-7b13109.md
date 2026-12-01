# 性能批次的 review（2026-12-01）

```text
commit:            7b13109（review 修复）；被 review 的批次 e6e26d5..fd37935
change:            逐项看 bench/pipe/libc/C3 heap 五个提交，修 memset 宽度假设、
                   mbench 自检循环论证、release 镜像混进 bench、wifi 配置继承 16 KiB
baseline:          fd37935（批次最后一个提交）；1f5de2c（我这边的最后改动）
target/config:     build all 默认镜像；C3 用默认 16 KiB heap 镜像；
                   wifi A/B 用 build/tmp-wifi80.conf（80 KiB，未入库）
board/port/image:  ESP32-C3 CH343 COM4；ATK 由板主复测（见 121e150 合入的卡）
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4；QEMU 11.1.3；python 3.14.9
host:              Windows / PowerShell
T0:                PASS — go vet 干净；go test -count=1 ./... 全绿（1 个 zig skip）
T1:                PASS — build all 18/18；release 配置单建通过
T2:                PASS — smoke rv32/rv32smp/arm + soak 3/3
T3:                PASS — C3 默认镜像 accept 42/42；mbench 自检 + 数字复现
T4:                NOT RUN（本轮不跑 soak）
```

## 复现的数字（C3 @160 MHz，默认 16 KiB heap 镜像）

```text
mbench: selfcheck ok (4 offsets x 4 offsets x 0..96 bytes, memcpy/memset/memmove)
memcpy:  2048 KiB in 37 ms  55351 KiB/s
memset:  2048 KiB in 27 ms  75851 KiB/s
memmove: 2044 KiB in 44 ms  46454 KiB/s
mbench pipe: 1024 KiB in 48 ms  21333 KiB/s
piperace 1 256: 136 ms  1882 KiB/s   (piperace: ok)
```

与批次提交里写的一致（±噪声），所以 libc/pipe 的 A/B 结论站得住。

## 改了什么

1. **`user/lib.c` memset**：填充字节用 `v * 0x01010101` 复制，注释却说是“与
   word 宽度无关”。它只对 4 字节 `size_t` 成立；现有目标都是 32 位，行为没
   错，但改成按字节构造 word，不再依赖宽度。
2. **`user/mbench.c` 自检**：memset 的参考缓冲原先也是用 memset 建的，系统性
   错误（比如漏掉对齐前的头部）会同时弄坏两边、检查通过。参考改用显式字节
   循环。
3. **`configs/release.conf`**：加上 `mbench`、`fsbench`。它们是 benchmark，
   release 列表存在的意义就是把这类程序挡在用户镜像外；不加的话下一个 tag
   会带出去。
4. **`configs/esp32c3-wifi*.conf`**：wifi 配置原先靠 target 默认的 80 KiB，
   而 target 现在是 16 KiB。blob 的 malloc 走 `wifi_shim.c` → `kmalloc()`，
   树里的注释也写明 wifi 需要更大的 arena，所以四个 wifi 配置显式 `heap = 80k`。

## wifi 的 A/B（说明这不是 heap 改出来的）

同一块板、同一棵树的 wifi 镜像，两种 heap 都起不来：

```text
16 KiB: free → kernel heap 16384，peak 768 B；ls /dev 无 wifi；wifiscan: /dev/wifi not ready
80 KiB: free → kernel heap 81920，peak 768 B；ls /dev 无 wifi；wifiscan: /dev/wifi not ready
```

peak 只到 768 B，说明 blob 的 malloc 几乎没跑起来，失败点在初始化更早的位置，
与 arena 大小无关。这是既有问题，本轮只把配置值恢复，不改 wifi 驱动。

## 没跑的

- **ATK**：本轮不重复；板主的卡已经在 `121e150` 合入（`5774baf` 那张给出
  CDC GET **34.7 / 35.5 KiB/s**，`1f5de2c` + 块读 transtest）。
- **RP2040 / Pico 2**：`NOT RUN`（无板）。libc/pipe 改动对所有目标生效，
  QEMU 三目标已覆盖功能面。
- **T4**：`NOT RUN`。
