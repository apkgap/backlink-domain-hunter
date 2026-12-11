# 02 — System Architecture & 12-Point Engineering Cross-Check Audit

## 1. ภาพรวมสถาปัตยกรรมระบบ (High-Level Architecture)

```text
+-------------------------------------------------------------------------+
|                    Wails v2 Desktop Container (.exe)                    |
|                                                                         |
|  +-------------------------------------------------------------------+  |
|  |         Frontend: Next.js (Static Export / WebView2)              |  |
|  |  [Batch Input] [Control Panel] [Stats Cards] [Filterable Table]   |  |
|  |  Zustand Store  <--- Throttled EventsOn (250ms) ---               |  |
|  |       |                                            |              |  |
|  |  Wails RPC Bindings (Safe Client Wrapper)          |              |  |
|  +-------|--------------------------------------------|--------------+  |
|          v                                            |                 |
|  +----------------------------------------------------|--------------+  |
|  |                  Backend: Go Application (app.go)  |              |  |
|  |                                                    |              |  |
|  |  [Job Orchestrator & Context Manager] -----> [Event Broadcaster]  |  |
|  |     |                |                  |                         |  |
|  |     v                v                  v                         |  |
|  |  [Discovery]    [Crawler Pool]     [Checker Pool]                 |  |
|  |  - robots.txt   - Fast (net/http)  - HTTP Status (HEAD->GET)      |  |
|  |  - sitemap.xml  - JS (go-rod)      - Domain Cache (eTLD+1)        |  |
|  |  - URL Queue    - Hijack Assets    - DNS NS + RDAP + Whois (.th)  |  |
|  |                 - Placement Tag    - Wayback CDX (Lazy, 1 Worker) |  |
|  |                          \              /                         |  |
|  |                           v            v                          |  |
|  |                  [Single-Writer SQLite Repo (WAL)]                |  |
|  |                           |            |                          |  |
|  |                           v            v                          |  |
|  |                    [app_data.db]  [Excelize / JSON Exporter]      |  |
|  +-------------------------------------------------------------------+  |
+-------------------------------------------------------------------------+
```

---

## 2. การไหลของข้อมูลแบบ Pipeline (Data Pipeline)

1. **Stage 1 — Job Initialization:**
   * รับรายการ `SeedURLs` + `ScanConfig` จาก Frontend -> สร้าง `scan_jobs` ใน SQLite -> ระบุ `root_domain` ด้วย `publicsuffix.EffectiveTLDPlusOne` (คำนวณตอน runtime ไม่เก็บเป็นคอลัมน์ใน `scan_jobs`; นับ `MaxPagesPerSite` แยกต่อ root domain ของแต่ละ seed).
2. **Stage 2 — Discovery & Queue Seeding:**
   * โหลดแถว `crawl_queue` เดิมของ Job (กรณี Resume; `state='QUEUED'` เท่านั้น ข้าม `VISITED`)
   * ดึง `robots.txt` -> `sitemap.xml` (จำกัดความลึก Sitemap Index สูงสุด 3 ชั้น และจำกัดจำนวน URL สูงสุดตาม `MaxPages * 3` กัน OOM จากเว็บที่มี Sitemap 100,000 หน้า)
   * หากไม่มี Sitemap ใส่ `SeedURL` เข้า Queue เพื่อไต่ Internal Links
3. **Stage 3 — Page Crawl & Extraction (Worker Pool):**
   * ดึง URL ออกจาก Queue -> ตรวจสอบ `Ext Filter` (นามสกุลไฟล์; `robots.txt` ใช้หา Sitemap เท่านั้นใน MVP ไม่บังคับ Disallow) -> ดึง HTML ผ่าน `FastFetcher` หรือ `RodRenderer`
   * รัน `Extractor` เพื่อแยก:
     * `InternalLinks` -> ผ่าน URL Normalizer (ตัด `#hash`, ตัด `utm_*`/`fbclid`) -> เติมกลับ Queue หากยังไม่เกิน `MaxPages`
     * `OutboundLinks` -> ผ่าน `eTLD+1` check + `Placement` (`CONTENT` vs `BOILERPLATE`) + `Rel` (`dofollow` vs `nofollow`) -> ส่งเข้า `WriterChannel` และส่งเฉพาะ URL/Domain ที่ยังไม่เคยเช็กเข้า `CheckerQueue`
