// Package storage implements the SQLite persistence layer for Backlink Domain
// Hunter (docs/03 §3, docs/00 binding decisions B1–B3, B5, B7, B24, B27).
//
// Design invariants:
//
//   - Every write goes through a single writer goroutine fed by a channel.
//     Writes are coalesced into batched transactions that flush at 50 rows or
//     500 ms, whichever comes first (docs/02 §3 risk #8). There are no ad-hoc
//     writes from caller goroutines, so SQLITE_BUSY cannot occur between our
//     own writers.
//   - Reads (QueryLinks, GetJobs, cache lookups) run directly against the
//     database; WAL mode allows them to proceed concurrently with the writer.
//   - The schema lives in migrations.sql, embedded with //go:embed and applied
//     on every Open. It is fully idempotent (IF NOT EXISTS); there is no
//     migration framework and no inline DDL anywhere else (B3).
//   - The production database file lives at
//     os.UserConfigDir()/backlink-domain-hunter/app_data.db (B27), never next
//     to the executable.
//   - The domain intel cache is fresh for 24 h (B7): GetDomainIntelCache
//     reports fresh=false when the entry is absent or checked_at is at least
//     24 h old, and callers fire RDAP/WHOIS only in that case.
package storage

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/publicsuffix"
	_ "modernc.org/sqlite" // pure-Go SQLite driver; keeps the build CGO-free

	"backlink-domain-hunter/internal/models"
)

//go:embed migrations.sql
var migrationsSQL string

const (
	// DefaultBatchSize is the row count that triggers an immediate flush of
	// the pending write batch (docs/00 §3 M1: flush at 50 rows).
	DefaultBatchSize = 50
	// DefaultFlushInterval is the maximum time a pending write batch waits
	// before being committed (docs/00 §3 M1: flush at 500 ms).
	DefaultFlushInterval = 500 * time.Millisecond
	// CacheTTL is how long a domain_intel_cache entry stays fresh (B7).
	CacheTTL = 24 * time.Hour

	driverName = "sqlite"
	appDirName = "backlink-domain-hunter"
	dbFileName = "app_data.db"

	// timeFormat is the layout used for every timestamp persisted to SQLite.
	timeFormat = time.RFC3339Nano
	// nameTimeFormat renders the start timestamp inside synthesized job
	// names, e.g. "example.co.th 2026-12-11 14:00" (B24).
	nameTimeFormat = "2006-01-02 15:04"
)

// ErrClosed is returned by write methods after Close has been called.
var ErrClosed = errors.New("storage: store is closed")

// QueueState is the lifecycle state of a crawl_queue row (docs/03 §3).
type QueueState string

const (
	QueueQueued  QueueState = "QUEUED"
	QueueVisited QueueState = "VISITED"
	QueueFailed  QueueState = "FAILED"
)

// QueueItem is a URL to append to a job's crawl queue.
type QueueItem struct {
	URL   string
	Depth int
}

// QueueEntry is a crawl_queue row claimed by PopNextURL.
type QueueEntry struct {
	ID    int64
	JobID int64
	URL   string
	Depth int
}

// JobStats carries the mutable counters and status of a scan job. It is a
// storage-layer input type; the frozen contract models.ScanJob is the output
// shape returned by GetJobs/GetJob.
type JobStats struct {
	Status          models.JobStatus
	PagesDiscovered int
	PagesScanned    int
	TotalOutbound   int
	Broken404Count  int
	DeadDomainCount int
	AvailableCount  int
}

// DomainIntel mirrors one domain_intel_cache row. DNSHasNS uses the schema
// encoding: -1 unknown, 0 no, 1 yes.
type DomainIntel struct {
	RootDomain         string
	DNSHasNS           int
	DomainAvailability models.DomainAvailability
	WhoisSource        string // "RDAP" | "WHOIS_TCP" | "NONE" | ""
	WaybackFirstSeen   string
	WaybackSnapshots   int
	CheckedAt          time.Time
}

// Option customizes a Store at Open time. The defaults implement the binding
// decisions; options exist so tests can run deterministically and offline.
type Option func(*options)

type options struct {
	now           func() time.Time
	batchSize     int
	flushInterval time.Duration
}

// WithClock injects the clock used for all timestamps (job names, created_at,
// cache checked_at and TTL evaluation). Defaults to time.Now.
func WithClock(now func() time.Time) Option {
	return func(o *options) {
		if now != nil {
			o.now = now
		}
	}
}

// WithBatchSize overrides the row-count flush trigger (default 50). Values
// <= 0 are ignored. Intended for tests.
func WithBatchSize(n int) Option {
	return func(o *options) {
		if n > 0 {
			o.batchSize = n
		}
	}
}

// WithFlushInterval overrides the time-based flush trigger (default 500 ms).
// Values <= 0 are ignored. Intended for tests.
func WithFlushInterval(d time.Duration) Option {
	return func(o *options) {
		if d > 0 {
			o.flushInterval = d
		}
	}
}

