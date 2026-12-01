# transtest.py 改块读（2026-12-01）

```text
commit:            a02cc93
change:            scripts/esp-c3/transtest.py 的控制台读 read(1) → read(4096) + 2 ms 超时 + 跨行缓冲
baseline:          e094e21（主机侧 v0.1.3/5278461 只修了 tosstudio/tosput）
target/config:     测试脚本；镜像不需要重刷
board/port/image:  ESP32-C3 CH343 COM4（回归）；ATK CDC 由板主用同一脚本复测
toolchain:         python 3.14.9；pyserial
host:              Windows / PowerShell
T0:                PASS — `python -c "ast.parse(...)"` 语法检查；
                   `transtest.py COM4 --sizes 1024,65536` 2/2 通过（含 64 KiB）
T1/T2:             `NOT RUN` — 只改测试脚本，不改固件
T3:                PARTIAL — C3 UART 64 KiB get 7.4 KiB/s（115200 线速上限），CRC 一致
T4:                NOT RUN
```

## 为什么

`read_line()` 是 `self.s.read(1)`：一条 1377 字符的 D 行 = 1377 次
pyserial + 驱动往返。用它量 ATK 的 `xfer get`，量到的是**宿主按字节读**的
速度，不是板子的——所以控制台 sink 改完后看起来“卡在 27 KB/s 没动”。

## 命令与结果

```sh
python scripts/esp-c3/transtest.py COM4 --sizes 1024,65536
# PUT  1024 3.8 KiB/s, GET 1024 5.3 KiB/s
# PUT 65536 6.9 KiB/s, GET 65536 7.4 KiB/s
# 2/2 transfer check(s) verified
```

## 关键输出

```text
GET     65536 bytes  7.4 KiB/s  crc32 ...   round-trip
```

## 没跑的

- **ATK CDC 复测**：`NOT RUN`（板不在本机）。用同一个脚本
  `python scripts/esp-c3/transtest.py COM26 --dtr --no-reset --sizes 65536`
  再量一次，那个数才是板子的；`OPEN-ITEMS` §34 已更新说明。
- **C3 原生 USB**：`NOT RUN`（本机只有 CH343）。
