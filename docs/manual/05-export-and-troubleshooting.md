# บทที่ 5 — Export ผล, จัดการ Job และแก้ปัญหา

บทนี้ครอบคลุมสามเรื่อง: การส่งออกผลเป็น Excel/JSON/CSV, การจัดการรายการ job ใน sidebar, และตารางแก้ปัญหาพร้อม FAQ

> **หมายเหตุสำคัญ:** คู่มือนี้เขียนจาก UI ที่รันในเบราว์เซอร์ด้วย **mock backend** (ข้อมูลจำลอง) จุดไหนที่พฤติกรรมจริงจะต่างจาก mock หรือยังไม่ implement จะกำกับไว้ว่า **(โหมด mock)** หรือ **(แอปจริง)** ทุกจุด อ้างอิงสเปกหลักคือ `docs/03` §2, `docs/04` §2.8 และ `SMOKE.md`

---

## 5.1 Export Excel — ไฟล์ `.xlsx` 3 ชีต

ปุ่ม **Export Excel** อยู่ขวาบนของหน้าจอ (TopActionBar) ข้างปุ่ม Export JSON

* ปุ่มกดได้เมื่อเลือก job แล้วเท่านั้น ถ้ายังไม่มี job ปุ่มจะเทา
* ระหว่าง export ปุ่มแสดง spinner และปุ่ม export ทั้งสองกดซ้ำไม่ได้จนกว่าจะเสร็จ
* **(แอปจริง)** ระบบเปิด Save File Dialog ให้เลือกที่เซฟ แล้วสร้างไฟล์ `.xlsx` จริง เมื่อเสร็จมี toast แจ้ง `Saved: <path ที่เซฟ>` (ตาม contract `ExportExcel` ใน `docs/03` §2)
* ถ้า export ล้มเหลว จะมี toast สีแดง `Export failed: ...`

### สามชีตและชื่อชีตแบบเป๊ะ

ไฟล์มี 3 ชีต ชื่อตามนี้เท่านั้น (ตรวจรับใน `docs/00` M6 และ `SMOKE.md` ข้อ 5):

| ชื่อชีต | สีแท็บ | แถวที่บรรจุ | จุดเด่น |
| :-- | :-- | :-- | :-- |
| `Available_Domains` | เขียว | เฉพาะแถวที่ `domain_availability = 'AVAILABLE'` (โดเมนว่างน่าจด) | มีคอลัมน์ลิงก์กดเปิด **Wayback Machine** (`https://web.archive.org/web/*/{domain}`) และ **Ahrefs Free Checker** (`https://ahrefs.com/backlink-checker`) เพื่อตรวจประวัติก่อนซื้อ |
| `Broken_Links_404` | ส้ม | เฉพาะแถวที่ `status = 'BROKEN_404'` (หน้าหาย แต่โดเมนยังมีเจ้าของ) | เรียงให้แถว placement `CONTENT` (ลิงก์ในเนื้อหา) ขึ้นก่อน — เหมาะกับงาน Broken Link Building |
| `All_Outbound_Links` | น้ำเงิน | ลิงก์ขาออก **ทั้งหมด** ของ job นั้น | ข้อมูลดิบครบทุกแถว ไว้ตรวจทานหรือวิเคราะห์เอง |

(ที่มา: `docs/04` §2.8)

### การจัดสไตล์ที่ใช้ได้ทันที

ไฟล์ไม่ได้เป็นแค่ตารางเปล่า แต่จัดสไตล์พร้อมใช้งาน:

* Header สีเข้ม อ่านง่าย
* **Freeze Top Row** — ตรึงแถวหัวตาราง เลื่อนลงกี่แถวก็ยังเห็นชื่อคอลัมน์
* **Auto-Filter** — มีปุ่มกรองในหัวคอลัมน์ กรองต่อใน Excel ได้เลย
* ปรับความกว้างคอลัมน์อัตโนมัติ ข้อความยาวไม่ถูกตัด

### ภาษาไทยต้องไม่เพี้ยน

Anchor text ภาษาไทย (เช่น "อ่านรีวิวฉบับเต็ม") ต้องเปิดอ่านใน Microsoft Excel บน Windows ได้ครบไม่เพี้ยน นี่เป็นเกณฑ์ตรวจรับบังคับ (`docs/06` M5 และ `SMOKE.md` ข้อ 5) ถ้าเปิดแล้วไทยเป็นต่างดาว ให้ถือว่า export พัง ไม่ใช่ฟอนต์เครื่องคุณ

