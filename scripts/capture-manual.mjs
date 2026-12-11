import { spawn } from "node:child_process"
import { existsSync, mkdirSync, writeFileSync, mkdtempSync } from "node:fs"
import { tmpdir } from "node:os"
import { join } from "node:path"
import net from "node:net"

const ROOT = new URL("..", import.meta.url).pathname.replace(/^\/([A-Za-z]:)/, "$1")
const OUT_DIR = process.env.MANUAL_OUT
  ? process.env.MANUAL_OUT.replace(/^\/([A-Za-z]:)/, "$1")
  : join(ROOT, "docs", "manual", "img")
const WIDTH = Number(process.env.MANUAL_WIDTH || 1600)
const HEIGHT = Number(process.env.MANUAL_HEIGHT || 1000)
const BASE_URL = process.env.MANUAL_URL || "http://localhost:4173/"
const CHROME_CANDIDATES = [
  "C:/Program Files/Google/Chrome/Application/chrome.exe",
  "C:/Program Files (x86)/Google/Chrome/Application/chrome.exe",
  "C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe",
  "C:/Program Files/Microsoft/Edge/Application/msedge.exe",
]
const chromePath = CHROME_CANDIDATES.find((p) => existsSync(p))
if (!chromePath) {
  console.error("NO_BROWSER")
  process.exit(1)
}

const sleep = (ms) => new Promise((r) => setTimeout(r, ms))

function freePort() {
  return new Promise((resolve, reject) => {
    const srv = net.createServer()
    srv.listen(0, "127.0.0.1", () => {
      const port = srv.address().port
      srv.close(() => resolve(port))
    })
    srv.on("error", reject)
  })
}

async function waitFor(url, tries = 60) {
  for (let i = 0; i < tries; i++) {
    try {
      const res = await fetch(url)
      if (res.ok) return await res.json()
    } catch {}
    await sleep(250)
  }
  throw new Error("devtools endpoint never came up: " + url)
}

class Cdp {
  constructor(ws) {
    this.ws = ws
    this.id = 0
    this.pending = new Map()
    ws.addEventListener("message", (ev) => {
      const msg = JSON.parse(ev.data)
      if (msg.id && this.pending.has(msg.id)) {
        const { resolve, reject } = this.pending.get(msg.id)
        this.pending.delete(msg.id)
        msg.error ? reject(new Error(msg.error.message)) : resolve(msg.result)
      }
    })
  }
  send(method, params = {}) {
    const id = ++this.id
    return new Promise((resolve, reject) => {
      this.pending.set(id, { resolve, reject })
      this.ws.send(JSON.stringify({ id, method, params }))
    })
  }
  async evaluate(expression) {
    const res = await this.send("Runtime.evaluate", {
      expression,
      returnByValue: true,
      awaitPromise: true,
    })
    if (res.exceptionDetails) throw new Error(res.exceptionDetails.text)
    return res.result.value
  }
}

const rectByText = (text) => `
(() => {
  const nodes = Array.from(document.querySelectorAll('button, [role="tab"], [role="button"], a, [data-slot="toggle-group-item"]'));
  const el = nodes.find((n) => (n.textContent || '').trim().includes(${JSON.stringify(text)}));
  if (!el) return null;
  el.scrollIntoView({ block: 'center', inline: 'center' });
  const r = el.getBoundingClientRect();
  return { x: r.x + r.width / 2, y: r.y + r.height / 2, label: (el.textContent || '').trim().slice(0, 60) };
})()`

const rectBySelector = (sel) => `
(() => {
  const el = document.querySelector(${JSON.stringify(sel)});
  if (!el) return null;
  el.scrollIntoView({ block: 'center', inline: 'center' });
  const r = el.getBoundingClientRect();
  return { x: r.x + r.width / 2, y: r.y + r.height / 2, label: ${JSON.stringify(sel)} };
})()`

async function realClick(cdp, rect) {
  for (const type of ["mousePressed", "mouseReleased"]) {
    await cdp.send("Input.dispatchMouseEvent", {
      type,
      x: rect.x,
      y: rect.y,
      button: "left",
      clickCount: 1,
    })
  }
}

const setSearch = (value) => `
(() => {
  const input = document.querySelector('input[placeholder*="Search"]');
  if (!input) return 'MISSING:search';
  const setter = Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype, 'value').set;
  setter.call(input, ${JSON.stringify(value)});
  input.dispatchEvent(new Event('input', { bubbles: true }));
  return 'TYPED:' + input.value;
})()`

const SCROLL_BOTTOM = `
(() => {
  let n = 0;
  for (const el of document.querySelectorAll('*')) {
    if (n > 60) break;
    if (el.scrollHeight > el.clientHeight + 4) { el.scrollTop = el.scrollHeight; n++; }
  }
  window.scrollTo(0, document.body.scrollHeight);
  return 'SCROLLED:' + n;
})()`

