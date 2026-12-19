"use strict";

const screenEl = document.getElementById("screen");
const statusEl = document.getElementById("status");
const speedEl = document.getElementById("speed");
const form = document.getElementById("input-form");
const inputEl = document.getElementById("cmd");
const sendBtn = document.getElementById("send");
const resetBtn = document.getElementById("reset-fs");
const clearBtn = document.getElementById("clear-screen");
const ctrlCBtn = document.getElementById("send-ctrlc");
const quickEl = document.getElementById("quick");

const QUICK = [
  { group: "基础", items: [
    ["help", false],
    ["ls /bin", false],
    ["cat /readme.txt", false],
    ["ps", false],
    ["free", false],
    ["uptime", false],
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

let screenText = "";
let pendingCR = false;
let stripEscape = 0; // 0 normal, 1 after ESC, 2 inside CSI
let awaitingPrompt = true;
let ready = false;
let booting = false;
let renderQueued = false;
let history = [];
let historyPos = 0;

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

function setReady(state) {
  ready = state;
  inputEl.disabled = !state;
  sendBtn.disabled = !state;
  resetBtn.disabled = !state;
  ctrlCBtn.disabled = !state;
  setQuickEnabled(state);
  if (state) {
    setStatus("就绪 · 输入命令");
    if (window.matchMedia && window.matchMedia("(pointer: fine)").matches) {
      inputEl.focus();
    }
  }
}

function queueRender() {
  if (renderQueued) return;
  renderQueued = true;
  requestAnimationFrame(() => {
    renderQueued = false;
    if (screenText.length > 200000) {
      const cut = screenText.indexOf("\n", screenText.length - 160000);
      screenText = screenText.slice(cut < 0 ? screenText.length - 160000 : cut + 1);
    }
    screenEl.textContent = screenText;
    screenEl.scrollTop = screenEl.scrollHeight;
  });
}

function appendOutput(text) {
  let out = "";
  for (let i = 0; i < text.length; i++) {
    const ch = text[i];
    const code = text.charCodeAt(i);

    if (stripEscape) {
      if (stripEscape === 1 && ch === "[") {
        stripEscape = 2;
      } else if (stripEscape === 2) {
        if (code >= 0x40 && code <= 0x7e) stripEscape = 0;
      } else {
        stripEscape = 0;
      }
      continue;
    }
    if (ch === "\x1b") { stripEscape = 1; continue; }
    if (ch === "\r") { pendingCR = true; continue; }
    if (pendingCR) {
      pendingCR = false;
      if (ch !== "\n") out += "\n";
    }
    if (ch === "\n") { out += "\n"; continue; }
    if (ch === "\b") {
      if (out.length) {
        out = out.slice(0, -1);
      } else if (screenText.length && screenText[screenText.length - 1] !== "\n") {
        screenText = screenText.slice(0, -1);
      }
      continue;
    }
    if (code < 0x20 && ch !== "\t") continue;
    out += ch;
  }
  if (out) screenText += out;
  queueRender();

  if (awaitingPrompt && /tos>\s*$/.test(screenText)) {
    awaitingPrompt = false;
    setReady(true);
  }
}

function workerSend(payload) {
  worker.postMessage(payload);
}

function sendLine(line) {
  if (!ready) return;
  workerSend({ type: "input", data: line + "\r" });
}

function runQuick(cmd) {
  if (!ready) return;
  sendLine(cmd);
  if (window.matchMedia && window.matchMedia("(pointer: fine)").matches) {
    inputEl.focus();
  }
}

function resetVm() {
  if (booting) return;
  booting = true;
  setReady(false);
  resetBtn.disabled = true;
  awaitingPrompt = true;
  pendingCR = false;
  stripEscape = 0;
  screenText = "";
  queueRender();
  speedEl.textContent = "";
  setStatus("正在重置文件系统…");
  workerSend({ type: "reset" });
}

buildQuickButtons();
setStatus("正在加载模拟器…");
resetBtn.disabled = true;
inputEl.disabled = true;
sendBtn.disabled = true;
ctrlCBtn.disabled = true;

form.addEventListener("submit", (e) => {
  e.preventDefault();
  if (!ready) return;
  const line = inputEl.value;
  inputEl.value = "";
  if (line.trim() && history[history.length - 1] !== line) history.push(line);
  historyPos = history.length;
  sendLine(line);
});

inputEl.addEventListener("keydown", (e) => {
  if (e.key === "ArrowUp") {
    if (historyPos > 0) {
      historyPos--;
      inputEl.value = history[historyPos];
      e.preventDefault();
    }
  } else if (e.key === "ArrowDown") {
    if (historyPos < history.length - 1) {
      historyPos++;
      inputEl.value = history[historyPos];
    } else {
      historyPos = history.length;
      inputEl.value = "";
    }
    e.preventDefault();
  }
});

resetBtn.addEventListener("click", resetVm);

clearBtn.addEventListener("click", () => {
  screenText = "";
  pendingCR = false;
  stripEscape = 0;
  queueRender();
});

ctrlCBtn.addEventListener("click", () => {
  if (!ready) return;
  workerSend({ type: "input", data: "\x03" });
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
      appendOutput("\n[web] " + (msg.text || "warning") + "\n");
      break;
    case "halted":
      setStatus(msg.text || "CPU 已停机", true);
      setReady(false);
      break;
    case "fatal":
      setStatus("初始化失败: " + (msg.text || "unknown"), true);
      appendOutput("\n[web] 初始化失败: " + (msg.text || "unknown") + "\n");
      setReady(false);
      break;
  }
});

worker.addEventListener("error", (event) => {
  const text = event.message || "worker error";
  setStatus("Worker 错误: " + text, true);
  appendOutput("\n[web] Worker 错误: " + text + "\n");
  setReady(false);
});
