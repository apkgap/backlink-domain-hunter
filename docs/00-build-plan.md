# 00 — Build Plan (ฉบับใช้งานจริง)

เอกสารนี้คือ **แผนทำงานที่ผูกมัด** สำหรับสร้าง Backlink Domain Hunter บนเครื่องนี้
เกิดจาก Arena review 3 candidates + cross-judge (ดู §7) และ **แทนที่ตาราง milestone ใน `06` §1** กับข้อความที่ขัดกันเองในเอกสารชุดนี้

สิ่งที่เอกสารนี้ทำ:
* ฟันธงจุดขัดแย้งทุกจุดให้เหลือคำตอบเดียว (§2)
* เรียง milestone ใหม่ให้ทุกขั้นมี gate ที่ **รันได้จริงบนเครื่องนี้วันนี้** (§3)
* บันทึก contract amendment ที่ผ่านความเห็นชอบของ Arena ตามกฎเหล็ก `03:3` (§6)

สิ่งที่เอกสารนี้ **ไม่ทำ**: ไม่เขียนทับสเปกเดิม ส่วนที่ `01`–`07` ไม่ขัดแย้งกัน ยังยึดตามเดิมทั้งหมด โดยเฉพาะ Frozen Contracts (`03`) และ 12-Point Cross-Check (`02` §3)

**ที่ตั้งเอกสาร:** ย้ายมาอยู่ที่ `docs/` ราก repo แล้ว (เดิมอยู่ `backlink-domain-hunter-blueprint-v2/backlink-domain-hunter-docs/`) ดังนั้นอ้างอิง `docs/03-...` ใน `README.md` และ `prompts/**` ใช้ได้ตรงตัว ไม่ต้อง alias
ต่อไปในเอกสารนี้ `01`–`07` = `docs/01-...md` ถึง `docs/07-...md`, `P0`/`P1`/`P2` = `docs/prompts/00`–`02`

> **ธรรมเนียมเลขบรรทัด:** `file:line` ทั้งหมดในเอกสารนี้ (เฉพาะ §1 และคอลัมน์หลักฐาน) อ้างถึง **ฉบับก่อนแก้รอบนี้** เพราะตาราง defect พูดถึงสภาพเดิมที่ผิด ส่วนเอกสารฉบับปัจจุบันให้ locate ด้วยหัวข้อ/§ แทนเลขบรรทัด (เลขเลื่อนหลังแก้)

---

## 0. ข้อเท็จจริงเรื่อง toolchain (ตรวจจริงบนเครื่องนี้ 11 ธ.ค. 2026)

| คำสั่ง | ผล | สถานะ |
| :-- | :-- | :-- |
| `go version` | `go1.27.4 windows/amd64` | ใช้ได้ |
| `node --version` | `v24.16.0` | ใช้ได้ |
| `npm --version` | `11.13.0` | ใช้ได้ |
| `git --version` | `2.54.0.windows.1` | ใช้ได้ |
| `wails version` | **v2.17.2 ติดตั้งแล้ว** ที่ `C:\Users\akega\go\bin\wails.exe` (บน PATH; build จาก module cache ใน scratch module นอก repo เพราะ `go install` ถูก permissions บล็อก — วิธีอยู่ใน `TOOLCHAIN.md` §7) | ใช้ได้ |
| `gcc --version` | ไม่พบใน PATH | **ต้องยืนยันก่อนใช้** |
| `upx --version` | ไม่พบใน PATH | **ต้องยืนยันก่อนใช้** |
| `go test ./...` (probe module) | `ok` | ใช้ได้ |
| `go test -race ./...` (probe module) | **ล้มเหลว:** `go: -race requires cgo; enable cgo by setting CGO_ENABLED=1` | รันไม่ได้บนเครื่องนี้ |
| `CGO_ENABLED=1 go test -race ./...` | **ล้มเหลว:** `cgo: C compiler "gcc" not found` | รันไม่ได้บนเครื่องนี้ |

หลักฐานรันที่ `C:/gapdev/.arena-bh/toolchain-probe/` (module เปล่าที่มี test เดียว) ไม่ใช่การคาดเดา
ผลนี้ทำให้ gate `go test -race` ใน `06:52`, `07:84`, `P0:16` **ตันตั้งแต่งานแรก** ถ้าไม่เปลี่ยนโปรไฟล์การทดสอบ (B6)

การโหลด dependency จาก npm registry **ตรวจแล้วว่ารันได้** (`npm ping` → PONG, `npm view shadcn version` → `4.24.1`); Go module proxy **ตรวจแล้วว่ารันได้** (`go list -m -versions golang.org/x/net` คืนรายการเวอร์ชันผ่าน `proxy.golang.org`)

---

## 1. ข้อบกพร่องที่พบและจัดการแล้ว

เฉพาะข้อที่เปลี่ยน "สิ่งที่ถูกสร้าง" หรือ "ลำดับงาน" คอลัมน์สุดท้ายบอกว่าจัดการที่ไหน

| # | ข้อบกพร่อง | หลักฐาน | จัดการ |
| :-- | :-- | :-- | :-- |
| D1 | ชื่อตาราง cache ขัดกัน `domain_intel` vs `domain_intel_cache` | `02:79` vs `03:248` | แก้ข้อความใน `02` แล้ว + B1 |
| D2 | `ResumeScan` อ้างตาราง `visited_urls`/`url_queue` ที่ไม่มีใน schema (มีแค่ `crawl_queue`) | `03:161`, `02:45` vs `03:209–217` | แก้ข้อความใน `02`/`03` แล้ว + B2 |
| D3 | migration มีสองกลไก (ไฟล์ `.sql` vs inline ใน `sqlite.go`) | `03:182` vs `P1:17–19` | B3 |
| D4 | หัวแผน "6-Step" แต่ตารางมี M1–M7 | `06:3`, `06:7–13`, `README:22` | แก้ label แล้ว + B4 |
| D5 | PageSize default 50 vs "50 หรือ 100" | `03:125` vs `05:80` | B5 |
| D6 | บังคับ `go test -race` เป็น gate ทั้งที่โปรไฟล์ CGO-free และเครื่องไม่มี gcc; `set CGO_ENABLED=0` เป็น syntax cmd.exe วางใน bash block; `-upx` ต้องมี UPX | `06:50–61`, `07:84`, `P0:16` | แก้คำสั่งใน `06` แล้ว + B6 |
| D7 | ตรรกะ TTL ของ whois cache เขียนกลับด้าน ("ยังไม่หมดอายุ" = ยิงตอน cache สด) | `04:82` เทียบ `P1:76` | แก้ข้อความใน `04` แล้ว + B7 |
| D8 | `frontend/src/lib/types.ts` ถูกสั่งให้ Agent-1 สร้าง ทั้งที่ matrix ยกให้ Agent-6 | `07:20` vs `07:73`, `P1:113` | แก้ `07` แล้ว + B8 |
| D9 | M1 ตรวจรับด้วย `wails dev` ทั้งที่ Agent-1 ไม่มีสิทธิ์แตะ `frontend/**` และ `app.go` เป็นของ Agent-5 | `06:7` vs `07:68,72`, `P1:11` | B9 + ตาราง milestone ใหม่ |
| D10 | ทุก prompt อ้าง `docs/...` แต่ไฟล์จริงอยู่ลึกกว่านั้น | `README:32`, `P0:8–10` | ย้ายมา `docs/` แล้ว + B10 |
| D11 | สั่งเช็ก Robots ตอน crawl แต่ไม่มีสเปก Disallow/user-agent matching ที่ใด | `02:49` vs `04:32` | B11 (เลื่อน Disallow ไป Phase 2) |
| D12 | enum `REDIRECT` (3xx) ขัดกับ client ที่ follow redirect อัตโนมัติ ≤5 hops | `03:44` vs `04:69` | B12 |
| D13 | `WaybackSnapshots` คือจำนวนเดือน (collapse 6 หลัก + limit 100) ไม่ใช่จำนวน snapshot | `04:99–100` vs `03:113` | B13 |
| D14 | ไม่มีที่ใดล็อก embed path ของ `main.go` ให้ตรง `distDir: "out"` (template Wails ใช้ `frontend/dist`) | `05:10`, `P1:121`; ไม่มีเอกสารใดกล่าวถึง `//go:embed` | B14 |
| D15 | RDAP allowlist กำกวม ("โหลด/ฝัง" + รายการตัวอย่างลงท้าย "ฯลฯ") และ `404 → AVAILABLE` ไม่มีเงื่อนไข = ช่อง false `AVAILABLE` | `04:85,88` vs `02:74`, `P2:32` | แก้ `04` แล้ว + B15 |
| D16 | `scan:log` / `recheck:updated` มี payload แต่ไม่มี Go struct ใน contract → สองภาษาเขียนคนละรูป | `03:176,178` vs `03` §1; `05:64` บังคับ mirror 100% | amendment §6 + B23 |
| D17 | preset tab "Needs Manual Check" ต้อง OR ข้ามสองคอลัมน์ แต่ `LinkFilter` กรองได้แบบ AND เท่านั้น | `05:94` vs `03:120–121` | amendment §6 + B23 |
| D18 | `scan_jobs.name NOT NULL` แต่ `StartScan(cfg)` และ `NewScanModal` ไม่มีแหล่งชื่องาน → INSERT แรกล้ม | `03:195`, `03:160`, `03:62–78`, `05:54` | B24 |
| D19 | `02` บอกให้ระบุ `root_domain` ที่ job แต่ schema ไม่มีคอลัมน์นี้ และรับได้หลาย seed | `02:43` vs `03:193–206`, `01:19` | B20 |
| D20 | `go.mod` เป็นของ Agent-1 คนเดียว แต่ agent อื่นต้องเพิ่ม import; `go mod tidy` จะตัด dependency ที่ประกาศล่วงหน้าทิ้ง | `07:64,68`, `P1:14` | B25 |
| D21 | whois ถูก gate ไว้ที่ `DEAD_DOMAIN` แต่ `RecheckLinks` ต้องเช็กซ้ำได้ทุกแถวที่เลือก | `04:82` vs `03:167` | B26 |
| D22 | `AGENTS.md` ระบุ jitter default 500–1500 ms ขัด contract (500/1200) | `AGENTS.md:118` vs `03:68–69` | แก้ `AGENTS.md` แล้ว + B16 |
| D23 | เกณฑ์ตรวจรับหลาย milestone ไม่ใช่คำสั่ง และยิงเว็บจริง (flaky gate) | `06:8,12,41–44` | ตาราง milestone ใหม่ + `SMOKE.md` (M9) |
| D24 | `CheckBrowserHealth()` คืน `map[string]string` โดยไม่ตกลง key | `03:170`, `05:89` | B28 |
| D25 | ไม่ระบุตำแหน่งไฟล์ DB; วางข้าง `.exe` จะล้มเมื่ออยู่ใน `Program Files` | `02:33` ระบุแค่ชื่อ `app_data.db` | B27 |

