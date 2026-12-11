# คู่มือการใช้งาน Backlink Domain Hunter (ภาษาไทย)

คู่มือนี้เขียนจาก UI ที่รันจริง พร้อม screenshot จาก headless Chrome (ไม่ใช่ภาพวาด)
สถานะปัจจุบัน: **frontend preview + mock backend** — ตัวโปรแกรม desktop `.exe` (Wails v2) ยังอยู่ในแผน (`docs/00-build-plan.md` M9) จุดไหนที่เป็น mock หรือยังไม่ implement คู่มือจะบอกตรงๆ

## สารบัญ

| บท | ไฟล์ | เนื้อหา |
| :-- | :-- | :-- |
| 1 | [01-getting-started.md](01-getting-started.md) | โปรแกรมนี้คืออะไร, รัน preview ยังไง, โหมด mock, browser health, สิ่งที่ยังขาด |
| 2 | [02-scanning.md](02-scanning.md) | สร้างงานสแกน: ทุกฟิลด์ใน New Scan, ค่าเริ่มต้น, Pause/Resume/Stop, progress, Live Log |
| 3 | [03-results.md](03-results.md) | อ่านตารางผลให้ถูก: ทุกคอลัมน์, ตารางสถานะ/availability/placement, Wayback "เดือน", ตัวอย่างอ่านทีละแถว |
| 4 | [04-triage.md](04-triage.md) | คัดกรอง: search, filters, preset tabs, sort, pagination, เลือกแถว + Recheck, quick actions |
| 5 | [05-export-and-troubleshooting.md](05-export-and-troubleshooting.md) | Export Excel 3 ชีต / JSON, จัดการ job, troubleshooting, FAQ |

## รัน UI เพื่ออ่านคู่มือ

```bash
cd frontend && npm run build          # สร้าง static export ที่ frontend/out
npx --yes serve frontend/out -l 4173  # เปิด http://localhost:4173
```

หรือระหว่างพัฒนา: `cd frontend && npm run dev`

## สร้าง screenshot ใหม่ทั้งหมด (rerunnable)

```bash
node scripts/capture-manual.mjs                 # ทุก scenario
node scripts/capture-manual.mjs job new-scan    # เฉพาะบางภาพ
```

* script ขับ Chrome headless ผ่าน CDP โดยตรง **ไม่ต้องติดตั้ง dependency เพิ่ม** (ใช้ WebSocket ในตัว Node)
* ต้องมี Chrome/Edge บนเครื่อง และ server ที่ `MANUAL_URL` (default `http://localhost:4173/`)
* ภาพลงที่ `docs/manual/img/<scenario>.png`; scenario ทั้งหมด: `dashboard job new-scan preset-available preset-broken preset-needs search pagesize recheck livelog export`
* หลังแก้ UI ให้รันใหม่ทั้งชุดแล้ว commit ภาพพร้อมโค้ด เพื่อให้คู่มือไม่ล้าหลัง

## ข้อควรจำก่อนอ่าน

* ตัวเลข/แถวในภาพเป็น **ข้อมูล mock** ไม่ใช่ผลสแกนจริง
* ป้าย "Browser mock mode" มุมซ้ายล่าง หมายถึงยังไม่มี Go backend ต่ออยู่
* ความหมายของสถานะ (เช่น `BLOCKED_WAF` ≠ ลิงก์เสีย) ยึดตาม `docs/03` และ `docs/04` ไม่เปลี่ยนตาม mock