# Web demo emulator sources

These C files are the ESP32-C3 / RV32IMC emulator core from
[RV32EMU-C](https://github.com/yafengabc/RV32EMU-C), revision `c9248df`,
vendored here so the browser demo can be built without depending on a local
checkout of that repository.

The upstream files are unchanged except:

- `elf.c` / `rv32.h`: added `elf_load_mem()` so the browser passes ELF bytes
  directly instead of using `fopen`.
- `web_emu.c`: WASI reactor entry points (`emu_boot`, `emu_input`,
  `emu_run_slice`, `emu_reset`, output ring exports).  It reuses the machine
  setup from upstream `main.c` without the CLI, host terminal or file I/O.

`web/site/worker.js` instantiates the resulting `emu.wasm` and provides the
few WASI imports it needs (`clock_time_get` plus harmless `fd_*` stubs).
