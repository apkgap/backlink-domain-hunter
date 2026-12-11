# บทที่ 2 — สร้างและควบคุมงานสแกน

บทนี้พาคุณสร้างงานสแกนใหม่ตั้งแต่ต้น แล้วควบคุมมันระหว่างทำงาน: ดูความคืบหน้า, Pause / Resume / Stop และอ่าน Live Log

> **สถานะปัจจุบัน:** คู่มือนี้เขียนจาก frontend preview ที่ต่อ **mock backend** (ยังไม่มี Go backend / ไฟล์ `.exe` ของ Wails) ตัวเลข แถว และข้อความ log ในภาพทั้งหมดเป็น **ข้อมูลจำลอง** ไม่ใช่ผลสแกนจริง จุดไหนที่เป็น mock หรือยังไม่ implement จะกำกับไว้ตรงๆ

---

## 2.1 เปิดหน้าต่าง New Scan

1. ดูที่แถบซ้ายมือ ด้านบนสุดมีปุ่ม **`+ New Scan`**
2. คลิกปุ่มนั้น หน้าต่าง modal **New Scan** จะเปิดขึ้น
3. ถ้ายังไม่ได้เลือกงาน (พื้นที่ตารางแสดงสถานะว่าง "No job selected") จะมีปุ่ม **New Scan** ให้คลิกได้เช่นกัน (เปิด modal เดียวกัน)

สิ่งแรกที่ต้องรู้: **modal นี้ไม่มีช่องให้ตั้งชื่องาน** ชื่อ job ถูกสร้างอัตโนมัติจาก seed แรก + วัน-เวลาเริ่ม (ดูหัวข้อ 2.3) คุณจึงไม่ต้องคิดชื่อเอง

ตัว modal มีพื้นที่เลื่อนภายใน (scroll) ฟิลด์ส่วนล่าง (สวิตช์ตรวจโดเมน / Wayback / exclude social และช่อง ignore hosts) อยู่ต่ำกว่าขอบจอในภาพประกอบ ต้องเลื่อนลงภายใน modal จึงเห็นครบ

ภาพประกอบของ modal อยู่ในหัวข้อ 2.7 ขั้นที่ 2

---

## 2.2 ทุกฟิลด์ใน New Scan (เรียงตามลำดับบนหน้าจอ)

ค่าเริ่มต้นยึดตาม contract ที่ freeze แล้ว (`docs/03-contracts-and-database-schema.md` §1, `ScanConfig`) และ `frontend/src/lib/scan-config.ts` ตรงกับที่แสดงใน `NewScanModal.tsx`

| ฟิลด์ | ความหมาย | ค่าเริ่มต้น |
| :-- | :-- | :-- |
| **Seed URLs** (textarea) | รายการเว็บตั้งต้นที่จะ crawl บรรทัดละหนึ่ง URL รับเฉพาะ `http://` / `https://` ระบบตัดช่องว่างหัวท้ายและกันซ้ำให้ | ว่าง (placeholder `https://www.example.co.th/`, `https://blog.example.com/`) |
| **Crawl mode** (select) | วิธีดึงหน้าเว็บ: `FAST_HTTP` / `JS_RENDER` / `HYBRID` (ดูหัวข้อ 2.2.1) | `Hybrid` (`HYBRID`) |
| **Max pages / site** | เพดานจำนวนหน้าที่ crawl ต่อหนึ่ง seed (กัน crawl ไม่จบ) | `100` |
| **JS render wait (ms)** | เวลารอให้หน้า JS render เสร็จก่อนดึงลิงก์ (มิลลิวินาที) | `2000` |
| **Crawl workers** | จำนวน worker crawl พร้อมกัน (ขนาน) | `5` (ถ้าเลือก `JS_RENDER` จะปรับเป็น `2` อัตโนมัติ) |
| **Check workers** | จำนวน worker ตรวจลิงก์พร้อมกัน (HTTP / DNS / RDAP / Wayback) | `10` |
| **Min delay (ms)** | ดีเลย์ต่ำสุดระหว่าง request (กันโดนแบน) | `500` |
| **Max delay (ms)** | ดีเลย์สูงสุดระหว่าง request (สุ่มระหว่าง min–max) | `1200` |
| **Discover via sitemap.xml** (switch) | อ่าน `robots.txt` → `sitemap.xml` เพื่อหา URL ก่อน crawl DOM | เปิด |
| **Auto-scroll in JS mode** (switch) | เลื่อนหน้าอัตโนมัติตอน render เพื่อกระตุ้นลิงก์แบบ lazy-load | เปิด |
| **Check HTTP status** (switch) | ยิงเช็กสถานะแต่ละ URL ปลายทาง: 200 / 404 / WAF / timeout | เปิด |
| **Check domain availability** (switch) | ตรวจว่าโดเมนที่ตายยังว่างอยู่ด้วย RDAP / WHOIS (`.th` ใช้ THNIC) | เปิด |
| **Check Wayback history** (switch) | ดึงวันที่พบครั้งแรก + จำนวนเดือน snapshot จาก Wayback Machine | เปิด |
| **Exclude social networks** (switch) | ข้ามโซเชียล: facebook / x / instagram / line / youtube ฯลฯ | เปิด |
| **Custom ignore hosts** (textarea) | โดเมนเพิ่มเติมที่ต้องการข้าม คั่นด้วย comma หรือขึ้นบรรทัดใหม่ | ว่าง (placeholder `shopee.co.th, lazada.co.th`) |

