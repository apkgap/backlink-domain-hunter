# 03 — Frozen Shared Contracts & SQLite Database Schema

> **กฎเหล็กสำหรับ Swarm Sub-Agents:** ห้าม Sub-Agent ตัวใดแก้ไขชื่อฟิลด์ JSON, Enum Constants, SQLite Table/Column Names หรือ Wails Event Names ในเอกสารนี้โดยพลการ หากจำเป็นต้องแก้ ต้องผ่านความเห็นชอบในรอบ Arena Review และอัปเดตไฟล์นี้เป็น Source of Truth ก่อนเสมอ

> **Amendment ที่ผ่าน Arena review แล้ว (บันทึกตามกฎข้างบน):** เพิ่ม `LogPayload`, `RecheckUpdatedPayload` และ `LinkFilter.Preset` — ดูเหตุผลและสิ่งที่ปฏิเสธได้ใน `00-build-plan.md` §6 ชื่อฟิลด์/enum/ตาราง/event เดิมไม่ถูกเปลี่ยน

---

## 1. Go Shared Domain Models (`internal/models/types.go`)

```go
package models

type CrawlMode string

const (
	CrawlModeFast   CrawlMode = "FAST_HTTP" // net/http + goquery
	CrawlModeJS     CrawlMode = "JS_RENDER" // go-rod Headless Chrome/Edge
	CrawlModeHybrid CrawlMode = "HYBRID"    // Fast ก่อน หากลิงก์ < threshold ค่อยสลับ JS
)

type JobStatus string

const (
	JobPending   JobStatus = "PENDING"
	JobRunning   JobStatus = "RUNNING"
	JobPaused    JobStatus = "PAUSED"
	JobCompleted JobStatus = "COMPLETED"
	JobStopped   JobStatus = "STOPPED"
	JobFailed    JobStatus = "FAILED"
)

type LinkPlacement string

const (
	PlacementContent     LinkPlacement = "CONTENT"     // ใน article/main/post-content
	PlacementBoilerplate LinkPlacement = "BOILERPLATE" // header/footer/nav/aside/sidebar
	PlacementUnknown     LinkPlacement = "UNKNOWN"
)

type LinkStatus string

const (
	StatusPending    LinkStatus = "PENDING"     // รอเช็ก HTTP Status
	StatusActive     LinkStatus = "ACTIVE_200"  // 200-299
	StatusRedirect   LinkStatus = "REDIRECT"    // 3xx (เก็บ FinalURL ด้วย)
	StatusBrokenPage LinkStatus = "BROKEN_404"  // 404, 410 (โดเมนยังอยู่ แต่หน้าหาย)
	StatusBlockedWAF LinkStatus = "BLOCKED_WAF" // 403, 429, 503 (ห้ามตีความเป็นเสีย!)
	StatusServerErr  LinkStatus = "SERVER_5XX"  // 500, 502, 504
	StatusTimeout    LinkStatus = "TIMEOUT"     // เน็ตช้า/หมดเวลา
	StatusDeadDomain LinkStatus = "DEAD_DOMAIN" // DNS Lookup ล้มเหลวหลัง Retry 2 รอบ
)

type DomainAvailability string

const (
	AvailUnchecked   DomainAvailability = "UNCHECKED"
	AvailTaken       DomainAvailability = "TAKEN"
	AvailAvailable   DomainAvailability = "AVAILABLE"    // ยืนยันจาก Authoritative RDAP/Whois
	AvailManualCheck DomainAvailability = "MANUAL_CHECK" // TLD ไม่รองรับ RDAP / โดน Rate Limit
	AvailError       DomainAvailability = "ERROR"
)

type ScanConfig struct {
	SeedURLs          []string  `json:"seedUrls"`
	Mode              CrawlMode `json:"mode"`              // default: HYBRID (amendment F)
	MaxPagesPerSite   int       `json:"maxPagesPerSite"`   // default: 100
	CrawlWorkers      int       `json:"crawlWorkers"`      // Fast: 5, JS: 2
	CheckWorkers      int       `json:"checkWorkers"`      // default: 10
	MinDelayMs        int       `json:"minDelayMs"`        // default: 800 (amendment D)
	MaxDelayMs        int       `json:"maxDelayMs"`        // default: 2500 (amendment D)
	JSRenderWaitMs    int       `json:"jsRenderWaitMs"`    // default: 2000
	AutoScroll        bool      `json:"autoScroll"`        // default: true
	UseSitemap        bool      `json:"useSitemap"`        // default: true
	CheckHTTPStatus   bool      `json:"checkHttpStatus"`   // default: true
	CheckWhois        bool      `json:"checkWhois"`        // default: true
	CheckWayback      bool      `json:"checkWayback"`      // default: true
	ExcludeSocial     bool      `json:"excludeSocial"`     // default: true
	CustomIgnoreHosts []string  `json:"customIgnoreHosts"` // โดเมนที่ต้องการข้ามเพิ่ม
}

type ScanJob struct {
	ID              int64      `json:"id"`
	Name            string     `json:"name"`
	Status          JobStatus  `json:"status"`
	ConfigJSON      string     `json:"configJson"`
	PagesDiscovered int        `json:"pagesDiscovered"`
	PagesScanned    int        `json:"pagesScanned"`
	TotalOutbound   int        `json:"totalOutbound"`
	Broken404Count  int        `json:"broken404Count"`
	DeadDomainCount int        `json:"deadDomainCount"`
	AvailableCount  int        `json:"availableCount"`
	CreatedAt       string     `json:"createdAt"`
	UpdatedAt       string     `json:"updatedAt"`
}

type OutboundLink struct {
	ID                 int64              `json:"id"`
	JobID              int64              `json:"jobId"`
	ScannedAt          string             `json:"scannedAt"`
	SourceRootDomain   string             `json:"sourceRootDomain"`
	SourceURL          string             `json:"sourceUrl"`
	TargetHost         string             `json:"targetHost"`
	TargetRootDomain   string             `json:"targetRootDomain"` // eTLD+1 เช่น example.co.th
	TargetURL          string             `json:"targetUrl"`
	FinalURL           string             `json:"finalUrl"`
	AnchorText         string             `json:"anchorText"`
	Placement          LinkPlacement      `json:"placement"`
	LinkType           string             `json:"linkType"` // "dofollow" | "nofollow"
	Rel                string             `json:"rel"`
	HttpCode           int                `json:"httpCode"`
	Status             LinkStatus         `json:"status"`
	DomainAvailability DomainAvailability `json:"domainAvailability"`
	WaybackFirstSeen   string             `json:"waybackFirstSeen"` // เช่น "2018-04-12" หรือ ""
	WaybackSnapshots   int                `json:"waybackSnapshots"`
	ErrorMessage       string             `json:"errorMessage"`
	ContextText        string             `json:"contextText"`        // ข้อความรอบลิงก์ ~200 ตัวอักษร (amendment H)
	Flags              string             `json:"flags"`              // comma list: parked,soft404,hijack (amendment I)
	Score              int                `json:"score"`              // คะแนนโดเมน 0–100 อธิบายเหตุผลได้ (amendment J; ไม่ใช่ DR/DA)
	ScoreReasons       string             `json:"scoreReasons"`       // semicolon list เช่น age=12y;months=41;injob=7;anchor=clean;flags=none;avail=AVAILABLE (amendment J)
}

type LinkFilter struct {
	JobID              int64   `json:"jobId"`
	Search             string  `json:"search"`             // ค้นหา SourceURL, TargetDomain, Anchor
	Status             string  `json:"status"`             // "" = ทั้งหมด หรือ LinkStatus
	DomainAvailability string  `json:"domainAvailability"` // "" = ทั้งหมด หรือ DomainAvailability
	Placement          string  `json:"placement"`          // "" = ทั้งหมด | "CONTENT" | "BOILERPLATE"
	LinkType           string  `json:"linkType"`           // "" | "dofollow" | "nofollow"
	Preset             string  `json:"preset"`             // "" | "NEEDS_ATTENTION" (= status='BLOCKED_WAF' OR domain_availability='MANUAL_CHECK')
	Page               int     `json:"page"`               // 1-indexed
	PageSize           int     `json:"pageSize"`           // default: 50 (clamp 1-100; UI selector {50,100})
	SortBy             string  `json:"sortBy"`             // "scanned_at" | "status" | "target_root_domain" | "score" (amendment J)
	SortDir            string  `json:"sortDir"`            // "asc" | "desc"
}

type PaginatedLinks struct {
	Items      []OutboundLink `json:"items"`
	TotalCount int            `json:"totalCount"`
	Page       int            `json:"page"`
	PageSize   int            `json:"pageSize"`
}

type ProgressPayload struct {
	JobID           int64     `json:"jobId"`
	Status          JobStatus `json:"status"`
	CurrentURL      string    `json:"currentUrl"`
	Stage           string    `json:"stage"` // "DISCOVERY" | "CRAWLING" | "CHECKING" | "DONE"
	PagesDiscovered int       `json:"pagesDiscovered"`
	PagesScanned    int       `json:"pagesScanned"`
	QueueRemaining  int       `json:"queueRemaining"`
	TotalOutbound   int       `json:"totalOutbound"`
	Broken404Count  int       `json:"broken404Count"`
	DeadDomainCount int       `json:"deadDomainCount"`
	AvailableCount  int       `json:"availableCount"`
	Message         string    `json:"message"`
}

type LogPayload struct {
	Level   string `json:"level"`
	Time    string `json:"time"`
	Message string `json:"message"`
}

type RecheckUpdatedPayload struct {
	LinkID             int64              `json:"linkId"`
	Status             LinkStatus         `json:"status"`
	DomainAvailability DomainAvailability `json:"domainAvailability"`
	HttpCode           int                `json:"httpCode"`
	WaybackFirstSeen   string             `json:"waybackFirstSeen"`
}
```

