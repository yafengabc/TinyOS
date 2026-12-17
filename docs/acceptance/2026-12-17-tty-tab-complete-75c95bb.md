# tty 极简 TAB 路径补全（75c95bb）2026-12-17

```text
commit:            75c95bb（随附 docs/SHELL-GUIDE.md 与 help 更新）
change:            控制台 tty 行编辑的 TAB 从固定插空格改为极简路径补全：
                   光标前最后一个词按路径补全，唯一匹配才补全，目录补 '/'；
                   支持绝对路径、当前目录相对路径和 /dev /proc 虚拟项；
                   无匹配、多匹配、含引号/反斜杠时保持旧行为插入空格。
                   新增 process_console_cwd()、ramdisk_tab_complete()（trylock +
                   littlefs 回调和 tty_poll 重入保护）；x86 内核扇区预算
                   206 -> 212（LFS LBA 207 -> 213）以容纳内核增长。
baseline:          f5ad54c（TAB 固定插空格）
target/config:     esp32c3-generic 默认镜像；build all 20 目标；QEMU rv32/rv32smp/arm/x86
board/port/image:  ESP32-C3-MINI-1 双口板 COM4 CH343 UART0；
                   build/kernel-esp32c3-generic.elf / tinyos-esp32c3-generic-full.bin
host:              Windows 11 / PowerShell
T0:                PASS（go build/vet/test；pinned PASS）
T1:                PASS（build all 20/20；x86 新预算通过 layout 校验）
T2:                PASS（smoke rv32/rv32smp/arm/x86 4/4；soak --cycles 3 3/3；
                   emutest EMU TEST OK）
T3:                PASS（C3 accept.py 43/43；串口 TAB 实测见下）
T4:                NOT RUN（本轮为行编辑/补全路径）
logs:              build/testlogs/tab-build-c3.log、tab-buildall2.log、
                   tab-gotest2.log、tab-smoke-{rv32,rv32smp,arm,x86}.log、
                   tab-soak3.log、tab-emutest.log、tab-build-c3-final.log、
                   tab-flash-c3.log、tab-accept-c3.log、tab-console.log、
                   tab-console2.log、tab-buildall-final.log
```

## C3 串口实测

```text
cd /te<TAB>          -> cd /tests/            （目录自动补 '/'）
cd /; head -1 /tests/ar<TAB>
                     -> head -1 /tests/args.c
cd /tests; head -1 args<TAB>
                     -> head -1 args.c        （相对当前目录）
cat /proc/upt<TAB>   -> cat /proc/uptime      （/proc 虚拟项）
ls /dev/gp<TAB>      -> ls /dev/gpio          （/dev 虚拟项）
ls /bin/h<TAB>       -> ls /bin/h             （多匹配，插入空格，保持旧行为）
head -1 /tests/cov<TAB>
                     -> head -1 /tests/cov    （cover.c/cover.rir 多匹配）
```

## 注意与限制

- 极简版不解析引号/反斜杠/通配符，词中出现 `'`、`"`、`\` 时退化为插入空格。
- 仅在光标位于当前词末尾时补全；光标在词中时插入空格。
- 无匹配或多匹配时不打印候选列表、不做公共前缀扩展，直接插入空格。
- 路径长度沿用 TOS_PATH_MAX（63 字节）；`./`、`../` 未做规范化。
- 本轮只接 C3；Pico 2 / P4 / RP2040 / ATK 板级 T3 与 T4 为 `NOT RUN`。
