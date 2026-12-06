# P4 控制台：回退 1ca66de 的 mret 等级修改（2026-12-06）

```text
commit:            040edca
change:            arch/rv32/start.S: revert the mcause[31]/CLIC-level hunk of 1ca66de
baseline:          4868021 (contains the regression)
target/config:     esp32p4-generic (default config); T0/T1 all targets; T2 QEMU rv32 + rv32smp
board/port/image:  ESP32-P4 devkit; USB-Serial/JTAG COM9; build/tinyos-esp32p4-generic.bin at 0x2000
toolchain:         go 1.27.3, clang 23.1.4, qemu 11.1.3, python 3.14.9
host:              Windows (MSYS2 UCRT64), PowerShell
T0:                PASS (go build, go vet, rv32 build, go test -count=1, toscc hello.tos);
                   gofmt reports only files this change does not touch
T1:                PASS (19/19 targets, go run ./cmd/tos build all)
T2:                PASS (rv32, rv32smp smoke: ps / ls | wc / execfmt / piperace 64 KiB /
                   prot stack / deep 3 / rselftest; both "SMOKE TEST OK")
                   rselftest prints FAIL on both, also on 4868021 without this change
T3:                PASS on esp32p4-generic for echo/sleep/cat/help and a littlefs write;
                   piperace 1 1 and 2 8 still stop after "spawn p0" (pre-existing, OPEN-ITEMS 39/40)
T4:                NOT RUN (not a scheduler/kernel-generation change; no soak)
logs:              build/t0.log (local, not committed)
```

## 执行的命令与结果

```sh
# T0
go build ./...                                                  # rc=0
go vet ./...                                                    # rc=0
go run ./cmd/tos build -target rv32                             # rc=0
go test ./... -count=1                                          # rc=0 (tostest/internal)
(cd goc32 && go run . ../user/hello.c -o ../build/toscc-hello.tos)  # hello.tos produced
git ls-files '*.go' | gofmt -l                                  # pre-existing list only

# T1
go run ./cmd/tos build all                                      # all 19 targets built, rc=0

# T2
go run ./cmd/tostest smoke -target rv32    -commands "..."      # SMOKE TEST OK
go run ./cmd/tostest smoke -target rv32smp -commands "..."      # SMOKE TEST OK

# T3 (P4, COM9)
esptool --port COM9 --before default-reset --after hard-reset \
  write-flash 0x2000 build/tinyos-esp32p4-generic.bin           # flashed
```

P4 串口实测（同一启动内连续发送）：

```text
echo hi            -> hi + tos>
sleep 500          -> tos>（按时唤醒）
echo after         -> after + tos>
cat /proc/uptime   -> 4.388 + tos>
echo zzz > /zzz    -> tos>
cat /zzz           -> zzz + tos>
help               -> 完整 2 KiB 文本 + tos>
```

## 结论与边界

- 回归来自 `1ca66de`（二分：`5fe8f2b` 通过，`1ca66de` 首次失败，其父提交通过）。
- 回退只删该提交在 `start.S` 的 hunk；`piperace` 停在 `spawn p0` 是既有未决项，
  不是回退引入（`1ca66de^` 与 `4868021` 上都能复现相同行为）。
- T2 的 `rselftest: FAIL` 在未改动的 `4868021` 上同样复现，已记入
  `docs/OPEN-ITEMS.md` §40 补充。
- T3 只跑了 P4；RP2350、RP2040、C3 真机本次 `NOT RUN`（改动是回退到这些
  RV32 端口长期运行的旧代码，且 T1/T2 覆盖构建与 QEMU）。