// Store is the SQLite repository. All writes are serialized through its
// internal writer channel; reads are safe for concurrent use.
type Store struct {
	db            *sql.DB
	now           func() time.Time
	batchSize     int
	flushInterval time.Duration

	writeCh    chan *writeOp
	quit       chan struct{}
	writerDone chan struct{}
	closeErr   error

	mu     sync.RWMutex // guards closed; held for read during submit
	closed bool
}

// writeOp is one unit of work for the writer goroutine. rows is the number of
// table rows the operation writes, used for the 50-row flush trigger. fn runs
// inside the batch transaction; res receives the outcome exactly once.
type writeOp struct {
	rows int
	fn   func(tx *sql.Tx) error
	res  chan error
}

// DefaultDBPath returns the production database location per B27:
// os.UserConfigDir()/backlink-domain-hunter/app_data.db.
func DefaultDBPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("storage: resolve user config dir: %w", err)
	}
	return filepath.Join(dir, appDirName, dbFileName), nil
}

// OpenDefault opens the store at DefaultDBPath.
func OpenDefault(opts ...Option) (*Store, error) {
	p, err := DefaultDBPath()
	if err != nil {
		return nil, err
	}
	return Open(p, opts...)
}

// Open opens (creating if needed) the file-backed SQLite database at path,
// applies the WAL pragmas and runs the embedded idempotent migration. The
// pragmas are attached to the DSN so every pooled connection gets them:
// journal_mode=WAL, synchronous=NORMAL, foreign_keys=ON, busy_timeout=5000.
func Open(path string, opts ...Option) (*Store, error) {
	o := options{
		now:           time.Now,
		batchSize:     DefaultBatchSize,
		flushInterval: DefaultFlushInterval,
	}
	for _, fn := range opts {
		fn(&o)
	}
	if path == "" {
		return nil, errors.New("storage: empty database path")
	}
	if path == ":memory:" {
		// Each pooled connection would get its own private memory database,
		// silently breaking the single-writer model. Use a temp file instead.
		return nil, errors.New("storage: :memory: is not supported; use a file path")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("storage: create database directory: %w", err)
	}

	dsn := filepath.ToSlash(path) +
		"?_pragma=busy_timeout(5000)" +
		"&_pragma=foreign_keys(ON)" +
		"&_pragma=journal_mode(WAL)" +
		"&_pragma=synchronous(NORMAL)"
	db, err := sql.Open(driverName, dsn)
	if err != nil {
		return nil, fmt.Errorf("storage: open sqlite: %w", err)
	}

	ctx := context.Background()
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("storage: ping sqlite: %w", err)
	}
	var mode string
	if err := db.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); err != nil {
		db.Close()
		return nil, fmt.Errorf("storage: verify journal_mode: %w", err)
	}
	if !strings.EqualFold(mode, "wal") {
		db.Close()
		return nil, fmt.Errorf("storage: journal_mode = %q, want WAL", mode)
	}
	if _, err := db.ExecContext(ctx, migrationsSQL); err != nil {
		db.Close()
		return nil, fmt.Errorf("storage: run migrations: %w", err)
	}
	if err := ensureLinkColumns(ctx, db); err != nil {
		db.Close()
		return nil, fmt.Errorf("storage: migrate outbound_links columns: %w", err)
	}

	s := &Store{
		db:            db,
		now:           o.now,
		batchSize:     o.batchSize,
		flushInterval: o.flushInterval,
		writeCh:       make(chan *writeOp, 1024),
		quit:          make(chan struct{}),
		writerDone:    make(chan struct{}),
	}
	go s.writerLoop()
	return s, nil
}

func ensureLinkColumns(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, "PRAGMA table_info(outbound_links)")
	if err != nil {
		return fmt.Errorf("storage: read outbound_links schema: %w", err)
	}
	existing := make(map[string]bool)
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			rows.Close()
			return fmt.Errorf("storage: scan outbound_links schema: %w", err)
		}
		existing[name] = true
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("storage: iterate outbound_links schema: %w", err)
	}
	rows.Close()
	for _, col := range []struct{ name, ddl string }{
		{"context_text", "ALTER TABLE outbound_links ADD COLUMN context_text TEXT NOT NULL DEFAULT ''"},
		{"flags", "ALTER TABLE outbound_links ADD COLUMN flags TEXT NOT NULL DEFAULT ''"},
		{"score", "ALTER TABLE outbound_links ADD COLUMN score INTEGER NOT NULL DEFAULT 0"},
		{"score_reasons", "ALTER TABLE outbound_links ADD COLUMN score_reasons TEXT NOT NULL DEFAULT ''"},
	} {
		if existing[col.name] {
			continue
		}
		if _, err := db.ExecContext(ctx, col.ddl); err != nil {
			return fmt.Errorf("storage: add column %s: %w", col.name, err)
		}
	}
	return nil
}

// Close flushes every pending write, stops the writer goroutine and closes
// the database. It is safe to call more than once; subsequent calls return
// nil. Writes submitted after Close return ErrClosed.
func (s *Store) Close() error {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		close(s.quit)
	}
	s.mu.Unlock()

	// Every caller waits for the final flush; closeErr is written by the
	// writer before it closes writerDone, so reading it here is race-free.
	<-s.writerDone
	return s.closeErr
}

