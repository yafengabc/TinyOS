# 浏览器在线体验 demo（ESP32-C3 WASM 模拟器，2026-12-19）

```text
commit:            ca45711
change:            新增 web/ 在线体验 demo：把 RV32EMU-C 的 ESP32-C3 模拟核心
                   编成 wasm32-wasip1 reactor，Web Worker 中运行真实
                   kernel-esp32c3-generic.elf + littlefs ramdisk，静态页面提供
                   终端、快捷命令、重置文件系统；新增 GitHub Pages 工作流和
                   README 徽标
baseline:          793fd47
target/config:     web（静态站点）；固件为 esp32c3-generic 默认配置
board/port/image:  本机 Python HTTP 服务 + GitHub Pages
                   https://yafengabc.github.io/TinyOS/；
                   Chromium（OpenCode desktop browser），x86_64 host
toolchain:         go 1.27.3 windows/amd64；clang 23.1.4（本地 MSYS2
                   ucrt64 + wasi-libc）；CI wasi-sdk 25.0；
                   python 3.14.9
host:              Windows 11 / PowerShell
T0:                PASS：go build ./... / go vet ./... /
                   go test ./... -count=1 全绿
T1:                PASS（目标子集）：python web/build.py 构建
                   esp32c3-generic kernel/ramdisk 并生成 emu.wasm；
                   全目标 build all 本轮 NOT RUN
T2:                NOT RUN（未改 TinyOS 内核/arch/用户态）
T3:                PASS（浏览器端到端）：本地与 GitHub Pages 均在
                   Chromium 打开到 `tos>`；help / ls /bin / source etc/demo.sh /
                   wfile+cat / reboot 保留文件 / 重置文件系统清除文件 /
                   csc -> rvm -> rcc -> cover 全链路；速度约 17.8–27.2 MIPS
T4:                NOT RUN
logs:              build/testlogs/web-build.log、web-build-full.log、
                   web-build-final.log；GitHub Actions run 50442700224
                   （Build 1m40s + Deploy 10s，成功）；原始浏览日志未入库
```

## 构建与资源

```text
python web/build.py 输出：
  web/site/assets/emu.wasm       99,840 B
  web/site/assets/kernel.elf     83,840 B
  web/site/assets/ramdisk.bin   524,288 B
  合计 707,968 B（未计 HTTP 压缩；静态站点无需后端）
```

实现要点：

- `web/emu/` 收录 RV32EMU-C 核心（来源 commit `c9248df`），新增
  `elf_load_mem()` 与 `web_emu.c`；无文件/终端依赖，WASI 只需时钟和 fd stub。
- `web/site/worker.js` 单线程 Web Worker 跑 10 ms 时间片，UART TX 环形输出、
  RX 串口速率喂入（16 B/ms），无需 SharedArrayBuffer / COOP / COEP。
- 软重启保留模拟 flash，硬重置恢复初始 ramdisk；“重置文件系统”按钮已实测
  清除新建文件；静态资源全部相对路径，页脚链接源码。
- `.github/workflows/pages.yml`：Ubuntu 24.04 + Go + LLVM + wasi-sdk 25，
  自动构建并 `actions/deploy-pages@v4` 发布；仓库 Pages source 已设为
  GitHub Actions。

## 验证命令

```sh
go build ./...
go vet ./...
go test ./... -count=1
python web/build.py
python -m http.server 8765 --directory web/site
# 浏览器打开 http://127.0.0.1:8765/ 与 https://yafengabc.github.io/TinyOS/
# GitHub Actions: run 50442700224 成功
```

## 没做 / 说明

- 仅实测 Chromium；Firefox / Safari / 移动端触屏未跑（见
  [`docs/OPEN-ITEMS.md` §57](../OPEN-ITEMS.md)）。
- WiFi/BLE 与真实 flash 时序未模拟；`py` 不在默认 C3 镜像的 `/bin` 中，
  快捷按钮只列镜像实际拥有的程序。
- 没有改 TinyOS 内核或用户态，T2/T4 不适用；未上板。
- 生成物 `web/site/assets/{emu.wasm,kernel.elf,ramdisk.bin}` 由
  `web/.gitignore` 忽略，不提交二进制；Pages workflow 构建时重新生成。
