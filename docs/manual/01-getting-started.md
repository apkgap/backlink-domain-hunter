# บทที่ 1 — เริ่มต้นใช้งาน (Getting Started)

บทนี้พาคุณรู้จัก Backlink Domain Hunter ตั้งแต่ศูนย์ โปรแกรมนี้ทำอะไร ยังไม่ทำอะไร รันหน้าจอ preview ขึ้นมาได้อย่างไร แล้วอ่านหน้าจอแรกให้เป็น ก่อนข้ามไปบทถัดไป

> **สถานะวันนี้ (11 ธ.ค. 2026):** โปรแกรมยังเป็น **preview ของ frontend เท่านั้น** รันในเบราว์เซอร์กับ backend จำลอง (mock) ยังไม่มีตัวสแกนจริง และยังไม่มีไฟล์ `.exe` ตัวเลขและแถวทุกอย่างในภาพคู่มือเป็นข้อมูลจำลอง ไม่ใช่ผลสแกนจริง คู่มือจะบอกจุดที่เป็น mock ตรงๆ ทุกจุด

---

## 1. โปรแกรมนี้คืออะไร

Backlink Domain Hunter คือเครื่องมือเดสก์ท็อปสำหรับ Windows สำหรับคนทำ SEO และสายล่าโดเมน เป้าหมายสุดท้ายเป็นไฟล์ `.exe` ไฟล์เดียว สร้างด้วย Wails v2 โดยฝังหน้าเว็บ (Next.js แบบ static export) ไว้ใน exe เลย ไม่ต้องติดตั้งเซิร์ฟเวอร์ใดๆ บนเครื่องผู้ใช้

งานหลักของโปรแกรมมี 3 อย่าง

| สิ่งที่หา | ความหมาย | เอาไปทำอะไร |
| :-- | :-- | :-- |
| Outbound backlinks | ลิงก์ที่เว็บเป้าหมายยิงออกไปหาเว็บอื่น | แกะรอยว่าเว็บไหนรับ guest post / วิเคราะห์คู่แข่ง |
| Broken 404 | หน้าปลายทางถูกลบ (`404`/`410`) แต่โดเมนยังมีเจ้าของ | ทำ Broken Link Building ขอเปลี่ยนลิงก์เสียมาชี้เว็บเรา |
| Expired domains | โดเมนปลายทางหมดอายุ DNS ไม่ตอบ แล้วตรวจยืนยันว่าว่างจริง | จดโดเมนกลับมาในราคาปกติ หรือทำ 301 redirect |

จุดขายตามสเปก (`docs/01-product-and-business-spec.md`)

1. **รันบนเครื่องตัวเอง ไม่มีค่ารายเดือน** — เป็นเครื่องมือเดสก์ท็อป ไม่ใช่บริการ SaaS แบบ subscription
2. **สแกนเว็บ JavaScript ได้จริง** เว็บ Next.js/React/Vue ที่โหลดลิงก์ด้วย JS จะถูกเรนเดอร์ด้วยโหมด `JS_RENDER` ซึ่งใช้ Chrome/Edge บนเครื่องคุณ (ผ่าน go-rod) ไม่ใช่แค่ดึง HTML ดิบ
3. มี 3 โหมดสแกน: `Fast HTTP` (เว็บ static/WordPress), `JS_RENDER` (เว็บ SPA), และ `Auto/Hybrid` (เริ่มแบบเร็ว แล้วสลับไปเรนเดอร์เมื่อเจอเว็บ JS)
4. ผลบันทึกใน SQLite บนเครื่อง หยุดแล้วสแกนต่อได้ และ export เป็น Excel (3 ชีต) หรือ JSON

### สิ่งที่โปรแกรมไม่ทำ (โดยตั้งใจ)

