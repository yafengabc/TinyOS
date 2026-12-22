# toscc RV32 第三十三轮：把热门的数字区间测试提到等式测试之前

- **commit**: `40018ee`
- **环境**: 真板 ATK-DNRP2350AM（Hazard3 RV32 ×2 @150 MHz，tick 1 kHz），USB CDC `2e8a:000a` → COM26
- **镜像**: `build/opt/rg3.tos` = `build/opt/rg4.tos`（SHA256 相同），14124 B（上一版 14105 B）

## 变更

`rv32PromoteRangeTests`（`goc32/internal/native32/rv32_rangetest.go`，开关
`TOSCC_NO_RANGEFIRST`），挂在 `rv32ThreadStateEdges` 之后。

状态机里剩下的 case 体把两个测试排成"等式测试在前、区间测试在后"：

```
.L13: xori a4, s0, 46        # c == '.'
      bnez a4, .L39
.L37: li a2, 5 ...           # '.' 体
.L39: addi a4, s0, -48       # isdigit(c)
      bgeu t0, a4, .L3_st4
```

数字是这条路径上最热的输入，却要先付 `xori + bnez`。把区间测试复制到等式测试
之前，命中的字符直接跳过后面全部内容（等价于把两个互斥测试重排到最热的一支在
前）。只在满足以下条件时应用：等式测试的目标块**只有一个入口**（`rv32BranchTargets == 1`）、
块首就是同一寄存器、同一负偏移的 `addi`、紧随 `bgeu` 且读同一寄存器。

`core_state_transition` 的数字热循环：9 条/字符 → **7 条/字符**
（`lbu / addi / beqz / xori(',') / bnez / addi(-48) / bgeu`）。

一个实现细节值得记：最初要求"区间块紧跟等式测试"，于是永远不命中——`.L37` 的
'.' 体正夹在中间，而它恰好是数字不会执行的块。去掉邻接要求、改为"目标块单入口"
之后命中；另加"前两条已经是同一对指令"的守卫，避免重复插入。

## 真板结果

| 指标 | 变更前 `stt`(c52712a) | 变更后 `rg3`(40018ee) | 变化 |
|---|---|---|---|
| CoreMark 2000 迭代 ticks | 7455 / 7456 | 7374 / 7375 | −81（−1.09%） |
| CRC | e9f5,e714,1fd7,8e3a,4983 | 同左（逐位相同） | 无变化 |

同 boot 两次测量取第二次（7455 → 7374），并回跑上一版镜像取 CRC 对照，
两版 CRC 完全一致。

分项基准（`%TEMP%\cmQ`，N=2000，每段两端各一次 `clock_ms`）：

| 段 | clang -O2 | toscc 本轮 | 上一轮 | 比值 |
|---|---|---|---|---|
| core_bench_state（state） | 347 | 615 | 739 | 1.77×（原 2.13×） |
| core_bench_matrix | 395 | 531 | 531 | 1.34× |
| core_init_state | 87 | 124 | 124 | 1.43× |
| core_list_init | 87 | 200 | 199 | 2.30× |

## 层级

- T0 **PASS**：`goc32` build；`goc32/internal/native32` 全包 `go test -count=1`
  PASS（新增 `TestPromoteRangeTests`、`TestPromoteRangeTestsNeedsSingleEntry`）；
  根仓 `go build ./...`、`go vet ./...`、`go test ./...` 仅既有
  `TestPinnedToolchainSources`（OPEN-ITEMS §15）。
- T3 真板 **PASS**：上表。
- T1（全目标）/ T2（QEMU）/ T4（soak）/ RP2040 行 / `toscc-behavior` rv32 全表 /
  `toscc-diff` / ARM 真板：**NOT RUN**（按本项目真板任务约定）。

## 复现

```
cd goc32 && go build -o ..\build\toscc.exe .
cd .. && .\build\toscc.exe -target rv32 -no-rvc -tos . -o build\opt\rg4.tos user\coremark
tools\tosput\tosput.exe COM26 build\opt\rg4.tos /bin/rg3
python %TEMP%\runline.py "rg3 2000" 60      # 跑两遍，取第二遍
```
