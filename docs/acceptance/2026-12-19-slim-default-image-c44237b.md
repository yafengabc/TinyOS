# 默认镜像精简：按特性裁剪工具与删除根目录 Python 脚本（2026-12-19）

```text
commit:            c44237b
change:            buildUser 按特性裁剪用户程序：wifiscan/wificonn 需 wifi，
                   net/ping/dhcp/host/http 需 net，fb/screen/splash/lcdconsole
                   需 lcd 外设；删除 files/demo.py、files/pytest.py、
                   files/pytest2.py；同步 help 文案、GUIDE/SHELL-GUIDE 与
                   rp2350 smptest 中的 py demo.py
baseline:          85e6664
target/config:     esp32c3-generic 默认（无 config）；另验证
                   configs/esp32c3-wifi.conf、build all 21 目标
board/port/image:  QEMU rv32/rv32smp/arm；C3 默认镜像通过 rv32emu emutest
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4
host:              Windows 11 / PowerShell
T0:                PASS：go build ./... / go vet ./... /
                   go test ./... -count=1 全绿
T1:                PASS：build all -> all 21 targets built；
                   esp32c3-wifi.conf 重建后仍含 wificonn/wifiscan/net/ping/
                   dhcp/host/http
T2:                PASS：QEMU smoke rv32/rv32smp/arm -> SMOKE TEST OK
                   （rselftest FAIL 为既有基线问题）；emutest ->
                   EMU TEST OK (boot 76 ms, reboot 155 ms, 0 missing)
T3:                NOT RUN（未上板，仅构建/模拟器）
T4:                NOT RUN
logs:              build/testlogs/slim-c3-build.log、slim-t0.txt、
                   slim-t1-all.txt、slim-emutest.log、slim-t2-smoke.txt、
                   slim-web-build.log；原始日志不入库
```

## 结果

```text
默认 esp32c3-generic：
  /bin 52 -> 41 个程序
  移除 wifi/net：dhcp host http net ping wificonn wifiscan
  移除无屏幕板上的显示工具：fb screen splash lcdconsole
  / 下移除：demo.py pytest.py pytest2.py（无 py 解释器）
  fs-stage 总文件 64 -> 50，staged 193,873 B

configs/esp32c3-wifi.conf 回归：
  /bin 仍有 wificonn wifiscan net ping dhcp host http（特性开启不误删）
```

## 执行的命令

```sh
go build ./...
go vet ./...
go test ./... -count=1
go run ./cmd/tos build -target esp32c3-generic
go run ./cmd/tos build all
go run ./cmd/tos build -config configs/esp32c3-wifi.conf
go run ./cmd/tostest emutest
go run ./cmd/tostest smoke -target rv32 -commands "ps, ls /bin | wc, cat /proc/execfmt, piperace, prot stack, deep 3, rselftest" -commandwait-ms 15000
go run ./cmd/tostest smoke -target rv32smp -commands "ps, ls /bin | wc, cat /proc/execfmt, piperace, prot stack, deep 3, rselftest" -commandwait-ms 15000
go run ./cmd/tostest smoke -target arm -commands "ps, ls /bin | wc, cat /proc/execfmt, piperace, prot stack, deep 3, rselftest" -commandwait-ms 15000
python web/build.py
```

## 没做 / 说明

- 真机 T3/T4 未跑；本次只改构建期用户程序选择和静态文件集合。
- 未删除 `user/py/` 源码（保留为解释器实现记录），只移除镜像中的
  `/demo.py`、`/pytest.py`、`/pytest2.py` 且默认 `py` 仍被排除。