* **ไม่สร้างฐานข้อมูล backlink ขาเข้า (inbound) ทั่วโลก** แบบ Ahrefs/Majestic — โปรแกรมเจาะ outbound links จากเว็บที่คุณระบุเท่านั้น
* **ไม่ bypass CAPTCHA หรือ WAF** ถ้าเจอ Cloudflare/WAF บล็อก โปรแกรมจะบันทึกสถานะ `BLOCKED_WAF` ตรงๆ แล้วข้ามไป ไม่พยายามยิงซ้ำจนโดนแบน IP ดังนั้น `BLOCKED_WAF` ไม่ได้แปลว่าลิงก์เสีย
* **ไม่รัน Node.js server บนเครื่องผู้ใช้** ตัวจริงเป็น exe เดียวล้วนๆ (ส่วน preview ในบทนี้รันในเบราว์เซอร์ระหว่างพัฒนาเท่านั้น)

---

## 2. สถานะปัจจุบัน: มีหน้าจอแล้ว ยังไม่มีตัวสแกนจริง

พูดตรงๆ: วันนี้มีแค่ **frontend + mock backend** ส่วนที่เป็น Go ยังไม่ต่อเข้า UI และยัง build เป็น exe ไม่ได้

| ส่วนประกอบ | สถานะวันนี้ |
| :-- | :-- |
| Frontend (Next.js + shadcn/ui, ธีมมืด, UI ภาษาอังกฤษ) | ✅ ใช้ได้ครบทุกหน้าจอ |
| Mock backend ในเบราว์เซอร์ (`frontend/src/lib/mock-backend.ts`) | ✅ จำลองครบทุกปุ่ม: สแกน, กรอง, recheck, export |
| Go foundation (`internal/models`, `internal/storage`, `internal/logger`) | 🟡 มีโค้ดบางส่วนแล้ว แต่ยังไม่ถูกเรียกใช้จาก UI |
| Go backend ตัวสแกน (crawler, checker, Wails app, `main.go`) | ❌ ยังไม่เขียน |
| Wails CLI (`wails`) | ❌ ยังไม่ติดตั้งบนเครื่องนี้ (ตรวจจริง 11 ธ.ค. 2026) |
| ไฟล์ `.exe` สำหรับผู้ใช้ | ❌ ยังไม่มี — อยู่ในแผนขั้น M9 ตาม `docs/00-build-plan.md` |

### โหมด mock ทำงานอย่างไร

ตัวเชื่อมชื่อ `frontend/src/lib/wails-bridge.ts` จะเช็กก่อนทุกคำสั่งว่ารันอยู่ใน Wails หรือไม่ (ดู `window.go`)

* **ใน exe จริง:** มี `window.go` → ทุกคำสั่งเรียก Go backend แท้
* **ในเบราว์เซอร์ธรรมดา (preview วันนี้):** ไม่มี `window.go` → ทุกคำสั่งตกไปที่ mock backend ซึ่งจำลองข้อมูลในหน่วยความจำ

ผลที่ตามมาซึ่งคุณต้องรู้ก่อนใช้งาน preview

1. **มีงานตัวอย่าง 3 งานเสมอ** (ดูตารางในหัวข้อ 4) ไม่ได้สแกนเว็บจริง
2. **ข้อมูลอยู่ในแรมเท่านั้น** กด refresh เมื่อไร ทุกอย่างกลับสู่ค่าเริ่มต้น งานที่คุณสร้างเองจะหาย
3. **งานสถานะ `Running` จะสแกนเสร็จเองในไม่กี่วินาที** แล้วเปลี่ยนเป็น `Completed` เพราะเป็น simulation ไม่ใช่การ crawl จริง
4. **ปุ่ม Export ยังไม่สร้างไฟล์จริง** mock คืนค่าเป็น path ปลอม (เช่น `C:\Users\dev\Downloads\...`) รายละเอียดอยู่บทที่ 5
5. **ไฟ "Chrome detected" เป็นค่าคงที่ของ mock** ไม่ได้ตรวจเครื่องคุณจริง (ดูหัวข้อ 4.2)

---

## 3. รัน preview บนเครื่องคุณ

### 3.1 สิ่งที่ต้องมี

ค่าในตารางตรวจจริงบนเครื่องพัฒนาเมื่อ 11 ธ.ค. 2026 (ตาม `docs/00-build-plan.md` §0 และตรวจซ้ำวันนี้)