4. **Stage 4 — Intelligence Checking (Async Checker Pool):**
   * **HTTP Check:** ยิงเช็กสถานะปลายทาง (Deduplicated by `target_url`)
   * **Domain Availability Check:** เฉพาะรายการ `DEAD_DOMAIN` (Deduplicated by `target_root_domain`) -> ยิง `net.LookupNS` -> ยิง RDAP / Whois
   * **Wayback Check:** เฉพาะรายการ `AVAILABLE` หรือ `DEAD_DOMAIN` (Queue แยก Concurrency = 1) -> ยิง Wayback CDX API
5. **Stage 5 — Throttled UI Sync & Export:**
   * `EventBroadcaster` รวบรวมอัปเดตทุก **250ms** แล้วยิงก้อนเดียวไปให้ Next.js ลดอาการหน้าจอค้าง
   * เมื่อผู้ใช้กด Export ระบบดึงข้อมูลจาก SQLite โดยตรง (ไม่ได้ดึงจาก RAM ฝั่ง React) ทำให้ส่งออกข้อมูลหลักหมื่นแถวได้เสถียร

---

## 3. 12-Point Engineering Cross-Check Audit (ผลการตรวจสอบจุดเสี่ยงและทางแก้)

ส่วนนี้คือการ **Cross-Check สถาปัตยกรรม** เพื่ออุดรอยรั่วที่มักทำให้โปรเจกต์ `Next.js + Go + Wails + Crawler` พังเมื่อรันจริงบน Windows:

