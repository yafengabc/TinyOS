# toscc vs clang 差分对拍与编译器差异修复（RV32/ARM，2026-12-20）

```text
commit:            57ab885
change:            新增 tests/toscc_diff/*.c（10 个确定性样例）与
                   scripts/toscc-diff.py，在 QEMU 中逐字比较 toscc 与 clang
                   路径输出；修复对拍发现的 RVC c.lw/c.sw 非零偏移编码错误、
                   ARM pool-DSE 跨内部标签删存储、Thumb-2 GEP 融合活跃区间、
                   ARM/RV32 聚合参数位置与序言两阶段保存、前端 plain char
                   无符号、数组 decay、32 位 ptrdiff、静态全局地址偏移、
                   RV32 64 位 sub 缺失与 peephole base 写安全
baseline:          8bb7f22
target/config:     rv32（-O2/-Oz/-no-rvc）与 arm（-O2/-Oz）；
                   configs/rv32-rir.conf、configs/arm-rir.conf
board/port/image:  QEMU rv32 / arm（无硬件路径改动，不需要烧录）
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4；QEMU 11.1.3；
                   python 3.14.9
host:              Windows 11 / PowerShell
T0:                PASS：go build ./...；go vet ./...；go test ./... -count=1；
                   goc32 go test ./... -count=1；native32 go test ./... -count=1；
                   scripts/toscc-regress.py 11/11（RV32 8 + ARM 3）；
                   scripts/toscc-diff.py --arch all（RV32 10 样例 50 产物
                   30 对；ARM 10 样例 40 产物 20 对）全部 PASS
T1:                NOT RUN（未重跑全目标构建；上卡 15b8c37 已覆盖 21 目标）
T2:                NOT RUN（未重跑完整 smoke/soak；diff 内 QEMU rv32/arm
                   单文件循环 PASS）
T3:                NOT RUN（无硬件路径改动；实机验收见 15b8c37 卡）
T4:                NOT RUN（无硬件路径改动；10 分钟 soak 见 15b8c37 卡）
logs:              build/toscc-diff/{rv32,arm}.log 本地保留，不入库
```

## 对拍结果

```text
rv32: 10 samples, 50 artifacts, 30 pairs PASS
  toscc -O2 == clang -O2; toscc -Oz == clang -Oz; toscc -no-rvc == clang -O2
arm:  10 samples, 40 artifacts, 20 pairs PASS
  toscc -O2 == clang -O2; toscc -Oz == clang -Oz
samples: abi arith bits control funcs globals opt_edge pointers strings structs
```

对拍中定位并修复的差异类别：

- RVC `c.lw`/`c.sw` 非零偏移立即数被重复右移，大结构体拷贝值错位。
- ARM `armPoolDSE` 把 inline `icmp` 生成的标签当成块边界，丢弃跨标签仍会被读的槽存储。
- Thumb-2 GEP 融合把基址/下标读取推迟到 load/store；槽分配与 r2 分配未延长其活跃区间。
- RV32/ARM 聚合参数位置在调用方与 callee 不一致；callee 序言先加载栈参数并在保存
  寄存器参数前覆盖了入参寄存器。
- 前端/IR：plain char 改为无符号、数组在二元/解引用处 decay、32 位指针差、
  `&global[i]`/`&global.field` 静态初始化偏移、64 位 `sub`、peephole base 写保护。

## 复现命令

```sh
go build ./...
go vet ./...
go test ./... -count=1
(cd goc32 && go test ./... -count=1)
(cd goc32/internal/native32 && go test ./... -count=1)
python scripts/toscc-regress.py --keep-log
python scripts/toscc-diff.py --arch all --keep-log --verbose
```