**ข้อที่ตรวจแล้ว *ไม่* พบความขัดแย้ง:** ผิว RPC 11 เมธอด (`03:160–170`) และ event 4 ตัว (`03:175–178`) สอดคล้องกันทุกจุดที่อ้างใน `05`, `07`, `P1:96`; enum `CrawlMode`/`JobStatus`/`LinkPlacement`/`DomainAvailability` ตรงกันทุกเอกสาร; นโยบาย `.th` (fallback `whois.thnic.co.th`, คลุมเครือ → `MANUAL_CHECK`) ตรงกันใน `02:74`, `04:90–94`, `P1:78`
หมายเหตุ: `recheck:updated` ใช้ `linkId` ขณะที่ `OutboundLink` ใช้ `id` — **ไม่ใช่บั๊ก** เป็นคนละ shape แต่ต้อง map ให้ชัด (B29) ห้ามเปลี่ยนชื่อฟิลด์ที่ freeze แล้ว

---

## 2. ข้อตัดสินที่ผูกมัด (Binding Decisions)

| # | ข้อตัดสิน | แก้ |
| :-- | :-- | :-- |
| B1 | ตาราง cache ชื่อ **`domain_intel_cache`** เท่านั้น ไม่สร้าง `domain_intel` | D1 |
| B2 | คิว/ประวัติใช้ **`crawl_queue` ตารางเดียว** (`QUEUED`/`VISITED`/`FAILED`); Resume = re-queue แถว `QUEUED` และข้าม `VISITED` | D2 |
| B3 | migration = **`internal/storage/migrations.sql`** ไฟล์เดียว ฝังด้วย `//go:embed` ใน `sqlite.go` แล้วรันตอน Open (idempotent, `IF NOT EXISTS` ทั้งหมด) ไม่มี migration framework | D3 |
| B4 | roadmap ที่ใช้จริง = **M0–M9 ใน §3** แทนตาราง `06` §1 (ซึ่งมี 7 ขั้นและใช้อ้างอิง scope เท่านั้น) | D4 |
| B5 | `PageSize` default **50** เมื่อค่า ≤ 0; UI ให้เลือก {50, 100}; backend clamp 1–100 | D5 |
| B6 | **สองโปรไฟล์ทดสอบ:** ทุก milestone ผ่าน `go test ./...` + `go vet ./...` แบบ `CGO_ENABLED=0`; `go test -race ./...` เป็น **release gate มีเงื่อนไข** รันเฉพาะเครื่องที่ยืนยันแล้วว่ามี C toolchain (ยังไม่มีบนเครื่องนี้) ถ้ายังไม่มีให้บันทึกว่า gate ยังไม่ผ่าน **ห้ามอ้างว่า race ผ่าน**; shell ใช้ PowerShell `$env:CGO_ENABLED="0"` หรือ bash `export CGO_ENABLED=0` **ห้าม `set CGO_ENABLED=0`**; build ใช้ `wails build -clean` **ไม่มี `-upx`** | D6 |
| B7 | ยิง RDAP/WHOIS เมื่อ **ไม่มี cache หรือ `checked_at` เก่ากว่า 24 ชม.** เท่านั้น แล้ว upsert cache | D7 |
| B8 | `frontend/src/lib/types.ts` เป็นของ **เจ้าของ frontend (M7/M8)** เท่านั้น; ฝั่ง foundation เป็นเจ้าของ `internal/models/types.go` เดียว; บังคับความตรงกันด้วย `TestContractMirror` | D8 |
| B9 | milestone ฝั่ง Go ตรวจรับด้วย `go build`/`go test` **ไม่ใช่ `wails dev`**; `wails dev`/`wails build` ย้ายไป M9 หลังมี `frontend/out`; `wails` CLI = ต้องยืนยันก่อนใช้ | D9 |
| B10 | เอกสารอยู่ที่ **`docs/` ราก repo** (ย้ายแล้ว ไม่คัดลอก ไม่ alias); scaffold โค้ดที่ราก repo `C:/gapdev/backlink-hunter/` | D10 |
| B11 | MVP ใช้ `robots.txt` **เพื่อหา Sitemap เท่านั้น** ไม่บังคับ Disallow (เลื่อน Phase 2); ความสุภาพต่อเว็บเป้าหมายใช้ per-host limiter + jitter + UA สมจริง | D11 |
| B12 | HTTP checker follow redirect ≤5 hops แล้ว **map สถานะจาก response สุดท้าย**; ติด `REDIRECT` เฉพาะเมื่อชนเพดาน 5 hops (เก็บ `http_code` ของ 3xx สุดท้าย); บันทึก `FinalURL` ทุกครั้งที่มีการ redirect | D12 |
| B13 | `WaybackSnapshots` = **จำนวนเดือนที่มี snapshot จาก CDX query เดียวกัน** (`matchType=domain` + `collapse=timestamp:6&limit=100` → ค่า 0–100); UI/export ต้องติด label "เดือนที่มี snapshot (สูงสุด 100)" | D13 |
| B14 | `main.go` ใช้ **`//go:embed all:frontend/out`** ให้ตรง `distDir: "out"` ห้ามใช้ `frontend/dist`; ระหว่างที่ยังไม่มี frontend ให้มี stub `frontend/out/index.html` เพื่อให้ gate `go build` มีความหมายจริง; `prebuild` ล้าง `out` ก่อนทุก build และ **ห้ามรัน `next dev` ค้างระหว่าง `wails build`** เพราะ dev server เขียน `out/dev` ปนใน export dir (พบจริงบนเครื่องนี้ แล้ว kill process ทิ้ง) | D14 |
| B15 | RDAP allowlist = **snapshot ฝัง static** ใน `internal/checker/rdap_bootstrap.go` (ดาวน์โหลดจาก IANA bootstrap ครั้งเดียวตอนพัฒนาแล้ว embed) **ไม่โหลดสดตอน runtime**; `rdap.org` 404 → `AVAILABLE` ได้เฉพาะเมื่อ (ก) TLD อยู่ใน allowlist **และ** (ข) ลิงก์เป็น `DEAD_DOMAIN` ที่ผ่าน retry 2 รอบ + `net.LookupNS` ยืนยันว่าไม่มี NS; ตระกูล `.th` (`.th`, `.co.th`, `.in.th`, `.or.th`, `.ac.th`) **ห้ามใช้ RDAP** → TCP WHOIS `whois.thnic.co.th` ตาม keyword ใน `04:92–94`; คลุมเครือ/timeout/TLD ไม่รู้จัก → `MANUAL_CHECK` เสมอ | D15 |
| B16 | ค่า default ยึด `03`: `MinDelayMs=500`, `MaxDelayMs=1200`, `MaxPagesPerSite=100`, `CrawlWorkers` Fast=5/JS=2, `CheckWorkers=10` (เลข 1,500 ใน `02:80` เป็นตัวอย่าง ไม่ผูกมัด) | D22 |
| B17 | tracking params ที่ลบ = รายการเต็มใน `04:26` (`utm_source`, `utm_medium`, `utm_campaign`, `utm_term`, `utm_content`, `fbclid`, `gclid`, `mc_cid`, `mc_eid`, `ref`) รายการย่อใน `P1:34` ไม่ใช่ขอบเขตที่ลดได้ | — |
| B18 | dependency ยึด `04` §1 **รวม `wails/v2`** (รายการใน `P1:14` ตกหล่น) | — |
| B19 | HTTP dedup ระดับ `target_url` = **in-memory ต่อ job** (ผล persist ลง `outbound_links` อยู่แล้ว) ไม่สร้างตาราง cache ใหม่; เช็กข้าม job ใช้ `RecheckLinks` | — |
| B20 | **ไม่เพิ่มคอลัมน์ `root_domain`** ใน `scan_jobs`; คำนวณตอน runtime ด้วย `publicsuffix.EffectiveTLDPlusOne` เก็บที่ `outbound_links.source_root_domain`/`target_root_domain`; `MaxPagesPerSite` นับแยกต่อ root domain ของแต่ละ seed (1 job มีหลาย seed ได้ตาม `SeedURLs`) | D19 |
| B21 | Hybrid trigger (amendment C): พบ SPA container (`__next`, `root`, `__nuxt`, `___gatsby`, `app`) **และ** จำนวน `<a href>` ไม่ใช่ placeholder ภายใน `<main>`/`<article>` (ไม่มี thìนับทั้งหน้า) < 5 → เรนเดอร์ซ้ำด้วย rod; threshold = 5 คงที่; **HYBRID ยังอยู่ใน MVP** | — |
| B22 | checker/engine/broadcaster ทุกตัวรับ **injectable endpoint, DNS resolver, sleeper/ticker** เพื่อให้เทสต์ offline ทั้งหมดผ่าน `httptest`/mock — ไม่เปลี่ยนชื่อ/ชนิดฟิลด์ตาม contract | D23 |
| B23 | **Contract amendment 3 รายการ** (บันทึกใน `03` แล้ว ตามกฎ `03:3`): `LogPayload`, `RecheckUpdatedPayload`, `LinkFilter.Preset` (ค่าเดียวที่อนุญาต `"NEEDS_ATTENTION"` → `WHERE status='BLOCKED_WAF' OR domain_availability='MANUAL_CHECK'`) — ดู §6 | D16, D17 |
| B24 | `scan_jobs.name` สังเคราะห์ใน `CreateJob` = **root domain ของ seed แรก + วันที่-เวลาเริ่ม** (เช่น `example.co.th 2026-12-11 14:00`) ไม่เพิ่มฟิลด์ใน `ScanConfig` ไม่เพิ่มช่องใน UI | D18 |
| B25 | Protocol `go.mod`: เจ้าของ foundation ประกาศ dependency ทั้งชุดของ `04` §1 ด้วย `go get` จริงใน M1 (เขียน `go.mod`+`go.sum`); **ห้ามรัน `go mod tidy` ก่อน M9** (อาการที่เห็น: gopls เตือน `"<dep> is not used in this module"` ครบทุกตัวที่ยังไม่มีคน import — เป็นเรื่องตั้งใจ ไม่ใช่บั๊ก ห้ามลบ dep หรือ tidy เพื่อแก้ warning); dependency ใหม่ที่นอก `04` §1 ต้องผ่าน Arena decision แล้วให้เจ้าของ `go.mod` ลงเท่านั้น | D20 |
| B26 | `whois.go` ต้องเป็นฟังก์ชันที่เรียกได้อิสระ **ไม่ hard-code gate `DEAD_DOMAIN` ข้างใน**; trigger มีสองทาง: (ก) pipeline อัตโนมัติเฉพาะ `status='DEAD_DOMAIN'` (ข) `RecheckLinks` ยิงได้กับทุกแถวที่ผู้ใช้เลือก | D21 |
| B27 | ไฟล์ DB อยู่ที่ **`os.UserConfigDir()/backlink-domain-hunter/app_data.db`** ห้ามวางข้าง `.exe` | D25 |
| B28 | `CheckBrowserHealth()` คืน key **`browser`, `path`, `status`** (`status` = `ok` หรือ `not_found`) | D24 |
| B29 | คงชื่อฟิลด์ **`linkId`** ใน `recheck:updated` ตาม contract; `wails-bridge.ts` map `linkId` → `id` ของแถวอย่างชัดเจน และมีเทสต์ mirror คุม — **ห้าม rename เป็น `id`** | — |
| B30 | M0 บันทึกผลตรวจเครื่องลง **`TOOLCHAIN.md`** ใน repo (ไม่ใช่ความรู้ที่อยู่ในแผนอย่างเดียว) และ `git init` + `.gitignore` (`*.db`, `frontend/node_modules/`, `frontend/.next/`, `build/bin/`) — เป็นงานของ agent ผู้ implement; **ห้าม commit จนกว่าผู้ใช้จะสั่งเอง** | D10, D6 |
| B31 | **แหล่ง component = shadcn.io/ui ผ่าน shadcn CLI** (`npx shadcn@latest`) โดย **Tailwind v4 ยังอยู่** เพราะ component ของ shadcn เป็น Tailwind-based ("ใช้ shadcn แทน Tailwind" ทำไม่ได้); ถ้า shadcn.io ต้องใช้บัญชี/Pro token (หน้า quickstart ของเขาบอกว่า MCP URL มาพร้อม Pro และฝัง token) → ใช้ registry official `@shadcn` แทนแล้วรายงานสิ่งที่บล็อก ห้ามฝัง token หรือ sign-in; รายละเอียดอยู่ที่ `05` §1.1 — **ตรวจแล้ว 11 ธ.ค. 2026: shadcn.io เป็น auth-gated** (`GET /r/button.json` → 401, CLI ได้ `[Unauthorized] Sign in (free) ... token`) จึงใช้ `@shadcn` official (radix/nova, 29 primitives) โดยไม่ config `@shadcn-io` ไม่ sign-in ไม่ฝัง token | คำขอผู้ใช้ |
| B32 | **กฎสไตล์ของ skill `shadcn` ที่ติดตั้งใน repo เป็นข้อผูกมัด** (semantic tokens, ห้าม raw palette/`dark:` override/`space-y-*`, `gap-*`/`size-*`/`truncate`/`cn()`, FieldGroup+Field, TabsTrigger ใน TabsList, Dialog มี Title, `data-icon`, Badge/Alert/Empty/Skeleton/Separator/Progress แทน markup เอง); สีสถานะใช้ CSS variables `--status-*` ใน `globals.css` ไฟล์เดียว — ตารางอยู่ที่ `05` §4 | คำขอผู้ใช้ |