> เกร็ด: คอลัมน์จำนวน snapshot ของ Wayback นับเป็น **เดือนที่มี snapshot (สูงสุด 100)** ไม่ใช่จำนวน snapshot ทั้งหมด — ป้ายกำกับนี้ต้องติดทั้งใน UI และ export (`docs/04` §2.7)

### โหมด mock: ได้แค่ path กับ toast — ไม่มีไฟล์จริง

**(โหมด mock)** ปุ่ม Export Excel ยังทำงาน แต่ backend จำลองแค่รอ ~0.5 วินาทีแล้วคืน path ปลอม ๆ ให้ UI แสดง toast:

```text
Saved: C:\Users\dev\Downloads\backlink-hunter-job-2.xlsx
```

**ไม่มีไฟล์ถูกสร้างบนดิสก์** path นี้เป็นค่า hard-code ใน `mock-backend.ts` อย่าไปหาไฟล์ที่ `C:\Users\dev\Downloads` เพราะไม่มีอยู่จริง การสร้างไฟล์ 3 ชีตจริงเป็นงานของ Go backend (`internal/exporter/excel.go`) ซึ่งยังไม่อยู่ใน preview นี้

![กด Export Excel ในโหมด mock — มุมขวาล่างมี toast "Saved: C:\Users\dev\Downloads\backlink-hunter-job-2.xlsx" ซึ่งเป็น path จำลอง ไม่มีไฟล์จริงถูกสร้าง สังเกตป้าย "Browser mock mode" มุมซ้ายล่าง](img/export.png)

*ภาพ: หน้าจอ job `marketingoops.com` ขณะกด Export Excel — toast แสดง path จำลองของโหมด mock (สร้างใหม่ได้ด้วย `node scripts/capture-manual.mjs export`)*

---

## 5.2 Export JSON — ข้อมูลดิบไว้วิเคราะห์ต่อ

ปุ่ม **Export JSON** อยู่ถัดจาก Export Excel พฤติกรรมปุ่มเหมือนกัน: ต้องเลือก job ก่อน, มี spinner ระหว่างทำ, เสร็จแล้ว toast `Saved: <path>`

* **(แอปจริง)** เปิด Save File Dialog แล้วสร้างไฟล์ `.json` คืน path ที่เซฟ (`docs/03` §2 `ExportJSON`)
* เนื้อหาคือลิงก์ขาออกของ job นั้น **อ่านจาก SQLite ตรง ๆ** ฟิลด์ครบตาม contract `OutboundLink` (`docs/03` §1) เช่น `sourceUrl`, `targetRootDomain`, `anchorText`, `placement`, `status`, `domainAvailability`, `waybackFirstSeen`
* **จำนวน record ต้องเท่ากับจำนวนแถวใน DB** ของ job นั้นเป๊ะ ๆ — เทียบด้วย `SELECT COUNT(*) FROM outbound_links WHERE job_id = ?` (`SMOKE.md` ข้อ 6, เกณฑ์ M6) ถ้าไม่เท่าถือว่า export พัง
* เหมาะกับเอาไปวิเคราะห์ต่อด้วย script, นำเข้าเครื่องมืออื่น หรือเก็บเป็นหลักฐาน

**(โหมด mock)** เหมือน Excel: คืน path ปลอม `C:\Users\dev\Downloads\backlink-hunter-job-<id>.json` พร้อม toast เท่านั้น **ไม่มีไฟล์จริง**

**Export CSV** (amendment K): ปุ่ม **Export CSV** ถัดจาก Export JSON ส่งออกทุกแถวของ job เป็นไฟล์ `.csv` เดียว — UTF-8 มี BOM (เปิดใน Excel แล้วไทยไม่เพี้ยน), CRLF, quoting แบบ RFC4180 และ header ครบทุกคอลัมน์รวม Context Text/Flags/Score/Score Reasons; พฤติกรรมปุ่ม/toast เหมือน Excel/JSON ทุกอย่าง (`docs/03` §2 `ExportCSV`; โหมด mock คืน path ปลอม `.csv` เช่นเดียวกัน)

---

## 5.3 จัดการ Job ใน Sidebar

