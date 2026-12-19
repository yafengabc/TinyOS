/*
 * TinyOS browser demo - Web Worker around the WebAssembly ESP32-C3 emulator.
 *
 * The worker owns the WASM instance and runs it in small wall-clock slices,
 * yielding to the event loop after each slice so keyboard input messages are
 * handled promptly.  Output is drained from the C output ring and posted as
 * UTF-8 strings to the page.  No SharedArrayBuffer / COOP / COEP is needed.
 */
"use strict";

const SLICE_MS = 10;
const INPUT_BUF_SIZE = 8192;

let memory = null;
let ex = null;
let inputPtr = 0;
let decoder = new TextDecoder("utf-8");
let running = false;
let loopTimer = 0;
let lastStatsAt = 0;
let lastInst = 0;
let droppedReported = 0;

function memoryView() {
  return new DataView(memory.buffer);
}

/* Minimal WASI snapshot used by wasi-libc in a reactor module.  The emulator
 * only needs a clock and (for rare host diagnostics) fd stubs; guest UART
 * output goes through emu_out_* instead. */
const wasi = {
  clock_time_get(clockId, precision, outPtr) {
    const ns = BigInt(Math.round(performance.now() * 1e6));
    memoryView().setBigUint64(outPtr, ns, true);
    return 0;
  },
  fd_write(fd, iovsPtr, iovsLen, nwrittenPtr) {
    const dv = memoryView();
    let total = 0;
    for (let i = 0; i < iovsLen; i++) {
      const p = iovsPtr + i * 8;
      total += dv.getUint32(p + 4, true);
    }
    dv.setUint32(nwrittenPtr, total, true);
    return 0;
  },
  fd_fdstat_get(fd, statPtr) {
    const dv = memoryView();
    // struct fdstat: filetype(u8) @0, flags(u16) @2, rights(u64) @8, @16
    dv.setUint8(statPtr, 2 /* character device */);
    dv.setUint16(statPtr + 2, 0, true);
    dv.setBigUint64(statPtr + 8, 0xffffffffffffffffn, true);
    dv.setBigUint64(statPtr + 16, 0xffffffffffffffffn, true);
    return 0;
  },
  fd_close(fd) { return 0; },
  fd_seek(fd, offset, whence, newoffsetPtr) {
    memoryView().setBigUint64(newoffsetPtr, 0n, true);
    return 0;
  },
  fd_prestat_get(fd, bufPtr) { return 8; },      // EBADF: no preopens
  fd_prestat_dir_name(fd, pathPtr, len) { return 8; },
  proc_exit(code) {
    throw new Error("WASI proc_exit(" + code + ")");
  },
};

function post(type, payload) {
  self.postMessage(Object.assign({ type }, payload || {}));
}

function drainOutput() {
  if (!ex) return;
  const len = ex.emu_out_len();
  if (!len) return;
  const ptr = ex.emu_out_ptr();
  const bytes = new Uint8Array(memory.buffer, ptr, len).slice();
  ex.emu_out_clear();
  const text = decoder.decode(bytes, { stream: true });
  if (text) post("output", { text });

  const dropped = ex.emu_out_dropped();
  if (dropped !== droppedReported) {
    const delta = dropped - droppedReported;
    droppedReported = dropped;
    post("warning", { text: "输出过快，丢弃了 " + delta + " 字节" });
  }
}

function sendStats(now) {
  if (!ex) return;
  if (now - lastStatsAt < 500) return;
  const inst = ex.emu_inst_count();
  const dt = now - lastStatsAt;
  const mips = dt > 0 ? (inst - lastInst) / (dt * 1000) : 0;
  lastStatsAt = now;
  lastInst = inst;
  post("stats", { mips, inst });
}

function scheduleLoop(delay) {
  if (!running) return;
  loopTimer = self.setTimeout(loop, delay || 0);
}

function loop() {
  loopTimer = 0;
  if (!running || !ex) return;
  let cont = 1;
  try {
    cont = ex.emu_run_slice(SLICE_MS);
  } catch (e) {
    running = false;
    post("warning", { text: "模拟器异常: " + (e && e.message ? e.message : e) });
    return;
  }
  drainOutput();
  sendStats(performance.now());
  if (!cont) {
    running = false;
    post("halted", { text: "CPU 已停机；可点击“重置文件系统”重新启动。" });
    return;
  }
  scheduleLoop(0);
}

async function fetchAsset(name) {
  const url = new URL("assets/" + name, self.location.href);
  const res = await fetch(url);
  if (!res.ok) throw new Error(`fetch ${name}: HTTP ${res.status}`);
  return await res.arrayBuffer();
}

function allocAndCopy(buf) {
  const ptr = ex.emu_alloc(buf.byteLength);
  if (!ptr) throw new Error("emu_alloc failed");
  new Uint8Array(memory.buffer, ptr, buf.byteLength)
    .set(new Uint8Array(buf));
  return ptr;
}

async function boot() {
  try {
    post("status", { text: "正在加载模拟器与固件…" });
    const [wasmBuf, elfBuf, rdBuf] = await Promise.all([
      fetchAsset("emu.wasm"),
      fetchAsset("kernel.elf"),
      fetchAsset("ramdisk.bin"),
    ]);

    post("status", { text: "正在初始化 ESP32-C3 模拟器…" });
    const result = await WebAssembly.instantiate(wasmBuf, {
      wasi_snapshot_preview1: wasi,
    });
    const instance = result.instance || result;
    ex = instance.exports;
    memory = ex.memory;
    ex._initialize();

    const elfPtr = allocAndCopy(elfBuf);
    const rdPtr = allocAndCopy(rdBuf);
    const rc = ex.emu_boot(elfPtr, elfBuf.byteLength, rdPtr, rdBuf.byteLength);
    ex.emu_free(elfPtr);
    ex.emu_free(rdPtr);
    if (rc !== 0) throw new Error("emu_boot failed: " + rc);

    inputPtr = ex.emu_alloc(INPUT_BUF_SIZE);
    if (!inputPtr) throw new Error("emu_alloc(input) failed");

    decoder = new TextDecoder("utf-8");
    lastInst = ex.emu_inst_count();
    lastStatsAt = performance.now();
    running = true;
    post("status", { text: "正在启动 TinyOS…" });
    scheduleLoop(0);
  } catch (e) {
    running = false;
    post("fatal", { text: (e && e.message) ? e.message : String(e) });
  }
}

self.onmessage = (event) => {
  const msg = event.data || {};
  if (msg.type === "input") {
    if (!ex || !running) return;
    const bytes = new TextEncoder().encode(msg.data || "");
    if (!bytes.length) return;
    const n = Math.min(bytes.length, INPUT_BUF_SIZE);
    new Uint8Array(memory.buffer, inputPtr, n).set(bytes.subarray(0, n));
    ex.emu_input(inputPtr, n);
    return;
  }
  if (msg.type === "reset") {
    if (!ex) return;
    if (loopTimer) {
      self.clearTimeout(loopTimer);
      loopTimer = 0;
    }
    const rc = ex.emu_hard_reset();
    if (rc !== 0) {
      post("fatal", { text: "hard reset failed: " + rc });
      return;
    }
    decoder = new TextDecoder("utf-8");
    droppedReported = 0;
    lastInst = ex.emu_inst_count();
    lastStatsAt = performance.now();
    running = true;
    post("status", { text: "正在重启 TinyOS…" });
    scheduleLoop(0);
    return;
  }
};

boot();
