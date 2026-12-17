# 控制台常用操作修复：shell 与工具（2fde096）2026-12-17

```text
commit:            2fde096
change:            按 Linux 用户常见操作在 C3 控制台实测后修复：
                   kernel/ramdisk.c：create_locked() 打开后立即 lfs_file_sync()，
                   使 shell `>` 真正截断已有文件；shell 支持 `>>` 追加和最多
                   8 段管道 A|B|C；提示符剥离只认以 / 开头的 cwd 提示符。
                   工具：cat 支持 stdin/多文件；ls 支持多目标、-l/-a/-la、
                   恢复 cwd、仅 /bin 显示 applet 别名；wc 增加 -l/-w/-c；
                   head/tail 支持 -N/-nN；echo -n；rm -f/--；grep 无匹配返回 1；
                   help 与 docs/SHELL-GUIDE.md 同步。
baseline:          5793e78（C3 accept 43/43；控制台实测复现的问题见下）
target/config:     esp32c3-generic 默认镜像；build all 20 目标；QEMU rv32/rv32smp/arm
board/port/image:  ESP32-C3-MINI-1 双口板；UART0 CH343 COM4（115200）；
                   build/kernel-esp32c3-generic.elf / tinyos-esp32c3-generic-full.bin
toolchain:         go 1.27.x / clang 23.1.x / python 3.14 / QEMU / esptool
host:              Windows 11 / PowerShell
T0:                PASS（go build/vet/test；pinned PASS）
T1:                PASS（build all 20/20）
T2:                PASS（smoke rv32/rv32smp/arm 3/3；arm/rv32 -expect 2/2；
                   soak --cycles 3 3/3；emutest EMU TEST OK）
T3:                PASS（C3 UART0 accept.py 43/43；控制台手工回归覆盖下列问题）
T4:                NOT RUN（本轮为 shell/工具修复，未跑长稳）
logs:              build/testlogs/shellfix-build.log、shellfix-vet.log、
                   shellfix-gotest.log、shellfix-buildall.log、
                   shellfix-smoke-{rv32,rv32smp,arm}.log、
                   shellfix-expect-{arm,rv32}.log、shellfix-soak3.log、
                   shellfix-emutest.log、shellfix-build-final.log、
                   shellfix-flash-final.log、shellfix-accept-final.log、
                   shellfix-console-final.log（原始日志本地，不入库）
```

## 控制台实测发现的问题与修复

```text
1. echo 12345 > /t; echo a > /t; cat /t
   before: a + 345（旧尾部残留，6 bytes）
   after:  a（2 bytes）
   修复：create_locked() 在 opencfg O_TRUNC 后立即 lfs_file_sync() 提交截断，
   否则 shell create()+dup2() 克隆出的句柄重新打开路径时看到旧文件大小。

2. echo second >> /app
   before: sh: cannot write to > /app
   after:  追加成功；文件不存在时创建
   修复：shell 识别 `>>`，open() 后 lseek(SEEK_END)，缺失时 create()。

3. ls /bin | grep a | wc -l / echo a | cat | wc
   before: 多级管道把 "|" 和后续命令当成参数
   after:  正确执行（最多 8 段）；shell 逐段接线并关闭自身句柄。

4. echo tos> /strip
   before: 提示符剥离误吃前两个词，去执行 /strip
   after:  正常写入内容 "tos"；/tests tos> pwd 的粘贴提示符仍可剥离。

5. echo hi | cat; cat /a /b
   before: usage: cat <file> / 只读第一个文件
   after:  stdin 管道与多文件按顺序输出，缺失文件报错后继续。

6. ls /tests/cover.c /tests/state.c; ls /missing /tests; ls -la /tests
   before: 多参数只生效最后一个；-a/-la 报 unknown option；
           任意目录有 tools 文件时会误打印 /bin applet 别名
   after:  多目标按顺序输出、逐项报错、多目录带标题、cwd 恢复；
           -l/-a/-la 可用；只有 /bin 才追加 applet 别名。

7. wc -l file; wc -lw file; wc -c file; ls /tests | wc -l
   before: wc 把 -l/-w/-c 当成文件名
   after:  选项及组合生效，多文件仍输出 total。

8. head -2 file; head -n2 file; tail -2 file
   before: 被当成文件名
   after:  与 -n N 等价。

9. echo -n hi; run echo -n xx
   before: 打印 "-n hi"
   after:  不输出末尾换行（内建 echo、$(...) 捕获和 tools echo 均支持）。

10. rm -f /missing; echo $?
    before: 报 cannot remove 并返回失败
    after:  忽略缺失并返回 0。

11. echo foo | grep bar; echo $?
    before: 0
    after:  1（有匹配为 0，打开/读错误为 1）。
```

## 执行的命令

```sh
go build ./...
go vet ./...
go run ./cmd/tos build -target rv32
go test ./... -count=1
go run ./cmd/tos build all

go run ./cmd/tostest smoke -target <rv32|rv32smp|arm> \
  -commands "ps, ls /bin | wc, cat /proc/execfmt, piperace, prot stack, deep 3, rselftest" \
  -commandwait-ms 15000
go run ./cmd/tostest smoke -target arm  -commands "prot stack, echo after" -expect MemManage
go run ./cmd/tostest smoke -target rv32 -commands "prot stack, echo after" -expect "store access fault"
python scripts/soak.py --cycles 3 --targets rv32,rv32smp,arm
go run ./cmd/tostest emutest

go run ./cmd/tos build -target esp32c3-generic
python scripts/esp-c3/flash.py --full -p COM4
python scripts/esp-c3/accept.py -p COM4
# 串口控制台逐条执行上面的手工回归命令
```

## 没跑 / 说明

- 只接 C3（COM4 UART0）；Pico 2 / ESP32-P4 / RP2040 / ATK 的板级 T3/T4 为
  `NOT RUN`（T1 已构建全部 20 个目标）。
- T4 长稳 `NOT RUN`；`go test` 既有环境 skip 不变。
- C3 手工回归留下的临时文件已用 `rm -f` 清理，根目录恢复为默认镜像状态。
