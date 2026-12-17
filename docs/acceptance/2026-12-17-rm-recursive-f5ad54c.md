# `rm -r/-rf` 递归删除（f5ad54c）2026-12-17

```text
commit:            f5ad54c（含 docs/SHELL-GUIDE.md 与 help 同步）
change:            shell rm 支持 -r/-R 递归删除目录；-f 仍只忽略不存在的路径；
                   拒绝 "."、".."、"/"；删除后恢复调用者 cwd；help 更新。
baseline:          6eb468f（普通 rm 对当前目录下的 csc 副本已可删除，
                   但 rm -r/-rf 报 unknown option -r）
target/config:     esp32c3-generic 默认镜像；build all 20 目标；QEMU 三架构
board/port/image:  ESP32-C3-MINI-1 双口板 COM4 CH343 UART0；
                   build/kernel-esp32c3-generic.elf
host:              Windows 11 / PowerShell
T0/T1:             PASS（go build/vet/test；build all 20/20）
T2:                PASS（smoke rv32/rv32smp/arm 3/3；emutest EMU TEST OK）
T3:                PASS（C3 accept.py 43/43；控制台 rm 回归见下）
T4:                NOT RUN
logs:              build/testlogs/rmr-build-c3.log、rmr-flash-c3.log、
                   rmr-accept-c3.log、rmr-console.log、rmr-gotest.log、
                   rmr-buildall.log、rmr-smoke-*.log、rmr-emutest.log
```

## 实测

```text
cd /; cp /bin/csc csc; ls csc -> csc; rm csc; ls csc -> cannot access
cd /tests; cp /bin/csc sub/csc; cd sub; rm csc -> 成功；/bin/csc 仍存在
mkdir /d; echo x > /d/f; cp /bin/csc /d/sub/csc; rm -r /d -> 成功，ls /d 报错
mkdir /d/sub; cp /bin/csc /d/sub/csc; rm -rf /d/sub -> 成功
cd /tests; mkdir -p tmpd/sub; cp /bin/csc tmpd/sub/csc; rm -rf tmpd -> 成功
rm -rf /missing -> $?=0；rm -f /missing -> $?=0；rm /missing -> 报错，$?=1
rm -r . -> 拒绝（cannot remove .），$?=1
rm -x file -> unknown option -x，$?=2
```

C3 最终重新 `--full` 刷写恢复默认文件系统并通过 `accept.py` 43/43；其他板级与 T4 `NOT RUN`。