---

## 2. Wails RPC Methods (`app.go`) & Real-time Events

### Go Methods ที่ Expose ให้ Next.js เรียกใช้
| Method Signature | หน้าที่ |
| :--- | :--- |
| `StartScan(cfg models.ScanConfig) (int64, error)` | สร้าง Job ใหม่และเริ่ม Pipeline คืนค่า `jobID` (`CreateJob` สังเคราะห์ `name` = root domain ของ seed แรก + วันที่-เวลาเริ่ม เพราะ `scan_jobs.name` เป็น `NOT NULL` และ `ScanConfig` ไม่มีช่องชื่อ) |
| `ResumeScan(jobID int64) error` | โหลดแถว `crawl_queue` ที่ `state='QUEUED'` มาทำต่อ และข้าม `state='VISITED'` (ไม่มีตาราง `visited_urls`/`url_queue` ใน schema) |
| `PauseScan(jobID int64) error` | หยุดรับงานใหม่ชั่วคราว (เซฟสถานะ Queue ลง DB) |
| `StopScan(jobID int64) error` | ยกเลิก Context ของ Job ทันทีและปิด `go-rod` tabs |
| `GetJobs() ([]models.ScanJob, error)` | ดึงประวัติ Job ทั้งหมด |
| `DeleteJob(jobID int64) error` | ลบ Job และข้อมูลลิงก์ทั้งหมดของ Job นั้น |
| `QueryLinks(filter models.LinkFilter) (models.PaginatedLinks, error)` | ดึงข้อมูลลิงก์แบบ Server-side Pagination + Filter |
| `RecheckLinks(linkIDs []int64) error` | ยิงเช็ก HTTP + DNS/RDAP + Wayback ซ้ำเฉพาะรายการที่เลือก **แบบ force-fresh ไม่ใช้ cache 24 ชม.** (amendment G: เป็น action ยืนยันด้วยมือ ณ ตอนกด); pipeline อัตโนมัติยังใช้ cache ตาม B7 |
| `ExportExcel(jobID int64) (string, error)` | เปิด Save File Dialog และสร้าง `.xlsx` 3 ชีต คืนค่า Path ที่เซฟ |
| `ExportJSON(jobID int64) (string, error)` | เปิด Save File Dialog และสร้าง `.json` คืนค่า Path ที่เซฟ |
| `ExportCSV(jobID int64) (string, error)` | เปิด Save File Dialog และสร้าง `.csv` ครบทุกแถวของ job ผ่าน store query path เดียวกับ exporter อื่น — UTF-8 มี BOM (ไทยเปิดใน Excel ไม่เพี้ยน), CRLF, quoting แบบ RFC4180, header รวมคอลัมน์ Context Text/Flags/Score/Score Reasons คืนค่า Path ที่เซฟ; ยกเลิก dialog คืน `""` (amendment K) |
| `CheckBrowserHealth() (map[string]string, error)` | เช็กว่าพบ Chrome/Edge บนเครื่องหรือไม่ (แสดงสถานะใน UI) คืน key `browser`, `path`, `status` (`status` = `ok` หรือ `not_found`) |
| `AddToWatchlist(rootDomain string) error` | เพิ่ม root domain (eTLD+1) เข้า watchlist (ตาราง `watchlist`) — idempotent, เพิ่มซ้ำไม่ error; domain ว่าง/ช่องล้วนถูกปฏิเสธ (amendment L) |
| `RemoveFromWatchlist(rootDomain string) error` | ลบ root domain ออกจาก watchlist — ลบรายการที่ไม่มีก็เป็น no-op ไม่ error (amendment L) |
| `GetWatchlist() ([]string, error)` | คืน root domain ทั้งหมดใน watchlist เรียงตาม `created_at` แล้ว `root_domain` (slice ว่างเมื่อไม่มีรายการ) (amendment L) |

