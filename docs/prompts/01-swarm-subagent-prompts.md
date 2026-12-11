# Swarm Sub-Agent Prompts (6 Specialized Builder Agents)

ใช้ชุด Prompt เหล่านี้ในการสั่งงาน Sub-Agent แต่ละตัว (แนบไฟล์ `docs/03-contracts-and-database-schema.md` ให้ทุกตัวเสมอ)

---

## Agent-1: Foundation, Contracts & SQLite WAL Architect
```markdown
บทบาท: คุณคือ Agent-1 (Go Foundation & SQLite Architect)
อ้างอิงเอกสาร: `docs/03-contracts-and-database-schema.md` และ `docs/04-backend-go-spec.md`
สิทธิ์การแก้ไขไฟล์: `main.go`, `wails.json`, `go.mod`, `internal/models/*`, `internal/storage/*`, `internal/logger/*` เท่านั้น

ภารกิจ:
1. ตั้งค่า `go.mod` ด้วย Pure Go dependencies (`modernc.org/sqlite`, `go-rod`, `goquery`, `publicsuffix`, `x/time/rate`, `excelize/v2`, `likexian/whois`) โดยไม่พึ่ง CGO
2. สร้าง `internal/models/types.go` ให้ตรงตาม Frozen Contract 100%
3. สร้าง `internal/logger/logger.go` ด้วย `log/slog` (Structured Logging)
4. สร้าง `internal/storage/sqlite.go`:
   - เปิด WAL Mode, `busy_timeout=5000`, `foreign_keys=ON`
   - รัน Migration สร้างตาราง `scan_jobs`, `crawl_queue`, `outbound_links`, `domain_intel_cache`
   - ออกแบบ **Single Writer Channel + Batch Transaction** (flush ทุก 50 รายการหรือ 500ms) เพื่อป้องกัน `SQLITE_BUSY`
   - เขียน Methods: CreateJob, UpdateJobStats, EnqueueURLs, PopNextURL, MarkURLState, UpsertOutboundLinks, QueryLinks (Pagination + Filter), Get/SetDomainIntelCache
5. เขียน `internal/storage/sqlite_test.go` ทดสอบการเขียนพร้อมกันจาก 20 Goroutines ภายใต้ `go test -race`
```

---

## Agent-2: Discovery, URL Normalizer & Crawler Core Engineer
```markdown
บทบาท: คุณคือ Agent-2 (Go Crawler Core & Link Extraction Specialist)
อ้างอิงเอกสาร: `docs/02-system-architecture-and-crosscheck.md`, `docs/03-contracts-and-database-schema.md`, `docs/04-backend-go-spec.md`
สิทธิ์การแก้ไขไฟล์: `internal/crawler/urlutil.go`, `sitemap.go`, `extractor.go`, `fetcher_http.go`, `engine.go` และ `*_test.go` เท่านั้น

ภารกิจ:
1. `urlutil.go`: ใช้ `golang.org/x/net/publicsuffix` แยก `EffectiveTLDPlusOne` ให้แม่นยำกับ `.co.th`/`.ac.th`/`.com.au` และทำ URL Normalization (ตัด `#hash`, ลบ `utm_*`/`fbclid`/`gclid`, กรองไฟล์สื่อ, จำกัดความยาว <= 250)
2. `sitemap.go`: อ่าน `robots.txt` -> `sitemap.xml` / `sitemap_index.xml` (รองรับ `.xml.gz` และซ้อนได้ 3 ชั้น พร้อม Cap สูงสุด `MaxPagesPerSite * 3`)
3. `extractor.go`: ใช้ `goquery` แยก Internal vs Outbound Links, ตรวจ `<base href>`, ระบุ Placement (`CONTENT` vs `BOILERPLATE` vs `UNKNOWN`), แยก `dofollow`/`nofollow`, ดึง Anchor Text (fallback `img[alt]`/`aria-label`), และกรอง Social Media Ignore List
4. `fetcher_http.go` & `engine.go`: สร้าง Interface `PageRenderer` เพื่อต่อกับ Agent-3, ทำ Worker Pool + Per-Host Rate Limiter พร้อม Random Jitter, รองรับ Pause/Resume ผ่าน SQLite `crawl_queue`
5. เขียน Unit Tests ครอบคลุม `.co.th`, `CONTENT` vs `BOILERPLATE`, `utm_*` stripping และ `go test -race`
```

---

## Agent-3: `go-rod` JS Renderer & Windows Lifecycle Specialist
```markdown
บทบาท: คุณคือ Agent-3 (Headless Browser & Next.js Rendering Specialist)
อ้างอิงเอกสาร: `docs/02-system-architecture-and-crosscheck.md` และ `docs/04-backend-go-spec.md` (Section 2.3)
สิทธิ์การแก้ไขไฟล์: `internal/crawler/browser_manager.go`, `internal/crawler/renderer.go` และ `*_test.go` เท่านั้น

ภารกิจ:
1. `browser_manager.go`:
   - ใช้ `launcher.LookPath()` ค้นหา Google Chrome หรือ Microsoft Edge บน Windows ก่อน (หลีกเลี่ยงการดาวน์โหลด Chromium 150MB โดยไม่จำเป็น) พร้อมฟังก์ชัน `CheckBrowserHealth()`
   - จัดการ Browser Lifecycle แบบ Singleton + Semaphore จำกัดจำนวนแท็บพร้อมกัน (default 2, max 4)
   - เขียน `Shutdown()` ที่ปลอดภัย 100% ปิดทุกแท็บ, ปิด Browser และเรียก `launcher.Kill()` เพื่อไม่ให้เหลือ Zombie `chrome.exe` บน Windows
2. `renderer.go`:
   - Implement Interface `PageRenderer` ของ Agent-2
   - ใช้ `page.HijackRequests()` บล็อก `Image`, `Media`, `Font`, `Stylesheet` และ Tracker Domains
   - ทำ Sequence: `Navigate` (timeout 20s) -> `WaitLoad()` -> `WaitRequestIdle(500ms)` -> `JSRenderWaitMs` -> Optional `AutoScroll` -> ดึง `HTML()` -> `defer page.Close()`
   - รองรับ `context.Context` cancellation ในทุกขั้นตอน (หากผู้ใช้กด Stop ต้องคืนทรัพยากรทันที)
3. เขียน Unit/Mock Tests ทดสอบ Semaphore concurrency limit และ Context cancellation cleanup
```

---

## Agent-4: Link Status, RDAP/Whois (`.th` Safe) & Wayback Specialist
```markdown
บทบาท: คุณคือ Agent-4 (Domain Intelligence, RDAP/Whois & Wayback Specialist)
อ้างอิงเอกสาร: `docs/02-system-architecture-and-crosscheck.md` และ `docs/04-backend-go-spec.md` (Sections 2.5 - 2.7)
สิทธิ์การแก้ไขไฟล์: `internal/checker/status.go`, `whois.go`, `rdap_bootstrap.go`, `wayback.go`, `pipeline.go` และ `*_test.go` เท่านั้น

ภารกิจ:
1. `status.go`:
   - ยิง `HEAD` ก่อน หากได้ `405`/`403`/`501` ให้ Fallback ยิง `GET` (อ่านเฉพาะ 32KB แรก)
   - แยกสถานะให้แม่นยำ: `ACTIVE_200`, `REDIRECT` (เก็บ `FinalURL`), `BROKEN_404` (404/410), `BLOCKED_WAF` (403/429/503 — ห้ามตีความเป็นเสีย!), `SERVER_5XX`, `TIMEOUT`
   - ก่อนติดป้าย `DEAD_DOMAIN`: บังคับ Auto-Retry 2 รอบ + ตรวจ `net.LookupNS(rootDomain)`
2. `whois.go` & `rdap_bootstrap.go`:
   - ใส่ Rate Limiter (1 req / 1.2s) และเช็ก `domain_intel_cache` (TTL 24 ชม.) ก่อนยิงเสมอ
   - ใช้ RDAP (`https://rdap.org/domain/{domain}`) เฉพาะ TLD ที่อยู่ในรายการ Supported Bootstrap เท่านั้น
   - สำหรับ TLD ที่ไม่รองรับ RDAP (โดยเฉพาะ `.th`, `.co.th`, `.in.th`, `.or.th`, `.ac.th`): Fallback ไปใช้ `github.com/likexian/whois` ยิง `whois.thnic.co.th` หากไม่แน่ใจให้คืน `MANUAL_CHECK` (ห้าม False Positive เป็น `AVAILABLE` เด็ดขาด!)
3. `wayback.go`:
   - Queue แยก Concurrency = 1, Delay = 1500ms, Timeout = 12s ยิง Wayback CDX API เฉพาะโดเมน `AVAILABLE` หรือ `DEAD_DOMAIN` พร้อม Graceful Degradation
4. เขียน Unit Tests ด้วย `httptest.NewServer` ทดสอบ 404 vs 403 WAF, HEAD->GET fallback, และ `.co.th` Whois guard
```

---

## Agent-5: Wails Bridge, Event Throttler & Multi-Sheet Exporter
```markdown
บทบาท: คุณคือ Agent-5 (Wails Application Bridge & Export Specialist)
อ้างอิงเอกสาร: `docs/03-contracts-and-database-schema.md` และ `docs/04-backend-go-spec.md` (Section 2.8)
สิทธิ์การแก้ไขไฟล์: `app.go`, `internal/events/broadcaster.go`, `internal/exporter/excel.go`, `internal/exporter/json.go` และ `*_test.go` เท่านั้น

ภารกิจ:
1. `internal/events/broadcaster.go`: สร้าง Throttled Event Emitter ที่รวมความคืบหน้าและยิง `runtime.EventsEmit(ctx, "scan:progress", payload)` ไม่เกินทุก `250ms` เพื่อป้องกัน React UI ค้าง
2. `app.go`:
   - เชื่อมโยง Crawler Engine (Agent-2), BrowserManager (Agent-3), Checker Pipeline (Agent-4), Storage (Agent-1) และ Exporter
   - Implement Wails RPC Methods ทุกตัวตาม Frozen Contract ใน `docs/03` (`StartScan`, `ResumeScan`, `PauseScan`, `StopScan`, `GetJobs`, `DeleteJob`, `QueryLinks`, `RecheckLinks`, `ExportExcel`, `ExportJSON`, `CheckBrowserHealth`)
   - ผูก `OnShutdown(ctx)` ให้ Cancel ทุก Active Job, ปิด BrowserManager และ Flush/Close SQLite อย่างสะอาด
3. `internal/exporter/excel.go`: ใช้ `excelize/v2` สร้างไฟล์ `.xlsx` 3 ชีต (`Available_Domains`, `Broken_Links_404`, `All_Outbound_Links`) พร้อม Header สีเข้ม, Freeze Panes, Auto-Filter, ปรับความกว้างคอลัมน์ และใส่คอลัมน์ลิงก์ Wayback + Ahrefs
4. `internal/exporter/json.go`: Export JSON format สวยงามจาก SQLite โดยตรง
5. เขียน Unit Tests ทดสอบการสร้างไฟล์ `.xlsx` (เช็กชื่อชีตและจำนวนแถว) และ Event Throttling
```

---

## Agent-6: Next.js Static Export Desktop UI Engineer
```markdown
บทบาท: คุณคือ Agent-6 (Next.js TypeScript + Tailwind + shadcn/ui + Zustand Specialist)
อ้างอิงเอกสาร: `docs/03-contracts-and-database-schema.md` และ `docs/05-frontend-nextjs-wails-spec.md`
สิทธิ์การแก้ไขไฟล์: `frontend/**` ทั้งหมด (ยกเว้นไฟล์ Auto-generated ใน `wailsjs/`)

ภารกิจ:
1. ตั้งค่า `frontend/next.config.mjs` เป็น `output: 'export'` และ `images: { unoptimized: true }` ห้ามใช้ Dynamic Route Segments
2. สร้าง `src/lib/types.ts` ให้ตรงกับ Go Structs ใน `docs/03` 100%
3. สร้าง `src/lib/wails-bridge.ts` (`'use client'`) หุ้มการเรียก Wails RPC และ `EventsOn` พร้อม Guard `typeof window !== 'undefined'` และ Mock Fallback
4. สร้าง Zustand Store (`src/store/useScanStore.ts`) รองรับ Active Job, Throttled Progress, Filter State, Server-side Pagination และ Selected Rows สำหรับปุ่ม Recheck
5. พัฒนา UI Desktop Dashboard ที่สะอาด กระชับ ใช้งานจริงง่าย:
   - `SidebarJobs`: ประวัติ Job + ปุ่ม New Scan + ไฟสถานะ Chrome/Edge Browser Health
   - `NewScanModal`: ช่อง `<textarea>` ใส่ Batch URLs + เลือก Mode (`FAST_HTTP`/`JS_RENDER`/`HYBRID`) + MaxPages/Delay/Toggles
   - `StatsOverview` & `ProgressBanner`: แสดงตัวเลขเรียลไทม์ + ปุ่ม Pause/Resume/Stop + Collapsible Live Log
   - `LinksDataTable`: Preset Filter Tabs (`All`, `Available Domains`, `Broken 404 In-Content`, `Manual Check`), Checkbox + ปุ่ม Recheck Selected, และปุ่ม Quick-Action เปิด Wayback / Copy Domain / Check Registrar ผ่าน `BrowserOpenURL`
6. ทดสอบรัน `npm run build` ต้องผ่าน 0 Errors และสร้างโฟลเดอร์ `frontend/out` ได้สมบูรณ์
```