**Invariant ที่ห้ามพังเด็ดขาด**
1. **zero false `AVAILABLE`** — B7 + B15 + B26 และลำดับ DNS-verify ก่อน RDAP/WHOIS; มีเทสต์ negative บังคับตั้งแต่ M3
2. **`.exe` เดียวแบบ CGO-free** — `CGO_ENABLED=0`, `modernc.org/sqlite`, ห้าม import แพ็กเกจที่ต้อง cgo; M9 รัน `CGO_ENABLED=0 go build ./...` ตรงๆ

---

## 3. ตาราง Milestone (แทน `06` §1 ทั้งก้อน)

ลำดับ: **M0 → M1 → M2 → M3 → M4 → M5 → M6 → M9**
**M7 ขนานกับ M2–M6 ได้ทันทีหลัง M0** (พึ่ง contract ที่ freeze แล้วเท่านั้น) และ **M8 ต่อจาก M7**
ทุก milestone = agent เดียวจบใน pass เดียว ไฟล์ไม่ทับกัน; ทุกคำสั่ง go รันที่ราก repo ด้วย `CGO_ENABLED=0`; เทสต์ทั้งหมด offline (`httptest`/mock/fixture) ตามเจตนารมณ์ `06` §2.1

| M | เป้าหมาย | ไฟล์ที่แตะ | Acceptance gate | สิ่งที่พิสูจน์ |
| :-- | :-- | :-- | :-- | :-- |
| **M0** layout + contracts skeleton | บันทึก toolchain, วาง VCS, `go.mod` + contract ฝั่ง Go ตรง `03` §1 (รวม amendment §6) + logger; ใช้ stdlib ล้วนจึงรัน offline ได้ | `TOOLCHAIN.md`, `.gitignore`, `go.mod`, `internal/models/types.go`, `internal/models/types_test.go`, `internal/logger/logger.go` | `go build ./...` และ `go vet ./...` exit 0; `types_test.go` assert ค่า enum string ทั้ง 5 ชุดตรงกับ `03`; `ls docs/03-contracts-and-database-schema.md` เจอไฟล์ | contract คอมไพล์ได้และถูก freeze ตั้งแต่แรก; ไม่มี CGO dependency; ผลตรวจเครื่องอยู่ใน repo |
| **M1** storage & single writer | schema ตาม `03` §3 + WAL pragmas + writer channel (flush 50 แถว/500 ms) + repo methods ตาม `P1:21`; `go get` dependency ทั้งชุด (B25) | `internal/storage/migrations.sql`, `internal/storage/sqlite.go`, `internal/storage/sqlite_test.go` | `go test ./internal/storage/...` ผ่าน: เปิด DB ซ้ำ 2 ครั้งไม่ error (idempotent), ตารางครบ 4 ชื่อรวม `domain_intel_cache`, เขียนพร้อมกัน 20 goroutines แล้วแถวครบไม่มี `SQLITE_BUSY`, `QueryLinks` filter/sort/pagination รวม `Preset="NEEDS_ATTENTION"`, `crawl_queue` resume ข้าม `VISITED`, cache TTL 24 ชม., `CreateJob` สังเคราะห์ name (B24) | risk #8 (`02:76`); B1–B3, B7 ฝั่ง storage, B19, B23, B24; เป็นรากของ Resume |
| **M2** URL util & extractor | pure functions แยก root domain/normalize URL และแยก placement/rel/anchor | `internal/crawler/urlutil.go`, `internal/crawler/extractor.go`, `*_test.go` | `go test ./internal/crawler/...` ผ่านเคส `06` §2.1: `blog.example.co.th`≡`shop.example.co.th`, `example.co.th`≠`other.co.th`, ตัด tracking/`#hash`, URL >250 ถูกปฏิเสธ, กรองนามสกุลไฟล์, `<article>`→CONTENT, `<footer>`→BOILERPLATE, `rel="noopener sponsored"`→nofollow, `<img alt>`→anchor | risk #1, #10 (`02:69,78`); ความแม่น placement ซึ่งเป็นคุณค่าหลักของรายงาน |
| **M3** intelligence (safety core) | status checker + RDAP allowlist ฝัง + WHOIS `.th` + Wayback queue เดียว + pipeline ต่อ storage | `internal/checker/status.go`, `rdap_bootstrap.go`, `whois.go`, `wayback.go`, `pipeline.go`, `*_test.go` | `go test ./internal/checker/...` ผ่านเคส `06` §2.1 + เพิ่ม: 403/429/503→`BLOCKED_WAF` (assert ≠`BROKEN_404`), HEAD 405→GET→200, `DEAD_DOMAIN` ต้อง retry 2 + NS verify (resolver mock), **RDAP 404 บน TLD นอก allowlist ห้ามได้ `AVAILABLE`**, `.co.th` วิ่งเข้า TCP WHOIS mock หรือได้ `MANUAL_CHECK`, cache สด → นับ request แล้วไม่ยิงซ้ำ, redirect >5 hops → `REDIRECT`, Wayback timeout → ข้ามไม่ล้ม job, `RecheckLinks` เรียก whois ได้กับแถวที่ไม่ใช่ `DEAD_DOMAIN` (B26) | **zero false `AVAILABLE`** (B7, B12, B15, B22, B26), risk #6, #7, #11; ทำก่อน crawler เพื่อล็อก invariant ด้วยเทสต์ก่อนมีโค้ดอื่นมาพัน |
| **M4** discovery & fast crawler | robots→sitemap (gzip, ≤3 ชั้น, cap `MaxPagesPerSite*3`), worker pool + per-host limiter+jitter, Pause/Resume ผ่าน `crawl_queue`, ประกาศ interface `PageRenderer` + hybrid hook (B21) | `internal/crawler/sitemap.go`, `fetcher_http.go`, `engine.go`, `*_test.go` | `go test ./internal/crawler/...` ผ่านเทสต์ httptest: sitemap index ซ้อน 3 ชั้น + `.xml.gz` + cap, เว็บปลอม 30 หน้า crawl 10 แล้ว stop → resume เริ่มหน้าที่ 11 ไม่ซ้ำ, jitter อยู่ในช่วง [500,1200] ms (ฉีด sleeper), hybrid hook เรียก fake `PageRenderer` เมื่อเข้าเงื่อนไข B21, จบด้วย `WaitGroup` ภายใน timeout (ไม่มี goroutine ค้าง) | risk #12; data pipeline Stage 2–3 (`02:44–52`); Resume แบบ offline ตาม `06:43` |
| **M5** JS renderer & browser lifecycle | `launcher.LookPath()` (ห้ามดาวน์โหลด Chromium), semaphore tabs (2, max 4), hijack image/media/font/stylesheet+tracker, hydration sequence ตาม `04:43–49`, `Shutdown()` ปิด tabs+browser+`launcher.Kill()`, implement `PageRenderer` | `internal/crawler/browser_manager.go`, `renderer.go`, `*_test.go` | `go test ./internal/crawler/...` ผ่านเทสต์ offline: ตาราง hijack resource types ถูกต้อง, semaphore ไม่เกิน 2, cancel ctx ระหว่าง render แล้ว cleanup ครบ, `Shutdown()` เรียกซ้ำได้; **manual smoke (ต้องมี Chrome/Edge — ต้องยืนยันก่อนใช้):** `JS_RENDER` ≥ `FAST_HTTP` บนเว็บ Next.js และปิดหน้าต่างกลางสแกนแล้วไม่มี `chrome.exe` ค้าง (`06:41–42`) | risk #4, #5; offline พิสูจน์ logic, manual พิสูจน์บน Windows จริง |
| **M6** bridge & exporters | `app.go` ครบ 15 RPC ตาม `03` §2 (รวม `ExportCSV` amendment K และ watchlist 3 ตัว amendment L) + throttler 250 ms + Excel 3 ชีต/JSON/CSV อ่านจาก SQLite ตรง; แยก core export (รับ path) ออกจาก Save Dialog เพื่อ test ได้ | `app.go`, `internal/events/broadcaster.go`, `internal/exporter/excel.go`, `json.go`, `csv.go`, `*_test.go` | `go build ./...` exit 0; `go test ./internal/events/... ./internal/exporter/...` ผ่าน: ยิง 1,000 update ใน 1 วินาที → emit ≤4 ครั้ง/วินาที (ฉีด ticker), เปิด `.xlsx` ด้วย excelize แล้วมีชีต `Available_Domains`/`Broken_Links_404`/`All_Outbound_Links` + freeze header + auto-filter + anchor ภาษาไทย round-trip, ชีต 404 เรียง CONTENT ก่อน, JSON/CSV จำนวนแถวตรง DB (CSV มี UTF-8 BOM + CRLF); เทสต์ reflection assert `App` มีเมธอดครบ 12 ชื่อตาม signature | risk #9; contract surface ไม่ drift; export ใช้ได้จริงโดยไม่พึ่ง GUI |
| **M7** frontend foundation (ขนานได้หลัง M0) | scaffold Next.js App Router + `output:'export'`, `distDir:"out"`, Tailwind v4 + shadcn CLI (B31), TS mirror ของ contract, `wails-bridge.ts` (guard + mock fallback + map `linkId`→`id` ตาม B29), Zustand store | `frontend/package.json`, `frontend/next.config.mjs`, `frontend/src/lib/types.ts`, `wails-bridge.ts`, `frontend/src/store/useScanStore.ts`, `frontend/src/app/{layout,page,globals}`, `internal/models/types_mirror_test.go` | `npm install` (เครือข่ายถึง npm registry ตรวจแล้ว: ใช้ได้) แล้ว `npm run build` ใน `frontend/` exit 0; มี `frontend/out/index.html`; `go test ./internal/models/ -run TestContractMirror` ผ่าน (อ่าน `types.ts` แล้ว assert ทุก JSON tag ของ `types.go` ปรากฏเป็น property); เปิด `npm run dev` ใน browser ธรรมดาแล้ว render ได้ด้วย mock (manual) | risk #2, #3 (`02:70–71`); static export ปลอด dynamic route; B8/B14/B29 ฝั่ง frontend; mirror ไม่ drift แบบ objective |
| **M8** frontend UI ครบ | components ตาม `05` §2: SidebarJobs, NewScanModal, StatsOverview, ProgressBanner+log, LinksFilterBar/DataTable/StatusBadges, preset tabs (รวม `Needs Manual Check` ผ่าน `Preset`), Recheck selected, Quick-Action (`BrowserOpenURL`), page-size selector {50,100} | `frontend/src/components/**`, `frontend/src/app/page.tsx`, `frontend/src/store/useScanStore.ts` | `npm run build` exit 0; grep ผ่านกฎสไตล์ `05` §4.3 (ไม่มี `space-y-*`/`dark:*`/raw palette/z-index บน overlay); manual ผ่าน mock: สลับ preset tab → filter ตรง (รวม tab OR), เลือกแถว → ปุ่ม Recheck เปิด, stats อัปเดตจาก event mock โดยไม่ยัด array เกิน 100 แถวเข้า store | UX ตาม `01` §2 ครบในหน้าจอเดียว; pagination ฝั่ง server จริง (B5); D17 ถูกแก้จริงไม่ใช่แค่ในแผน |
| **M9** integration, packaging & Arena | `main.go` (`//go:embed all:frontend/out`) + `wails.json` ตาม `05` + `OnShutdown` (cancel jobs → ปิด browser → flush/close DB); ย้าย manual smoke ของ `06` §2.2 ลง `SMOKE.md`; รัน Arena 4 Critics + Judge ตาม `P2` แก้ P0/P1 | `main.go`, `wails.json`, `SMOKE.md`, ไฟล์แก้ตามผล Arena (เจ้าของเดิมแก้) | `CGO_ENABLED=0 go build ./...` exit 0; `go test ./...` + `go vet ./...` ผ่าน; **ต้องยืนยันก่อนใช้:** ติดตั้ง `wails` CLI แล้ว `wails build -clean` ได้ `build/bin/BacklinkDomainHunter.exe`; manual smoke ตาม `SMOKE.md` (Resume 10/30, ปิดกลางสแกนไม่มี process ค้าง, `.xlsx` เปิดใน Excel ไทยไม่เพี้ยน); Arena verdict P0 = 0; race gate ตาม B6 (รันเมื่อมี C toolchain — **ต้องยืนยันก่อนใช้**) | ได้ `.exe` CGO-free ใช้งานจริง; ปิด loop ตาม `07` §4 โดยไม่โกหกสถานะ race |