### Wails Events (Go -> Next.js)
| Event Name | Payload Type | ความถี่สูงสุด |
| :--- | :--- | :--- |
| `scan:progress` | `models.ProgressPayload` | Throttled ไม่เกินทุก `250ms` |
| `scan:log` | `models.LogPayload` (`{ level, time, message }`) | เฉพาะเหตุการณ์สำคัญ (Error, Sitemap Found, Browser Ready) |
| `scan:finished` | `models.ProgressPayload` | 1 ครั้งเมื่อจบ/หยุด Job |
| `recheck:updated` | `models.RecheckUpdatedPayload` (`{ linkId, status, domainAvailability, httpCode, waybackFirstSeen }`) | ทันทีเมื่อ Recheck รายการเสร็จ |

---

## 3. SQLite Database Schema (`internal/storage/migrations.sql`)

ไฟล์นี้ฝังด้วย `//go:embed` ใน `internal/storage/sqlite.go` แล้วรันตอน Open (idempotent) ไม่มี DDL inline ที่อื่น
ไฟล์ DB อยู่ที่ `os.UserConfigDir()/backlink-domain-hunter/app_data.db` (ห้ามวางข้าง `.exe` เพราะ `Program Files` เขียนไม่ได้)
DB เก่าที่สร้างก่อน amendment H/I/J จะได้คอลัมน์ `context_text`, `flags`, `score`, `score_reasons` เพิ่มผ่าน guarded ALTER ตอน Open (`PRAGMA table_info(outbound_links)` แล้ว `ADD COLUMN` เฉพาะคอลัมน์ที่ขาด; ค่า default 0/'' ทำให้แถวเดิมอ่านได้ทันที) — idempotent เปิดซ้ำไม่ error
DB เก่าที่สร้างก่อน amendment L จะได้ตาราง `watchlist` เพิ่มผ่าน `CREATE TABLE IF NOT EXISTS` ใน migrations.sql ซึ่งรันทุกครั้งที่ Open (guarded, idempotent — เปิดซ้ำไม่ error และแถวเดิมไม่หาย)

