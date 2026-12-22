# toscc RV32 第三十九轮：删掉折叠遗留的死常量

- **commit**: `a400fca`
- **环境**: 真板 ATK-DNRP2350AM（Hazard3 RV32 ×2 @150 MHz，tick 1 kHz），USB CDC COM26
- **镜像**: `build/opt/li1.tos`，14468 B（上一版 14472 B），SHA1 与实测镜像 `db7.tos` 完全一致

## 变更

`calc_func` 的缓存返回路径上是

```
andi a0, s3, 127
li   a5, 65535
j    .Lret_calc_func
```

那个 65535 是两轮前把 `and` 折进窄存储后剩下的孤儿，每次缓存命中白付一条指令。

判断"这个常量死了"本身是难点：下一条指令没提到寄存器，不等于它已死。`ecall`
读 a0-a7，`call` 读它的参数，尾跳 `j tos_sys1` 读的正是桩函数刚放进 a0 的调用号。
因此扫描只跨越**寄存器用途被完整建模**的指令，其余一律当屏障；`j` 会跟到它命名的
标号里继续看；`ret` 按"读 a0/a1"处理。

第一版没有这些约束，把 `syscall.s` 里 150 多条 syscall 号（`li a0, 57` 之类）
全删了，上板即挂死、只剩回显。`TestDropDeadLiKeepsTailJumpArgument` 就是那次事故。

## 真板结果

| 镜像 | 内容 | ticks（两遍） |
|---|---|---|
| `fw3` | 上一轮基线 | 5997 / 5997 |
| `db5` | 死常量 + 取位折叠 | 6015 / 6015 |
| `db6` | 只有取位折叠 | 6022 / 6022 |
| **`db7` = `li1`** | **只有死常量** | **5993 / 5993、5994** |

CRC `e9f5,e714,1fd7,8e3a,4983` 全程不变。对 clang -O2（4495）1.33×。

## 被否决的一项

`srai r,x,k` + `andi r,r,1` + 分支 → `andi r,x,1<<k` + 分支：语义正确（`andi` 12 位
立即数限制 k ≤ 10，且要求寄存器在分支两侧都已死），指令少一条，但真板 6022，比
基线慢 25 ticks。与第三十八轮 `li 65535`+`and` 折叠同样属于删除后热循环位移的布局
效应。**不进主干，函数与测试一并删除。**

## 层级

- T0 **PASS**：`native32` 全包 `go test -count=1` 与 `go vet` PASS（新增 7 例：孤儿常量、
  活常量保留、标号处停下、跨分支仍活、尾跳参数、跟随跳转、返回值）；`goc32` 全模块
  `go test` PASS；根仓 `go build ./...` / `go vet ./...` PASS。
- T3 真板 **PASS**：上表，每版两遍，取第二遍。
- T1 / T2 / T4 / RP2040 行 / `toscc-behavior` rv32 全表 / `toscc-diff` / ARM 真板：
  **NOT RUN**。

## 复现

```
cd goc32 && go build -o ..\build\toscc.exe .
cd .. && .\build\toscc.exe -target rv32 -no-rvc -tos . -o build\opt\li1.tos user\coremark
tools\tosput\tosput.exe COM26 build\opt\li1.tos /bin/li1
python %TEMP%\runline.py "li1 2000" 100      # 跑两遍，取第二遍
```

开关 `TOSCC_NO_DEADLI`；`TOSCC_DBG_DEADLI` 打印每一处删除，便于二分。

## 事故记录

本轮中途真板被上一版（`db1`，含错误折叠）挂死，只剩 USB CDC 回显，DTR 翻转无效，
需物理重插。教训：任何"删除指令"的 pass 都必须先穷举它跨不过的指令类型。
