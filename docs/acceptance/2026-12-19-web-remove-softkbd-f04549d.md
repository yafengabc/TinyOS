# 移除未起作用的移动端软键盘捕获（2026-12-19）

```text
commit:            f04549d
change:            删除隐藏 textarea#kbd-capture 及 input/composition/
                   beforeinput 事件转发路径；恢复纯 #screen 键盘聚焦；
                   提示与 web/README 改为需要硬件键盘；保留字体 16–20px
                   与 PuTTY 风格全屏终端
baseline:          c44237b
target/config:     web（静态站点）；无固件/构建脚本变更
board/port/image:  本机 http://127.0.0.1:8765/ + GitHub Pages
                   https://yafengabc.github.io/TinyOS/；Chromium
toolchain:         go 1.27.3 windows/amd64；python 3.14.9
host:              Windows 11 / PowerShell
T0:                PASS（沿用 c44237b 的 go build/vet/test；本提交仅前端）
T1:                NOT RUN
T2:                NOT RUN
T3:                PASS（Chromium 本地 + 在线页面）：页面
                   textarea/input/form 数量为 0，activeElement 为 screen；
                   键盘直接输入 `ls /` 输出 dev/ proc/ bin/ etc/ readme.txt
                   tests/（无 .py）；加载后自动聚焦终端；全屏 edit 路径保留
T4:                NOT RUN
logs:              本机临时 HTTP 实测；GitHub Actions run 50449068717
```

## 说明

- 实测真机软键盘兼容无效，按用户要求彻底移除，不再保留不可见 textarea。
- 当前在线页面与默认 C3 镜像同一次部署已包含 `c44237b` 的精简内容：
  `/` 无 `.py` 文件，`/bin` 无 wifi/net 与无屏幕板上的显示工具。
