# 浏览器终端默认字体放大（2026-12-19）

```text
commit:            5c03719
change:            fitTerminalFont 默认字号上限 14px -> 20px、下限 7px -> 16px
                   （按终端宽度在 16–20px 间缩放）；终端行高 1.45 -> 1.38；
                   响应式断点 920px -> 1100px，让侧栏在窄窗口下移到终端下方，
                   使 80 列终端保持可读字号；去掉终端 max-height 截断
baseline:          59247b2
target/config:     web（静态站点）；无固件/构建脚本变更
board/port/image:  本机 http://127.0.0.1:8765/ + GitHub Pages
                   https://yafengabc.github.io/TinyOS/；Chromium 视口 1000px
toolchain:         go 1.27.3 windows/amd64；python 3.14.9
host:              Windows 11 / PowerShell
T0:                PASS（沿用：本次仅前端字体/样式，无 Go/C 改动）
T1:                NOT RUN
T2:                NOT RUN
T3:                PASS（Chromium）：1000px 视口计算字号 **19.24px**（旧公式在
                   同宽度侧栏并排时仅约 12px）；80 列宽 959px 恰好等于终端
                   可视宽度，无横向溢出；24 行完整显示（高 659px）；
                   GitHub Pages 重新部署
T4:                NOT RUN
logs:              本机临时 HTTP 实测；GitHub Actions run 50447593682
```

## 关键数据

```text
修复前：@media(max-width:920px) 以上侧栏并排，1000px 窗口终端约 594px 宽
        -> 字号公式约 11.7px（旧下限 7px / 上限 14px）
修复后：1000px 窗口侧栏下移，终端宽 959px，font-size = 19.24px
        scrollWidth == clientWidth == 959，24 行高 659px
公式：min(20, max(16, (clientWidth - 28) / (80 * 0.605))) px
```

## 说明

- 仅改 `web/site/app.js`、`web/site/style.css`、`web/README.md`；没有改
  TinyOS 内核、固件、WASM 或构建流程。
- 窄窗口/移动端保持最小 16px 并允许横向滚动，不再缩到 7px 难以阅读。