| รายการ | สถานะบนเครื่องนี้ | จำเป็นสำหรับ |
| :-- | :-- | :-- |
| Node.js | ✅ v24.16.0 | รัน dev server และ build frontend |
| npm | ✅ 11.13.0 | ติดตั้ง dependency |
| Chrome หรือ Edge | ✅ Chrome ที่ `C:\Program Files\Google\Chrome\Application\chrome.exe` | โหมด `JS_RENDER` ของตัวจริง (preview ยังไม่เรนเดอร์จริง) และใช้ถ่าย screenshot คู่มือ |
| WebView2 runtime | ✅ เวอร์ชัน 158.0.4370.61 | หน้าต่างของ exe จริง (Wails v2 บน Windows ใช้ WebView2) |
| Go | ✅ go1.27.4 windows/amd64 | build backend ในอนาคต |
| Wails CLI | ❌ ไม่พบใน PATH | build `.exe` — วันนี้ยังทำไม่ได้ |
| gcc | ❌ ไม่พบใน PATH | ไม่จำเป็นสำหรับ build ตามแผน (โปรไฟล์ CGO-free) |

สรุป: วันนี้คุณรัน **preview** ได้ทันที แต่จะ build **exe จริง** ยังไม่ได้ เพราะขาดทั้งโค้ด Go backend และ Wails CLI

### 3.2 วิธีที่ 1 — dev server (ระหว่างพัฒนา)

1. เปิด terminal ที่โฟลเดอร์ `frontend/`
2. รัน `npm install` ถ้ายังไม่มี `node_modules`
3. รัน `npm run dev`
4. เปิดเบราว์เซอร์ที่ `http://localhost:3000`

### 3.3 วิธีที่ 2 — static export (รูปแบบเดียวกับที่จะฝังใน exe)

1. เปิด terminal ที่โฟลเดอร์ `frontend/`
2. รัน `npm run build` — ได้โฟลเดอร์ static ที่ `frontend/out` (ตั้งค่า `output: "export"` ใน `next.config.mjs`)
3. เปิด static server ชี้ไปที่โฟลเดอร์นั้น เช่น `npx --yes serve frontend/out -l 4173`
4. เปิดเบราว์เซอร์ที่ `http://localhost:4173` — **บนเครื่องพัฒนามี server รันอยู่แล้วที่ port นี้** เปิดได้เลย

ทั้งสองวิธีได้ UI เหมือนกัน และเข้าโหมด mock เหมือนกัน เพราะไม่มี `window.go` ของ Wails

---

## 4. หน้าจอแรก: อ่าน sidebar ให้เป็น

เปิดแอปขึ้นมาครั้งแรก คุณจะเห็นหน้าตาแบบนี้

![หน้าจอแรกเมื่อเปิดแอป — sidebar ซ้ายมีรายการงาน 3 งาน มุมล่างซ้ายมีไฟเขียว Chrome detected และป้าย Browser mock mode](img/dashboard.png)

*ภาพที่ 1 — หน้าจอเต็มเมื่อเปิดแอป: ฝั่งซ้ายคือ sidebar (รายการงาน + สถานะ browser) ฝั่งขวาคือ workspace ของงานที่ถูกเลือกอัตโนมัติ*

ไล่ดูทีละจุด

1. **หัว sidebar** — ชื่อโปรแกรม "Backlink Domain Hunter" พร้อมคำโปรย `Outbound links · 404s · expired domains`
2. **ปุ่ม `+ New Scan`** — เปิดฟอร์มสร้างงานสแกนใหม่ (อ่านทุกฟิลด์ในบทที่ 2)
3. **กลุ่ม `Scan Jobs`** — ประวัติงานทั้งหมด เรียงจากใหม่ไปเก่า ใน preview มีงาน mock 3 งาน:

   | ชื่องาน | สถานะเริ่มต้น | หมายเหตุ |
   | :-- | :-- | :-- |
   | `marketingoops.com 2026-12-11 13:40` | `Running` | งานจำลองกำลังสแกน ตัวเลขขยับเอง |
   | `siamtechblog.co.th 2026-12-10 09:15` | `Completed` | สแกนเสร็จแล้ว 236 ลิงก์ |
   | `reviewdee.in.th 2026-12-09 20:05` | `Stopped` | ถูกหยุดไว้ที่ 18/60 หน้า |

   แต่ละแถวแสดงชื่องาน ป้ายสถานะ และวันที่-เวลาสร้างตามเวลาเครื่อง (รูปแบบเช่น `11 Dec, 20:40`) เมื่อชี้เมาส์ค้างที่แถวจะมีไอคอนถังขยะโผล่มาทางขวา กดแล้วมีกล่องยืนยันก่อนลบ