ปุ่มท้าย modal: **Cancel** (ปิดทิ้ง) และ **Start Scan** (เริ่มงาน)

### 2.2.1 เลือก Crawl mode ยังไง

| โหมด | ทำงานยังไง | เหมาะเมื่อ |
| :-- | :-- | :-- |
| **Fast HTTP** (`FAST_HTTP`) | `net/http` + `goquery` อ่าน HTML ดิบ เร็วสุด แต่ **มองไม่เห็นลิงก์ที่ JS สร้าง** | เว็บเนื้อหา static / บล็อกเก่า / ต้องการความเร็ว |
| **JS Render** (`JS_RENDER`) | เปิด headless Chrome/Edge จริง เห็นหน้าที่ render ด้วย Next.js / React | เว็บสมัยใหม่ / SPA ที่ลิงก์โผล่หลัง JS ทำงาน |
| **Hybrid** (`HYBRID`) | เริ่มด้วย Fast ก่อน ถ้าหน้าดูเหมือน render ฝั่ง client (ลิงก์น้อยผิดปกติ) ค่อย re-render ด้วย JS | ไม่แน่ใจ / คละกันหลายเว็บ — **ค่าเริ่มต้นที่แนะนำ** |

หมายเหตุ: การเปลี่ยนโหมดจะ **รีเซ็ต Crawl workers** ให้ (`JS_RENDER` = 2, โหมดอื่น = 5) เพราะ headless browser กินทรัพยากรกว่า

> **mock:** ใน preview การเลือกโหมดไม่ได้ยิง HTTP หรือเปิด browser จริง เป็นเพียงค่าที่ถูกบันทึกใน config และสะท้อนใน log / ตัวเลขจำลอง

### 2.2.2 Workers และ delay

- **Crawl workers** = ความขนานตอน crawl หน้า; **Check workers** = ความขนานตอนตรวจลิงก์ปลายทาง เพิ่มให้เร็วขึ้นแต่เพิ่มโหลดเครื่อง/เครือข่าย
- **Min/Max delay** = ช่วงสุ่มดีเลย์ระหว่าง request ต่อโฮสต์ ลดโอกาสโดน rate-limit / แบน ค่ามาก = ช้าแต่สุภาพ
- **JS render wait** ใช้เฉพาะเมื่อมีการ render JS; **Auto-scroll** ช่วยกระตุ้นลิงก์ lazy-load ตอน render

### 2.2.3 สวิตช์ตรวจและตัวกรอง

