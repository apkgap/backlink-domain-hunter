# SMOKE.md — Manual smoke checklist (ไม่ใช่ gate อัตโนมัติ)

รายการจาก `docs/06` §2.2 ที่ตรวจด้วยคำสั่งอัตโนมัติไม่ได้ หรือต้องพึ่งของจริงบนเครื่อง (Chrome/Edge, Microsoft Excel, เว็บจริง)
แยกออกจาก gate ของแต่ละ milestone ใน `docs/00-build-plan.md` §3 เพราะ gate ที่พึ่งอินเทอร์เน็ต/มือทำให้ Arena ตัดสิน pass/fail ไม่ได้ (D23)

รันเมื่อถึง M9 และหลังทุกครั้งที่แก้โค้ดที่แตะ browser lifecycle, resume, หรือ exporter
บันทึกผลจริง (วันที่, เครื่อง, เวอร์ชัน, ผล) ต่อท้ายไฟล์นี้ ห้ามติ๊กผ่านโดยไม่ได้รัน

> **สถานะ M9 smoke: บางส่วน** — ทำแล้ว: เปิด exe/หน้าต่าง/DB path/ปิด graceful (§3 บางส่วน, §7 บางส่วน) · **ยังไม่รัน:** §2 render parity, §3 ปิดกลางสแกน JS_RENDER, §4 resume ข้าม session 10/30, §5 เปิด xlsx ใน Excel, §6 JSON count, §8 quick actions · ห้ามถือว่า M9 smoke ผ่านครบจนกว่าจะบันทึกครบ

---

## 1. Race detector — **ผ่านแล้ว (11 ธ.ค. 2026)**

* เครื่องนี้ติดตั้ง MinGW-w64 (WinLibs gcc 16.2) แล้ว; ต้องชี้ `CC` เป็น absolute path เพราะ PATH ของ shell เดิมไม่ refresh
* คำสั่ง: `CC="…/mingw64/bin/gcc.exe" CGO_ENABLED=1 go test -race ./... -count=1 -timeout 600s`
* คาดหวัง: `ok` ทุกแพ็กเกจ, 0 data race — ผลจริงผ่านครบ (รายละเอียดใน `TOOLCHAIN.md` §3)

## 2. Next.js render parity

* เงื่อนไขก่อนรัน: มี Chrome/Edge บนเครื่อง (`CheckBrowserHealth` ขึ้น `ok`)
* ขั้นตอน: สแกนเว็บที่สร้างด้วย Next.js จริง 1 เว็บ 10 หน้า รันโหมด `FAST_HTTP` แล้วรัน `JS_RENDER` กับเว็บเดิม
* คาดหวัง: `JS_RENDER` ได้ลิงก์ **มากกว่าหรือเท่ากับ** `FAST_HTTP` เสมอ (ลิงก์ client-side ต้องไม่หาย)
* บันทึก: จำนวนลิงก์ทั้งสองโหมด + URL ที่เพิ่มมา

## 3. Process cleanup บน Windows

* ขั้นตอน: เริ่มสแกนโหมด `JS_RENDER` → ปิดหน้าต่างโปรแกรม (`X`) กลางคันทันที
* คาดหวัง: Task Manager ไม่มี `chrome.exe` / `msedge.exe` headless ค้าง (ตรวจทั้ง process ของผู้ใช้และ background)
* บันทึก: จำนวน process ก่อน/หลัง

## 4. Pause & Resume ข้าม session

* ขั้นตอน: สแกนเว็บ 30 หน้า → หยุดที่ 10/30 → ปิดโปรแกรม → เปิดใหม่ → กด Resume
* คาดหวัง: เริ่มที่หน้าที่ 11 ไม่สแกนซ้ำ 10 หน้าแรก (`crawl_queue` state `VISITED` ถูกข้าม)
* บันทึก: `pages_scanned` ก่อน/หลัง + URL แรกที่สแกนต่อ