**การแบ่งงานถ้าใช้ swarm:** คง File Ownership Matrix (`07` §3) **โดยแก้ตาม B8** (Agent-1 ไม่แตะ `frontend/**`) และใช้ milestone เป็นหน่วยตรวจรับแทน Wave — M0/M1 = Agent-1, M2 = Agent-2, M3 = Agent-4, M4 = Agent-2, M5 = Agent-3, M6 = Agent-5, M7/M8 = Agent-6, M9 = orchestrator + Arena
ข้อควรระวัง: M4 แตะ `internal/crawler/*` และ M3 แตะ `internal/checker/pipeline.go` — ถ้ารันขนานต้องให้เจ้าของเดียวกันถือทั้งสองไฟล์ใน milestone นั้น ห้ามข้ามคอลัมน์ของ matrix

---

## 4. ตัด/เลื่อน (Cut list)

| รายการ | ตัดสิน | เหตุผล / สิ่งที่ใช้แทน |
| :-- | :-- | :-- |
| robots.txt Disallow enforcement | เลื่อน Phase 2 | `02:49` สั่งให้เช็กแต่ไม่มีสเปก parse (D11) — implement แบบเดาเสี่ยงบล็อกเกิน/น้อยเกิน; ใช้ robots หา Sitemap อย่างเดียว (B11) + limiter/jitter/UA |
| `-upx` ในคำสั่ง build | ตัด | UPX ไม่พบใน PATH (ตรวจแล้ว); `06:61` เองก็อนุญาตให้ตัด → `wails build -clean` |
| `go test -race` เป็น gate บล็อกทุก milestone | เลื่อนเป็น release gate มีเงื่อนไข | รันไม่ได้บนเครื่องนี้ (ตรวจแล้ว) — บล็อกไปก็ตันเปล่า; ใช้ `go test ./...` + เทสต์ 20 goroutines + `go vet` ทุก milestone แทน แล้วรัน race บนเครื่องที่มี gcc ก่อน release (B6) **ไม่ตัดทิ้งถาวร** |
| โหลด IANA RDAP bootstrap สดตอน runtime | ตัด | เพิ่ม network dependency บนเส้นทาง safety-critical และทำให้ผลไม่ deterministic (D15) → allowlist ฝัง static (B15) |
| ตาราง HTTP cache ถาวร / cache ข้าม job | เลื่อน | ไม่มีใน schema frozen; เพิ่มตารางต้องผ่าน Arena (`03:3`); ใช้ in-memory dedup ต่อ job (B19) + `RecheckLinks` |
| Dark/Light theme toggle | เลื่อน | ไม่ใช่คุณค่าหลัก; ใช้ theme เดียว (dark) ใน pass แรก |
| Migration framework (goose/atlas ฯลฯ) | ตัด | schema เดียว idempotent พอ; เพิ่ม dependency เปล่า → `migrations.sql` + `go:embed` (B3) |
| Integration test กับเว็บจริงเป็น gate | เลื่อนเป็น checklist มือใน `SMOKE.md` | gate ที่พึ่งอินเทอร์เน็ต/มือ = flaky และ Arena ตัดสินไม่ได้ (D23); แทนด้วย offline test ใน M1–M8 |
| Proxy rotation, SEO metric API, scheduled scans | คงเป็น Phase 2 ตาม `01:51–53` | ย้ำว่าห้ามหลุดเข้า MVP |

