"use strict";

const screenEl = document.getElementById("screen");
const kbdCapture = document.getElementById("kbd-capture");
const rowsHost = document.getElementById("term-rows");
const statusEl = document.getElementById("status");
const speedEl = document.getElementById("speed");
const resetBtn = document.getElementById("reset-fs");
const clearBtn = document.getElementById("clear-screen");
const ctrlCBtn = document.getElementById("send-ctrlc");
const quickEl = document.getElementById("quick");

const ROWS = 24;
const COLS = 80;

const QUICK = [
  { group: "基础", items: [
    ["help", false],
    ["ls /bin", false],
    ["cat /readme.txt", false],
    ["ps", false],
    ["free", false],
    ["uptime", false],
  ]},
  { group: "全屏编辑", items: [
    ["edit /tests/cover.c", true],
    ["edit /demo.txt", true],
  ]},
  { group: "脚本与应用", items: [
    ["source etc/demo.sh", true],
    ["hello", false],
  ]},
  { group: "文件系统", items: [
    ["wfile demo.txt hello from browser", true],
    ["cat demo.txt", false],
    ["df", false],
  ]},
  { group: "保护与故障", items: [
    ["prot stack", false],
    ["deep 3", false],
    ["crash", false],
  ]},
  { group: "片上工具链", items: [
    ["csc /tests/cover.c /tests/cover.rir", true],
    ["rvm /tests/cover.rir", false],
    ["rcc /tests/cover.rir /bin/cover", true],
    ["cover", false],
  ]},
  { group: "其他", items: [
    ["reboot", false],
  ]},
];

const worker = new Worker("worker.js");

/* ---- 80x24 terminal emulator ---------------------------------------- */

const cells = Array.from({ length: ROWS }, () => new Array(COLS).fill(" "));
const rowEls = [];
let curRow = 0;
let curCol = 0;
let cursorVisible = true;
let savedRow = 0;
let savedCol = 0;
let parserState = 0; // 0 normal, 1 ESC, 2 CSI, 3 OSC, 4 charset
let csiBuf = "";
let renderQueued = false;

let awaitingPrompt = true;
let ready = false;
let booting = false;

function initTerminalRows() {
  const frag = document.createDocumentFragment();
  for (let r = 0; r < ROWS; r++) {
    const el = document.createElement("div");
    el.className = "term-row";
    rowEls.push(el);
    frag.appendChild(el);
  }
  rowsHost.replaceChildren(frag);
  clearTerminal(false);
}

function clearTerminal(render) {
  for (let r = 0; r < ROWS; r++) cells[r].fill(" ");
  curRow = curCol = 0;
  savedRow = savedCol = 0;
  cursorVisible = true;
  parserState = 0;
  csiBuf = "";
  if (render !== false) queueRender();
}

function newLine() {
  curRow++;
  if (curRow >= ROWS) {
    cells.shift();
    cells.push(new Array(COLS).fill(" "));
    curRow = ROWS - 1;
  }
  curCol = 0;
}

function putChar(ch) {
  if (curRow < 0) curRow = 0;
  if (curRow >= ROWS) curRow = ROWS - 1;
  if (curCol < 0) curCol = 0;
  if (curCol >= COLS) curCol = COLS - 1;
  cells[curRow][curCol] = ch;
  if (curCol < COLS - 1) {
    curCol++;
  } else {
    curCol = 0;
    newLine();
  }
}

function eraseLine(mode) {
  const row = cells[curRow];
  if (mode === 2) {
    row.fill(" ");
  } else if (mode === 1) {
    for (let c = 0; c <= Math.min(curCol, COLS - 1); c++) row[c] = " ";
  } else {
    for (let c = curCol; c < COLS; c++) row[c] = " ";
  }
}

function eraseDisplay(mode) {
  if (mode === 2 || mode === 3) {
    for (let r = 0; r < ROWS; r++) cells[r].fill(" ");
  } else if (mode === 1) {
    for (let r = 0; r < curRow; r++) cells[r].fill(" ");
    for (let c = 0; c <= Math.min(curCol, COLS - 1); c++) cells[curRow][c] = " ";
  } else {
    for (let c = curCol; c < COLS; c++) cells[curRow][c] = " ";
    for (let r = curRow + 1; r < ROWS; r++) cells[r].fill(" ");
  }
}

function parseParams(s) {
  if (!s) return [];
  return s.split(";").map((p) => {
    const n = parseInt(p, 10);
    return Number.isFinite(n) ? n : 0;
  });
}

