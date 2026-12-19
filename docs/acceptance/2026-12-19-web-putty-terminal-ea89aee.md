# 浏览器 demo：去掉输入框，PuTTY 风格终端（2026-12-19）

```text
commit:            ea89aee
change:            删除终端下方的输入框/form；页面只保留终端本身，点击终端
                   或页面空白处重新聚焦键盘，快捷键与字符直接发送到 UART；
                   光标加闪烁样式；快捷按钮发送整行命令后自动把焦点还给终端
baseline:          c0955df
target/config:     web（静态站点）；esp32c3-generic 默认固件，无固件/构建脚本变更
board/port/image:  本机 Python HTTP 服务 + GitHub Pages
                   https://yafengabc.github.io/TinyOS/；Chromium
toolchain:         go 1.27.3 windows/amd64；python 3.14.9
host:              Windows 11 / PowerShell
T0:                PASS：go test ./... -count=1 全绿（仅 web 静态文件改动）
T1:                NOT RUN
T2:                NOT RUN
T3:                PASS（Chromium 端到端）：页面无 input/textarea/form
                   元素；加载完成自动聚焦 #screen；直接按 u p t i m e Enter
                   得到 uptime 输出；点快捷按钮 `edit /demo.txt` 进入全屏编辑
                   且焦点仍在终端；GitHub Pages workflow 重新部署
T4:                NOT RUN
logs:              本地 127.0.0.1:8765 实测（临时服务已停止）；
                   GitHub Actions run 50445535354；原始日志未入库
```

## 验证要点

```text
document.querySelectorAll('input,textarea,form').length === 0
document.activeElement.id === 'screen'
逐键 u p t i m e Enter -> uptime: ... pid=2
quick button edit /demo.txt -> 80x24 编辑器，activeElement 仍为 screen
```

## 没做 / 说明

- 去掉输入框后，终端输入依赖硬件键盘/浏览器键盘事件；移动端软键盘不再
  自动弹出（§57 的移动端范围本来也未实测）。
- 粘贴通过 `paste` 事件接收，Ctrl 组合键在终端聚焦时发送给客户机。