4. **แอปเลือกงานล่าสุดให้เองเมื่อเปิด** — ในภาพคืองาน `marketingoops.com` ฝั่งขวาจึงแสดง workspace ทันที ไม่ต้องคลิกอะไรก่อน
5. **เท้า sidebar (มุมล่างซ้าย)** — ไฟสถานะ browser และป้ายโหมด mock ดูหัวข้อถัดไป

### 4.1 ป้าย `Browser mock mode` หมายถึงอะไร

ป้ายนี้ขึ้น**เฉพาะเมื่อรันนอก Wails** (เปิดในเบราว์เซอร์ธรรมดาแบบ preview วันนี้) แปลว่า "ยังไม่มี Go backend ต่ออยู่ ทุกอย่างคือข้อมูลจำลอง" เมื่อไรที่คุณรันใน exe จริง ป้ายนี้จะหายไปเอง เพราะ bridge เรียก Go แท้แล้ว

### 4.2 ไฟสถานะ browser (`Chrome detected` + path)

มุมล่างซ้ายบอกความพร้อมของโหมด `JS_RENDER` ซึ่งต้องใช้ Chrome/Edge บนเครื่อง

| สิ่งที่เห็น | ความหมาย |
| :-- | :-- |
| จุดเขียว + `Chrome detected` + path ใต้ชื่อ | พบเบราว์เซอร์ โหมด `JS_RENDER` พร้อมใช้ |
| จุดแดง + `Chrome/Edge not found` / `JS_RENDER mode unavailable` | ไม่พบเบราว์เซอร์ โหมด `JS_RENDER` ใช้ไม่ได้ |
| `Checking browser…` | กำลังตรวจ (ขึ้นชั่วครู่ตอนเปิดแอป) |

**ข้อควรระวังของ preview:** ค่าที่เห็นวันนี้เป็น **mock คงที่** — mock คืน `Chrome` + path `C:\Program Files\Google\Chrome\Application\chrome.exe` + สถานะ `ok` เสมอ ไม่ว่าเครื่องคุณจะมี Chrome จริงหรือไม่ก็ตาม ใน exe จริง backend จะตรวจเครื่องจริงแล้วส่งค่า `browser` / `path` / `status` กลับมาตาม contract

---

## 5. เลือกงาน แล้วดู workspace

1. คลิกชื่องานใน sidebar เช่น `marketingoops.com 2026-12-11 13:40`
2. แถวที่เลือกจะ highlight และ workspace ฝั่งขวาโหลดผลของงานนั้น (หน้าเดียวทั้งแอป ไม่มี URL แยกต่องาน)
3. อ่าน workspace จากบนลงล่างตามตารางด้านล่าง

![workspace ของงานที่เลือก — แถบ progress, การ์ดสรุป 4 ใบ, ตารางผล และ Live Log ด้านล่าง ตัวเลขขยับเพราะงานจำลองกำลังสแกน](img/job.png)

*ภาพที่ 2 — workspace หลังคลิกงานใน sidebar: สังเกตแถบ progress (140/210 หน้า), การ์ดสรุป 4 ใบ, แถว `github.com` ที่เป็น Dead Domain + Available และ Live Log ล่างสุดที่มี 1 บรรทัด*