function handleCsi(raw, final) {
  let s = raw;
  let priv = false;
  if (s.startsWith("?")) {
    priv = true;
    s = s.slice(1);
  } else if (s.startsWith(">") || s.startsWith("!")) {
    return;
  }
  const p = parseParams(s);
  const a = (i, def) => (p[i] === undefined || p[i] === 0 ? def : p[i]);

  if (priv) {
    if (final === "h" || final === "l") {
      if (a(0, 0) === 25) cursorVisible = final === "h";
      // Alternate-screen toggles (?1049h/l) are accepted as this single buffer.
    }
    return;
  }

  switch (final) {
    case "A": curRow = Math.max(0, curRow - a(0, 1)); break;
    case "B": curRow = Math.min(ROWS - 1, curRow + a(0, 1)); break;
    case "C": curCol = Math.min(COLS - 1, curCol + a(0, 1)); break;
    case "D": curCol = Math.max(0, curCol - a(0, 1)); break;
    case "E": curRow = Math.min(ROWS - 1, curRow + a(0, 1)); curCol = 0; break;
    case "F": curRow = Math.max(0, curRow - a(0, 1)); curCol = 0; break;
    case "G": curCol = Math.min(COLS - 1, Math.max(0, a(0, 1) - 1)); break;
    case "d": curRow = Math.min(ROWS - 1, Math.max(0, a(0, 1) - 1)); break;
    case "H":
    case "f":
      curRow = Math.min(ROWS - 1, Math.max(0, a(0, 1) - 1));
      curCol = Math.min(COLS - 1, Math.max(0, a(1, 1) - 1));
      break;
    case "J": eraseDisplay(a(0, 0)); break;
    case "K": eraseLine(a(0, 0)); break;
    case "s": savedRow = curRow; savedCol = curCol; break;
    case "u": curRow = savedRow; curCol = savedCol; break;
    case "m": break; // SGR colours are ignored; TinyOS programs do not use them.
    default: break;
  }
}

function processText(text) {
  for (let i = 0; i < text.length; i++) {
    const ch = text[i];
    const code = text.charCodeAt(i);

    if (parserState === 1) { // after ESC
      if (ch === "[") {
        parserState = 2;
        csiBuf = "";
      } else if (ch === "]") {
        parserState = 3;
      } else if (ch === "(" || ch === ")") {
        parserState = 4;
      } else {
        parserState = 0;
      }
      continue;
    }
    if (parserState === 2) {
      if (code >= 0x40 && code <= 0x7e) {
        handleCsi(csiBuf, ch);
        parserState = 0;
      } else if (csiBuf.length < 64) {
        csiBuf += ch;
      }
      continue;
    }
    if (parserState === 3) { // OSC: skip until BEL or ESC \
      if (code === 7 || ch === "\x1b") parserState = 0;
      continue;
    }
    if (parserState === 4) {
      parserState = 0;
      continue;
    }

    if (ch === "\x1b") { parserState = 1; continue; }
    if (ch === "\r") { curCol = 0; continue; }
    if (ch === "\n") { newLine(); continue; }
    if (ch === "\b") { if (curCol > 0) curCol--; continue; }
    if (ch === "\t") {
      const next = Math.min(COLS - 1, (Math.floor(curCol / 8) + 1) * 8);
      curCol = next;
      continue;
    }
    if (code < 0x20 || code === 0x7f) continue;
    putChar(ch);
  }
}

function rowText(row, from, to) {
  return cells[row].slice(from, to).join("");
}

function renderTerminal() {
  for (let r = 0; r < ROWS; r++) {
    const row = cells[r];
    let end = COLS;
    while (end > 0 && row[end - 1] === " ") end--;
    const el = rowEls[r];
    if (cursorVisible && r === curRow && curCol < COLS) {
      const before = rowText(r, 0, curCol);
      const ch = row[curCol];
      const after = rowText(r, Math.min(curCol + 1, COLS), Math.max(end, curCol + 1));
      const span = document.createElement("span");
      span.className = "term-cursor";
      span.textContent = ch === " " ? "\u00a0" : ch;
      el.replaceChildren(document.createTextNode(before), span,
                         document.createTextNode(after));
    } else {
      el.textContent = rowText(r, 0, end);
    }
  }
  screenEl.scrollTop = screenEl.scrollHeight;
  screenEl.scrollLeft = 0;
}

function queueRender() {
  if (renderQueued) return;
  renderQueued = true;
  requestAnimationFrame(() => {
    renderQueued = false;
    renderTerminal();
  });
}

