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