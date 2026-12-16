# RIR8 工具链同步 + 内核 binfmt（#! / RIR8 magic） 2026-12-16

```text
commit:            7f8df0c
change:            内核新增 binfmt 解释器分发（#! shebang、RIR8 magic -> /bin/rvm）；
                   同步 tinyos-script main（b7cc843）RIR8 csc/rvm/rcc/rir8.h/后端
                   （含 Thumb-1/2 argv native）；sh 不再做 RIR 特判，所有 exec() 走同一机制
baseline:          eed39ec（0.9.0 tag 代码）
target/config:     rv32-rir.conf（QEMU 验证）；默认构建 20 目标（T1）
board/port/image:  ESP32-C3 双口板 UART0 CH340K = COM12（115200）；
                   build/tinyos-esp32c3-generic-full.bin（RIR8 + binfmt 默认镜像）
toolchain:         tinyos-script main b7cc843；go 1.27.x / clang 23.1.x / python 3.14 / QEMU
host:              Windows 11 / PowerShell
T0:                PASS（go build/vet/test；TestPinnedToolchainSources PASS，
                   4 项既有 skip；toscc hello 样例 PASS；gofmt 13 项既有未格式化）
T1:                PASS（build all 20/20）
T2:                PASS（smoke rv32/rv32smp/arm 3/3；arm/rv32 -expect 2/2；
                   soak --cycles 3 3/3；rvm-cover rv32 与 --target arm 均 PASS；
                   QEMU arm thumb2 原生 rcc argv 参数 PASS）
T3:                PASS（C3 UART0 accept.py 43/43；C3 上直接执行 RIR8 带参、
                   #! 脚本带参均正确；QEMU rv32/arm 直接执行与原生 argv 通过）
T4:                NOT RUN（本改动不改变调度器/flash 负载；0.9.0 T4 证据保留）
logs:              build/binfmt-qemu-*.log、build/rvm-cover-binfmt-b7*.log、
                   build/binfmt-b7-arm-native-args.log、
                   build/binfmt-b7-c3-accept.log、build/binfmt-b7-c3-direct.log、
                   build/t1-build-all-binfmt-b7.log、build/t2-*-binfmt-b7.log、
                   build/testlogs/go-test-binfmt-b7.log（原始日志本地，不入库）
```

## 实现

1. **`kernel/binfmt.c` / `kernel/binfmt.h`**：注册式解释器格式表
   - `script`（version 1）：识别文件开头 `#!`，解析解释器路径和行内可选的
     单个参数；首行限制 `BINFMT_LINE_MAX=128`，超长返回 malformed 而不是截断。
   - `rir8`（version 1）：识别 `RIR8` magic，映射到 `/bin/rvm`。
   - `/proc/execfmt` 追加 `binfmt ver note` 段，列出 `script` 与 `rir8`。
2. **`kernel/syscall.c` `do_exec()`**：解析出路径后，沿 binfmt 链把启动重写成
   “解释器 + 可选参数 + 原脚本路径 + 原始 argv[1..]”，最多 4 层嵌套；
   解释器本身是普通用户态程序，由现有 ELF/LZ4TOS 加载器装入任务窗口。
   没有解释器（如关闭 `rir` 的镜像缺 `/bin/rvm`）按显式路径报错；递归成环
   报 `interpreter nesting too deep`；畸形首行报 `malformed interpreter line`。
3. **工具链同步**：从 `../tinyos-script` main（`b7cc843`）复制
   `csc.c`、`rvm.c`、`rcc.c`、`rv32.inc`、`thumb1.inc`、`thumb2.inc` 和
   `rir8.h`（三处），`rvm` 支持 `[-r reps] [-s] [-q] image [args...]`，
   Thumb-1/Thumb-2 `rcc` 后端实现 `argc`/`argv` native。
4. **`user/sh/sh.c` 未加 RIR 特判**：所有 shell/exec 路径都依赖内核 binfmt；
   `files/tests/args.c`、`shebang.sh`、`shebang_arg.sh` 作为测试夹具。
5. **`scripts/rvm-cover.py`** 增加直接执行检查：`/args.rir -l foo bar` 与
   `/tests/shebang.sh`、`/tests/shebang_arg.sh one two`。

## 验证结果

```text
QEMU rv32-rir:
  csc /tests/args.c /ar.rir; ./ar.rir -l foo bar
    arg=-l / arg=foo / arg=bar / argc=4 / LONG
  csc /tests/cover.c /t.rir; ./t.rir
    cover: ok
  /tests/shebang.sh             -> shebang-ok
  /tests/shebang_arg.sh one two -> /tests/shebang_arg.sh one two
  wfile /loop.sh #!/loop.sh; /loop.sh
    exec: '/loop.sh': interpreter nesting too deep
  cat /proc/execfmt -> lz4tos/elf32 之后出现 binfmt/script/rir8 行
  scripts/rvm-cover.py (rv32 & --target arm): cover/state/ready +
    binfmt direct PASS
  QEMU arm: rcc /ar.rir /bin/ar; /bin/ar -l foo bar -> arg=-l/arg=foo/
    arg=bar/argc=4/LONG (Thumb-2 native argv)

ESP32-C3 COM12（RIR8 默认镜像，b7cc843 后端）:
  accept.py 43/43 passed
  csc /tests/args.c /ar.rir; ./ar.rir -l foo bar -> 正确参数输出
  /tests/shebang.sh -> shebang-ok
  /tests/shebang_arg.sh one two -> 正确参数输出
```

## 没跑 / 注意

- Thumb-1 后端的 runtime argv 只在宿主 `tools/test.py` 的 ELF 检查和
  QEMU arm（Thumb-2）原生 argv 上验证；RP2040（Thumb-1 板）本轮没有接板
  复测，仍属 `NOT RUN`。
- 本轮未在 Pico 2 / P4 / RP2040 上重刷镜像（用户当前只接 C3）；T0/T1/T2 与
  C3 UART0、QEMU 覆盖了内核 binfmt 与 RIR8 工具链路径。
- 0.9.0 tag `v0.9.0`（`eed39ec`）保持不变；本提交是其后主线新改动。