- ปิด **Check HTTP status** = ไม่ยิงเช็กสถานะปลายทาง (เร็วกว่า แต่ไม่รู้ 404 / WAF)
- ปิด **Check domain availability** = ไม่ถาม RDAP/WHOIS (ไม่รู้โดเมนว่าง)
- ปิด **Check Wayback history** = ไม่ดึงประวัติ Wayback (ไม่มีวันที่พบครั้งแรก / snapshot)
- **Exclude social networks** ตัดโซเชียลออกจากรายการเป้าหมาย (เทียบที่ระดับ eTLD+1)
- **Custom ignore hosts** ข้ามโดเมนที่คุณระบุเพิ่ม (เช่น marketplace) ระบบ lower-case และกันซ้ำให้ เทียบที่ eTLD+1

> **mock:** สวิตช์เหล่านี้กำหนดพฤติกรรมของ pipeline จริง ใน preview ผลจำลองอาจไม่สะท้อนทุกสวิตช์แบบ 1:1

---

## 2.3 การตรวจสอบค่า (Validation) และชื่องาน

### Seed ว่าง / ไม่ถูกต้อง

- กด **Start Scan** โดยไม่ใส่ seed (หรือใส่แต่บรรทัดที่ไม่ใช่ `http(s)://`) → ใต้ช่อง Seed URLs ขึ้นข้อความ:
  **"Enter at least one http(s) URL, one per line."**
- งาน **ไม่เริ่ม** modal ยังเปิดอยู่
- บรรทัดว่างและบรรทัดที่ไม่ขึ้นต้น `http://` / `https://` ถูก **ทิ้งเงียบๆ** ตอน parse (ไม่ error รายบรรทัด) ถ้าทิ้งแล้วเหลือ 0 จึง error ข้างบน
- ปุ่ม Start Scan **ยังคลิกได้** ตอน seed ว่าง (กดแล้วถึงโชว์ error); ปุ่มจะถูก disable เฉพาะเมื่อ delay ผิด หรือกำลังเริ่มงานอยู่

### Delay ผิดลำดับ

- ถ้า **Min delay > Max delay** → ใต้ช่อง Max delay ขึ้น:
  **"Max delay must be ≥ min delay."**
- ปุ่ม **Start Scan ถูก disable** จนกว่าจะแก้ให้ min ≤ max

### การ clamp ค่าตอนส่ง

ก่อนส่ง config ระบบบังคับค่าต่ำสุด: pages / crawl workers / check workers ≥ 1, min delay / JS wait ≥ 0 และ max delay ≥ min delay (กันค่าติดลบหรือศูนย์ที่ทำให้ pipeline พัง)

### ชื่องานถูกสร้างอัตโนมัติ

- ไม่มีช่องชื่อใน modal เพราะ `ScanConfig` ไม่มีฟิลด์ชื่อ แต่ตาราง `scan_jobs.name` เป็น `NOT NULL`
- backend จึงสังเคราะห์ชื่อ = **root domain ของ seed แรก + วัน-เวลาเริ่ม**
- ตัวอย่างจริงในภาพ: seed `https://marketingoops.com/` → ชื่อ **`marketingoops.com 2026-12-11 13:40`**
- รูปแบบ: `<root-domain> <YYYY-MM-DD HH:MM>`
- หมายเหตุ: backend จริงใช้ publicsuffix หา root domain; mock ใช้ eTLD+1 แบบง่าย ชื่อจึงอาจต่างจากของจริงเล็กน้อยในเคส TLD ซับซ้อน

---

## 2.4 เริ่มสแกนและดูความคืบหน้า

1. กด **Start Scan**
2. modal ปิด, มี toast **"Scan started"**, งานใหม่ถูกเลือกเป็น active job
3. แถบบน (Top Action Bar) แสดงชื่องาน + `X/Y pages scanned` + ป้ายสถานะ (เช่น Running)
4. **Progress banner** ปรากฏใต้แถบบน (เฉพาะตอนสถานะ `RUNNING` หรือ `PAUSED`)

### Progress banner บอกอะไร

| ส่วน | ความหมาย |
| :-- | :-- |
| **ป้าย stage** (ซ้าย) | ขั้นตอน: `Discovery` (หา URL), `Crawling` (crawl หน้า), `Checking links` (ตรวจลิงก์), `Done`; ถ้าหยุดชั่วคราวจะโชว์ **`Paused`** แทน |
| **URL ปัจจุบัน** (กลาง) | URL ที่กำลังทำ; ถ้าไม่มีจะโชว์ข้อความสรุปหรือชื่องานแทน |
| **`X/Y pages · queue N`** (ขวา) | หน้าที่สแกนแล้ว / หน้าที่พบทั้งหมด และจำนวนหน้าที่ยังรอในคิว |
| **แถบ progress** | เปอร์เซ็นต์ = pages scanned ÷ pages discovered |

