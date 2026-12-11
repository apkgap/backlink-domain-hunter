# Backlink Domain Hunter

เครื่องมือเดสก์ท็อป Windows สำหรับนักทำ SEO และคนล่าโดเมนหมดอายุ: สแกน **outbound backlinks ทั้งเว็บไซต์** แยก **ลิงก์เสีย (404/410)** ออกจาก **โดเมนตาย/จดใหม่ได้ (AVAILABLE)** เช็ก RDAP + WHOIS (รวม `.th` ผ่าน TCP WHOIS) และประวัติ Wayback แล้ว export เป็น **Excel 3 ชีต / JSON / CSV-ready**

Stack: **Go + Wails v2** (backend, CGO-free, `.exe` ไฟล์เดียว) · **Next.js static export + Tailwind v4 + shadcn/ui + Zustand** (frontend ฝังใน exe) · **SQLite** (WAL, single-writer)

## เริ่มใช้งาน

```bash
# รันฝั่ง Go + build exe (ต้องมี Go 1.21+, Node 20+, Wails CLI)
npm --prefix frontend ci
npm --prefix frontend run build
wails build -clean -m -skipbindings     # ได้ build/bin/BacklinkDomainHunter.exe

# ดูหน้า UI อย่างเดียว (mock backend รันในเบราว์เซอร์ ไม่ต้องมี Go)
npm --prefix frontend run dev           # หรือ
npm --prefix frontend run build && npx --yes serve frontend/out -l 4173
```

## เอกสาร

| ไฟล์ | เนื้อหา |
| :-- | :-- |
| [`docs/manual/README.md`](docs/manual/README.md) | **คู่มือการใช้งานภาษาไทย** 5 บท พร้อม screenshot จริง |
| [`docs/00-build-plan.md`](docs/00-build-plan.md) | แผนทำงานจริง: ข้อตัดสินผูกมัด, milestone M0–M9, amendment ที่อนุมัติ |
| [`docs/03-contracts-and-database-schema.md`](docs/03-contracts-and-database-schema.md) | Frozen contracts: Go structs, Wails RPC/events, SQLite schema |
| [`docs/02-system-architecture-and-crosscheck.md`](docs/02-system-architecture-and-crosscheck.md) | สถาปัตยกรรม + 12 จุดเสี่ยงที่ห้ามพลาด |
| [`docs/08-ideas-and-use-cases.md`](docs/08-ideas-and-use-cases.md) · [`docs/09-research-competitive-features.md`](docs/09-research-competitive-features.md) | ทิศทางต่อยอด + research คู่แข่ง/feature backlog |
| [`TOOLCHAIN.md`](TOOLCHAIN.md) · [`SMOKE.md`](SMOKE.md) | ข้อเท็จจริงเครื่องที่ทดสอบ + checklist งานมือ |
| [`AGENTS.md`](AGENTS.md) | กฎสำหรับ AI coding agents ที่ทำงานใน repo นี้ |

## ตรวจงาน

```bash
go build ./... && go vet ./... && go test ./... -count=1     # CGO_ENABLED=0
cd frontend && npx tsc --noEmit && npm run build
node scripts/capture-manual.mjs          # สร้าง screenshot คู่มือใหม่ (headless Chrome ผ่าน CDP)
node scripts/check-doc-locale.mjs        # จับอักขระภาษาอื่นที่หลุดปนในเอกสารไทย
```

`go test -race` เป็น release gate แยก ต้องมี C toolchain (gcc/MinGW) — ถ้าเครื่องไม่มีให้บันทึกว่ายังไม่ผ่าน ห้ามอ้างว่าผ่าน

## ข้อจำกัดที่ตั้งใจ

ไม่ bypass CAPTCHA/WAF (บันทึกเป็น `BLOCKED_WAF` แล้วข้าม) · ไม่สร้างฐาน backlink ทั่วโลกเอง · ไม่รัน Node server บนเครื่องผู้ใช้ · ค่า `AVAILABLE` ยืนยันจาก RDAP/WHOIS authoritative เท่านั้น — โดเมนที่เช็กไม่ได้คือ `MANUAL_CHECK` ไม่ใช่ "ว่าง"