ใช้ `modernc.org/sqlite` พร้อม Pragma ตอนเปิด Connection:
```sql
PRAGMA journal_mode = WAL;
PRAGMA synchronous = NORMAL;
PRAGMA foreign_keys = ON;
PRAGMA busy_timeout = 5000;
```

```sql
CREATE TABLE IF NOT EXISTS scan_jobs (
    id                INTEGER PRIMARY KEY AUTOINCREMENT,
    name              TEXT NOT NULL,
    status            TEXT NOT NULL DEFAULT 'PENDING',
    config_json       TEXT NOT NULL,
    pages_discovered  INTEGER NOT NULL DEFAULT 0,
    pages_scanned     INTEGER NOT NULL DEFAULT 0,
    total_outbound    INTEGER NOT NULL DEFAULT 0,
    broken_404_count  INTEGER NOT NULL DEFAULT 0,
    dead_domain_count INTEGER NOT NULL DEFAULT 0,
    available_count   INTEGER NOT NULL DEFAULT 0,
    created_at        TEXT NOT NULL,
    updated_at        TEXT NOT NULL
);

-- เก็บคิวและประวัติ URL ภายในของแต่ละ Job เพื่อรองรับการ Pause / Resume
CREATE TABLE IF NOT EXISTS crawl_queue (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    job_id     INTEGER NOT NULL REFERENCES scan_jobs(id) ON DELETE CASCADE,
    url        TEXT NOT NULL,
    state      TEXT NOT NULL DEFAULT 'QUEUED', -- 'QUEUED' | 'VISITED' | 'FAILED'
    depth      INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL,
    UNIQUE(job_id, url)
);
CREATE INDEX IF NOT EXISTS idx_crawl_queue_job_state ON crawl_queue(job_id, state);

-- ตารางหลักเก็บ Outbound Links ที่ตรวจพบ
CREATE TABLE IF NOT EXISTS outbound_links (
    id                  INTEGER PRIMARY KEY AUTOINCREMENT,
    job_id              INTEGER NOT NULL REFERENCES scan_jobs(id) ON DELETE CASCADE,
    scanned_at          TEXT NOT NULL,
    source_root_domain  TEXT NOT NULL,
    source_url          TEXT NOT NULL,
    target_host         TEXT NOT NULL,
    target_root_domain  TEXT NOT NULL,
    target_url          TEXT NOT NULL,
    final_url           TEXT NOT NULL DEFAULT '',
    anchor_text         TEXT NOT NULL DEFAULT '',
    placement           TEXT NOT NULL DEFAULT 'UNKNOWN',
    link_type           TEXT NOT NULL DEFAULT 'dofollow',
    rel                 TEXT NOT NULL DEFAULT '-',
    http_code           INTEGER NOT NULL DEFAULT 0,
    status              TEXT NOT NULL DEFAULT 'PENDING',
    domain_availability TEXT NOT NULL DEFAULT 'UNCHECKED',
    wayback_first_seen  TEXT NOT NULL DEFAULT '',
    wayback_snapshots   INTEGER NOT NULL DEFAULT 0,
    error_message       TEXT NOT NULL DEFAULT '',
    context_text        TEXT NOT NULL DEFAULT '',
    flags               TEXT NOT NULL DEFAULT '',
    score               INTEGER NOT NULL DEFAULT 0,
    score_reasons       TEXT NOT NULL DEFAULT '',
    UNIQUE(job_id, source_url, target_url)
);
CREATE INDEX IF NOT EXISTS idx_links_job_status ON outbound_links(job_id, status);
CREATE INDEX IF NOT EXISTS idx_links_job_avail  ON outbound_links(job_id, domain_availability);
CREATE INDEX IF NOT EXISTS idx_links_target_dom ON outbound_links(target_root_domain);

-- Cache ระดับโดเมน (eTLD+1) เพื่อไม่ให้ยิง RDAP / Whois / Wayback ซ้ำซ้อน
CREATE TABLE IF NOT EXISTS domain_intel_cache (
    root_domain         TEXT PRIMARY KEY,
    dns_has_ns          INTEGER NOT NULL DEFAULT -1, -- -1 unknown, 0 no, 1 yes
    domain_availability TEXT NOT NULL DEFAULT 'UNCHECKED',
    whois_source        TEXT NOT NULL DEFAULT '',    -- 'RDAP' | 'WHOIS_TCP' | 'NONE'
    wayback_first_seen  TEXT NOT NULL DEFAULT '',
    wayback_snapshots   INTEGER NOT NULL DEFAULT 0,
    checked_at          TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS watchlist (
    root_domain TEXT PRIMARY KEY,
    note        TEXT NOT NULL DEFAULT '',
    created_at  TEXT NOT NULL
);
```