function fitTerminalFont() {
  // A monospace glyph is about 0.605em wide.  Fill the terminal width up to
  // a comfortable 20px default; never shrink below 16px (scroll horizontally
  // instead) so the default view is readable without browser zoom.
  const avail = Math.max(200, screenEl.clientWidth - 28);
  const px = Math.min(20, Math.max(16, avail / (COLS * 0.605)));
  rowsHost.style.fontSize = px.toFixed(2) + "px";
}

/* ---- page UI --------------------------------------------------------- */

function buildQuickButtons() {
  const frag = document.createDocumentFragment();
  for (const group of QUICK) {
    const title = document.createElement("div");
    title.className = "group-title";
    title.textContent = group.group;
    frag.appendChild(title);
    for (const [cmd, wide] of group.items) {
      const b = document.createElement("button");
      b.type = "button";
      b.textContent = cmd;
      b.title = "发送: " + cmd;
      if (wide) b.className = "wide";
      b.disabled = true;
      b.dataset.cmd = cmd;
      b.addEventListener("click", () => runQuick(cmd));
      frag.appendChild(b);
    }
  }
  quickEl.replaceChildren(frag);
}

function setQuickEnabled(enabled) {
  for (const b of quickEl.querySelectorAll("button")) b.disabled = !enabled;
}

function setStatus(text, isError) {
  statusEl.textContent = text;
  statusEl.classList.toggle("error", !!isError);
}

function wantsSoftKeyboard() {
  return !!(window.matchMedia && window.matchMedia("(pointer: coarse)").matches);
}

function terminalFocused() {
  return document.activeElement === screenEl || document.activeElement === kbdCapture;
}

function focusTerminal() {
  // On touch devices focus the invisible capture textarea from inside the
  // user gesture so the OS soft keyboard is allowed to appear.  Desktop keeps
  // focus on the visible terminal div (no textarea involvement).
  if (wantsSoftKeyboard()) {
    try { kbdCapture.focus({ preventScroll: true }); } catch (e) { kbdCapture.focus(); }
  } else {
    screenEl.focus();
  }
}

function setReady(state) {
  ready = state;
  resetBtn.disabled = !state;
  ctrlCBtn.disabled = !state;
  setQuickEnabled(state);
  if (state) {
    setStatus("就绪 · 键盘输入已连接");
    focusTerminal();
  }
}

function currentPromptLine() {
  if (curRow < 0 || curRow >= ROWS) return "";
  return cells[curRow].slice(0, Math.max(0, curCol)).join("");
}

function maybeReady() {
  if (awaitingPrompt && /tos>\s*$/.test(currentPromptLine())) {
    awaitingPrompt = false;
    setReady(true);
  }
}

function appendOutput(text) {
  processText(text);
  queueRender();
  maybeReady();
}

function sendBytes(data) {
  if (!ready || !data) return;
  worker.postMessage({ type: "input", data });
}

function sendLine(line) {
  if (!ready) return;
  sendBytes(line + "\r");
}

function runQuick(cmd) {
  if (!ready) return;
  sendLine(cmd);
  focusTerminal();
}

function resetVm() {
  if (booting) return;
  booting = true;
  setReady(false);
  resetBtn.disabled = true;
  awaitingPrompt = true;
  clearTerminal();
  speedEl.textContent = "";
  setStatus("正在重置文件系统…");
  worker.postMessage({ type: "reset" });
}

/* Terminal keyboard: send every keystroke to the guest UART.  In cooked
 * mode the TinyOS line discipline echoes and edits; in raw mode (edit, top)
 * the program receives arrows/Ctrl keys directly. */
function terminalKeyBytes(e) {
  if (e.isComposing) return null;
  const k = e.key;
  if (e.ctrlKey && !e.altKey && !e.metaKey) {
    if (k.length === 1) {
      const up = k.toUpperCase().charCodeAt(0);
      if (up >= 64 && up <= 95) return String.fromCharCode(up - 64);
    }
    return null;
  }
  if (e.altKey || e.metaKey) return null;
  switch (k) {
    case "Enter": return "\r";
    case "Backspace": return "\x7f";
    case "Tab": return "\t";
    case "Escape": return "\x1b";
    case "ArrowUp": return "\x1b[A";
    case "ArrowDown": return "\x1b[B";
    case "ArrowRight": return "\x1b[C";
    case "ArrowLeft": return "\x1b[D";
    case "Home": return "\x1b[H";
    case "End": return "\x1b[F";
    case "Delete": return "\x1b[3~";
    default:
      if (k.length === 1) return k;
      return null;
  }
}

