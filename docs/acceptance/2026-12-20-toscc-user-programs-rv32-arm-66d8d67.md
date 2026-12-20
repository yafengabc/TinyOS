# toscc 编译真实 user/ 程序对拍（RV32/ARM，2026-12-20）

```text
commit:            66d8d67
change:            用 toscc 实际编译并运行 user/ 侧程序（新增 scripts/toscc-user.py）：
                   RV32/ARM 各 11 个程序与树内 clang 构建版本对拍；修复编译真实
                   user 程序暴露的问题：跨 TU 原型函数进入静态函数指针表/调用
                   签名、extern 全局声明被误发成零初始化重复定义、RV32 大函数
                   条件分支超 4 KiB 范围（放宽为反转短分支跳过 JAL）、## 拼接
                   丢失前导空白、预定义 __VERSION__
baseline:           45495d1
target/config:     rv32/arm 的 configs/*-rir.conf；用户程序用 toscc -target
                   rv32/arm 编译到 .tos，再经 tos build 打包 QEMU 镜像
board/port/image:  QEMU rv32 / arm（无硬件路径改动，不需要烧录）
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4；QEMU 11.1.3；
                   python 3.14.9
host:              Windows 11 / PowerShell
T0:                PASS：go build/vet/test ./...；goc32 build/vet/test ./...；
                   internal/{common,ir,native32} go vet/test ./...；
                   scripts/toscc-regress.py 11/11；
                   scripts/toscc-diff.py --arch all（RV32 29 样例 87 对；
                   ARM 29 样例 58 对）全 PASS
T1:                PASS：go run ./cmd/tos build all（21/21 目标）
T2:                NOT RUN（未重跑完整 smoke/expect/soak；user 侧 QEMU
                   smoke 见下，diff 内单文件循环 PASS）
T3:                NOT RUN（无硬件路径改动；0.9.1 实机验收见 15b8c37 卡）
T4:                NOT RUN（无硬件路径改动；10 分钟 soak 见 15b8c37 卡）
logs:              build/toscc-user/{rv32,arm}.log 本地保留，不入库
```

## 真实 user 程序运行对拍

```text
python scripts/toscc-user.py --keep-log
rv32: PASS 11 files (hello hello_printf ls help reloc rselftest wheap
           prot sleep fsbench tools)
arm:  PASS 11 files (同一列表)
精确比较: ls /、ls -l /、help、reloc、rselftest、wheap、prot、sleep abc
规范化比较: hello/hello_printf（忽略 pid/uptime/argv[0]）
校验比较: fsbench readme.txt（相同 4 KiB 与 sum 校验）
tools 覆盖 /bin/tools 后验证 applets 列表、echo、head、wc
```

编译覆盖调查（toscc 目标 rv32）：

- `user/*.c` 53 个顶层程序中 51 个成功编译；失败仅：
  `floattest.c`（浮点指令/运行时未支持）、`mbench.c`（64 位有符号除法未支持）。
- 目录程序：`rcc`、`sh`、`tools`、`cpuprobe`、`py` 成功编译；已知限制：
  `csc` 含内联汇编、`rvm` 栈帧 9632 字节超过源码 TOS_STACK(8192)、
  `coremark` 使用 64 位无符号除法、`pvm` 解析器拒绝非类型的 sizeof 常量表达式。
- 其中 `tools`/`py` 修复前分别因 `@G_applets` 原型未识别和
  `@G_py_builtins` extern 声明重复定义失败；`rcc`/`py` 修复前因 RV32 条件
  分支超范围失败，当前均可链接生成 .tos。

本轮修复对应单元测试：

- `goc32/internal/as/as_test.go`：RV32 超范围前/后向条件分支放宽。
- `goc32/internal/common/preprocess_test.go`：`##` 拼接保留空格、`__VERSION__`。
- `goc32/internal/ir/prototypes_test.go`：源文件原型进入函数指针表/跨 TU
  调用签名，extern 全局声明去重。

## 复现命令

```sh
python scripts/toscc-user.py --keep-log
go build ./... && go vet ./... && go test ./... -count=1
(cd goc32 && go build ./... && go vet ./... && go test ./... -count=1)
(cd goc32/internal/common && go vet ./... && go test ./... -count=1)
(cd goc32/internal/ir && go vet ./... && go test ./... -count=1)
(cd goc32/internal/native32 && go vet ./... && go test ./... -count=1)
python scripts/toscc-regress.py --keep-log
python scripts/toscc-diff.py --arch all --keep-log --verbose
go run ./cmd/tos build all
```
