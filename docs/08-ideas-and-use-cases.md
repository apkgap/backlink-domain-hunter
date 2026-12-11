# 08 — เอาไปทำไรได้อีก: จากเครื่องสแกนลิงก์ เป็นเครื่องมือหาเงิน

เอกสารนี้ตอบคำถาม "มันดูทื่อ เอาไปทำไรได้อีก" โดยแยกเป็นสามส่วน:
(1) ทำไมตอนนี้มันดูทื่อ (2) plays ที่ข้อมูลที่มีอยู่แล้วทำเงินได้ (3) อัปเกรดอะไรทำให้หายทื่อ เรียงตามความคุ้ม
ทุกข้อกำกับว่า **มีแล้ว** / **เสนอใหม่** และชี้ไปที่โค้ด/สเปกจริง ไม่ขายฝัน

---

## 1. ทำไมตอนนี้มันดูทื่อ

มันรายงาน **สถานะ** แต่ไม่บอก **มูลค่า** และไม่บอก "แล้วฉันควรทำอะไรต่อ"

* ตารางบอก `BROKEN_404` / `AVAILABLE` แต่ไม่บอกว่าแถวนี้ *คุ้มแค่ไหน* ที่จะไล่ต่อ
* ไม่มีคะแนน ไม่มีการจัดอันดับ ผู้ใช้ต้องเลื่อน 20,000 แถวเองเพื่อหา 10 แถวที่คุ้ม
* ไม่มีความจำข้ามงาน: สแกน 10 เว็บได้ 10 job ที่ไม่คุยกัน ทั้งที่โดเมนเดียวกันโผล่ซ้ำคือสัญญาณ
* ไม่มีการกระทำต่อเนื่อง: เช็กเสร็จแล้วจบ — ไม่มี outreach, ไม่มี watchlist, ไม่มี alert, ไม่มีรายงานส่งลูกค้า
* ข้อมูลเสริมที่คนล่าโดเมนใช้จริง (DR/DA, traffic, ราคาจด) ไม่มี — และของฟรีไม่มีจริง ต้องใช้ API key ของผู้ใช้เอง

สรุป: มันคือ **เซนเซอร์** ที่ดีแล้ว แต่ยังไม่ใช่ **เครื่องมือตัดสินใจ** ข่าวดี: วัตถุดิบสำหรับขั้นต่อไปถูกเก็บไว้ครบแล้ว

---

## 2. วัตถุดิบที่มีอยู่ในมือ (และแปลงเป็นอะไรได้)

| ฟิลด์/ข้อมูลที่มีแล้ว | อยู่ที่ไหน | แปลงเป็นสัญญาณอะไร |
| :-- | :-- | :-- |
| `source_url` + `target_root_domain` ทุก job | `outbound_links` | กราฟ "ใครอ้างใคร" ใน corpus ของเรา → นับ inbound สะสมข้ามงาน |
| `placement` (CONTENT/BOILERPLATE) | `outbound_links` | ลิงก์ในเนื้อหา = editorial จริง; ใน footer = template/ขายลิงก์ |
| `link_type` + `rel` | `outbound_links` | dofollow ในเนื้อหา = เว็บน่าลง guest post / niche edit |
| `anchor_text` | `outbound_links` | keyword mining + สัญญาณ spam (casino/pharma/loan anchors) |
| `status` chain (WAF ≠ broken ≠ dead) | `outbound_links` | ความมั่นใจของสัญญาณ; แถว BLOCKED_WAF คือ "ยังไม่รู้" ไม่ใช่ "เสีย" |
| `domain_availability` + `whois_source` | `outbound_links` + `domain_intel_cache` | โดเมนว่างที่ยืนยันแล้ว = ของซื้อได้ |
| `wayback_first_seen` + เดือนที่มี snapshot | `outbound_links` | อายุ/ความต่อเนื่องของประวัติ = สัญญาณคุณภาพโดเมน |
| จำนวนหน้าที่สแกน/คิวต่อ job | `scan_jobs` + `crawl_queue` | ขอบเขต corpus (บอก bias ของคะแนนได้) |

จุดสำคัญ: **อย่าเรียกคะแนนที่คำนวณจาก corpus ของเราว่า DR/DA** มันคือ "inbound ภายในเว็บที่เราสแกน" เท่านั้น ต้อง label ตรงๆ ไม่งั้นขายความเชื่อผิดๆ

---

## 3. Plays ที่ทำเงินได้ (เรียงตามความคุ้มต่อแรง)

