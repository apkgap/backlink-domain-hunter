package models

const UserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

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
	ID              int64     `json:"id"`
	Name            string    `json:"name"`
	Status          JobStatus `json:"status"`
	ConfigJSON      string    `json:"configJson"`
	PagesDiscovered int       `json:"pagesDiscovered"`
	PagesScanned    int       `json:"pagesScanned"`
	TotalOutbound   int       `json:"totalOutbound"`
	Broken404Count  int       `json:"broken404Count"`
	DeadDomainCount int       `json:"deadDomainCount"`
	AvailableCount  int       `json:"availableCount"`
	CreatedAt       string    `json:"createdAt"`
	UpdatedAt       string    `json:"updatedAt"`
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
	ContextText        string             `json:"contextText"`
	Flags              string             `json:"flags"`
	Score              int                `json:"score"`
	ScoreReasons       string             `json:"scoreReasons"`
}

type LinkFilter struct {
	JobID              int64  `json:"jobId"`
	Search             string `json:"search"`             // ค้นหา SourceURL, TargetDomain, Anchor
	Status             string `json:"status"`             // "" = ทั้งหมด หรือ LinkStatus
	DomainAvailability string `json:"domainAvailability"` // "" = ทั้งหมด หรือ DomainAvailability
	Placement          string `json:"placement"`          // "" = ทั้งหมด | "CONTENT" | "BOILERPLATE"
	LinkType           string `json:"linkType"`           // "" | "dofollow" | "nofollow"
	Preset             string `json:"preset"`             // "" | "NEEDS_ATTENTION" (= status='BLOCKED_WAF' OR domain_availability='MANUAL_CHECK')
	Page               int    `json:"page"`               // 1-indexed
	PageSize           int    `json:"pageSize"`           // default: 50 (clamp 1-100; UI selector {50,100})
	SortBy             string `json:"sortBy"`             // "scanned_at" | "status" | "target_root_domain" | "score"
	SortDir            string `json:"sortDir"`            // "asc" | "desc"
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