เมื่อ job จบ (`COMPLETED`) หรือถูกหยุด (`STOPPED`) banner นี้จะ **หายไป** (เหลือแต่ตารางผล)

### การ์ดสถิติ 4 ใบ

| การ์ด | นับอะไร |
| :-- | :-- |
| **Total Outbound** | ลิงก์ออกภายนอกที่พบสะสมทั้งหมด ("external links found so far") |
| **Broken 404** | หน้าที่หาย (404/410) แต่ **โดเมนยังอยู่** ("pages gone, domain still alive") |
| **Dead Domains** | โดเมนที่ DNS lookup ล้มเหลวหลัง retry 2 รอบ ("DNS failed after 2 retries") |
| **Available Domains** | โดเมนที่ **ยืนยันว่าว่าง** ด้วย RDAP / WHOIS ("confirmed by RDAP / WHOIS") |

ค่าการ์ดอัปเดตสดจาก event `scan:progress` ระหว่างสแกน; เมื่อจบจะอ่านจากแถว job แทน

> ภาพรวมหน้าจอ job แบบเต็ม (ตารางผล + แถบบน + banner) ดู [`img/job.png`](img/job.png) ประกอบบทที่ 3
> **mock:** ตัวเลขในการ์ดและ banner เป็นค่าจำลองที่ไล่เพิ่มขึ้นตามเวลา ไม่ใช่ผลตรวจจริง

---

## 2.5 Pause / Resume / Stop

ปุ่มทั้งสามอยู่ **ขวาบนของ Top Action Bar** แสดงตามสถานะ:

| ปุ่ม | โชว์เมื่อ | ทำอะไรกับคิว | สิ่งที่คุณเห็น |
| :-- | :-- | :-- | :-- |
| **Pause** | `RUNNING` | หยุดรับงานใหม่ชั่วคราว **เซฟสถานะคิวลง DB** (ไม่ทิ้งงานค้าง) | ป้ายเปลี่ยนเป็น `Paused`, ปุ่ม Pause กลายเป็น **Resume**, banner ยังอยู่ |
| **Resume** | `PAUSED` | โหลดแถวคิวที่ `state='QUEUED'` มาทำต่อ **ข้าม** แถวที่ `VISITED` แล้ว | ป้ายกลับไปเป็น stage เดิม, ปุ่ม Resume กลายเป็น **Pause**, ตัวเลขเดินหน้าต่อ |
| **Stop** | `RUNNING` หรือ `PAUSED` | **ยกเลิกทันที** (cancel context + ปิด tab browser) คิวที่เหลือถูกทิ้ง | สถานะเป็น `STOPPED`, banner และปุ่ม Pause/Resume/Stop **หายไป**, ผลที่เก็บแล้วยังอยู่ |

ข้อแตกต่างสำคัญ: **Pause เก็บคิวไว้ทำต่อได้; Stop ทิ้งคิว** (แต่ลิงก์ที่สแกนไปแล้วไม่หาย)

> **mock:** ใน preview ปุ่มทั้งสาม **ทำงานได้ภายใน session** (จำลองการพัก/ทำต่อ/หยุด) แต่ไม่คงสถานะข้ามการ restart (ดูข้างล่าง)

### Resume ข้ามการ restart โปรแกรม

- นี่คือ **ฟีเจอร์ของ backend จริง**: คิวถูกเก็บในตาราง `crawl_queue` (SQLite) จึงปิดโปรแกรมแล้วเปิดใหม่ยัง Resume ต่อได้
- **ใน mock mode ทำไม่ได้**: คิวและสถานะอยู่ในหน่วยความจำของ browser เท่านั้น refresh / ปิดแล้วเปิดใหม่ mock จะ reset กลับเป็น job ตัวอย่างเริ่มต้น ไม่มีการ resume ข้าม restart
- สรุป: อย่าทดสอบ "resume ข้าม restart" ใน preview — มันยังไม่ implement ฝั่ง mock