Sidebar ซ้ายมือแสดงรายการ **Scan Jobs** ทั้งหมด พร้อมปุ่ม **New Scan** ด้านบน

![Sidebar แสดงรายการ job พร้อมป้ายสถานะและเวลาสร้าง ด้านล่างมี Browser Health และป้าย Browser mock mode](img/dashboard.png)

*ภาพ: sidebar ในโหมด mock — job ใหม่สุดอยู่ด้านบน (ภาพ dashboard จากบทที่ 1)*

### แต่ละรายการแสดงอะไร

* **ชื่อ job** — สังเคราะห์จาก root domain ของ seed แรก + วันที่-เวลาเริ่ม เช่น `marketingoops.com 2026-12-11 13:40` (`docs/03` §2 `StartScan`)
* **ป้ายสถานะ** ของ job:

| ป้าย | สี | ความหมาย |
| :-- | :-- | :-- |
| Pending | เทา | สร้างแล้ว ยังไม่เริ่ม |
| Running | น้ำเงิน | กำลังสแกน |
| Paused | เหลือง | หยุดชั่วคราว คิวถูกเซฟไว้ |
| Completed | เขียว | สแกนจบครบ |
| Stopped | เทา | ผู้ใช้กด Stop |
| Failed | แดง | ล้มเหลว |

* **เวลาสร้าง** เช่น `11 Dec, 20:40` (วัน เดือนย่อ เวลา 24 ชม.)
* ในตัวอย่าง mock รายการเรียงใหม่สุดขึ้นก่อน

### สลับ job

คลิกที่รายการ job หนึ่ง ๆ:

* รายการนั้นถูก highlight เป็น active
* ตารางผลโหลดใหม่ของ job นั้น เริ่มที่หน้า 1 ล้างแถวที่เลือกไว้
* การ์ด stats, แถบ progress และปุ่ม Pause/Resume/Stop ด้านบนเปลี่ยนตาม job ที่เลือก
* TopActionBar แสดงชื่อ job พร้อมจำนวนหน้า `scanned/discovered`

รายละเอียดปุ่ม Pause/Resume/Stop อยู่ใน[บทที่ 2](02-scanning.md)

### ลบ job — มี dialog ยืนยันก่อนเสมอ

1. เอาเมาส์ชี้รายการ job → ไอคอนถังขยะปรากฏทางขวา
2. คลิก → dialog **"Delete this job?"** เปิดขึ้น พร้อมข้อความว่า job นั้น (ระบุชื่อ) **และลิงก์ขาออกทั้งหมดของมันจะถูกลบถาวรจากฐานข้อมูล**
3. เลือก **Cancel** (ยกเลิก) หรือ **Delete** (ปุ่มแดง)

สิ่งที่ถูกลบในแอปจริง: ตัว job + แถว `outbound_links` ทั้งหมดของ job + คิว `crawl_queue` ของ job (ตารางลูกตั้ง `ON DELETE CASCADE` ไว้ใน schema — `docs/03` §3) ลบแล้วกู้คืนไม่ได้

หลังลบ: มี toast `Job deleted` และแอปเลือก job ถัดไปให้อัตโนมัติ ถ้าไม่เหลือ job เลย หน้าจอกลับสู่สถานะว่าง

**(โหมด mock)** การลบทำงานเหมือนกันแต่ลบจากข้อมูลในหน่วยความจำ ไม่ใช่ SQLite จริง

### Resume ข้ามการปิด-เปิดโปรแกรม (ฟีเจอร์ backend)

**(แอปจริง)** จุดขายสำคัญ: สแกนค้างไว้แล้วปิดโปรแกรมได้

* `PauseScan` เซฟสถานะคิวลง DB (`docs/03` §2)
* `ResumeScan` โหลดเฉพาะแถว `crawl_queue` ที่ `state='QUEUED'` มาทำต่อ และ**ข้าม**แถว `state='VISITED'` — ไม่สแกนซ้ำหน้าที่ทำแล้ว
* ขั้นตอน smoke ที่ใช้ตรวจ (`SMOKE.md` ข้อ 4): สแกนเว็บ 30 หน้า → หยุดที่ 10/30 → ปิดโปรแกรม → เปิดใหม่ → กด Resume → ต้องเริ่มที่หน้าที่ 11 ไม่ย้อนไปสแกน 10 หน้าแรก