// submit sends one write operation through the single writer channel and
// waits for its batch to commit. The read lock covers the closed-check and
// the channel send only: Close can therefore acquire the write lock (and
// trigger the final flush) while submitters are still waiting for results.
// Every op that passes the closed-check is guaranteed to be in the channel
// before quit closes, so the writer's drain loses nothing.
func (s *Store) submit(ctx context.Context, rows int, fn func(tx *sql.Tx) error) error {
	s.mu.RLock()
	if s.closed {
		s.mu.RUnlock()
		return ErrClosed
	}
	if rows < 1 {
		rows = 1
	}
	op := &writeOp{rows: rows, fn: fn, res: make(chan error, 1)}
	select {
	case s.writeCh <- op:
		s.mu.RUnlock()
	case <-ctx.Done():
		s.mu.RUnlock()
		return ctx.Err()
	}
	select {
	case err := <-op.res:
		return err
	case <-ctx.Done():
		// The operation may still commit; the caller only stops waiting.
		return ctx.Err()
	}
}

// writerLoop is the single writer. It batches operations and commits them in
// one transaction when 50 rows have accumulated or 500 ms have elapsed.
func (s *Store) writerLoop() {
	defer close(s.writerDone)
	ticker := time.NewTicker(s.flushInterval)
	defer ticker.Stop()

	batch := make([]*writeOp, 0, s.batchSize)
	pendingRows := 0
	flush := func() {
		if len(batch) == 0 {
			return
		}
		s.flushBatch(batch)
		batch = make([]*writeOp, 0, s.batchSize)
		pendingRows = 0
	}

	for {
		select {
		case op := <-s.writeCh:
			batch = append(batch, op)
			pendingRows += op.rows
			if pendingRows >= s.batchSize {
				flush()
			}
		case <-ticker.C:
			flush()
		case <-s.quit:
			// Close guarantees no new submissions after quit is closed, so
			// draining the channel here loses nothing.
			for {
				select {
				case op := <-s.writeCh:
					batch = append(batch, op)
					pendingRows += op.rows
				default:
					flush()
					s.closeErr = s.db.Close()
					return
				}
			}
		}
	}
}

