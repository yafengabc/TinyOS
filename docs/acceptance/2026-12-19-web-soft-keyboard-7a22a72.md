# 移动端软键盘输入：隐藏捕获字段（2026-12-19）

```text
commit:            7a22a72
change:            保留无可见输入框的 PuTTY 终端；增加 1x1 透明隐藏 textarea
                   (kbd-capture)：触屏(pointer: coarse)点击终端时在点击手势内
                   focus 它尝试唤起系统软键盘；input/composition/beforeinput
                   事件转发到 UART，桌面仍走 keydown；页面加载不主动弹键盘
baseline:          4437015
target/config:     web（静态站点）；无固件/构建脚本/Go 改动
board/port/image:  本机 http://127.0.0.1:8765/ + GitHub Pages
                   https://yafengabc.github.io/TinyOS/；Chromium 桌面
toolchain:         go 1.27.3 windows/amd64；python 3.14.9
host:              Windows 11 / PowerShell
T0:                PASS（沿用：本提交仅 web 前端）
T1:                NOT RUN
T2:                NOT RUN
T3:                PASS（桌面 Chromium 事件路径）：聚焦 kbd-capture 并派发
                   input("uptime\n") -> 内容清空、TinyOS 执行 uptime 并回显；
                   桌面点击终端重新聚焦 #screen，原逐键输入路径不变；
                   真机 Android/iOS 软键盘弹出 NOT RUN（当前无手机/触屏环境）
T4:                NOT RUN
logs:              本机临时 HTTP + 浏览器 evaluate 实测；无真机日志
```

## 实现要点与浏览器限制

- HTML 中仅新增 `<textarea id="kbd-capture">`，CSS 设 1x1px、透明、
  `pointer-events:none`、固定在视口内；页面没有可见输入框。
- `wantsSoftKeyboard()` 检测 `(pointer: coarse)`；点击终端或快捷按钮后在
  点击事件回调内 `focus()` 隐藏 textarea，满足浏览器“用户手势”要求。
- 桌面键盘仍由 `#screen` 的 `keydown` 处理；隐藏 textarea 的 `keydown` 也
  接同一处理器，软键盘常见的 `Unidentified` key 则通过 `input` 事件读取
  并清空 value；`beforeinput` 映射 `deleteContentBackward` 为 0x7f、
  `insertLineBreak/Paragraph` 为回车；`compositionstart/end` 避免输入法
  组合过程中重复发送。
- **无法在页面加载时“强制”弹出软键盘**：Chrome/Safari 都要求 soft
  keyboard 的 focus 必须发生在用户手势回调内；因此只能做到点击终端即弹，
  做不到自动弹。具体 iOS Safari 对 opacity/尺寸的策略需真机确认（§57）。

## 没做 / 说明

- 真机 Android Chrome / iOS Safari 软键盘弹出与中文输入法组合未跑；
  桌面 Chromium 仅验证事件转发路径。
- 其余行为（字体 16–20px、全屏 edit、无可见输入框）不变。