function handleTerminalKeyDown(e) {
  if (!ready) return;
  const data = terminalKeyBytes(e);
  if (data === null) return;
  e.preventDefault();
  sendBytes(data);
}

screenEl.addEventListener("keydown", handleTerminalKeyDown);
kbdCapture.addEventListener("keydown", handleTerminalKeyDown);

// Soft keyboards often emit only input/beforeinput events (keydown is
// "Unidentified"); forward whatever text they insert and map editing keys.
let composing = false;

function flushCaptureInput() {
  const value = kbdCapture.value;
  if (!value) return;
  kbdCapture.value = "";
  sendBytes(value.replace(/\r\n|\r|\n/g, "\r"));
}

kbdCapture.addEventListener("compositionstart", () => { composing = true; });
kbdCapture.addEventListener("compositionend", () => {
  composing = false;
  flushCaptureInput();
});
kbdCapture.addEventListener("input", (e) => {
  if (composing || e.isComposing) return;
  flushCaptureInput();
});
kbdCapture.addEventListener("beforeinput", (e) => {
  if (!ready) return;
  if (e.inputType === "deleteContentBackward" ||
      e.inputType === "deleteWordBackward") {
    e.preventDefault();
    sendBytes("\x7f");
  } else if (e.inputType === "insertLineBreak" ||
             e.inputType === "insertParagraph") {
    e.preventDefault();
    sendBytes("\r");
  }
});

document.addEventListener("paste", (e) => {
  if (!ready || !terminalFocused()) return;
  const text = (e.clipboardData || window.clipboardData).getData("text");
  if (!text) return;
  e.preventDefault();
  sendBytes(text.replace(/\r?\n/g, "\r"));
});

screenEl.addEventListener("click", () => {
  if (ready) focusTerminal();
});

function onTerminalFocus() {
  if (ready) setStatus("就绪 · 键盘输入已连接");
}
function onTerminalBlur(e) {
  if (e.relatedTarget === screenEl || e.relatedTarget === kbdCapture) return;
  if (ready) setStatus("就绪 · 点击终端输入");
}
screenEl.addEventListener("focus", onTerminalFocus);
screenEl.addEventListener("blur", onTerminalBlur);
kbdCapture.addEventListener("focus", onTerminalFocus);
kbdCapture.addEventListener("blur", onTerminalBlur);

// A click on empty page space also returns keyboard focus to the terminal,
// like clicking a PuTTY window; buttons/links keep their own focus.  On touch
// devices only an explicit tap on the terminal opens the soft keyboard.
document.addEventListener("click", (e) => {
  if (!ready || wantsSoftKeyboard()) return;
  if (e.target && e.target.closest && e.target.closest("button, a")) return;
  if (!terminalFocused()) screenEl.focus();
});

/* ---- boot / worker wiring ------------------------------------------- */

buildQuickButtons();
initTerminalRows();
fitTerminalFont();
if (window.ResizeObserver) {
  new ResizeObserver(fitTerminalFont).observe(screenEl);
} else {
  window.addEventListener("resize", fitTerminalFont);
}
setStatus("正在加载模拟器…");
resetBtn.disabled = true;
ctrlCBtn.disabled = true;

resetBtn.addEventListener("click", resetVm);

clearBtn.addEventListener("click", () => {
  clearTerminal();
  if (ready) focusTerminal();
});

ctrlCBtn.addEventListener("click", () => {
  sendBytes("\x03");
  if (ready) focusTerminal();
});

worker.addEventListener("message", (event) => {
  const msg = event.data || {};
  switch (msg.type) {
    case "status":
      setStatus(msg.text || "");
      break;
    case "output":
      appendOutput(msg.text || "");
      if (booting && ready) booting = false;
      break;
    case "stats":
      if (msg.mips > 0) speedEl.textContent = msg.mips.toFixed(1) + " MIPS";
      break;
    case "warning":
      setStatus(msg.text || "模拟器警告", true);
      break;
    case "halted":
      setStatus(msg.text || "CPU 已停机", true);
      setReady(false);
      break;
    case "fatal":
      setStatus("初始化失败: " + (msg.text || "unknown"), true);
      setReady(false);
      break;
  }
});

worker.addEventListener("error", (event) => {
  const text = event.message || "worker error";
  setStatus("Worker 错误: " + text, true);
  setReady(false);
});