// flushBatch commits one batch in a single transaction. Each operation runs
// inside its own SAVEPOINT so one failing row (e.g. a constraint violation)
// does not roll back the other operations in the batch.
func (s *Store) flushBatch(batch []*writeOp) {
	tx, err := s.db.BeginTx(context.Background(), nil)
	if err != nil {
		err = fmt.Errorf("storage: begin write batch: %w", err)
		for _, op := range batch {
			op.res <- err
		}
		return
	}
	errs := make([]error, len(batch))
	for i, op := range batch {
		sp := fmt.Sprintf("batch_op_%d", i)
		if _, err := tx.Exec("SAVEPOINT " + sp); err != nil {
			errs[i] = fmt.Errorf("storage: create savepoint: %w", err)
			continue
		}
		if err := op.fn(tx); err != nil {
			if _, rbErr := tx.Exec("ROLLBACK TO " + sp); rbErr != nil {
				err = errors.Join(err, fmt.Errorf("storage: rollback to savepoint: %w", rbErr))
			}
			if _, relErr := tx.Exec("RELEASE " + sp); relErr != nil {
				err = errors.Join(err, fmt.Errorf("storage: release savepoint: %w", relErr))
			}
			errs[i] = err
			continue
		}
		if _, err := tx.Exec("RELEASE " + sp); err != nil {
			errs[i] = fmt.Errorf("storage: release savepoint: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		commitErr := fmt.Errorf("storage: commit write batch: %w", err)
		for i := range errs {
			if errs[i] == nil {
				errs[i] = commitErr
			}
		}
	}
	for i, op := range batch {
		op.res <- errs[i]
	}
}

// ---------------------------------------------------------------------------
// Jobs
// ---------------------------------------------------------------------------

// CreateJob persists a new scan job in state PENDING and returns its ID.
// scan_jobs.name is NOT NULL but models.ScanConfig has no name field, so the
// name is synthesized per B24: the first seed's root domain (eTLD+1 via
// publicsuffix) plus the start timestamp, e.g. "example.co.th 2026-12-11 14:00".
// An empty SeedURLs slice is an error because no name can be synthesized.
func (s *Store) CreateJob(ctx context.Context, cfg models.ScanConfig) (int64, error) {
	if len(cfg.SeedURLs) == 0 {
		return 0, errors.New("storage: CreateJob requires at least one seed URL (B24 name synthesis)")
	}
	now := s.now()
	name := seedRootDomain(cfg.SeedURLs[0]) + " " + now.Format(nameTimeFormat)
	cfgJSON, err := json.Marshal(cfg)
	if err != nil {
		return 0, fmt.Errorf("storage: marshal scan config: %w", err)
	}
	ts := now.UTC().Format(timeFormat)
	var id int64
	err = s.submit(ctx, 1, func(tx *sql.Tx) error {
		res, err := tx.Exec(
			`INSERT INTO scan_jobs (name, status, config_json, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
			name, string(models.JobPending), string(cfgJSON), ts, ts)
		if err != nil {
			return fmt.Errorf("storage: insert scan job: %w", err)
		}
		id, err = res.LastInsertId()
		if err != nil {
			return fmt.Errorf("storage: read new job id: %w", err)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return id, nil
}

// seedRootDomain extracts the eTLD+1 of the first seed URL for B24 name
// synthesis. It accepts full URLs or bare hosts, lowercases, strips ports and
// passes IP addresses through unchanged. On publicsuffix failure it falls
// back to the host itself so a name can always be produced.
func seedRootDomain(seed string) string {
	host := strings.TrimSpace(seed)
	if u, err := url.Parse(host); err == nil && u.Host != "" {
		host = u.Hostname()
	}
	host = strings.ToLower(host)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if net.ParseIP(host) != nil {
		return host
	}
	if root, err := publicsuffix.EffectiveTLDPlusOne(host); err == nil {
		return root
	}
	return host
}

const jobColumns = `id, name, status, config_json, pages_discovered, pages_scanned,
	total_outbound, broken_404_count, dead_domain_count, available_count, created_at, updated_at`

func scanJob(row interface{ Scan(dest ...any) error }) (models.ScanJob, error) {
	var j models.ScanJob
	err := row.Scan(&j.ID, &j.Name, &j.Status, &j.ConfigJSON,
		&j.PagesDiscovered, &j.PagesScanned, &j.TotalOutbound,
		&j.Broken404Count, &j.DeadDomainCount, &j.AvailableCount,
		&j.CreatedAt, &j.UpdatedAt)
	return j, err
}

// GetJobs returns all jobs, newest first.
func (s *Store) GetJobs(ctx context.Context) ([]models.ScanJob, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+jobColumns+` FROM scan_jobs ORDER BY id DESC`)
	if err != nil {
		return nil, fmt.Errorf("storage: query jobs: %w", err)
	}
	defer rows.Close()
	jobs := make([]models.ScanJob, 0)
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, fmt.Errorf("storage: scan job: %w", err)
		}
		jobs = append(jobs, j)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: iterate jobs: %w", err)
	}
	return jobs, nil
}

// GetJob returns one job by ID.
func (s *Store) GetJob(ctx context.Context, jobID int64) (models.ScanJob, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+jobColumns+` FROM scan_jobs WHERE id = ?`, jobID)
	j, err := scanJob(row)
	if errors.Is(err, sql.ErrNoRows) {
		return models.ScanJob{}, fmt.Errorf("storage: job %d not found", jobID)
	}
	if err != nil {
		return models.ScanJob{}, fmt.Errorf("storage: get job %d: %w", jobID, err)
	}
	return j, nil
}

// UpdateJobStats overwrites the job's status and counters and bumps
// updated_at. It returns an error if the job does not exist.
func (s *Store) UpdateJobStats(ctx context.Context, jobID int64, stats JobStats) error {
	ts := s.now().UTC().Format(timeFormat)
	return s.submit(ctx, 1, func(tx *sql.Tx) error {
		res, err := tx.Exec(
			`UPDATE scan_jobs SET status = ?, pages_discovered = ?, pages_scanned = ?,
				total_outbound = ?, broken_404_count = ?, dead_domain_count = ?,
				available_count = ?, updated_at = ? WHERE id = ?`,
			string(stats.Status), stats.PagesDiscovered, stats.PagesScanned,
			stats.TotalOutbound, stats.Broken404Count, stats.DeadDomainCount,
			stats.AvailableCount, ts, jobID)
		if err != nil {
			return fmt.Errorf("storage: update job stats: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("storage: rows affected: %w", err)
		}
		if n == 0 {
			return fmt.Errorf("storage: job %d not found", jobID)
		}
		return nil
	})
}

func (s *Store) UpdatePageStats(ctx context.Context, jobID int64, pagesDiscovered, pagesScanned int, status models.JobStatus) error {
	ts := s.now().UTC().Format(timeFormat)
	return s.submit(ctx, 1, func(tx *sql.Tx) error {
		res, err := tx.Exec(
			`UPDATE scan_jobs SET pages_discovered = ?, pages_scanned = ?, status = ?, updated_at = ? WHERE id = ?`,
			pagesDiscovered, pagesScanned, string(status), ts, jobID)
		if err != nil {
			return fmt.Errorf("storage: update page stats: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("storage: rows affected: %w", err)
		}
		if n == 0 {
			return fmt.Errorf("storage: job %d not found", jobID)
		}
		return nil
	})
}

func (s *Store) UpdateJobStatus(ctx context.Context, jobID int64, status models.JobStatus) error {
	ts := s.now().UTC().Format(timeFormat)
	return s.submit(ctx, 1, func(tx *sql.Tx) error {
		res, err := tx.Exec(
			`UPDATE scan_jobs SET status = ?, updated_at = ? WHERE id = ?`,
			string(status), ts, jobID)
		if err != nil {
			return fmt.Errorf("storage: update job status: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("storage: rows affected: %w", err)
		}
		if n == 0 {
			return fmt.Errorf("storage: job %d not found", jobID)
		}
		return nil
	})
}

func (s *Store) UpdateLinkCounts(ctx context.Context, jobID int64) error {
	ts := s.now().UTC().Format(timeFormat)
	return s.submit(ctx, 1, func(tx *sql.Tx) error {
		res, err := tx.Exec(
			`UPDATE scan_jobs SET
				total_outbound = (SELECT COUNT(*) FROM outbound_links WHERE job_id = ?),
				broken_404_count = (SELECT COUNT(*) FROM outbound_links WHERE job_id = ? AND status = 'BROKEN_404'),
				dead_domain_count = (SELECT COUNT(*) FROM outbound_links WHERE job_id = ? AND status = 'DEAD_DOMAIN'),
				available_count = (SELECT COUNT(*) FROM outbound_links WHERE job_id = ? AND domain_availability = 'AVAILABLE'),
				updated_at = ?
			WHERE id = ?`,
			jobID, jobID, jobID, jobID, ts, jobID)
		if err != nil {
			return fmt.Errorf("storage: update link counts: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("storage: rows affected: %w", err)
		}
		if n == 0 {
			return fmt.Errorf("storage: job %d not found", jobID)
		}
		return nil
	})
}

// DeleteJob removes the job; crawl_queue and outbound_links rows cascade via
// the schema's ON DELETE CASCADE (foreign_keys=ON).
func (s *Store) DeleteJob(ctx context.Context, jobID int64) error {
	return s.submit(ctx, 1, func(tx *sql.Tx) error {
		res, err := tx.Exec(`DELETE FROM scan_jobs WHERE id = ?`, jobID)
		if err != nil {
			return fmt.Errorf("storage: delete job: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("storage: rows affected: %w", err)
		}
		if n == 0 {
			return fmt.Errorf("storage: job %d not found", jobID)
		}
		return nil
	})
}

// ---------------------------------------------------------------------------
// Crawl queue (B2: one table, QUEUED/VISITED/FAILED; resume skips VISITED)
// ---------------------------------------------------------------------------

// EnqueueURLs appends URLs to the job's crawl queue in state QUEUED.
// Existing (job_id, url) rows are left untouched (INSERT OR IGNORE), so
// re-discovering a URL never resets a VISITED or FAILED row back to QUEUED.
func (s *Store) EnqueueURLs(ctx context.Context, jobID int64, items []QueueItem) error {
	if len(items) == 0 {
		return nil
	}
	ts := s.now().UTC().Format(timeFormat)
	return s.submit(ctx, len(items), func(tx *sql.Tx) error {
		stmt, err := tx.Prepare(`INSERT OR IGNORE INTO crawl_queue (job_id, url, state, depth, created_at) VALUES (?, ?, 'QUEUED', ?, ?)`)
		if err != nil {
			return fmt.Errorf("storage: prepare enqueue: %w", err)
		}
		defer stmt.Close()
		for _, it := range items {
			if _, err := stmt.Exec(jobID, it.URL, it.Depth, ts); err != nil {
				return fmt.Errorf("storage: enqueue %q: %w", it.URL, err)
			}
		}
		return nil
	})
}

// PopNextURL atomically claims the oldest QUEUED row of the job, marks it
// VISITED and returns it. ok=false means the queue is empty. Because the
// claim happens inside the single writer, concurrent workers never receive
// the same URL, and after a restart the remaining QUEUED rows are exactly the
// resume set (B2): VISITED rows are skipped.
func (s *Store) PopNextURL(ctx context.Context, jobID int64) (QueueEntry, bool, error) {
	var e QueueEntry
	var found bool
	err := s.submit(ctx, 1, func(tx *sql.Tx) error {
		row := tx.QueryRow(
			`UPDATE crawl_queue SET state = 'VISITED'
			 WHERE id = (SELECT id FROM crawl_queue WHERE job_id = ? AND state = 'QUEUED' ORDER BY id LIMIT 1)
			 RETURNING id, job_id, url, depth`, jobID)
		switch err := row.Scan(&e.ID, &e.JobID, &e.URL, &e.Depth); {
		case errors.Is(err, sql.ErrNoRows):
			return nil
		case err != nil:
			return fmt.Errorf("storage: pop next url: %w", err)
		}
		found = true
		return nil
	})
	if err != nil {
		return QueueEntry{}, false, err
	}
	return e, found, nil
}

// MarkURLState sets the state of one queued URL (e.g. FAILED after a fetch
// error, or back to QUEUED to retry). Only QUEUED/VISITED/FAILED are valid.
func (s *Store) MarkURLState(ctx context.Context, jobID int64, rawURL string, state QueueState) error {
	switch state {
	case QueueQueued, QueueVisited, QueueFailed:
	default:
		return fmt.Errorf("storage: invalid queue state %q", state)
	}
	return s.submit(ctx, 1, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE crawl_queue SET state = ? WHERE job_id = ? AND url = ?`, string(state), jobID, rawURL)
		if err != nil {
			return fmt.Errorf("storage: mark url state: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("storage: rows affected: %w", err)
		}
		if n == 0 {
			return fmt.Errorf("storage: url %q not found in job %d queue", rawURL, jobID)
		}
		return nil
	})
}

// QueueRemaining counts the job's QUEUED rows (for ProgressPayload).
func (s *Store) QueueRemaining(ctx context.Context, jobID int64) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM crawl_queue WHERE job_id = ? AND state = 'QUEUED'`, jobID).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("storage: count queue: %w", err)
	}
	return n, nil
}

// ---------------------------------------------------------------------------
// Outbound links
// ---------------------------------------------------------------------------

const linkColumns = `id, job_id, scanned_at, source_root_domain, source_url,
	target_host, target_root_domain, target_url, final_url, anchor_text,
	placement, link_type, rel, http_code, status, domain_availability,
	wayback_first_seen, wayback_snapshots, error_message, context_text, flags,
	score, score_reasons`

func scanLink(row interface{ Scan(dest ...any) error }) (models.OutboundLink, error) {
	var l models.OutboundLink
	err := row.Scan(&l.ID, &l.JobID, &l.ScannedAt, &l.SourceRootDomain, &l.SourceURL,
		&l.TargetHost, &l.TargetRootDomain, &l.TargetURL, &l.FinalURL, &l.AnchorText,
		&l.Placement, &l.LinkType, &l.Rel, &l.HttpCode, &l.Status, &l.DomainAvailability,
		&l.WaybackFirstSeen, &l.WaybackSnapshots, &l.ErrorMessage, &l.ContextText, &l.Flags,
		&l.Score, &l.ScoreReasons)
	return l, err
}

const upsertLinkSQL = `INSERT INTO outbound_links (
	job_id, scanned_at, source_root_domain, source_url, target_host,
	target_root_domain, target_url, final_url, anchor_text, placement,
	link_type, rel, http_code, status, domain_availability,
	wayback_first_seen, wayback_snapshots, error_message, context_text, flags,
	score, score_reasons
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(job_id, source_url, target_url) DO UPDATE SET
	scanned_at = excluded.scanned_at,
	source_root_domain = excluded.source_root_domain,
	target_host = excluded.target_host,
	target_root_domain = excluded.target_root_domain,
	final_url = excluded.final_url,
	anchor_text = excluded.anchor_text,
	placement = excluded.placement,
	link_type = excluded.link_type,
	rel = excluded.rel,
	http_code = excluded.http_code,
	status = excluded.status,
	domain_availability = excluded.domain_availability,
	wayback_first_seen = excluded.wayback_first_seen,
	wayback_snapshots = excluded.wayback_snapshots,
	error_message = excluded.error_message,
	context_text = excluded.context_text,
	flags = excluded.flags,
	score = excluded.score,
	score_reasons = excluded.score_reasons`

// UpsertOutboundLinks inserts links, or updates the existing row when
// (job_id, source_url, target_url) already exists. Empty enum fields are
// normalized to the schema defaults (PENDING / UNCHECKED / UNKNOWN /
// dofollow) and an empty ScannedAt is stamped with the current clock.
func (s *Store) UpsertOutboundLinks(ctx context.Context, links []models.OutboundLink) error {
	if len(links) == 0 {
		return nil
	}
	ts := s.now().UTC().Format(timeFormat)
	return s.submit(ctx, len(links), func(tx *sql.Tx) error {
		stmt, err := tx.Prepare(upsertLinkSQL)
		if err != nil {
			return fmt.Errorf("storage: prepare link upsert: %w", err)
		}
		defer stmt.Close()
		for _, l := range links {
			if l.ScannedAt == "" {
				l.ScannedAt = ts
			}
			if l.Status == "" {
				l.Status = models.StatusPending
			}
			if l.DomainAvailability == "" {
				l.DomainAvailability = models.AvailUnchecked
			}
			if l.Placement == "" {
				l.Placement = models.PlacementUnknown
			}
			if l.LinkType == "" {
				l.LinkType = "dofollow"
			}
			if _, err := stmt.Exec(l.JobID, l.ScannedAt, l.SourceRootDomain, l.SourceURL,
				l.TargetHost, l.TargetRootDomain, l.TargetURL, l.FinalURL, l.AnchorText,
				string(l.Placement), l.LinkType, l.Rel, l.HttpCode, string(l.Status),
				string(l.DomainAvailability), l.WaybackFirstSeen, l.WaybackSnapshots,
				l.ErrorMessage, l.ContextText, l.Flags, l.Score, l.ScoreReasons); err != nil {
				return fmt.Errorf("storage: upsert link %q: %w", l.TargetURL, err)
			}
		}
		return nil
	})
}

// escapeLike escapes LIKE wildcards so Search terms match literally.
func escapeLike(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	s = strings.ReplaceAll(s, `_`, `\_`)
	return s
}

// QueryLinks returns one page of outbound links matching the filter, with
// server-side pagination (B5: PageSize defaults to 50 when <= 0 and is
// clamped to 1–100; Page is 1-indexed). Preset="NEEDS_ATTENTION" adds
// (status='BLOCKED_WAF' OR domain_availability='MANUAL_CHECK') (B23); all
// other filters combine with AND. SortBy is whitelisted to scanned_at /
// status / target_root_domain / score and SortDir to asc / desc.
func (s *Store) QueryLinks(ctx context.Context, f models.LinkFilter) (models.PaginatedLinks, error) {
	pageSize := f.PageSize
	if pageSize <= 0 {
		pageSize = 50
	}
	if pageSize > 100 {
		pageSize = 100
	}
	page := f.Page
	if page < 1 {
		page = 1
	}

	var where []string
	var args []any
	if f.JobID > 0 {
		where = append(where, "job_id = ?")
		args = append(args, f.JobID)
	}
	if f.Search != "" {
		like := "%" + escapeLike(f.Search) + "%"
		where = append(where, `(source_url LIKE ? ESCAPE '\' OR target_host LIKE ? ESCAPE '\' OR target_root_domain LIKE ? ESCAPE '\' OR anchor_text LIKE ? ESCAPE '\')`)
		args = append(args, like, like, like, like)
	}
	if f.Status != "" {
		where = append(where, "status = ?")
		args = append(args, f.Status)
	}
	if f.DomainAvailability != "" {
		where = append(where, "domain_availability = ?")
		args = append(args, f.DomainAvailability)
	}
	if f.Placement != "" {
		where = append(where, "placement = ?")
		args = append(args, f.Placement)
	}
	if f.LinkType != "" {
		where = append(where, "link_type = ?")
		args = append(args, f.LinkType)
	}
	switch f.Preset {
	case "":
		// no preset constraint
	case "NEEDS_ATTENTION":
		where = append(where, "(status = 'BLOCKED_WAF' OR domain_availability = 'MANUAL_CHECK')")
	default:
		return models.PaginatedLinks{}, fmt.Errorf("storage: unknown preset %q (only NEEDS_ATTENTION is allowed)", f.Preset)
	}
	clause := ""
	if len(where) > 0 {
		clause = " WHERE " + strings.Join(where, " AND ")
	}

	var total int
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM outbound_links"+clause, args...).Scan(&total); err != nil {
		return models.PaginatedLinks{}, fmt.Errorf("storage: count links: %w", err)
	}

	sortCol := "scanned_at"
	switch f.SortBy {
	case "", "scanned_at", "status", "target_root_domain", "score":
		if f.SortBy != "" {
			sortCol = f.SortBy
		}
	default:
		return models.PaginatedLinks{}, fmt.Errorf("storage: unknown sortBy %q", f.SortBy)
	}
	sortDir := "DESC"
	switch strings.ToLower(f.SortDir) {
	case "", "desc":
	case "asc":
		sortDir = "ASC"
	default:
		return models.PaginatedLinks{}, fmt.Errorf("storage: unknown sortDir %q", f.SortDir)
	}

	q := fmt.Sprintf("SELECT %s FROM outbound_links%s ORDER BY %s %s, id ASC LIMIT ? OFFSET ?",
		linkColumns, clause, sortCol, sortDir)
	qargs := append(append([]any{}, args...), pageSize, (page-1)*pageSize)
	rows, err := s.db.QueryContext(ctx, q, qargs...)
	if err != nil {
		return models.PaginatedLinks{}, fmt.Errorf("storage: query links: %w", err)
	}
	defer rows.Close()
	items := make([]models.OutboundLink, 0, pageSize)
	for rows.Next() {
		l, err := scanLink(rows)
		if err != nil {
			return models.PaginatedLinks{}, fmt.Errorf("storage: scan link: %w", err)
		}
		items = append(items, l)
	}
	if err := rows.Err(); err != nil {
		return models.PaginatedLinks{}, fmt.Errorf("storage: iterate links: %w", err)
	}
	return models.PaginatedLinks{Items: items, TotalCount: total, Page: page, PageSize: pageSize}, nil
}

// GetLinksByIDs fetches specific links by ID (used by RecheckLinks). The
// result is ordered by ID; missing IDs are simply absent.
func (s *Store) GetLinksByIDs(ctx context.Context, ids []int64) ([]models.OutboundLink, error) {
	if len(ids) == 0 {
		return []models.OutboundLink{}, nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	q := fmt.Sprintf("SELECT %s FROM outbound_links WHERE id IN (%s) ORDER BY id", linkColumns, placeholders)
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("storage: query links by id: %w", err)
	}
	defer rows.Close()
	links := make([]models.OutboundLink, 0, len(ids))
	for rows.Next() {
		l, err := scanLink(rows)
		if err != nil {
			return nil, fmt.Errorf("storage: scan link: %w", err)
		}
		links = append(links, l)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: iterate links: %w", err)
	}
	return links, nil
}

func (s *Store) CountInboundByRoot(ctx context.Context, jobID int64) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT target_root_domain, COUNT(*) FROM outbound_links WHERE job_id = ? GROUP BY target_root_domain`, jobID)
	if err != nil {
		return nil, fmt.Errorf("storage: count inbound by root: %w", err)
	}
	defer rows.Close()
	counts := make(map[string]int)
	for rows.Next() {
		var root string
		var n int
		if err := rows.Scan(&root, &n); err != nil {
			return nil, fmt.Errorf("storage: scan inbound count: %w", err)
		}
		counts[root] = n
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: iterate inbound counts: %w", err)
	}
	return counts, nil
}

// ---------------------------------------------------------------------------
// Domain intel cache (B7: fire RDAP/WHOIS only when absent or older than 24 h)
// ---------------------------------------------------------------------------

// GetDomainIntelCache returns the cached intelligence for a root domain.
// The bool reports freshness: true only when the entry exists AND its
// checked_at is less than 24 h old. When false (absent, stale, or an
// unparseable timestamp) the caller must re-run RDAP/WHOIS and then
// SetDomainIntelCache. A stale entry is still returned so callers can reuse
// e.g. Wayback data while re-verifying availability.
func (s *Store) GetDomainIntelCache(ctx context.Context, rootDomain string) (DomainIntel, bool, error) {
	var d DomainIntel
	var checked string
	err := s.db.QueryRowContext(ctx,
		`SELECT root_domain, dns_has_ns, domain_availability, whois_source, wayback_first_seen, wayback_snapshots, checked_at
		 FROM domain_intel_cache WHERE root_domain = ?`, rootDomain).
		Scan(&d.RootDomain, &d.DNSHasNS, &d.DomainAvailability, &d.WhoisSource,
			&d.WaybackFirstSeen, &d.WaybackSnapshots, &checked)
	if errors.Is(err, sql.ErrNoRows) {
		return DomainIntel{}, false, nil
	}
	if err != nil {
		return DomainIntel{}, false, fmt.Errorf("storage: get domain intel cache: %w", err)
	}
	t, perr := time.Parse(timeFormat, checked)
	if perr != nil {
		// Unparseable timestamp: treat as stale so the caller re-verifies
		// instead of trusting an unknown age (safe direction of B7).
		return d, false, nil
	}
	d.CheckedAt = t
	return d, s.now().Sub(t) < CacheTTL, nil
}

// SetDomainIntelCache upserts one cache row. A zero CheckedAt is stamped with
// the current clock; otherwise the caller-provided timestamp is persisted.
func (s *Store) SetDomainIntelCache(ctx context.Context, d DomainIntel) error {
	if d.RootDomain == "" {
		return errors.New("storage: domain intel cache entry needs a root domain")
	}
	if d.CheckedAt.IsZero() {
		d.CheckedAt = s.now()
	}
	if d.DomainAvailability == "" {
		d.DomainAvailability = models.AvailUnchecked
	}
	checked := d.CheckedAt.UTC().Format(timeFormat)
	return s.submit(ctx, 1, func(tx *sql.Tx) error {
		_, err := tx.Exec(
			`INSERT INTO domain_intel_cache
				(root_domain, dns_has_ns, domain_availability, whois_source, wayback_first_seen, wayback_snapshots, checked_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?)
			 ON CONFLICT(root_domain) DO UPDATE SET
				dns_has_ns = excluded.dns_has_ns,
				domain_availability = excluded.domain_availability,
				whois_source = excluded.whois_source,
				wayback_first_seen = excluded.wayback_first_seen,
				wayback_snapshots = excluded.wayback_snapshots,
				checked_at = excluded.checked_at`,
			d.RootDomain, d.DNSHasNS, string(d.DomainAvailability), d.WhoisSource,
			d.WaybackFirstSeen, d.WaybackSnapshots, checked)
		if err != nil {
			return fmt.Errorf("storage: upsert domain intel cache: %w", err)
		}
		return nil
	})
}

func (s *Store) AddToWatchlist(ctx context.Context, rootDomain string) error {
	rootDomain = strings.TrimSpace(rootDomain)
	if rootDomain == "" {
		return errors.New("storage: watchlist entry needs a root domain")
	}
	ts := s.now().UTC().Format(timeFormat)
	return s.submit(ctx, 1, func(tx *sql.Tx) error {
		if _, err := tx.Exec(
			`INSERT INTO watchlist (root_domain, created_at) VALUES (?, ?) ON CONFLICT(root_domain) DO NOTHING`,
			rootDomain, ts); err != nil {
			return fmt.Errorf("storage: add to watchlist: %w", err)
		}
		return nil
	})
}

func (s *Store) RemoveFromWatchlist(ctx context.Context, rootDomain string) error {
	rootDomain = strings.TrimSpace(rootDomain)
	if rootDomain == "" {
		return errors.New("storage: watchlist entry needs a root domain")
	}
	return s.submit(ctx, 1, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM watchlist WHERE root_domain = ?`, rootDomain); err != nil {
			return fmt.Errorf("storage: remove from watchlist: %w", err)
		}
		return nil
	})
}

func (s *Store) GetWatchlist(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT root_domain FROM watchlist ORDER BY created_at, root_domain`)
	if err != nil {
		return nil, fmt.Errorf("storage: query watchlist: %w", err)
	}
	defer rows.Close()
	domains := make([]string, 0)
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			return nil, fmt.Errorf("storage: scan watchlist: %w", err)
		}
		domains = append(domains, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("storage: iterate watchlist: %w", err)
	}
	return domains, nil
}