**(โหมด mock)** ข้อมูลอยู่ใน RAM ของเบราว์เซอร์เท่านั้น **refresh หน้าเมื่อไรข้อมูลหาย** แล้วกลับเป็น job ตัวอย่าง 3 รายการเดิม ปุ่ม Resume ใน mock แค่จำลองการสแกนต่อภายใน session เดียว ไม่ใช่ resume ข้าม session จริง — ฟีเจอร์นี้ต้องรอ Go backend + SQLite (milestone M1/M9 ใน `docs/00-build-plan.md`)

---

## 5.4 Troubleshooting — อาการ → สาเหตุ → วิธีแก้

| อาการ | สาเหตุ | วิธีแก้ |
| :-- | :-- | :-- |
| มุมซ้ายล่างมีป้าย **"Browser mock mode"** | เปิด UI ในเบราว์เซอร์ธรรมดา ยังไม่มี Go backend ต่ออยู่ (`window.go` ไม่มีอยู่) | ไม่ใช่ error — เป็นโหมด preview ข้อมูลจำลอง ถ้าต้องการของจริงต้อง build `.exe` ผ่าน Wails (ยังอยู่ในแผน M9, `docs/00`) ป้ายจะหายเองเมื่อรันใน Wails shell |
| Browser Health มุมซ้ายล่างขึ้นจุดแดง **"Chrome/Edge not found"** / "JS_RENDER mode unavailable" | เครื่องไม่มี Chrome/Edge — backend จริงใช้ `launcher.LookPath()` หา browser ที่ติดตั้งแล้ว ไม่ดาวน์โหลด Chromium ใหม่ (`docs/04` §2.3) | ติดตั้ง Google Chrome หรือ Microsoft Edge แล้วเปิดโปรแกรมใหม่ โหมด `JS_RENDER`/`HYBRID` จะพร้อมใช้ **(โหมด mock)** ตัวชี้วัดนี้จำลองว่า ok เสมอ จึงไม่สะท้อนเครื่องจริง |
| แถวขึ้นสถานะ **BLOCKED_WAF** (HTTP 403/429/503) | เว็บปลายทางบล็อกด้วย WAF/Cloudflare หรือชน rate limit — **ยังสรุปไม่ได้ว่าลิงก์เสีย** (`docs/04` §2.5 ห้ามสรุปว่าเสีย) | อย่าตีความเป็นลิงก์พัง เลือกแถวแล้วกด **Recheck Selected** ทีหลังเพื่อเช็กซ้ำ ระบบไม่พยายาม bypass WAF (`docs/01` §4) |
| Availability ขึ้น **MANUAL_CHECK** | RDAP ตอบ 429/5xx หรือ WHOIS ของ `.th` timeout/ตอบคลุมเครือ — ระบบเลือกปลอดภัยไว้ก่อน ไม่เดามั่ว (`docs/04` §2.6) | เช็กด้วยมือ: โดเมน `.th` เปิด `https://www.thnic.co.th/whois/` (มีปุ่มลัดในตาราง) โดเมนอื่นเช็กที่ registrar หรือใช้ quick action Whois แล้วค่อย Recheck ภายหลัง |
| สับสน **DEAD_DOMAIN** กับ **BROKEN_404** | คนละความหมาย: `BROKEN_404` = หน้าหาย (404/410) แต่โดเมนยังมีเจ้าของ; `DEAD_DOMAIN` = DNS ไม่พบโดเมน หลัง retry 2 รอบ + ยืนยัน NS แล้ว (`docs/04` §2.5) | ดูคอลัมน์ Status คู่กับ Availability: `DEAD_DOMAIN` + `AVAILABLE` คือเป้าล่าโดเมนหมดอายุ; `BROKEN_404` คือเป้า Broken Link Building — คนละ workflow (อ่าน[บทที่ 3](03-results.md)) |
| ตารางว่างเปล่าหลังใช้ filter | เงื่อนไขกรอง/preset/คำค้นรวมกันแล้วไม่ตรงแถวใดเลย | กดปุ่ม **Reset** ในแถบ filter (ล้างทุกเงื่อนไข) หรือสลับไปแท็บ **All Links** และล้างช่อง search |
| พิมพ์ search แล้วผลไม่มาทันที / ตารางอัปเดตช้าระหว่างสแกน | จงใจ debounce: search รอ ~300 ms หลังหยุดพิมพ์ (`LinksFilterBar.tsx`) และระหว่างสแกนตารางรีเฟรชทุก ~1.5 วินาที (`docs/05` §3.2) กัน UI ค้าง | ไม่ใช่บั๊ก — รอสักครู่ผลจะตามมาเอง ตัวเลข stats อัปเดตเร็วกว่าตาราง |
| Build `.exe` ไม่ได้ / พิมพ์ `wails` แล้วไม่รู้จักคำสั่ง | ยังไม่ติดตั้ง **wails CLI** (ตรวจแล้วไม่พบใน PATH — `docs/00` §0) และโปรแกรม Wails v2 บน Windows ใช้ **WebView2** เป็น shell แสดงผล (`docs/02` §1) | ติดตั้ง wails CLI ก่อน, ตรวจว่าเครื่องมี WebView2 Runtime (ถ้าไม่มีให้ลงจาก Microsoft), build frontend ให้ได้ `frontend/out` แล้วรัน `wails build -clean` → ได้ `build/bin/BacklinkDomainHunter.exe` (ขั้นตอน M9) |

