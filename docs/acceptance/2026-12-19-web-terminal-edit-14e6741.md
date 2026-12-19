# 浏览器 demo 全屏终端与 `edit` 支持（2026-12-19）

```text
commit:            14e6741
change:            web demo 从“输出文本 + 整行输入框”升级为 80x24 终端：
                   支持 ANSI CSI 光标定位/清屏/擦行/光标显隐、逐键键盘输入、
                   方向键/Tab/Home/End/Delete/Ctrl 组合键和粘贴；快捷按钮新增
                   `edit /tests/cover.c`、`edit /demo.txt`，保留整行输入框
baseline:          7ea5d38
target/config:     web（静态站点）；固件仍为 esp32c3-generic 默认配置
board/port/image:  本机 Python HTTP 服务 + GitHub Pages
                   https://yafengabc.github.io/TinyOS/；Chromium
toolchain:         go 1.27.3 windows/amd64；python 3.14.9；页面无需额外依赖
host:              Windows 11 / PowerShell
T0:                PASS：go build ./... / go vet ./... /
                   go test ./... -count=1 全绿
T1:                NOT RUN（仅改 web 静态前端，固件与构建脚本未变）
T2:                NOT RUN
T3:                PASS（Chromium 端到端）：点击终端后逐键输入 help、
                   ArrowUp 历史；top -n 1；edit /tests/cover.c 显示 80x24
                   全屏与行号/状态行；edit /demo.txt 输入 hello / world，
                   Ctrl+S 显示 saved，Ctrl+X 退出后 `cat /demo.txt`
                   输出 hello / world；GitHub Pages workflow 重新部署
T4:                NOT RUN
logs:              浏览器实测（本地 127.0.0.1:8765，临时静态服务已停止）；
                   GitHub Actions run 50444785136；原始日志未入库
```

## 关键验证

```text
逐键输入（终端获得焦点）：
  h e l p Enter -> help 输出，提示符回到 tos>
  ArrowUp -> 命令行显示历史命令

全屏编辑：
  点击快捷按钮 edit /tests/cover.c
  -> 第 0 行 "TinyOS edit: /tests/cover.c"，显示源码 1..22 行，
     第 22 行 "line 1/88  col 1"，第 23 行 ^S/^X/^K/^A/^E 帮助
  点击 edit /demo.txt -> 输入两行 hello / world -> Ctrl+S -> 状态 "saved"
  Ctrl+X 退出 -> shell 执行 cat /demo.txt 输出 hello / world

top -n 1 -> 屏幕清屏后从第 0 行输出表头与任务表，提示符恢复
```

## 实现要点

- `web/site/app.js`：24x80 字符网格；CSI `H/f/A/B/C/D/E/F/G/d/J/K/s/u`、
  `?25h/l` 支持；`\r` `\n` `\b` `\t` 处理；行溢出自动换行/滚屏；
  DOM 用文本节点 + 光标 `<span>` 渲染，不拼 innerHTML。
- 终端键盘事件把可打印字符、Enter、Backspace、Tab、Escape、方向键、
  Home/End/Delete、Ctrl 组合键按字节发往 UART；粘贴转换换行。
- `edit` 的 `\x1b[2J`、`\x1b[H`、`\x1b[?25l/h`、`\x1b[r;1H`、`\x1b[K`
  和状态行重绘均在 80x24 网格下验证；整行输入框保留为移动端/快捷输入方式。
- 无新二进制资产：WASM 与固件资产仍由 `web/build.py` / Pages workflow 生成。

## 执行的命令

```sh
go build ./...
go vet ./...
go test ./... -count=1
python -m http.server 8765 --directory web/site
# Chromium 打开本地页面并完成上述输入/编辑/保存/退出验证
git push origin main   # 触发 Deploy browser demo workflow
```

## 没做 / 说明

- T1/T2/T4 不适用（没有改 TinyOS 内核、用户态、板级或构建脚本）。
- Firefox / Safari / 手机触屏与输入法组合输入未验证，见
  [`docs/OPEN-ITEMS.md` §57](../OPEN-ITEMS.md)。
- 终端实现覆盖 TinyOS `edit` / `top` 使用的 CSI 子集；不是完整 xterm/VT100
  兼容层（未实现颜色、滚动区域、鼠标上报、备用屏幕缓冲）。