### P1 — Broken-link building outreach list (เสนอใหม่, แรงน้อย)
สิ่งที่คนทำ SEO จ่ายเงินให้: ลิสต์ "เว็บไหน หน้าไหน ลิงก์เสียชี้ไปไหน anchor อะไร" พร้อม **ร่างอีเมลติดต่อ** ขอแทนลิงก์ด้วยบทความของเรา
* ใช้แถว `BROKEN_404` + `placement=CONTENT` (มีแล้ว) → export CSV/mailmerge + mailto draft ต่อเว็บต้นทาง
* เพิ่มคอลัมน์ "Replacement URL" ให้ผู้ใช้ใส่บทความของเราครั้งเดียวแล้วระบบจับคู่ทุกแถว
* ต่อยอด: ตาราง `outreach` (sent/replied/converted) เปลี่ยนเครื่องมือเป็น CRM เล็กๆ ของงาน link building

### P2 — Expired-domain flip scoring (เสนอใหม่, แรงกลาง, มูลค่าสูง)
จัดอันดับโดเมน `AVAILABLE` ด้วยคะแนนที่อธิบายได้:
* อายุประวัติ (wayback first-seen) + ความต่อเนื่อง (เดือนที่มี snapshot)
* **จำนวนเว็บที่ยังลิงก์ค้าง** (นับข้าม job จาก ledger ข้อ 4) — โดเมนตายที่มีคนอ้าง 40 เว็บคุ้มกว่าที่ไม่มีใครอ้าง
* คุณภาพ anchor (keyword สมเหตุสมผล vs spam) + สัดส่วน CONTENT vs BOILERPLATE
* สัญญาณลบ: anchor พนัน/ยา/กู้เงิน, ลิงก์จากฟาร์ม, ประวัติสั้นผิดปกติ
* แสดงเป็น "คะแนน + เหตุผล 3 ข้อ" ไม่ใช่เลขลอยๆ; ปุ่ม "ไปหน้าจด" ต่อแถว (มี quick action แล้ว)

### P3 — Guest-post / niche-edit media list (เสนอใหม่, แรงน้อย)
เว็บที่มี **dofollow ใน CONTENT** ชี้ไปโดเมนธุรกิจหลายราย = เว็บรับลงบทความ/ขายลิงก์
* รวมข้าม job → ลิสต์ "เว็บรับลง" ต่อ niche พร้อมตัวอย่าง anchor/หน้าที่รับลง
* ขายลิสต์เป็น media list หรือใช้ติดต่อเอง; เป็นรายได้ตรงที่ข้อมูลที่มีอยู่แล้วตอบแทนได้ทันที

### P4 — Competitor & partner mapping (เสนอใหม่, แรงกลาง)
สแกนเว็บคู่แข่ง → cluster ปลายทางที่ถูกอ้างซ้ำ → เห็น affiliate network/พาร์ทเนอร์/แหล่ง guest post ของคู่แข่ง
* ต่อยอดเป็น "gap list": โดเมนที่คู่แข่งอ้างแต่เราไม่ถูกอ้าง → เป้าหมาย outreach

### P5 — Outbound risk audit สำหรับเว็บตัวเอง/ลูกค้า (เสนอใหม่, แรงน้อย, ขายง่าย)
สแกนเว็บ ourselves → รายงาน "ลิงก์เสีย X, ชี้โดเมนตาย Y, ชี้เพื่อนบ้าน spam Z, nofollow ผิดจุด W"
* เป็น deliverable ของเอเจนซี่: Excel/PDF ต่อลูกค้า (exporter 3 ชีตมีแล้ว ขยายเป็น report template)
* ขายเป็น service รายเดือนคู่กับ scheduled rescan (Phase 2)

### P6 — Content decay monitoring + alert (Phase 2 มีในแผนแล้ว)
rescan ตามกำหนด → diff เทียบครั้งก่อน → alert "ลิงก์เสียใหม่ 12 / โดเมนหลุดจอง 3" ผ่าน webhook/Line
* เปลี่ยนเครื่องมือจาก "ใช้ครั้งคราว" เป็น "ระบบเฝ้าระวัง" ที่ลูกค้าต่ออายุรายเดือน

### P7 — Wayback content recovery (เสนอใหม่, แรงกลาง)
โดเมนตายประวัติสะอาด: ดึง snapshot เก่าจาก Wayback (CDX มีแล้ว เพิ่มตัวดึง snapshot) เพื่อ rebuild/301
* ต่อยอดเป็น service "กู้เว็บเก่า" หรือปั้น money site จากเนื้อหาเดิมที่มีประวัติ

