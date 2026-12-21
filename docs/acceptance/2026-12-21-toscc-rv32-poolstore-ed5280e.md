# toscc 第十一轮：RV32 池槽 DSE + 拷贝原地折叠（QEMU 指令计数，2026-12-21）

```text
commit:            ed5280e（代码）；本卡随后的文档提交
change:            RV32 后端（`goc32/internal/native32`）：
                   - `storeSlot` 给 per-block 池槽 store 打 `# goc32pool`
                     （`layoutSlots` 已用 poolLo/poolHi 界定池范围；池值不跨
                     块、不是 phi 目标、也不会被取地址）。
                   - 新增 `rv32DropPoolStores`：单块反向扫描删死池槽 store。
                     只有**分支目标标签**结束块（合成标签仍贯穿），`call` 不
                     结束块（被调方看不到调用者帧）。补齐 ARM 早有 `armPoolDSE`
                     而 RV32 一直缺失的同一优化。
                   - 新增 `rv32FoldSelfUpdate`：`mv d, s` + `op d, d, ...` 合并为
                     `op d, s, ...`（下一条指令在所有路径上都重定义 d）。
                   - 新增 `poolstore_test.go` 5 个单测（删/保留/跨 call/原地折叠/
                     拷贝仍需保留）。
                   - 同轮**测量后否决**：跨块 load CSE + store→load 转发
                     （`ir_memcse.go`）。IR 指令数下降但 CoreMark 78→94 ms
                     （+20%），已删除，未提交。
baseline:          `2849683`（origin/main）；同一份源码、同一 QEMU、同为 `-O2`。
target/config:     QEMU rv32（virt，rv32imc）与 QEMU arm（mps2-an385）指令计数；
                   T1 全目标构建；T2 smoke rv32/arm。
board/port/image:  无真板（COM10/COM11 本轮都未连接），因此 T3/T4 `NOT RUN`；
                   QEMU 镜像 build/kernel-rv32.elf（virt）、build/kernel-arm.elf。
toolchain:         go 1.27.3 windows/amd64；clang 23.1.8；QEMU 11.1.3；
                   python 3.14.9
host:              Windows 11 / PowerShell 7.6.4
T0:                PASS（goc32 + native32 全绿；`go build ./...`、`go vet ./...`
                   干净）**除一条既有失败**：`TestPinnedToolchainSources` 报
                   `user/rvm/rvm.c` 与 `tinyos-script/src/rvm.c` 漂移。两个文件在
                   `2849683` 上均无本地改动（`git status`/`git diff` 干净），
                   与本轮 goc32 改动无关，见 `docs/OPEN-ITEMS.md` §15。
T1:                PASS：`go run ./cmd/tos build all` -> all 21 targets built。
T2:                PASS：QEMU smoke rv32/arm 均 `SMOKE TEST OK`
                   （rv32 的 `rselftest: FAIL` 是 OPEN-ITEMS §63 记录的既有现象）。
T3:                NOT RUN（无真板）。
T4:                NOT RUN（无真板）。
logs:              本机 build/opt/{cmpool1.txt,t0.txt,bisect.txt}；不入库。
```

## 关键数据

```text
CoreMark 100 迭代，QEMU -icount（1 指令 = 1 ns 虚拟时间，guest ms/1e6 = 指令数）

  rv32: clang 26 ms | toscc 78 -> 76 ms | 3.000x -> 2.923x | 四组 CRC 全等
  arm : clang 24 ms | toscc 60 ms      | 2.500x            | 四组 CRC 全等

静态指令数（同一份真实流水线产物，含内联）
  matrix_mul_matrix  782 -> 734
  core_state_transition 174 -> 167

被否决的改动（ir_memcse）: rv32 CoreMark 78 -> 94 ms（-20%）
```

## 复跑

```powershell
cd D:\projects\TinyOS\goc32; go build -o ..\build\toscc.exe .
cd D:\projects\TinyOS; python build\opt\cm_pair.py --arch rv32 --iters 100
cd D:\projects\TinyOS; python build\opt\cm_pair.py --arch arm  --iters 100
cd D:\projects\TinyOS; python scripts\toscc-behavior.py --arch rv32 --keep-log
```

`cm_pair.py` 把 toscc 版 CoreMark 暂存为 `files.local/bin/cm_tu`，
在同一次 boot 里与镜像自带的 clang 版 `/bin/coremark` 对比并校验 CRC；
结束时恢复 `files.local`。**注意**：中途被杀会让 `files.local/bin` 留下
`tu_*`，随后 `tos build` 会撞 300 KiB littlefs 分区上限——先清空再构建。

