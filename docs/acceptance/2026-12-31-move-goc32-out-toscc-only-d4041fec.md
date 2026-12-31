# 移出 goc32，toscc（rv32c）成为唯一编译器（2026-12-31）

```text
commit:            d4041fec（toolchain: move goc32 out and make rv32c/toscc the only compiler）
change:            把 TinyOS/goc32 移出为独立 GitHub 项目；把 toscc 需要的 as/ld/obj/common/frontend/toolchain 移入 toscc 并改写 import；删除 TinyOS/goc32、syscall 快照测试/脚本；toscc 补齐 ARM/Thumb 的 TinyOS .tos driver、Thumb 汇编缺口和 __arm_* 除法 helper；脚本/CI/文档切到 toscc
baseline:          52996fc3
target/config:     全部 21 个默认目标；toscc 单模块；RV32/Thumb-2/Thumb-1 TinyOS 目标
board/port/image:  host + QEMU（toscc-regress rv32/arm、toscc-user rv32）
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4；QEMU 11.1.3；python 3.14.9
host:              Windows 11 / PowerShell
T0:                PASS：根 go build/vet/test；toscc go build/go test ./...；check_docs；脚本 py_compile
T1:                PASS：go run ./cmd/tos build all 21/21；toscc -target rv32/esp32c3/esp32c6/arm/rpi-pico/rpi-pico2/atk/rp2040 生成 .tos 成功；无 -tos 的 `-o *.tos` 自动找 TinyOS 根成功
T2:                PASS：scripts/toscc-regress.py rv32 8 + arm 3 全部 QEMU 通过；scripts/toscc-user.py --arch rv32 11 files/11 pairs 通过；toscc go test ./... 全 PASS（internal/tinyos size budgets 与 page-fixup 测试按当前布局更新）
T3:                NOT RUN（无硬件路径改动，本轮未刷板）
T4:                NOT RUN
logs:              %TEMP%：toscc_go_test3.log、toscc_regress_final.log、toscc_user_final.log、root_test_final.log、toscc_compile_all2.log（本地，不入库）
notes:             - 独立 goc32 已推送到 https://github.com/yafengabc/goc32 提交 c410d2e，并把 tosfmt 打包为 ./tosfmt，可独立 go build/test。
                   - TinyOS/toscc/go.mod 不再依赖 goc32 或 goc/*；原 goc32 的源码仍以 __goc32_* ABI 符号名和注释形式出现在少量兼容位置，不是依赖。
                   - scripts/toscc-compile-all.py 仍有 user/py/py_obj.c 的 front-end struct member 问题（rv32c 既有），其余顶层程序通过；不作为 CI 门禁。
                   - scripts/bench/compare.py 与 docs/BENCH.md 中 goc32 名称属于历史 benchmark 记录，本轮未改。
```

## 关键命令与结果

```sh
go build ./... && go vet ./... && go test ./... -count=1          # TinyOS root PASS
(cd toscc && go build ./... && go test ./... -count=1)            # PASS
python scripts/toscc-regress.py                                   # ALL TESTS PASS (rv32 8 + arm 3)
python scripts/toscc-user.py --arch rv32                          # ALL TESTS PASS (11 files/11 pairs)
go run ./cmd/tos build all                                        # all 21 targets built
(cd tinyos-script && python tools/check_docs.py)                  # DOC CHECK OK
```

## 没跑的

- T3/T4 实板验收未跑（本轮为编译器和工具链结构调整，板级待 RP2040/P4 接板后一起补）。
- `scripts/toscc-compile-all.py` 的 `user/py/py_obj.c` 前端 struct-member 既有问题未修。
