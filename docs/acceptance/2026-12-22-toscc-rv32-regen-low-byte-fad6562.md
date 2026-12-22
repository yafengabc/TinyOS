# toscc RV32 第三十七轮：16 位"高字节复制到低位"压到五条

- **commit**: `fad6562`
- **环境**: 真板 ATK-DNRP2350AM（Hazard3 RV32 ×2 @150 MHz，tick 1 kHz），USB CDC COM26
- **镜像**: `build/opt/bs2.tos`，14504 B（上一版 14540 B）

## 变更

coremark `cmp_idx` 的 layer 0 分支重写节点字：

```c
a->data16 = (a->data16 & 0xff00) | (0x00ff & (a->data16 >> 8));
```

**这不是字节交换**：高字节留在原位并被复制到低半。发射器让两个被 mask 的半值
跨着一次 spill 都活着，于是每个操作数出来 13 条（load、`and`、pool 往返、再 load、
shift、mask、reload、`or`、末尾 16 位 mask），一次 layer-0 比较两个操作数共 26 条。

`rv32RegenLowByteIdiom`（开关 `TOSCC_NO_REGENLOW`）把窗口整体替换为 5 条：

```
lhu  A, (S)
srli C, A, 8
andi A, A, -256
or   A, A, C
sh   A, (S)
```

`sh` 只写 16 位，两半不会串，末尾 `& 0xFFFF` 无事可做；`0xFF00` 掩码折进 12 位
`andi`。`cmp_idx` 43 → 29 行。

## 真板结果

| 指标 | 上一版 `cr1` | 本轮 `bs2` | 变化 |
|---|---|---|---|
| CoreMark 2000 迭代 ticks | 6163 | **6102 / 6103** | −60（−1.0%） |
| CRC | e9f5,e714,1fd7,8e3a,4983 | 同左 | 无变化 |
| 镜像 | 14540 B | 14504 B | −36 B |

与 clang -O2（4495）1.37× → **1.36×**。

**被板子抓到的错误**：第一版按"字节交换"实现（`srli` + `slli 8` + `or`），
上板得到 2155 ticks、CRC `e9f5,74de,...,3142` —— 快得离谱正是因为数据错了
（list 内容变，find 提前退出）。改成 `andi -256` 后 CRC 逐字回位。教训：这类
"看似 swap 实则复制"的 idiom 必须用能覆盖语义的判据验证，不能只看指令数。

## 层级

- T0 **PASS**：`native32` 全包 `go test -count=1` PASS（新增
  `TestRegenLowByteIdiom` 逐条比对替换结果、`TestRegenLowByteNeedsSpillPool`
  无 pool 标记时不改写、`TestRegenLowByteIsNotASwap` 穷举 65536 值区分复制与交换）；
  根仓 `go build ./...` / `go vet ./...` PASS。
- T3 真板 **PASS**：上表，两次运行 CRC 一致。
- T1 / T2 / T4 / RP2040 行 / `toscc-behavior` rv32 全表 / `toscc-diff` /
  ARM 真板：**NOT RUN**。

## 复现

```
cd goc32 && go build -o ..\build\toscc.exe .
cd .. && .\build\toscc.exe -target rv32 -no-rvc -tos . -o build\opt\bs2.tos user\coremark
tools\tosput\tosput.exe COM26 build\opt\bs2.tos /bin/bs2
python %TEMP%\runline.py "bs2 2000" 100      # 跑两遍，取第二遍
```

## 分项（`%TEMP%\cmQ`，N=2000，真板）

| 段 | clang -O2 | 上一轮（`cr1`） | 本轮（`bs2`） |
|---|---|---|---|
| list（整段，2000×2 次 core_bench_list） | 4669 | 6163 | 6104 |
| `core_bench_state` | 347 | 484 | 484 |
| `core_bench_matrix` | 395 | 506 | 506 |
| `core_init_state` | 87 | 123 | 123 |
| `core_list_init` | 87 | 199 | 168 |

`core_list_init` 一并受益 31 ms（`copy_info`/插入路径里同类 16 位重写）。