**สิ่งที่พิจารณาตัดแล้ว *ปฏิเสธ* (ยังคงอยู่ใน MVP เพราะสเปกบังคับ):**
* Ahrefs quick-action + copy domain (`05:83–86`, `04:105`) — เป็น workflow หลักของสายล่าโดเมน
* Collapsible Live Log Console (`05:95`)
* `ExcludeSocial` toggle (`01:20`) และ `CustomIgnoreHosts` (`03:77`) — เป็นฟิลด์ใน frozen contract
* HYBRID auto-switch heuristic (`04:50`, `06:9`, `01:35–37`) — อยู่ใน scope MVP และตรวจรับ offline ได้ด้วย fake `PageRenderer` (B21) การเลื่อนคือตัด scope เงียบๆ
* Excel styling เกินพื้นฐาน (`04:105–107`) — สีแท็บ/ความกว้างคอลัมน์อยู่ในสเปก และเทสต์ read-back คุมได้

**สิ่งที่ห้ามตัด:** zero-false-`AVAILABLE` chain (retry 2 + `net.LookupNS` → allowlist RDAP / TCP WHOIS `.th` → `MANUAL_CHECK` เมื่อคลุมเครือ), CGO-free build, single writer channel, throttler 250 ms + server-side pagination, `launcher.LookPath()` + `Shutdown()` กัน zombie chrome, Export 3 ชีต + JSON

---

## 5. งาน 5 อย่างแรก

รันตามลำดับที่ราก repo `C:/gapdev/backlink-hunter/` (PowerShell; `$env:CGO_ENABLED="0"` ก่อนทุกคำสั่ง go)

1. **T1 = M0:** เขียน `TOOLCHAIN.md` (ผลตรวจ §0), `.gitignore`, `git init` + commit แรก; สร้าง `go.mod` (module `backlink-domain-hunter`), `internal/models/types.go` คัดจาก `03` §1 **ทุกตัวอักษร** รวม amendment §6, `internal/models/types_test.go`, `internal/logger/logger.go` (slog)
   * ตรวจ: `go build ./...` แล้ว `go vet ./...`
   * ผ่านเมื่อ: exit 0 ทั้งคู่ และเทสต์ enum ผ่าน (M0 ใช้ stdlib ล้วน จึงรัน offline ได้)
2. **T2 = M1:** สร้าง `internal/storage/migrations.sql` (schema `03` §3 ตรงตัว), `sqlite.go` (pragmas `03` §3, embed+run migration, writer channel flush 50/500 ms, methods ตาม `P1:21`, DB path ตาม B27, name synthesis ตาม B24), `sqlite_test.go`; `go get` dependency ทั้งชุดตาม `04` §1
   * ตรวจ: `go test ./internal/storage/...` (ครั้งแรกต้องโหลด `modernc.org/sqlite` — เครือข่าย **ต้องยืนยันก่อนใช้**)
   * ผ่านเมื่อ: เทสต์ idempotent-open, 20-goroutine write (แถวครบ ไม่มี `SQLITE_BUSY`), pagination รวม `Preset`, resume-queue, cache-TTL ผ่านทั้งหมด
3. **T3 (ครึ่งแรกของ M2):** สร้าง `internal/crawler/urlutil.go` + `urlutil_test.go` — `ExtractRootDomain` (lowercase, ตัดพอร์ต, IP passthrough, `publicsuffix.EffectiveTLDPlusOne`) และ `NormalizeCrawlURL` ตาม `04:24–29` + B17
   * ตรวจ: `go test ./internal/crawler/ -run "TestExtractRootDomain|TestNormalizeCrawlURL"`
   * ผ่านเมื่อ: เคส `.co.th` ทั้งสองคู่, ตัด tracking/fragment, ปฏิเสธ URL >250, กรองนามสกุลไฟล์ ผ่านครบ
4. **T4 (ครึ่งหลังของ M2):** สร้าง `internal/crawler/extractor.go` + `extractor_test.go` ตาม `04:52–66` (base href, placement regex, rel, anchor fallback, social filter)
   * ตรวจ: `go test ./internal/crawler/ -run TestExtractor`
   * ผ่านเมื่อ: เคส `06:24–28` (article→CONTENT, footer→BOILERPLATE, sponsored→nofollow, img alt→anchor) ผ่านครบ
