# user/kthread.c → user/thread.c（2026-12-01）

```text
commit:            7ac7d0e
change:            用户侧线程库文件改名 kthread.c → thread.c（内部 kstart/KT_TRACK/kt 同步改名），
                   API 仍是 lib.h 的 thread_create/join/exit/thread_mutex_*
baseline:          f413b84
target/config:     build all 默认镜像；线程用例用 configs/rv32-kthreads.conf、configs/arm-kthreads.conf
board/port/image:  QEMU rv32 / rv32smp / arm；无板
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4；QEMU 11.1.3
host:              Windows / PowerShell
T0:                PASS — go vet 干净；go test -count=1 ./... 全绿（1 个 zig skip）；
                   goc32 `go test ./...` 全绿
T1:                PASS — go run ./cmd/tos build all → 18/18；
                   C3 kthreads 配置（configs/c3-kthreads.conf）也构建通过
T2:                PASS — smoke rv32/rv32smp/arm（七条命令）+ soak 3/3
T3:                `NOT RUN` — 纯改名，逻辑逐字节不变；真机不在本机
T4:                NOT RUN
```

## 命令与结果

```sh
go vet ./...                                      # 无输出
go test ./... -count=1                            # 全 PASS，1 SKIP（zig not found）
go run ./cmd/tos build all                        # all 18 targets built
go run ./cmd/tostest smoke -target rv32 \
  -commands "ps, ls /bin | wc, cat /proc/execfmt, piperace, prot stack, deep 3, rselftest" \
  -commandwait-ms 4000                            # SMOKE TEST OK（rv32smp / arm 同）
python scripts/soak.py --cycles 3 --targets rv32,rv32smp,arm     # 3/3

# 线程库本身（改名后 thread.c 仍被正确链接）
go run ./cmd/tos build -target rv32 -config configs/rv32-kthreads.conf
go run ./cmd/tostest smoke -target rv32 -commands "kthreadtest" -commandwait-ms 60000
go run ./cmd/tos build -target arm -config configs/arm-kthreads.conf
go run ./cmd/tostest smoke -target arm -commands "kthreadtest" -commandwait-ms 60000
go run ./cmd/tos build -target esp32c3-generic -config configs/c3-kthreads.conf

cd goc32 && go test -count=1 ./...                # 全 PASS
python scripts/mksdk.py --out build/sdk-test --toscc build/toscc.exe
```

## 关键输出

```text
all 18 targets built
SMOKE TEST OK ×3
rv32 PASS / rv32smp PASS / arm PASS（soak 3 cycles）

kthreadtest: ok   concurrent malloc/free keeps every block intact
kthreadtest: all ok (0 failure(s))        # rv32 与 arm 各一次

build/sdk-test/user/ 里是 thread.c（不再是 kthread.c）
```

## 没跑的

- **真机 T3**：`NOT RUN`。改名不改逻辑，`kthreadtest` 在 QEMU 的 rv32（单核）与
  arm（M3）上都 `all ok`；C3/RP 的 kthreads 镜像本轮只验证了构建。
- **T4**：`NOT RUN`，不涉及内存/flash/窗口队列。

## 备注

`user/kthreadtest.c`（测试程序/命令名）与 `[features] kthreads`（内核线程能力，
用户代码里是 `TOS_KTHREADS`）**没有**改：前者是命令名，后者是能力名，与
`thread_*` 的 API 不冲突；要一起改是另一件事。