---

## 5.5 FAQ

| คำถาม | คำตอบ |
| :-- | :-- |
| สแกนแต่ละครั้งเสียเงินไหม? | **ไม่เสีย** โปรแกรมรันบนเครื่องคุณเอง ไม่เสียค่ารายเดือน (`docs/01` §2) ใช้บริการสาธารณะฟรี: RDAP, WHOIS, Wayback CDX API ไม่มี API key เสียเงินใน MVP — ส่วน SEO metric API แบบเสียเงิน (DataForSEO/Moz) เป็น Phase 2 และใช้ key ของผู้ใช้เอง (`docs/01` §3) |
| ทะลุ Cloudflare / bypass WAF ให้ไหม? | **ไม่** เป็น non-goal โดยตั้งใจ (`docs/01` §4) เจอ Cloudflare Turnstile/WAF บล็อกก็บันทึก `BLOCKED_WAF` ตรง ๆ แล้วข้ามไป ไม่ยิงซ้ำจนโดนแบน IP และไม่ bypass captcha/auth |
| สแกนเว็บ Next.js / React ได้ไหม? | **ได้** โหมด `JS_RENDER` ใช้ headless Chrome/Edge บนเครื่องคุณ (go-rod) รอ hydration + auto-scroll เก็บ link client-side ครบ (`docs/04` §2.3) โหมด `HYBRID` สลับไป render อัตโนมัติเมื่อเจอ `<div id="__next">`/`<div id="root">` ที่มีลิงก์น้อย เงื่อนไขคือเครื่องต้องติดตั้ง Chrome/Edge |
| ข้อมูลเก็บไว้ที่ไหน? | **(แอปจริง)** ไฟล์ SQLite `app_data.db` ที่ `os.UserConfigDir()/backlink-domain-hunter/app_data.db` (`docs/03` §3) บน Windows คือ `C:\Users\<ชื่อผู้ใช้>\AppData\Roaming\backlink-domain-hunter\app_data.db` — จงใจไม่วางข้าง `.exe` เพราะ `Program Files` เขียนไม่ได้ **(โหมด mock)** อยู่ใน RAM เท่านั้น refresh แล้วหาย |

---

## 5.6 อ่านต่อ

* [บทที่ 1 — เริ่มต้นใช้งาน](01-getting-started.md): รัน preview, โหมด mock, browser health, สิ่งที่ยังขาด
* [บทที่ 2 — การสแกน](02-scanning.md) และ[บทที่ 4 — คัดกรองผล](04-triage.md): Pause/Resume/Stop, filters, Recheck ที่อ้างถึงในบทนี้
* [สารบัญคู่มือทั้งหมด](README.md)
* เอกสารวิศวกรรม:
  * [`docs/00-build-plan.md`](../00-build-plan.md) — milestone ทั้งหมด โดยเฉพาะ M6 (exporters) และ M9 (build `.exe`)
  * [`SMOKE.md`](../../SMOKE.md) — checklist ตรวจด้วยมือ ข้อ 4 (Resume ข้าม session), ข้อ 5 (Excel 3 ชีต ไทยไม่เพี้ยน), ข้อ 6 (JSON ตรง DB)