5. **T5 (แกนความปลอดภัยของ M3):** สร้าง `internal/checker/status.go`, `rdap_bootstrap.go` (allowlist ฝัง), `whois.go` + เทสต์ httptest/mock resolver ตาม B12/B15/B22/B26
   * ตรวจ: `go test ./internal/checker/...`
   * ผ่านเมื่อ: mapping สถานะครบตาม `06` §2.1, HEAD 405→GET, `DEAD_DOMAIN` ต้องผ่าน retry+NS, **เทสต์ "RDAP 404 บน `.co.th` ห้ามได้ `AVAILABLE`" ผ่าน** — เทสต์นี้คือหัวใจ ถ้า fail ให้หยุดทั้งสายการผลิตแล้วแก้ก่อน

หลัง T5 จึงค่อยทำ wayback/pipeline (จบ M3), M4, M5, M6 และ M7/M8 ขนานตาม §3

---

## 6. Contract amendment record (ตามกฎเหล็ก `03:3`)

การแก้ชื่อฟิลด์/enum/ตาราง/event ทำได้เฉพาะเมื่อผ่าน Arena review และอัปเดต `03` เป็น source of truth ก่อน
Arena รอบนี้ (3 candidates + cross-judge, §7) **อนุมัติ 3 รายการ** และอัปเดต `03` แล้วในรอบเดียวกัน:

| amendment | เพิ่มอะไร | เหตุผล | ผลกระทบ |
| :-- | :-- | :-- | :-- |
| `LogPayload` | struct `{ level, time, message }` ใน `internal/models/types.go` + `types.ts` | `03:176` ระบุ payload ของ `scan:log` แต่ไม่มี type กลาง → Go/TS เขียนคนละรูปและ deserialize เพี้ยนแบบเงียบ (D16) | เพิ่ม type อย่างเดียว ไม่เปลี่ยนชื่อ event/ฟิลด์เดิม |
| `RecheckUpdatedPayload` | struct `{ linkId, status, domainAvailability, httpCode, waybackFirstSeen }` | เหมือนกันสำหรับ `recheck:updated` (`03:178`); คงชื่อ `linkId` ตาม B29 | เพิ่ม type อย่างเดียว |
| `LinkFilter.Preset` | ฟิลด์ `Preset string` ค่าเดียวที่อนุญาต `"NEEDS_ATTENTION"` → `WHERE status='BLOCKED_WAF' OR domain_availability='MANUAL_CHECK'` | preset tab "Needs Manual Check" (`05:94`) implement ไม่ได้ด้วย filter AND-only (D17); การเรียก `QueryLinks` สองครั้งแล้ว merge จะทำ pagination/`TotalCount` พัง | เพิ่มฟิลด์ optional; ค่าว่าง = พฤติกรรมเดิมทุกประการ |
| Amendment A (Arena รอบ 2) | Wayback CDX เพิ่ม `matchType=domain` | query เดิม exact-match พลาด www/หน้าลึก → โดเมนที่มีประวัติอ่านเป็น "never archived" ทำลายสัญญาณตัดสินใจซื้อ | ไม่แตะ type/enum; คง collapse/limit/B13; แก้ `04` §2.7 + wayback.go + test |
| Amendment B (Arena รอบ 2) | Placement classifier แบบ tokenize + carve-out `elementor-widget-*` | regex substring เดิมจัดบทความ Elementor ทั้งหน้าเป็น BOILERPLATE และ `align-content-*` เป็น CONTENT | ไม่แตะ enum; แก้ `04` §2.4 + extractor.go + tests |
| Amendment C (Arena รอบ 2) | Hybrid trigger: นับลิงก์ใน main/article (ไม่มี thìทั้งหน้า), เพิ่ม ids `__nuxt`/`___gatsby`/`app`, ข้าม placeholder hrefs | nav links บังกร่าง content ว่าง; Nuxt/Gatsby/Vue ไม่เคย trigger; `href="#"` ป่วน count | threshold 5 คงที่; แก้ `04` §2.3 + B21 + engine.go + tests |
| Amendment D (คำขอผู้ใช้ รอบ 3) | default jitter 800–2500 ms (เดิม 500–1200) | ลด 429/โดนบล็อกกลางคันบนเว็บไทยที่ยิงถี่ | แก้ comment ใน `03` + B16 + Go defaults + tests; ค่าที่ผู้ใช้ตั้งเองยัง honored |
| Amendment E (คำขอผู้ใช้ รอบ 3) | เพิ่ม dep `refraction-networking/utls` + transport ปลอม TLS fingerprint Chrome เป็นค่าเริ่มต้น (fallback มาตรฐานเมื่อ dial ล้ม) | เว็บหลัง Cloudflare ตรวจ JA3/JA4 ไม่ใช่แค่ header | dep ใหม่ตัวเดียวผ่านคำขอผู้ใช้; injectable สำหรับเทสต์; ห้าม CGO |
| Amendment F (คำขอผู้ใช้ รอบ 3) | default mode = HYBRID + detect หน้าด่านแม้ 200 → fallback rod หนึ่งครั้ง; FAST ติดด่าน label เป็น BLOCKED_WAF | เปิด headless ทุกเว็บช้า/กิน RAM; ไม่ fallback เลยก็พลาดเว็บติดด่าน | ใช้ detector เดียวร่วม fetcher/renderer; แก้ `03` comment + `04` §2.5 + engine |
| Amendment G (research รอบ 4) | `RecheckLinks` = force-fresh ไม่ใช้ cache 24 ชม. | คู่แข่งโดนบ่นว่าข้อมูลค้าง; การกดเช็กด้วยมือต้องยืนยัน ณ ตอนกด | เปลี่ยนพฤติกรรมไม่เปลี่ยน signature; pipeline ยังใช้ cache; แก้ `03` §2 + tests |
| Amendment H (research รอบ 4) | เพิ่ม `context_text` (ข้อความรอบลิงก์ ~200 ตัวอักษร) ใน `outbound_links` + `OutboundLink.ContextText` + TS mirror | คนทำ broken-link building ต้องอ่าน "ทำไมเขาลิงก์" เพื่อเสนอเนื้อหาแทน; ไม่มี tool ทำให้อัตโนมัติ | migration ALTER แบบ guarded; แก้ `03` §1/§3 + `04` §2.4 + extractor + mirror |
| Amendment I (research รอบ 4) | เพิ่ม `flags` (parked,soft404,hijack) ใน `outbound_links` + `OutboundLink.Flags` + TS mirror | กันซื้อโดเมนขยะ: 200 แต่เป็นหน้า parked/soft-404/โดนจดกลับ | detector ใช้ markers + redirect chain; แก้ `03` §1/§3 + `04` §2.5 + checker + mirror |
| Amendment J (research รอบ 5) | เพิ่ม `score` (0–100) + `score_reasons` ใน `outbound_links` + `OutboundLink.Score/ScoreReasons` + TS mirror; `LinkFilter.SortBy` รับ `"score"` | ผู้ใช้ต้องไล่อ่านแถว raw เองเพื่อคัดโดเมน; คะแนนอธิบายเหตุผลได้จากสัญญาณฟรีที่เรามีแล้ว (wayback age/continuity, corpus inbound, anchor spam, flags, availability) ลดเวลา triage — ห้ามเรียก DR/DA | migration ALTER แบบ guarded; คำนวณใน checker finalize ทุกแถวรวมแถวไม่มี wayback; แก้ `03` §1/§3 + `04` §2.6 + storage/exporter/UI + mirror |
| Amendment K (research รอบ 6) | เพิ่ม RPC ตัวที่ 12 `ExportCSV(jobID int64) (string, error)` + `internal/exporter/csv.go` + ปุ่ม Export CSV ใน TopActionBar | สาย automation/outreach (backlog `09`: export CSV) ต้องได้ไฟล์ `.csv` ที่เปิดใน Excel แล้วไทยไม่เพี้ยน โดยไม่ต้องแปลงจาก xlsx/json เอง | ไม่แตะ signature 11 ตัวเดิม; อ่านแถวผ่าน QueryLinks path เดียวกับ exporter อื่น; UTF-8 มี BOM + CRLF + RFC4180; header รวม Context Text/Flags/Score/Score Reasons; ยกเลิก dialog คืน path ว่าง; แก้ `03` §2 + `05` §3 + manual ch.5 + app.go/bridge/store/mock |
| Amendment L (research รอบ 7) | เพิ่มตาราง `watchlist(root_domain TEXT PRIMARY KEY, note TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL)` + RPC ตัวที่ 13–15 `AddToWatchlist(rootDomain string) error` / `RemoveFromWatchlist(rootDomain string) error` / `GetWatchlist() ([]string, error)` + ดาว toggle ใน Actions ของแต่ละแถว + สวิตช์ "Watchlist only" ใน filter bar | backlog `09`: ผู้ใช้ต้องปักโดเมนที่น่าสนใจไว้วิจัยต่อ ข้าม job/ข้าม session ได้ โดยไม่ปนกับผลสแกนปัจจุบัน | ไม่แตะ signature 12 ตัวเดิม/enum/ตารางเดิม; ตารางใหม่ผ่าน `CREATE TABLE IF NOT EXISTS` ใน migrations.sql (guarded, idempotent, DB เก่าได้ตารางตอน Open); writes ผ่าน single writer channel; "Watchlist only" กรอง client-side เหนือ current page เหมือน toggle อื่น (pagination ไม่เปลี่ยน); โหลดสถานะดาวครั้งเดียวตอน init; toast ตอนเพิ่ม/ลบ; mock = in-memory set + 2 โดเมน prefilled; แก้ `03` §2/§3 + `00` §6 + AGENTS.md count + app.go/bridge/store/mock/UI |
| Amendment D (คำขอผู้ใช้ รอบ 3) | default jitter 800–2500 ms (เดิม 500–1200) | ลด 429/โดนบล็อกกลางคันบนเว็บไทยที่ยิงถี่ | แก้ comment ใน `03` + B16 + Go defaults + tests; ค่าที่ผู้ใช้ตั้งเองยัง honored |
| Amendment E (คำขอผู้ใช้ รอบ 3) | เพิ่ม dep `refraction-networking/utls` + transport ปลอม TLS fingerprint Chrome เป็นค่าเริ่มต้น (fallback มาตรฐานเมื่อ dial ล้ม) | เว็บหลัง Cloudflare ตรวจ JA3/JA4 ไม่ใช่แค่ header | dep ใหม่ตัวเดียว ผ่านคำขอผู้ใช้; injectable สำหรับเทสต์; ห้าม CGO |
| Amendment F (คำขอผู้ใช้ รอบ 3) | default mode = HYBRID + detect หน้าด่านแม้ 200 → fallback rod หนึ่งครั้ง; FAST labelChallenge เป็น BLOCKED_WAF | เปิด headless ทุกเว็บช้า/กิน RAM; ไม่ fallback เลยก็พลาดเว็บติดด่าน | ใช้ detector เดียวร่วม fetcher/renderer; แก้ `03` comment + `04` §2.5 + engine |

