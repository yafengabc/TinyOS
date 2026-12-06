# ESP32-P4 P5：SPI flash littlefs 功能验证（2026-12-06）

```text
commit:            040edca (code) / e108d33 (docs)
change:            P5 flash filesystem functional validation, no code change
baseline:          4868021
target/config:     esp32p4-generic, default config (fs_backing = flash, lfs 512 KiB+)
board/port/image:  ESP32-P4 devkit; USB-Serial/JTAG COM9; build/tinyos-esp32p4-generic.bin
toolchain:         go 1.27.3, clang 23.1.4, qemu 11.1.3, python 3.14.9
host:              Windows (MSYS2 UCRT64)
T0/T1/T2:          PASS, see 2026-12-06-p4-console-mret-revert-040edca.md (same image)
T3:                PASS (functional P5 checks below)
T4:                NOT RUN (functional check, no soak)
logs:              local serial capture only
```

## 执行的命令与结果

同一启动：

```text
df                                littlefs  16252928  282624  15970304  1%
dd of=/p5.bin bs=4096 count=32    wrote 131072 bytes to /p5.bin
dd if=/p5.bin bs=4096 count=32    read 131072 bytes, pattern verified
fsbench /p5.bin                   128 KiB in 0 ms (sum 8024)
wfile /p5.txt hello p5            wrote /p5.txt
cat /p5.txt                       hello p5
```

复位（`esptool --before default-reset --after hard-reset run`）后：

```text
cat /p5.txt                       hello p5            <- persisted
dd if=/p5.bin bs=4096 count=32    pattern verified    <- content intact
df                                used 417792 (2%)    <- littlefs metadata/COW
ls /                              dev/ proc/ bin/ etc/ p5.bin p5.txt ...
```

目录与删除：

```text
mkdir /p5dir                      ok
wfile /p5dir/a.txt alpha          wrote
cat /p5dir/a.txt                  alpha
ls /p5dir                         a.txt
rm /p5dir/a.txt; rmdir /p5dir     ok
```

## 结论与边界

- littlefs 在 SPI flash 上的创建、写入、读取、掉电保持、目录、删除都通过；
  128 KiB 的 `dd` 写入与复位后的读回校验一致。P5 的功能面到此可以认为
  验收通过。
- `fsbench` 报 `128 KiB in 0 ms` 是工具按毫秒计时、读取走 XIP/缓存的结果，
  数字仅供参考，不作为吞吐结论。
- 同一批输出里仍有偶发丢首字节（`ls /` 出现 `de/`、`in/`、`roc/`，
  命令行 `ls /` 回显成 `ls/`）。这是 USJ TX 的丢字节问题，下一步单独处理。
- 本次没有新的构建产物或代码改动，镜像仍是控制台修复的 `040edca` 构建。
