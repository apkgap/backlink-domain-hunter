import { readFileSync, readdirSync, statSync } from "node:fs"
import { join } from "node:path"

const ROOT = new URL("..", import.meta.url).pathname.replace(/^\/([A-Za-z]:)/, "$1")
const TARGETS = ["docs", "AGENTS.md", "TOOLCHAIN.md", "SMOKE.md"]

const ALLOWED = [
  [0x0000, 0x024f],
  [0x0e00, 0x0e7f],
  [0x2000, 0x206f],
  [0x2190, 0x21ff],
  [0x2200, 0x22ff],
  [0x2500, 0x257f],
  [0x25a0, 0x25ff],
  [0x2700, 0x27bf],
  [0x2600, 0x26ff],
  [0x1f300, 0x1faff],
  [0xfe0f, 0xfe0f],
  [0x20e3, 0x20e3],
]

function allowed(cp) {
  return ALLOWED.some(([lo, hi]) => cp >= lo && cp <= hi)
}

function walk(p) {
  if (statSync(p).isFile()) return p.endsWith(".md") ? [p] : []
  return readdirSync(p).flatMap((e) => walk(join(p, e)))
}

const files = TARGETS.flatMap((t) => {
  const full = join(ROOT, t)
  try {
    return walk(full)
  } catch {
    return []
  }
})

const findings = []
for (const file of files) {
  const lines = readFileSync(file, "utf8").split("\n")
  lines.forEach((line, i) => {
    for (const ch of line) {
      const cp = ch.codePointAt(0)
      if (!allowed(cp)) {
        findings.push(`${file}:${i + 1} U+${cp.toString(16).toUpperCase()} ${ch} | ${line.trim().slice(0, 90)}`)
        break
      }
    }
  })
}

if (findings.length) {
  console.log(findings.join("\n"))
  process.exit(1)
}
console.log(`LOCALE_OK files=${files.length}`)