| # | จุดเสี่ยงที่ตรวจพบ (Potential Failure Mode) | ผลกระทบหากไม่แก้ | แนวทางแก้ไขที่บังคับใช้ในระบบ (Mandatory Mitigation) |
| :-: | :--- | :--- | :--- |
| **1** | **ตัด `www.` แล้วเทียบ Domain แบบง่ายๆ** | เว็บไทย `.co.th`, `.ac.th`, `.or.th` แยก Root Domain เพี้ยน (`a.co.th` กับ `b.co.th` ถูกมองเป็นโดเมนเดียวกันหรือตัดผิด) | บังคับใช้ `golang.org/x/net/publicsuffix` (`EffectiveTLDPlusOne`) ทุกจุดที่แยก Internal/External และเช็ก Whois |
| **2** | **Next.js Dynamic Routes พังใน `output: 'export'`** | `next build` ล้มเหลว หรือกดเปลี่ยนหน้าใน Wails แล้วจอขาว 404 | ห้ามใช้ Dynamic Route Segments (`/job/[id]`) ให้ใช้ Single-Page Dashboard + Zustand State หรือ Query Params (`/job?id=1`) เท่านั้น |
| **3** | **เรียก Wails Runtime ตอน Next.js Build** | เกิด Error `window is not defined` ระหว่าง `npm run build` | แยก Wrapper File `lib/wails-bridge.ts` ที่เป็น `'use client'` พร้อม Guard เช็ก `typeof window !== 'undefined' && window.go` ทุกฟังก์ชัน |
| **4** | **`go-rod` โหลด Chromium 150MB เอง & ค้าง Zombie Process บน Windows** | เปิดแอปครั้งแรกค้างนาน หรือปิดโปรแกรมแล้ว `chrome.exe` กิน RAM ค้างใน Task Manager | ใช้ `launcher.LookPath()` เรียก Chrome/Edge ที่มีอยู่แล้วบน Windows ก่อน และผูก `OnShutdown(ctx)` สั่ง `browser.Close()` + `launcher.Kill()` ทุกครั้ง |
| **5** | **`go-rod` โหลดรูป/ฟอนต์/วิดีโอทั้งหมดตอนสแกน** | สแกนช้ากว่าปกติ 4–5 เท่า และกินเน็ต/RAM มหาศาล | ใช้ `page.HijackRequests()` บล็อก Resource Type `image`, `media`, `font`, `stylesheet` (คง `document`, `script`, `xhr`, `fetch` ไว้) |
| **6** | **RDAP คืน `404` สำหรับโดเมน `.th` / ccTLD ที่ไม่รองรับ** | ระบบหลอกว่าโดเมน `.co.th` ที่มีเจ้าของอยู่แล้วเป็น `AVAILABLE` (False Positive ร้ายแรง!) | เช็ก IANA RDAP Bootstrap ก่อน หาก TLD ไม่รองรับให้ Fallback ไปใช้ Raw Whois (Port 43 เช่น `whois.thnic.co.th`) หากยังเช็กไม่ได้ให้ติดป้าย `MANUAL_CHECK` ห้ามเดาว่า `AVAILABLE` |
| **7** | **Cloudflare / WAF คืน `403` หรือ `503` / เน็ตหลุดชั่วคราว** | ระบบเข้าใจผิดว่าลิงก์ดีๆ เป็น `BROKEN_404` หรือ `DEAD_DOMAIN` | แยก Status `BLOCKED_WAF (403/429/503)` ออกชัดเจน และบังคับ **Auto-Retry 2 รอบ + DNS Verify** ก่อนติดป้าย `DEAD_DOMAIN` |
| **8** | **SQLite `SQLITE_BUSY` Error เมื่อ Goroutines เขียนพร้อมกัน** | บันทึกลิงก์ตกหล่นหรือโปรแกรมแครชกลางคัน | ใช้ `modernc.org/sqlite` (Pure Go ไม่ต้องใช้ CGO/GCC บน Windows) เปิด `PRAGMA journal_mode=WAL; busy_timeout=5000;` และใช้ **Single Writer Channel + Batch Transaction (ทุก 50 แถวหรือ 500ms)** |
| **9** | **Wails `EventsEmit` ยิงถี่เกินไป (Event Flooding)** | หน้าจอ Next.js กระตุกหรือค้างเมื่อเจอเว็บที่มี 500 ลิงก์ต่อวินาที | ใช้ **Event Aggregator / Throttler** ใน Go รวบส่ง Stats & Delta Update ไม่เกิน **4 ครั้ง/วินาที (250ms)** และตารางดึงข้อมูลแบบ **Server-side Pagination จาก SQLite** แทนการยัด Array 50,000 แถวเข้า React State |
| **10** | **Crawler ติดกับดัก Infinite Loop (Query Params / Calendar / Faceted Search)** | สแกนวนอยู่หน้าเดิม (`?page=1&sort=asc&utm_source=...`) จนครบ Max Pages โดยไม่ได้เนื้อหาใหม่ | ทำ URL Normalization: ตัด `#fragment`, ลบ Tracking Params (`utm_*`, `fbclid`, `gclid`, `ref`), เรียง Query Params ให้เป็นมาตรฐาน และจำกัดความยาว URL <= 250 ตัวอักษร |
| **11** | **ยิงเช็ก HTTP / RDAP / Wayback ซ้ำโดเมนเดิมหลายร้อยรอบ** | ช้ามากและโดน RDAP / Wayback แบน IP ทันที | ใช้ **2-Level Cache (In-Memory + SQLite Table `domain_intel_cache`)**: เช็ก HTTP ระดับ `target_url` และเช็ก RDAP/Wayback ระดับ `target_root_domain` เพียงครั้งเดียวต่อช่วงเวลา (TTL 24 ชม.) |
| **12** | **ยิงเช็กเว็บเป้าหมายเร็วเกินไปจนโดนบล็อก IP** | สแกนไปได้ 10 หน้าก็โดนเว็บเป้าหมายแบน | ใส่ **Per-Host Rate Limiter + Random Jitter** (เช่น 500ms–1,500ms) พร้อม User-Agent ที่สมจริง และปุ่มตั้งค่าปรับความเร็วได้จากหน้า UI |