## 5. Excel compatibility

* ขั้นตอน: Export `.xlsx` จาก job ที่มีข้อมูลจริง → เปิดด้วย Microsoft Excel บน Windows
* คาดหวัง: 3 ชีตครบ (`Available_Domains`, `Broken_Links_404`, `All_Outbound_Links`), ภาษาไทยใน Anchor Text อ่านออกไม่เพี้ยน, Freeze Top Row + Auto-Filter ทำงาน, ชีต 404 เรียง `CONTENT` ขึ้นก่อน, คอลัมน์ลิงก์ Wayback/Ahrefs กดเปิดได้
* บันทึก: ชื่อชีต + ตัวอย่าง anchor ไทยที่อ่านได้

## 6. Export JSON ตรงกับ DB

* ขั้นตอน: Export `.json` จาก job เดียวกับข้อ 5
* คาดหวัง: จำนวน record เท่ากับ `SELECT COUNT(*) FROM outbound_links WHERE job_id = ?` และฟิลด์ครบตาม contract
* บันทึก: จำนวนทั้งสองฝั่ง

## 7. UI ครบวงจรในหน้าจอเดียว (ผ่าน Wails shell จริง)

* เงื่อนไขก่อนรัน: `wails build -clean` ได้ `.exe` แล้ว (ต้องติดตั้ง wails CLI ก่อน — ยังไม่พบใน PATH)
* ขั้นตอน: New Scan (batch URLs) → ดู progress/stats วิ่ง → Pause → Resume → Stop → กรอง preset tab ทั้ง 4 → เลือกแถวแล้ว Recheck → Export Excel/JSON → ลบ job
* คาดหวัง: ทุกขั้นจบในหน้าจอเดียว ไม่มีจอขาว ไม่มี UI ค้างระหว่างสแกนเร็ว (event ≤ 4 ครั้ง/วินาที)
* บันทึก: ขั้นที่ทำไม่ได้ + อาการ

## 8. Quick actions เปิดเบราว์เซอร์ภายนอก

* ขั้นตอน: แถว `AVAILABLE`/`DEAD_DOMAIN` → กด Wayback / Copy domain / Registrar
* คาดหวัง: เปิดเบราว์เซอร์ภายนอกด้วย URL ตาม `docs/05` §3.3 และ copy โดเมนลง clipboard ได้จริง
* บันทึก: URL ที่เปิด + ผล clipboard

---

## บันทึกผล (ใหม่สุดบนสุด)

| วันที่ | เครื่อง/เวอร์ชัน | ข้อ | ผล | หลักฐาน |
| :-- | :-- | :-- | :-- | :-- |
| 2026-12-11 | Windows, go1.27.4, wails v2.17.2, exe 25,230,336 bytes | เปิด/ปิดจริง (ส่วนหนึ่งของ §3, §7) | **ผ่าน** | Launch PID 61992, MainWindowTitle "Backlink Domain Hunter", class `wailsWindow`, rect 1440×900, Responding=True; DB เกิดที่ `AppData\Roaming\backlink-domain-hunter\app_data.db`; CloseMainWindow → ออกภายใน 15s, child msedgewebview2 หาย, ไม่มี chrome/msedge ค้างจากแอป |
| 2026-12-11 | go1.27.4 + MinGW gcc 16.2 (CC ชี้ absolute path) | 1 | **ผ่าน** | `CGO_ENABLED=1 go test -race ./...` → `ok` ทุกแพ็กเกจ (root 4.9s, checker 32.6s, crawler 8.9s, storage 6.7s), 0 race |
| 2026-12-11 | Windows, go1.27.4, ไม่มี gcc/wails/upx (ก่อนติดตั้ง CLI) | 1 | ยังรันไม่ได้ | `go: -race requires cgo`; `CGO_ENABLED=1` → `cgo: C compiler "gcc" not found` |