const SCENARIOS = {
  dashboard: [],
  job: [{ click: "2026-12-11" }],
  "new-scan": [{ click: "New Scan" }],
  "preset-available": [{ click: "2026-12-11" }, { click: "Available Domains" }],
  "preset-broken": [{ click: "2026-12-11" }, { click: "Broken 404 (In-Content)" }],
  "preset-needs": [{ click: "2026-12-11" }, { click: "Needs Manual Check" }],
  search: [{ click: "2026-12-11" }, { type: "seo" }],
  pagesize: [{ click: "2026-12-11" }, { click: "100" }, { eval: SCROLL_BOTTOM }],
  recheck: [{ click: "2026-12-11" }, { selector: 'tbody tr input[type="checkbox"], tbody tr [role="checkbox"]' }],
  livelog: [{ click: "2026-12-11" }, { click: "Live Log" }],
  export: [{ click: "2026-12-11" }, { click: "Export Excel" }],
  details: [{ click: "2026-12-11" }, { selector: 'button[aria-label^="Details for"]' }],
  "exclude-parked": [
    { click: "2026-12-11" },
    {
      eval: `
(() => {
  const label = Array.from(document.querySelectorAll('*')).find((el) => el.children.length === 0 && (el.textContent || '').trim() === 'Exclude parked');
  if (!label) return 'MISSING:Exclude parked label';
  const scope = label.closest('div') || label.parentElement;
  const sw = scope && scope.querySelector('button[role="switch"]');
  if (!sw) return 'MISSING:Exclude parked switch';
  sw.click();
  return 'CLICKED:Exclude parked';
})()`,
    },
  ],
}

const EXPECTED_TAB = {
  "preset-available": "Available Domains",
  "preset-broken": "Broken 404 (In-Content)",
  "preset-needs": "Needs Manual Check",
}

async function capture(name) {
  const steps = SCENARIOS[name]
  if (!steps) return { name, ok: false, note: "unknown scenario" }
  const port = await freePort()
  const profile = mkdtempSync(join(tmpdir(), "manual-shot-"))
  const proc = spawn(chromePath, [
    "--headless=new",
    `--remote-debugging-port=${port}`,
    `--user-data-dir=${profile}`,
    "--no-sandbox",
    "--disable-dev-shm-usage",
    `--window-size=${WIDTH},${HEIGHT}`,
    "--hide-scrollbars",
    "about:blank",
  ], { stdio: "ignore" })
  const notes = []
  try {
    const list = await waitFor(`http://127.0.0.1:${port}/json/list`)
    const page = list.find((t) => t.type === "page")
    const ws = new WebSocket(page.webSocketDebuggerUrl)
    await new Promise((r, j) => {
      ws.addEventListener("open", r)
      ws.addEventListener("error", j)
    })
    const cdp = new Cdp(ws)
    await cdp.send("Page.enable")
    await cdp.send("Runtime.enable")
    await cdp.send("Emulation.setDeviceMetricsOverride", {
      width: WIDTH, height: HEIGHT, deviceScaleFactor: 1, mobile: false,
    })
    await cdp.send("Page.navigate", { url: BASE_URL })
    await sleep(3000)
    for (const step of steps) {
      if (step.click || step.selector) {
        const rect = await cdp.evaluate(step.click ? rectByText(step.click) : rectBySelector(step.selector))
        if (!rect) {
          notes.push("MISSING:" + (step.click || step.selector))
        } else {
          await sleep(300)
          await realClick(cdp, rect)
          notes.push("CLICKED:" + rect.label)
        }
      }
      if (step.type) notes.push(await cdp.evaluate(setSearch(step.type)))
      if (step.eval) notes.push(await cdp.evaluate(step.eval))
      await sleep(1600)
    }
    const activeTab = await cdp.evaluate(
      `(document.querySelector('[role="tab"][data-state="active"]') || {}).textContent || null`
    )
    const shot = await cdp.send("Page.captureScreenshot", { format: "png" })
    mkdirSync(OUT_DIR, { recursive: true })
    const file = join(OUT_DIR, `${name}.png`)
    writeFileSync(file, Buffer.from(shot.data, "base64"))
    ws.close()
    const missed = notes.filter((n) => String(n).startsWith("MISSING:"))
    const expected = EXPECTED_TAB[name]
    const tabOk = !expected || (activeTab || "").includes(expected)
    const ok = missed.length === 0 && tabOk
    return {
      name,
      ok,
      file,
      bytes: Buffer.from(shot.data, "base64").length,
      activeTab,
      notes,
      problems: [...missed, ...(tabOk ? [] : [`TAB_MISMATCH: want ${expected}, got ${activeTab}`])],
    }
  } catch (e) {
    return { name, ok: false, note: e.message, notes }
  } finally {
    proc.kill()
  }
}

const names = process.argv.slice(2)
const selected = names.length ? names : Object.keys(SCENARIOS)
const results = []
for (const name of selected) results.push(await capture(name))
console.log(JSON.stringify(results, null, 2))
process.exit(results.every((r) => r.ok) ? 0 : 1)