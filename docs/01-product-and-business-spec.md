# 01 — Product & Business Specification

## 1. ปัญหาและโอกาสทางธุรกิจ (Business Context)
ในวงการ SEO และการทำตลาดออนไลน์ เว็บบทความขนาดใหญ่ เว็บข่าว และเว็บบล็อกเฉพาะทางจำนวนมากมักมีการยิง **Outbound Backlinks** ออกไปหาเว็บไซต์ธุรกิจอื่นอยู่ตลอดเวลา (ทั้งจากการอ้างอิงแหล่งข้อมูลและการรับลง Guest Post) เมื่อเวลาผ่านไป หลายลิงก์ที่เคยชี้ไว้จะเกิดการเปลี่ยนแปลง 2 รูปแบบที่มีมูลค่าทางธุรกิจสูง:

1. **Broken Page (`404` / `410`)** — โดเมนปลายทางยังมีเจ้าของ แต่หน้าบทความปลายทางถูกลบไปแล้ว
   * **โอกาสทางธุรกิจ:** ใช้ทำ **Broken Link Building** (ติดต่อเจ้าของเว็บต้นทางขอให้เปลี่ยนลิงก์เสียมาชี้ที่บทความคุณภาพบนเว็บของเรา/ลูกค้า) หรือให้บริการ Technical SEO Audit
2. **Dead / Expired Domain (`DNS Error` -> `AVAILABLE`)** — โดเมนปลายทางไม่ได้ต่ออายุและหลุดจองกลับสู่ตลาด
   * **โอกาสทางธุรกิจ:** นำไปตรวจประวัติใน Wayback Machine และคะแนน Backlink (DR/DA) หากประวัติสะอาดและมีเว็บดังยิงลิงก์ค้างไว้อยู่ สามารถจดทะเบียนกลับมาในราคาปกติเพื่อทำ **Expired Domain Flipping**, ปั้นเป็น Money Site ใหม่ หรือทำ 301 Redirect
3. **Competitor & Guest Post Mapping (`200 OK` + `dofollow` ในเนื้อหา)**
   * **โอกาสทางธุรกิจ:** แกะรอยว่าเว็บสื่อใดรับลงบทความขายลิงก์ (Guest Post/Niche Edit) เพื่อทำนายหน้าขาย Backlink หรือวิเคราะห์พาร์ทเนอร์/Affiliate ของคู่แข่ง

---

## 2. กลุ่มผู้ใช้งานและ User Journey หลัก
* **ผู้ใช้งานหลัก:** นักพัฒนาเว็บ, นักทำ SEO, สายล่าโดเมนหมดอายุ (Domain Hunter), และเอเจนซี่รับทำ SEO ที่ต้องการเครื่องมือรันบนเครื่องตัวเองแบบ **ไม่เสียค่ารายเดือน** และ **สแกนเว็บ JavaScript (Next.js/React) ได้จริง**

### Core User Flow
1. **สร้างงานสแกน (New Scan Job):** ผู้ใช้ใส่ URL เว็บไซต์เป้าหมาย 1 เว็บ หรือวางทีละหลายเว็บ (Batch Input)
2. **ตั้งค่าพารามิเตอร์:** เลือกโหมด (`Fast HTTP`, `JS Render (Next.js/SPA)`, หรือ `Auto/Hybrid`), กำหนด `Max Pages`, `Concurrency`, `Delay (ms)`, และเปิด/ปิดตัวกรอง Social Media
3. **ติดตามผลแบบเรียลไทม์:** ดูแถบ Progress, จำนวนหน้าที่สแกนแล้ว, ยอด Outbound Links, ยอด 404 และยอดโดเมน `AVAILABLE` วิ่งขึ้นตารางสดๆ พร้อมปุ่ม Pause / Stop / Resume
4. **คัดกรองและตรวจสอบซ้ำ (Triage & Recheck):**
   * กรองดูเฉพาะลิงก์ในเนื้อหา (`CONTENT`) ตัด Header/Footer (`BOILERPLATE`) ออก
   * กรองดูเฉพาะ `AVAILABLE` หรือ `BROKEN_404`
   * กดปุ่ม **Recheck** เพื่อเช็กซ้ำรายการที่สงสัยว่าเป็น Timeout ชั่วคราว
   * กดลิงก์ลัดเปิดดูประวัติย้อนหลังใน **Wayback Machine** หรือเช็กคะแนนที่ **Ahrefs Free Backlink Checker**