### P8 — Niche authority graph + anchor keyword mining (เสนอใหม่, แรงกลาง)
ledger ข้ามงาน (ข้อ 4) → "ใครถูกอ้างมากสุดในนิชนี้" (proxy แบบซื่อสัตย์) + cluster anchor → keyword/content ideas
* เป็นชั้น intelligence ที่ทำให้เครื่องมือต่างจาก crawler ทั่วไป

---

## 4. อัปเกรดทำให้หายทื่อ (เรียงตามความคุ้ม)

| # | อัปเกรด | แรง | ผลต่อความรู้สึก "ทื่อ" |
| :-- | :-- | :-- | :-- |
| 1 | **คอลัมน์ Score + Next action** ต่อแถว (buy/outreach/skip/monitor) คำนวณจากฟิลด์ที่มี + tooltip "why" | น้อย | สูงสุด: ตารางเปลี่ยนเป็นลิสต์การกระทำ |
| 2 | **Opportunity inbox**: มุมมองจัดอันดับข้าม job แทนตารางดิบ (ใช้ score เดียวกัน) | กลาง | สูง: เปิดแอปมาเจอ "10 อย่างที่ควรทำวันนี้" |
| 3 | **Domain ledger ข้าม job** (ตาราง `domain_ledger`: inbound count, first/last seen, best anchor, spam flags) | กลาง | ปลดล็อก P2/P4/P8 |
| 4 | **Watchlist + notes** ต่อโดเมน (SQLite) + ปุ่ม "ติดตาม" | น้อย | กลาง: มีความจำส่วนตัว |
| 5 | **Outreach drafts + CSV/mailto** (P1) | กลาง | สูง: จบงานในเครื่องมือเดียว |
| 6 | **Report builder** ต่อลูกค้า (Excel/PDF template จาก exporter เดิม) | กลาง | สูงสำหรับเอเจนซี่ |
| 7 | **Domain detail drawer**: ประวัติ wayback, inbound ledger, anchors, ปุ่มกระทำ รวมในจุดเดียว | กลาง | สูง: เลิกกระโดดไปมาระหว่างคอลัมน์ |
| 8 | Scheduled rescan + diff alerts (P6, Phase 2) | มาก | สูงระยะยาว: รายได้ต่อเนื่อง |
| 9 | DR/DA enrichment ผ่าน API key ผู้ใช้เอง (DataForSEO/Moz, Phase 2) | กลาง | กลาง: ของฟรีไม่มีจริง อย่าสัญญา |

ลำดับเสนอ: 1 → 4 → 3 → 2 → 5 → 7 → 6 → 8 → 9
(1 กับ 4 ใช้ฟิลด์เดิมล้วน ไม่แตะ contract; 3 ต้อง amendment ตารางใหม่ผ่าน Arena ตามกฎ `03:3`)

---

## 5. ข้อควรระวัง (อย่าขายความเชื่อผิดๆ)

* คะแนนจาก corpus ของเรา **ไม่ใช่ DR/DA** — label ว่า "inbound ใน corpus ที่สแกน" เสมอ
* `BLOCKED_WAF`/`MANUAL_CHECK` คือ "ยังไม่รู้" อย่าให้ score ตีความเป็นเสียหรือว่าง
* Outreach ต้องเป็นแบบขอความยินยอม/ไม่ spam; เคารพ robots/rate limit; ไม่ bypass WAF (non-goal เดิม)
* Wayback เดือนที่มี snapshot ≠ จำนวน snapshot ≠ traffic; อย่าแปลงเป็น traffic โดยไม่มีแหล่งจริง
* โดเมน `AVAILABLE` วันนี้ถูกจดกลับพรุ่งนี้ได้ — ปุ่มซื้อควรพาไปหน้า registrar ให้เช็กซ้ำ ไม่ใช่สัญญาว่าว่าง

---

## 6. Map กลับเข้าแผน

* ข้อ 1/4/5/7 = เพิ่มใน milestone ใหม่หลัง M9 (เสนอเป็น M10 "intelligence layer") — ไม่แตะ frozen contract ยกเว้นตาราง ledger
* ข้อ 3 = amendment ตาราง `domain_ledger` ผ่าน Arena (`03:3`)
* ข้อ 8/9 = Phase 2 ที่ `01` §3 และแผน §4 มีอยู่แล้ว
* backlog currently deferred (export streaming, helper consolidation ฯลฯ) อยู่ในแผน §4 — ทำก่อนเพิ่มชั้น intelligence ถ้าจะสแกนระดับแสนแถว

อ่านต่อ: คู่มือใช้งาน `manual/README.md` · แผนทำงาน `00-build-plan.md` · สเปกข้อมูล `03-contracts-and-database-schema.md`