---

## 2.6 Live Log console

### เปิด / ปิด

1. ดูที่ **แถบล่างสุด** ของหน้าจอ มีปุ่ม **`Live Log`** (ไอคอน terminal + ลูกศร)
2. คลิกเพื่อ **กาง** console ขึ้น; คลิกอีกครั้งเพื่อหุบ
3. ข้างปุ่มมี **badge ตัวเลข** = จำนวนบรรทัด log ที่เก็บอยู่
4. ตอน **หุบ** อยู่ จะโชว์ข้อความ log **บรรทัดล่าสุด** แบบตัดสั้นให้เหลือบเห็น
5. ตอนกาง console จะ **auto-scroll** ลงล่างสุดตามบรรทัดใหม่

### บรรทัด log หน้าตาเป็นยังไง

แต่ละบรรทัด = **เวลา** + **ป้าย level** + **ข้อความ**

| Level | สีป้าย | ใช้กับ |
| :-- | :-- | :-- |
| `INFO` | ฟ้า | เหตุการณ์ปกติ: เริ่มงาน, พบ sitemap, browser พร้อม, จบงาน |
| `WARN` | เหลือง | คำเตือน: โดน rate limit, ถูกหยุดโดยผู้ใช้ |
| `ERROR` | แดง | ข้อผิดพลาด: whois timeout ฯลฯ |

ตัวอย่างข้อความที่พบ (จาก mock):

- `Job #4 started (HYBRID, 2 seed(s))`
- `Found sitemap.xml (420 URLs)`
- `Browser ready (Chrome) — JS_RENDER available`
- `Switched to JS_RENDER for <root-domain>`
- `RDAP rate limit hit, backing off 2s…` (WARN)
- `whois.thnic.co.th timeout — marked MANUAL_CHECK` (ERROR)
- `Scan finished: 93 outbound links`
- `Job #4 paused — queue saved` / `Job #4 resumed from crawl_queue` / `Job #4 stopped by user`

ตอนยังไม่มี log จะเห็นข้อความ: *"Waiting for events… important crawl/check milestones appear here."*

### ปุ่ม Clear

- อยู่มุมขวาของแถบ Live Log
- กดแล้ว **ล้างบรรทัดทั้งหมด** (badge กลับเป็น 0)
- ปุ่ม **disable** ตอนยังไม่มี log (กดไม่ได้)
- การล้าง log **ไม่กระทบ** งานสแกนหรือตารางผล เป็นเพียงการเคลียร์หน้าจอ
- ระบบเก็บ log ล่าสุดไว้ **300 บรรทัด** (เก่ากว่านั้นถูกตัดทิ้งอัตโนมัติ)

> **mock:** ข้อความ log เหล่านี้เป็น **สคริปต์จำลอง** ที่ไล่ยิงตามเวลา ไม่ใช่เหตุการณ์เครือข่ายจริง

ภาพประกอบของ Live Log ที่กางอยู่ อยู่ในหัวข้อ 2.7 ขั้นที่ 9

---

## 2.7 ทีละขั้น: สร้างสแกนแรกแล้วดู Live Log

ทำตามขั้นต่อไปนี้ใน preview (วิธีรัน preview ดูบทที่ 1)

1. **เปิด modal** — คลิก `+ New Scan` ที่แถบซ้ายบน
2. **ใส่ seed** — วาง URL ในช่อง Seed URLs บรรทัดละหนึ่ง URL เช่น `https://marketingoops.com/`
   ดูภาพ: สังเกตช่อง Seed URLs ด้านบน, Crawl mode = `Hybrid`, และค่าเริ่มต้น `100 / 2000 / 5 / 10 / 500 / 1200` ในกริดสองคอลัมน์ สวิตช์สามตัวแรก (sitemap / auto-scroll / HTTP) เปิดอยู่ ส่วนล่างต้องเลื่อนภายใน modal

   ![หน้าต่าง New Scan พร้อมค่าเริ่มต้น](img/new-scan.png)

   *ภาพ: modal New Scan — ดูช่อง Seed URLs (ยังว่าง เป็น placeholder), Crawl mode = Hybrid, กริดตัวเลขค่าเริ่มต้น และสวิตช์ Checks & filters; ปุ่ม Cancel / Start Scan ล่างขวา*
