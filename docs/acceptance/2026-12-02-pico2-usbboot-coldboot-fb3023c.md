# 2026-12-02 Pico 2 冷启动 `/proc/usbboot` —— issue #71

- issue: [#71](https://github.com/yafengabc/TinyOS/issues/71)（属于 #57 伞）
- commit: `fb3023c`
- 板: Raspberry Pi Pico 2（RP2350, Cortex-M33 ×2），CDC serial `62BD11016CFF484E`
- 端口: CDC = COM27、UART0 = COM32
- 镜像: `build/pico2-fb3023c/tinyos-rpi-pico2-smp.uf2` =
  `175a8b63d81939885bf8057d842690a30dae2ad3b9727e33fec0d8a122e3f9ce`
- 原始日志: `build/pico2-fb3023c/coldboot.log`

## 1. 要回答的问题

`usb_cdc_init()` 里 200 ms 的 D+ 掉电重连是给"刷完 UF2 后 ROM 的 MSC 节点还活着"准备的。
已有两组数据（BOOTSEL 后首启、ROM 暖重启）**逐字节相同**，判据分不开，所以倾向"不做"。
只差第三组：人工拔电冷启动。若冷启动也读 `usbctrl_released=1`，这条优化直接关掉。

## 2. 方法

脚本 `build/coldboot.py`：按 CDC 序列号轮询，等设备消失（断电）再出现（上电），
出现后 0.6 s 连上，依次发 `cat /proc/usbboot` 与 `uptime`。等价于 issue 里的

```sh
python scripts/rp2350/serial_console.py <uart-port> "cat /proc/usbboot" "uptime"
```

区别只在于自动检测断电时刻、且采样走 CDC。**每次都是真的拔掉 USB 电源线，
等 5 s 再插上**，没有按 RUN/RESET。

## 3. 三次冷启动原文

```text
round 1  CDC back 7.13 s after it went away   uptime 2.132 s
round 2  CDC back 5.95 s after it went away   uptime 2.124 s
round 3  CDC back 6.71 s after it went away   uptime 2.091 s

usbboot
  resets_at_entry  097db93f  usbctrl_released=1
  sie pre-tud_init 00000005  sie_ctrl=20010000
  sie after pads   00000005  after retrigger=00010005
  dplus drop       ran (200 ms)  sie while down=00000001
  lock timeouts    0  ungated=0
  console tx       dropped=0  handed=484
```

三次逐字节相同。

## 4. 与已有两组对照

| 场景 | `resets_at_entry` | `usbctrl_released` | `sie pre-tud_init` |
|---|---|---|---|
| ① BOOTSEL 刷机后首启（2026-11-20） | `087db93f` | 1 | `00000005` |
| ② ROM `reboot` 暖重启（2026-11-20） | `087db93f` | 1 | `00000005` |
| ③ **人工拔电冷启动（本次 ×3）** | `097db93f` | **1** | `00000005` |

`resets_at_entry` 只差 bit 24（`0x01000000`），USBCTRL 那一位（RP2350 bit 28）在三种
场景下都是"已被 ROM 放开"。`usbctrl_released` 与 `sie pre-tud_init` 三组完全一样。

## 5. 判读

按 issue 的判据：

> 如果冷启动也读到 `usbctrl_released=1`：**这条优化不做**，把结论写进
> `docs/OPEN-ITEMS.md` §5b 第 3 条并关闭本 issue（不改代码）。

三次冷启动全部是 `usbctrl_released=1`，所以：

- **不做**"只在需要时做 D+ 掉电重连"这条优化，`usb_delay_ms(200)` + 5 保留原样；
- 判据 `usbctrl_released` 对冷/暖/刷机三种场景没有区分度，本来就不可能拿它做条件；
- 代价只是每次启动多 205 ms，不影响正确性。

顺带确认：冷启动时 `dplus drop ran (200 ms)`，说明这段在当前实现里确实每次都跑；
`lock timeouts 0`、`console tx dropped 0`。

## 6. 结论

本条结论：**保留现状，不做优化**。#71 关闭，不产生实现 issue。
`docs/OPEN-ITEMS.md` §5b 第 3 条与 #57 的 D 表已同步更新。