5. **ส่งออกข้อมูล (Export):** กด Export เป็นไฟล์ Excel (`.xlsx`) แยกชีตพร้อมใช้งาน หรือ `.json` เพื่อนำไปวิเคราะห์ต่อ

---

## 3. ขอบเขตฟีเจอร์ (Feature Scope)

### Phase 1: MVP (Core Production Release)
* **Discovery Engine:** รองรับการดึง URL จาก `robots.txt` + `sitemap.xml` (รวม Sitemap Index ซ้อนชั้น) และ Fallback เป็น DOM Internal Crawling เมื่อเว็บไม่มี Sitemap
* **Hybrid Rendering Engine:**
  * `Fast Mode`: `net/http` + `goquery` สำหรับเว็บ Static/WordPress/SSR
  * `JS Render Mode`: `go-rod` (Headless Chrome/Edge บนเครื่องผู้ใช้) + Request Hijacking (บล็อกรูป/ฟอนต์/Tracker) + Hydration Wait + Auto-scroll สำหรับ Next.js/React/Vue
* **Smart Link Extraction:**
  * ใช้ `publicsuffix` (eTLD+1) แยกโดเมนภายใน/ภายนอกอย่างแม่นยำ (รองรับ `.co.th`, `.ac.th`, `.com.au`)
  * ระบุ `Link Placement`: `CONTENT` vs `BOILERPLATE` (Header/Footer/Sidebar/Nav)
  * แยกประเภท `dofollow` vs `nofollow` / `sponsored` / `ugc` และดึง `Anchor Text`
  * Social Media & Noise Domain Filter (ปรับแต่งรายการ Ignore List ได้)
* **Link & Domain Intelligence:**
  * เช็ก HTTP Status (`200`, `3xx`, `404/410`, `403/429/503 Blocked`, `Timeout`, `DNS Error`) พร้อม Auto-Retry กัน False Positive
  * เช็กโดเมนว่างผ่าน **RDAP API + Raw TCP Whois Fallback** (รองรับข้อจำกัด `.th` อย่างปลอดภัยไม่หลอกว่าว่าง)
  * ดึงข้อมูลปีแรกที่เก็บประวัติจาก **Wayback Machine CDX API** สำหรับโดเมน `AVAILABLE` / `DEAD_DOMAIN`
* **Persistence & Resume:** บันทึก Job, Visited URLs และ Results ลง SQLite ในเครื่อง สามารถหยุดแล้วสแกนต่อได้
* **Export Engine:** Export `.xlsx` (3 ชีตจัดสไตล์พร้อม Auto-filter) และ `.json`

### Phase 2: Post-MVP Enhancements (ไม่รวมในรอบแรก แต่เผื่อโครงสร้างไว้)
* Proxy Rotation Support (HTTP/SOCKS5) สำหรับเว็บที่มี Rate Limit เข้มงวดมาก
* Optional Third-Party SEO Metric Enrichment (เชื่อมต่อ API Key ของผู้ใช้เอง เช่น DataForSEO / Moz)
* Scheduled Recurring Scans (ตั้งเวลาสแกนซ้ำรายสัปดาห์)

---

## 4. Non-Goals (สิ่งที่ระบบนี้ *ไม่ทำ* โดยตั้งใจ)
* **ไม่สร้างฐานข้อมูล Inbound Backlinks ทั่วโลกเอง:** ระบบเน้นเจาะลึก Outbound Links จากเว็บเป้าหมายที่ผู้ใช้ระบุ (ต้นทุน 0 บาท)
* **ไม่ Bypass Captcha ที่ผิดเงื่อนไขการเข้าถึงหรือเจาะระบบ Auth:** หากเจอ Cloudflare Turnstile / WAF บล็อก ระบบจะบันทึกสถานะ `BLOCKED_WAF` อย่างตรงไปตรงมาและข้ามไป ไม่พยายามยิงซ้ำจนโดนแบน IP
* **ไม่รัน Node.js Server บนเครื่องปลายทาง:** Frontend ต้องเป็น Static Export ที่ฝังในไฟล์ `.exe` ผ่าน Wails v2 ทั้งหมด
