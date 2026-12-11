# 06 — Development Roadmap, Verification Matrix & Packaging

## 1. แผนการพัฒนารายเฟส (7 Milestones: M1–M7)

> **แผนใช้งานจริงอยู่ที่ `00-build-plan.md` §3 (M0–M9)** ซึ่งแทนตารางล่างนี้: ตารางเดิมมี M1 ที่เจ้าของ milestone ทำเกณฑ์ตรวจรับไม่ได้ (`wails dev` ต้องมี `app.go` + `frontend/**` ที่ Agent-1 ไม่มีสิทธิ์แตะ) และหลายเกณฑ์ตรวจด้วยคำสั่งไม่ได้ ตารางล่างนี้ยังใช้อ้างอิง **scope** ของแต่ละโมดูลได้

| Milestone | ขอบเขตงาน (Scope) | Sub-Agent ที่รับผิดชอบ | เกณฑ์ตรวจรับงาน (Definition of Done) |
| :--- | :--- | :--- | :--- |
| **M1: Foundation & Contracts** | ตั้งค่า Wails v2 + Next.js Static Export, สร้าง `models/types.go`, SQLite Schema + WAL Single Writer, `slog` Logger | Agent-1 (Foundation) | รัน `wails dev` เปิดหน้าต่างแอปได้, Unit test ของ SQLite WAL ผ่าน 100%, ไม่มี CGO error |
| **M2: Discovery & Extraction** | สร้าง `urlutil.go` (`publicsuffix`), `sitemap.go`, `extractor.go` (`CONTENT`/`BOILERPLATE`), `engine.go` (Fast HTTP + Queue + Resume) | Agent-2 (Crawler Core) | สแกนเว็บ WordPress/Static 20 หน้าได้ครบ, แยก `.co.th` ถูกต้อง, ปิด-เปิดแล้ว Resume ต่อได้ |
| **M3: JS Renderer (`go-rod`)** | สร้าง `renderer.go`: ค้นหา Chrome/Edge อัตโนมัติ, Request Hijacking, Hydration Wait, Auto-scroll, Hybrid Mode, Shutdown Cleanup | Agent-3 (JS Renderer) | สแกนเว็บ Next.js CSR/App Router ได้ลิงก์ครบ, ปิดแอปกลางคันแล้วไม่มี `chrome.exe` ค้างใน Task Manager |
| **M4: Intelligence Checker** | สร้าง `status.go` (Retry + WAF Guard), `whois.go` (RDAP + `.th` TCP Whois Fallback), `wayback.go` (CDX), Domain Cache | Agent-4 (Intelligence) | แยก `404` vs `403 WAF` vs `DEAD_DOMAIN` แม่น, `.co.th` ไม่หลอกว่า `AVAILABLE`, Wayback ดึงปีได้ |
| **M5: Bridge & Exporters** | สร้าง `app.go` RPC Methods, Event Throttler (250ms), `excel.go` (3 ชีตจัดสไตล์), `json.go` | Agent-5 (Bridge & Export) | Export `.xlsx` เปิดใน Excel ภาษาไทยไม่เพี้ยน มี 3 ชีตครบ, Event ไม่ Flood UI |
| **M6: Next.js Desktop UI** | สร้าง UI ครบทุก Component ด้วย Tailwind + shadcn/ui + Zustand, เชื่อม Wails Bridge, Recheck & Quick Actions | Agent-6 (Frontend UI) | `npm run build` Static Export ผ่านไร้ Error, กดสั่งสแกน-กรอง-Recheck-Export จบครบในหน้าจอเดียว |
| **M7: Arena Audit & Polish** | รัน **Arena Review** (4 Critics + 1 Judge), แก้ไข P0/P1 ทุกจุด, รัน Integration Test และ `wails build` | Arena Critics + Judge | ไม่มี P0 Blocker, ได้ไฟล์ `BacklinkDomainHunter.exe` พร้อมใช้งานจริงบน Windows |

---

## 2. Test Matrix (รายการทดสอบที่ต้องผ่านก่อน Release)

### 2.1 Unit Tests (ฝั่ง Go: `go test ./...` ทุก milestone; `go test -race ./...` เป็น release gate เมื่อมี C toolchain)
* **`urlutil_test.go`:**
  * `blog.example.co.th` vs `shop.example.co.th` -> Root domain เดียวกัน (`example.co.th`)
  * `example.co.th` vs `other.co.th` -> คนละโดเมน (`Outbound`)
  * ตัด `utm_source`, `fbclid`, `#section` ออกได้ครบ