| ส่วน | ตำแหน่ง | ทำหน้าที่ |
| :-- | :-- | :-- |
| Top action bar | บนสุด | ชื่องาน, `x/y pages scanned`, ป้ายสถานะ, ปุ่ม `Pause`/`Stop` (หรือ `Resume`/`Stop` เมื่อ paused), ปุ่ม `Export Excel` / `Export JSON` |
| Progress banner | ใต้แถบปุ่ม | ขั้นตอนปัจจุบัน (เช่น `Crawling`), URL ที่กำลังสแกน, แถบ progress, จำนวนคิวที่เหลือ |
| การ์ดสรุป 4 ใบ | กลางจอ | `Total Outbound`, `Broken 404`, `Dead Domains`, `Available Domains` — อัปเดตสดระหว่างสแกน |
| Preset tabs | เหนือตาราง | `All Links`, `Available Domains` (มี badge เขียวบอกจำนวน), `Broken 404 (In-Content)`, `Needs Manual Check` |
| แถบกรอง | เหนือตาราง | ช่องค้นหา, ตัวกรอง status/availability/placement/type, ปุ่ม `Reset`, ปุ่ม `Recheck Selected` |
| ตารางผล | กลางจอ | 1 แถว = 1 outbound link คอลัมน์: Target, Source, Placement, Type, HTTP, Status, Availability, Wayback, Actions |
| Live Log | ล่างสุด (พับได้) | log การทำงานสด พร้อมจำนวนบรรทัดและปุ่ม `Clear` — ในภาพมี `RDAP rate limit hit, backing off 2s…` |

ป้ายสถานะงานมีความหมายดังนี้

| Badge | ความหมาย | ปุ่มที่เห็นบน action bar |
| :-- | :-- | :-- |
| `Running` | กำลังสแกน | `Pause`, `Stop` |
| `Paused` | หยุดชั่วคราว คิวถูกเก็บไว้ | `Resume`, `Stop` |
| `Completed` | สแกนเสร็จ | ไม่มี (export อย่างเดียว) |
| `Stopped` | ถูกสั่งหยุด | ไม่มี (export อย่างเดียว) |

จุดน่าสนใจในภาพที่ 2 ซึ่งควรชี้ให้ดู

* แถว `github.com` เป็น `Dead Domain` + `Available` พร้อมคอลัมน์ Wayback (`2016-12-15`, `71 mo`) และไอคอนทางลัด 4 ตัวท้ายแถว: เปิด Wayback history, คัดลอกชื่อโดเมน, เปิด Ahrefs backlink checker, เปิดหน้าเช็ก registrar — รายละเอียดอยู่บทที่ 3 และ 4
* ตัวเลขในการ์ดและแถบ progress **ขยับเอง** เพราะงาน mock สถานะ `Running` กำลัง simulate การสแกน รอสักครู่จะขึ้น `Completed` เอง
* ถ้าตารางว่างเพราะกรองแล้วไม่เจอแถว จะขึ้น `No links match` ไม่ใช่ error

> จำไว้ว่าตัวเลขทั้งหมดคือ mock: กด refresh แล้วงาน `Running` จะกลับไปเริ่มใหม่ที่ 64/210 หน้า และงานที่คุณสร้างเองจะหายหมด (ข้อมูลอยู่ในแรม)

---

## 6. อ่านต่อ

* [บทที่ 2 — สร้างงานสแกน](02-scanning.md): ทุกฟิลด์ในฟอร์ม New Scan, ค่าเริ่มต้น, โหมดสแกน, Pause/Resume/Stop และ Live Log
* [บทที่ 3 — อ่านตารางผล](03-results.md): ทุกคอลัมน์, ตารางสถานะ/availability/placement, ความหมายของ Wayback "เดือน", ตัวอย่างอ่านทีละแถว
* [บทที่ 4 — คัดกรองและ Recheck](04-triage.md): search, filters, preset tabs, sort, pagination, เลือกแถวแล้ว Recheck, quick actions
* [บทที่ 5 — Export และแก้ปัญหา](05-export-and-troubleshooting.md): Export Excel 3 ชีต / JSON, จัดการงาน, troubleshooting, FAQ
* [สารบัญคู่มือ](README.md)