**สิ่งที่ไม่อนุมัติ:** rename `linkId` → `id` (ข้อเสนอของ candidate-2) และเพิ่ม `ScanConfig.HybridLinkThreshold` — ทั้งคู่แตะ frozen contract โดยไม่จำเป็น เพราะ B29 map ที่ bridge ได้ และ B21 ใช้ threshold คงที่ตาม `04:50` อยู่แล้ว
**สิ่งที่ไม่แตะเลย:** ชื่อตาราง/คอลัมน์, enum string, ชื่อ event, signature ของ RPC 11 ตัว, `PageSize` default

---

## 7. Synthesis note (Arena)

**วิธีรัน:** 3 candidates ได้ brief เดียวกัน (artifact = แผนฉบับปรับปรุง + defect ที่มีหลักฐาน) เขียนแยกไดเรกทอรีที่ `C:/gapdev/.arena-bh/candidate-{1,2,3}/PLAN.md` แล้ว cross-judge ให้คะแนนตาม rubric 6 ข้อ (evidence, coverage, coherence, ordering, contract discipline, executability)

**คะแนน:** cross-judge (glm-5.3, คนละ vendor กับ parent) ให้ candidate-1 = 18/18, candidate-3 = 15/18, candidate-2 = 8/18; ผู้ orchestrator อ่านทั้งสามฉบับ end-to-end แล้วให้ 18 / 16 / 8 — **ตรงกันเรื่องฐานและลำดับ**
หมายเหตุ bias: judge ใช้โมเดลเดียวกับ candidate-3 จึงสั่งให้ judge ให้คะแนนแบบ blind ตาม path label และตรวจ citation ซ้ำเอง; ผลไม่เปลี่ยน

**ฐานที่เลือก: candidate-1** เพราะเป็นแผนเดียวที่ (ก) ครอบคลุม build-blocker ครบทุกข้อที่ rubric ระบุ (ข) **ตัวฐานเองไม่แก้ frozen contract เลย** — ทุกข้อตัดสินลงฝั่งที่เอกสาร freeze รองรับอยู่แล้ว (amendment 3 รายการใน §6 มาจาก graft ของ candidate-3 และบันทึกตามกฎ `03:3`) (ค) ทุก milestone มี gate ที่รัน offline ได้วันนี้ และ (ง) map เข้า File Ownership Matrix ได้โดยไม่ชนไฟล์

**Grafts ที่พับเข้าฐาน (ทำมือ ไม่ใช่แปะ):**
| จาก | สิ่งที่ graft | เหตุผลที่ควร graft |
| :-- | :-- | :-- |
| candidate-3 | amendment machinery: `LogPayload`, `RecheckUpdatedPayload`, `LinkFilter.Preset` + กติกาแก้ `03` ใน commit เดียวกัน (B23, §6) | ฐานปล่อย D16/D17 ค้าง ทั้งที่ M8 ของฐานสมมติว่า preset tab ใช้ได้ — ซึ่งเป็นไปไม่ได้ด้วย filter AND-only |
| candidate-3 | name synthesis ใน `CreateJob` (B24) | ถ้าไม่มี INSERT แรกล้มเพราะ `03:195` `NOT NULL` |
| candidate-3 | `TOOLCHAIN.md` + `git init` ใน M0 (B30) และ stub `frontend/out/index.html` (B14) | ทำให้ข้อเท็จจริงเรื่องเครื่องอยู่ใน repo ไม่ใช่อยู่ในแผนอย่างเดียว และทำให้ gate `go build` มีความหมายก่อนมี frontend |
| candidate-3 | protocol `go.mod` + ห้าม `go mod tidy` ก่อน M9 (B25) | กัน wave ถัดไปพังเพราะ dependency ถูกตัด |
| candidate-3 | แยก trigger pipeline ออกจาก `RecheckLinks` (B26) | ปุ่ม Recheck ของแถว `TIMEOUT` จะใช้ไม่ได้ถ้า hard-code gate ไว้ใน `whois.go` |
| candidate-3 | DB path ผ่าน `os.UserConfigDir()` (B27) | วางข้าง `.exe` ล้มเมื่ออยู่ใน `Program Files` |
| candidate-3 | `TestContractMirror` (M7) | ฐาน assign เจ้าของ `types.ts` แล้วแต่ไม่มีกลไกบังคับความตรงกัน |
| candidate-2 | key set ของ `CheckBrowserHealth` = `browser`/`path`/`status` (B28) | `03:170` คืน map ไม่มี key ที่ตกลงกัน; ไม่มีผลกระทบชื่อ frozen |
| candidate-2 | **การวินิจฉัย** `linkId` vs `id` (B29) — ไม่ใช่การแก้ของมัน | คงชื่อ frozen แล้ว map ที่ bridge + เทสต์ mirror; การ rename ของ candidate-2 ไม่ผ่านกติกา `03:3` |

**สิ่งที่ปฏิเสธ:**
* candidate-2: rename `linkId`→`id`, เพิ่ม `ScanConfig.HybridLinkThreshold`, pageSize 25, ตัด Ahrefs button/Live Log/`ExcludeSocial` toggle/`CustomIgnoreHosts` (สเปกบังคับ), M1 ที่รวม Wails+Next+SQLite ไว้กับ agent เดียว (ซ้ำ anti-pattern D9), และคำสั่งตรวจรับ `go env CGO_ENABLED=0 go build ./...` ซึ่ง **รันแล้ว error จริง**: `go: invalid variable name "CGO_ENABLED=0"`
* candidate-3: คัดลอกเอกสารเป็นสองชุด (drift), โหลด RDAP registry สดตอน runtime (ขัด determinism บนเส้นทาง safety), clamp pageSize 200 (ไม่มีในสเปก), เลื่อน HYBRID heuristic (ตัด scope MVP เงียบๆ), ย้าย renderer ไปท้ายสุด (ฐานวาง M5 ให้ bridge ต่อ fetcher สองแบบครั้งเดียว)
* candidate-3 มี citation ผิด 2 จุดที่ judge ตรวจพบ: อ้าง `07:97` (ไฟล์มี 93 บรรทัด; ข้อความจริงอยู่ `P1:97`) และอ้าง `P2:34` เป็นคำวิจารณ์ HYBRID heuristic (บรรทัดนั้นวิจารณ์ hydration/`<base href>`/stylesheet hijack) — ไม่ได้รับ graft ส่วนที่พึ่ง citation สองจุดนี้

**จุดที่ทั้งสามเห็นตรงกัน (convergence):** ลด `go test -race` เป็น gate มีเงื่อนไข, คง single-writer + throttler 250 ms + server-side pagination, คง `JS_RENDER` เป็น differentiator, ยิง WHOIS เฉพาะ `DEAD_DOMAIN` + ช่องทาง Recheck, ฝัง RDAP allowlist แทนการเดา