* **`extractor_test.go`:**
  * ลิงก์ใน `<article><p><a href="...">` -> `CONTENT`
  * ลิงก์ใน `<footer><a href="...">` -> `BOILERPLATE`
  * ลิงก์ที่มี `rel="noopener sponsored"` -> `nofollow`
  * ลิงก์รูปภาพ `<a href="..."><img alt="Banner Logo"></a>` -> Anchor = `"Banner Logo"`
* **`status_test.go` (ใช้ `httptest.NewServer`):**
  * `200` -> `ACTIVE_200`
  * `404` / `410` -> `BROKEN_404`
  * `403` / `429` / `503` -> `BLOCKED_WAF` (ต้องไม่เป็น `BROKEN_404`)
  * `405` บน `HEAD` -> Fallback ยิง `GET` แล้วได้ `200` -> `ACTIVE_200`
* **`whois_test.go`:**
  * Mock TLD ที่ไม่รองรับ RDAP (`.co.th`) -> ต้องวิ่งเข้า TCP Whois หรือคืน `MANUAL_CHECK` ห้ามคืน `AVAILABLE` จาก RDAP 404 เด็ดขาด
* **`sqlite_test.go`:**
  * ยิงเขียนพร้อมกันจาก 20 Goroutines ผ่าน Single Writer Channel -> ไม่มี `SQLITE_BUSY` และข้อมูลครบทุกแถว

### 2.2 Integration & Smoke Tests (ทดสอบกับระบบจริง)
1. **Race Detector:** รัน `go test -race ./...` ต้องผ่าน 0 Data Race
2. **Next.js Render Test:** สแกนเว็บที่สร้างด้วย Next.js 1 เว็บ (10 หน้า) เปรียบเทียบโหมด `FAST_HTTP` vs `JS_RENDER` -> โหมด `JS_RENDER` ต้องดึงลิงก์ Client-side ได้มากกว่าหรือเท่ากับเสมอ
3. **Process Cleanup Test (Windows):** กดเริ่มสแกนโหมด `JS_RENDER` แล้วกดปิดหน้าต่างโปรแกรม (`X`) ทันที -> เปิด Task Manager ตรวจสอบต้องไม่มี Headless Chrome/Edge Process ค้าง
4. **Pause & Resume Test:** สแกนไปได้ 10/30 หน้า -> กด Stop -> ปิดโปรแกรมแล้วเปิดใหม่ -> กด Resume -> ต้องเริ่มจากหน้าที่ 11 โดยไม่สแกนซ้ำ 10 หน้าแรก
5. **Excel Compatibility Test:** เปิดไฟล์ `.xlsx` ที่ Export ออกมาด้วย Microsoft Excel บน Windows -> ภาษาไทยใน Anchor Text ต้องอ่านออกสมบูรณ์, มี 3 ชีตครบ, Auto-Filter ทำงานได้

---

## 3. คำสั่ง Build สำหรับ Windows Production (`.exe`)

```bash
# 1. ทดสอบ Go Unit Tests (โปรไฟล์ปกติ: CGO-free, รันได้ทุกเครื่อง)
export CGO_ENABLED=0          # PowerShell: $env:CGO_ENABLED="0"  (ห้ามใช้ set CGO_ENABLED=0 ซึ่งเป็น syntax ของ cmd.exe)
go test ./...
go vet ./...

# 2. ทดสอบ Next.js Static Export Build
cd frontend && npm run build && cd ..

# 3. Build ไฟล์ .exe (Pure Go, ไม่ต้องใช้ CGO; ต้องติดตั้ง wails CLI ก่อน)
#    -m = ข้าม go mod tidy (CLI v2.17.2 tidy ให้เองซึ่งจะ rewrite go.mod — ขัด B25)
#    -skipbindings = ไม่สร้าง bindings ลง frontend/src/lib/wailsjs (bridge ไม่ import อยู่แล้ว)
wails build -clean -m -skipbindings

# 4. Race Detector = release gate แยกต่างหาก ต้องมี C toolchain (gcc/MinGW) บน Windows
#    ถ้าไม่มี gcc คำสั่งนี้จะล้มเหลวด้วย "-race requires cgo" / "C compiler gcc not found"
#    ห้ามรายงานว่า race ผ่านถ้ายังไม่ได้รันจริง
go test -race ./...
```
*(หมายเหตุ: `-upx` ถูกตัดออกจากคำสั่งปกติเพราะต้องติดตั้ง UPX ก่อน; เพิ่มคืนได้เป็น `wails build -clean -upx` เมื่อติดตั้งแล้ว)*