3. **เลือกโหมด** — เปิด Crawl mode แล้วเลือก Fast HTTP / JS Render / Hybrid ตามหัวข้อ 2.2.1 (ค่าเริ่มต้น Hybrid ใช้ได้ทั่วไป)
4. **ปรับเพดาน/ความขนาน (ถ้าต้องการ)** — แก้ Max pages / site, Crawl workers, Check workers; จำไว้ว่าเปลี่ยนโหมดจะรีเซ็ต Crawl workers
5. **ตั้ง delay (ถ้าต้องการ)** — แก้ Min/Max delay ให้ min ≤ max ไม่งั้นปุ่ม Start จะ disable
6. **เลือกการตรวจ** — เปิด/ปิดสวิตช์ sitemap, auto-scroll, HTTP, domain availability, Wayback, exclude social ตามต้องการ (เลื่อนลงภายใน modal เพื่อเห็นสวิตช์ล่าง)
7. **เพิ่ม ignore hosts (ถ้าต้องการ)** — พิมพ์โดเมนที่ข้ามใน Custom ignore hosts คั่นด้วย comma หรือบรรทัดใหม่
8. **เริ่ม** — กด **Start Scan**; modal ปิด, toast "Scan started", แถบบนโชว์ชื่องานที่สังเคราะห์ให้ (เช่น `marketingoops.com 2026-12-11 13:40`)
9. **ดูความคืบหน้า + เปิด Live Log** — ดู Progress banner (stage / URL ปัจจุบัน / `X/Y pages · queue N`) และการ์ด 4 ใบ; แล้วคลิก **`Live Log`** ที่แถบล่างเพื่ออ่านเหตุการณ์
   ดูภาพ: สังเกตป้าย `Crawling` + URL ปัจจุบันใน banner, ตัวเลข `166/210 pages · queue 44`, การ์ด Total Outbound / Broken 404 / Dead Domains / Available Domains และ console ล่างที่กางอยู่พร้อมบรรทัด WARN / ERROR และปุ่ม Clear ขวา

   ![Live Log console กางอยู่ระหว่างสแกน](img/livelog.png)

   *ภาพ: งานกำลัง Running — banner `Crawling` + URL ปัจจุบัน + `166/210 pages · queue 44`, การ์ดสถิติ 4 ใบ, และ Live Log ล่างกางอยู่ (badge = 2 บรรทัด: WARN rate-limit, ERROR whois timeout) ปุ่ม Clear มุมขวา*
10. **ควบคุมงาน** — ใช้ **Pause** เพื่อพักคิว, **Resume** เพื่อทำต่อ, **Stop** เพื่อเลิกทันที (ดูหัวข้อ 2.5); จำไว้ว่าใน mock การ resume ข้าม restart ทำไม่ได้
11. **อ่านผล** — เมื่อตัวเลขนิ่งและ banner หาย (สถานะ Completed/Stopped) ไปอ่านตารางผลต่อในบทที่ 3

---

## สรุปสั้น

- New Scan = seed + โหมด + เพดาน/ความขนาน/delay + สวิตช์ตรวจ + ignore hosts; **ไม่มีช่องชื่อ** (ชื่อสังเคราะห์จาก seed แรก + เวลา)
- seed ว่าง → error ใต้ช่อง; min > max → error + ปุ่ม disable
- ระหว่างทำงาน: Progress banner (stage / URL / pages / queue) + การ์ด 4 ใบ
- Pause เก็บคิว, Resume ทำต่อ, Stop ทิ้งคิว; **resume ข้าม restart = backend จริงเท่านั้น ไม่ใช่ mock**
- Live Log = เวลา + level + ข้อความ, กาง/หุบได้, Clear ล้างหน้าจอ, เก็บ 300 บรรทัด
- ทุกตัวเลข/ข้อความใน preview เป็น **mock** ไม่ใช่ผลสแกนจริง