**ข้อขัดแย้งที่ orchestrator ฟันธงต่างจาก judge:** judge แนะนำ **คัดลอก** เอกสารไป `docs/` (เก็บต้นฉบับไว้) ผู้ orchestrator เลือก **ย้าย** เพราะการคัดลอกสร้าง source of truth สองชุดซึ่งจะ drift — เป็น failure mode ที่ blueprint เองเตือนไว้ (`03:3`, `AGENTS.md`); ข้อกังวลของ judge เรื่อง citation เก่าพัง กระทบเฉพาะ artifact ชั่วคราวใน `.arena-bh/` ซึ่งไม่ใช่ ground truth ของ repo และ `AGENTS.md` ถูกอัปเดต path แล้วในรอบนี้

**Verification (ทำแล้ว ไม่ใช่แค่สัญญา):** ดู §8

---

## 8. Verification log

| สิ่งที่ตรวจ | วิธี | ผล |
| :-- | :-- | :-- |
| toolchain (§0) | รันคำสั่งจริง + probe module | go/node/npm/git ใช้ได้; wails/gcc/upx ไม่พบ; `-race` ล้มเหลวทั้งสองโปรไฟล์ |
| คำสั่งตรวจรับของ candidate-2 | รัน `go env CGO_ENABLED=0 go build ./...` | exit 1, `go: invalid variable name "CGO_ENABLED=0"` → ไม่ได้รับเข้าแผน |
| frontend gates (orchestrator รันเอง ไม่เชื่อ self-report) | `npx tsc --noEmit` และ `npm run build` ใน `frontend/` | tsc exit 0; build exit 0; static routes `/`, `/icon.svg`, `/_not-found`; `out/index.html` 47,734 bytes ถูกสร้างใหม่ |
| กฎสไตล์ใน app code | grep `space-y-`/`space-x-`/`dark:bg-`/`dark:text-`/`z-50`/`z-[`/`[dbg]`/puppeteer ใน `frontend/src` + package.json | ไม่พบ `space-y-*`/`space-x-*`/`[dbg]`/puppeteer; `dark:`/`z-50` พบเฉพาะใน `components/ui/*` ที่เป็น upstream shadcn primitives (ไม่ใช่ app code) |
| scratch cleanup | `ls .smoke .mock-check .registry-probe` | ไม่พบทั้งสามโฟลเดอร์ |
| shadcn.io ติดตั้งได้โดยไม่ต้อง login หรือไม่ | `GET https://www.shadcn.io/r/button.json` + `npx shadcn@latest view @shadcn-io/button` | 401 / `[Unauthorized] Sign in (free) for your install command` → auth-gated, ใช้ `@shadcn` official แทน |
| frontend contract mirror (swarm slice 1) | auditor อ่าน `types.ts`/`wails-bridge.ts`/store เทียบ `03` | **PASS** 0 mismatch: 59 JSON tags, 25 enums, 11 RPC, 4 events, `linkId`→`id`, preset OR call เดียว |
| frontend styling (swarm slice 2) | auditor เทียบ skill rules + `05` §4 | **ISSUES 6**: ขาด `--status-active`/`--status-manual`; `SERVER_5XX`/`TIMEOUT` ใช้ dead/warning แทน blocked; `ACTIVE_200`/`REDIRECT` ใช้ available/info; `MANUAL_CHECK` ใช้ warning; placement `UNKNOWN` ใช้ outline; Skeleton `h-4 w-4` → ส่งเจ้าของไฟล์แก้แล้ว |
| frontend export/runtime safety (swarm slice 3) | auditor ตรวจ next.config/app/bridge/store/package.json | **PASS** (P2 8): `out/dev` ปนใน export dir, `EventsOff` ลบทุก handler, mock `detach()` ไม่ถูกเรียก, `use-mobile` ขาด `'use client'`, `shadcn` อยู่ deps, `.next` ค้าง, `patchJobCounters` alloc ใหม่ 4/s → แก้ 5 ข้อแรกแล้ว, ที่เหลือบันทึกเป็น gotcha ใน `05` §3.1 |
| frontend registry provenance (swarm slice 4) | auditor ตรวจ `components.json`, `ui/*`, credential scan ทั้ง tree | **PASS**: 29 ไฟล์จาก `@shadcn` official radix-nova, `registries: {}` (ไม่มี `@shadcn-io`), ไม่มี credential/`.env`, `badge.tsx` เพิ่ม 8 status variants ตาม `customization.md` |
| frontend รันจริง (orchestrator) | `npx serve frontend/out -l 4173` + headless Chrome ขับ click-through | HTTP 200, prerendered shell ครบ, 0 console/page errors, jobs/stats/table/tabs/live log ทำงาน, anchor ไทยถูกต้อง; ภาพที่ `C:/gapdev/.arena-bh/shot/shot-job.png` |
| frontend หลังแก้ 3 รอบ (orchestrator) | kill stray `next dev` (PID tree 35348) → `npm run build` → `node scripts/capture-manual.mjs job` → ดูภาพ | build exit 0, `out/dev` หาย, Active 200 ใช้โทเคน active แยกจาก available เขียว, Blocked WAF ม่วง, Broken 404 ส้ม, Dead Domain แดง, ไม่มีแถว social, Live Log โชว์ RDAP backoff |
| Arena รอบ 1 patch (orchestrator ตรวจซ้ำ) | `go build/vet/test ./...` + ls exe | เขียวทุกแพ็กเกจ; exe rebuild 25,278,976 bytes; P0 test `TestRecheckRefusesCachedAvailableOnLiveRow` + sheet exclusion อยู่จริง; round 2 (amendment A/B/C + R2) กำลังรัน |
| Arena รอบ 2 patch + rebuild สุดท้าย (orchestrator) | `wails build -clean -m -skipbindings` → `capture-manual.mjs` ทั้ง 11 scenario → `go test ./...` | exe 25,296,896 bytes; ภาพทุกใบ ok:true + activeTab ตรง preset; เทสต์เขียวทุกแพ็กเกจ; amendment A/B/C ลงโค้ด+เทสต์ครบตามสเปก; smoke จริงถูก gate ด้วย `BLH_REAL_BROWSER=1`/`-short` |
| รอบ 3 antibot + รอบ 4 features (orchestrator) | gates + `wails build` + capture 13 scenario (เพิ่ม details/exclude-parked) + ดูภาพ drawer | exe 27,091,968 bytes แล้ว rebuild รอบ 4; เทสต์เขียว; drawer แสดง context/flags จริง; Exclude parked ซ่อนแถว parked; commit `71182ea` (รอบ 2+3) และรอบ 4 ต่อท้าย |
| citation ของทั้งสามแผน | cross-judge เปิดไฟล์จริงที่บรรทัดที่อ้าง (25+/12+/30+ จุด) + orchestrator ตรวจซ้ำจุดสำคัญ | candidate-1 ผิด 0; candidate-3 ผิด 2 (ระบุใน §7); candidate-2 citation ถูกแต่คำสั่งผิด |
| เอกสารย้ายแล้ว reference resolve | `ls docs docs/prompts` + grep หา path เก่าใน repo | ไฟล์ครบ 12 ไฟล์ (รวม `00-build-plan.md`); ไม่เหลือ reference เก่าในฐานะ path ที่ใช้งาน (เหลือเฉพาะบันทึกประวัติใน §1/§7 และ `AGENTS.md`) |
| ข้อขัดแย้งถูกแก้ในต้นฉบับ | grep หา `domain_intel` เดี่ยว, `visited_urls`, `url_queue`, "6-Step", `set CGO_ENABLED`, `types.ts` ใน `07` Step 0 | ไม่เหลือในฐานะข้อความที่สั่งให้ทำ — เหลือเฉพาะบันทึกว่า "ไม่มีตารางนี้" / "ห้ามใช้ syntax นี้" |
| amendment อยู่ใน `03` จริง | grep `03` หา `LogPayload`, `RecheckUpdatedPayload`, `Preset` | พบครบ: struct สองตัวใน §1, ฟิลด์ `Preset` ใน `LinkFilter`, ตาราง event อ้าง struct ใหม่, หมายเหตุ amendment ที่หัวไฟล์ |
| คำภาษาอื่นหลุดปนในเอกสาร | grep `\p{Han}`/`\p{Arabic}`/`\p{Lao}`/`\p{Khmer}`/`\p{Hangul}` ทั่ว `docs/` + อ่านทวน | พบและแก้ 8 จุดระหว่างเขียน (เวียดนาม 2, จีน 1, อินโดนีเซีย 1, อาหรับ 2, อังกฤษ 2; 7 จุดในไฟล์นี้ 1 จุดใน `03`); ตรวจซ้ำไม่พบ |

**สิ่งที่ยังตรวจไม่ได้บนเครื่องนี้ (ต้องยืนยันก่อนใช้):** `wails dev`/`wails build` (CLI ไม่พบ), `go test -race` (gcc ไม่พบ), `npm install`/`go get` ครั้งแรก (ยังไม่ตรวจเครือข่าย), manual smoke ที่ต้องใช้ Chrome/Edge และ Microsoft Excel