/**
 * TypeScript mirror of the FROZEN contract in docs/03-contracts-and-database-schema.md §1
 * (`internal/models/types.go`).
 *
 * Rules (docs/00 B8, AGENTS.md "Frozen contracts"):
 * - JSON keys are camelCase and MUST match the Go `json:"..."` tags exactly.
 * - Enum values are the exact frozen strings — never rename or add values here
 *   without an Arena review decision updating docs/03 first.
 * - Includes the three approved amendments: LogPayload, RecheckUpdatedPayload,
 *   LinkFilter.preset.
 * - `RecheckUpdatedPayload.linkId` stays `linkId` (B29). The bridge maps it to
 *   the row's `id` explicitly; do NOT rename the frozen field.
 */

export type CrawlMode = "FAST_HTTP" | "JS_RENDER" | "HYBRID";

export type JobStatus =
  | "PENDING"
  | "RUNNING"
  | "PAUSED"
  | "COMPLETED"
  | "STOPPED"
  | "FAILED";

export type LinkPlacement = "CONTENT" | "BOILERPLATE" | "UNKNOWN";

export type LinkStatus =
  | "PENDING"
  | "ACTIVE_200"
  | "REDIRECT"
  | "BROKEN_404"
  | "BLOCKED_WAF"
  | "SERVER_5XX"
  | "TIMEOUT"
  | "DEAD_DOMAIN";

export type DomainAvailability =
  | "UNCHECKED"
  | "TAKEN"
  | "AVAILABLE"
  | "MANUAL_CHECK"
  | "ERROR";

export interface ScanConfig {
  seedUrls: string[];
  mode: CrawlMode;
  /** default: 100 */
  maxPagesPerSite: number;
  /** Fast: 5, JS: 2 */
  crawlWorkers: number;
  /** default: 10 */
  checkWorkers: number;
  /** default: 500 */
  minDelayMs: number;
  /** default: 1200 */
  maxDelayMs: number;
  /** default: 2000 */
  jsRenderWaitMs: number;
  /** default: true */
  autoScroll: boolean;
  /** default: true */
  useSitemap: boolean;
  /** default: true */
  checkHttpStatus: boolean;
  /** default: true */
  checkWhois: boolean;
  /** default: true */
  checkWayback: boolean;
  /** default: true */
  excludeSocial: boolean;
  /** extra hosts to skip */
  customIgnoreHosts: string[];
}

export interface ScanJob {
  id: number;
  name: string;
  status: JobStatus;
  configJson: string;
  pagesDiscovered: number;
  pagesScanned: number;
  totalOutbound: number;
  broken404Count: number;
  deadDomainCount: number;
  availableCount: number;
  createdAt: string;
  updatedAt: string;
}

export interface OutboundLink {
  id: number;
  jobId: number;
  scannedAt: string;
  sourceRootDomain: string;
  sourceUrl: string;
  targetHost: string;
  /** eTLD+1, e.g. example.co.th */
  targetRootDomain: string;
  targetUrl: string;
  finalUrl: string;
  anchorText: string;
  placement: LinkPlacement;
  /** "dofollow" | "nofollow" */
  linkType: string;
  rel: string;
  httpCode: number;
  status: LinkStatus;
  domainAvailability: DomainAvailability;
  /** e.g. "2018-04-12" or "" */
  waybackFirstSeen: string;
  /** months with a snapshot from one CDX query (collapse=timestamp:6, limit=100) → 0–100 (B13) */
  waybackSnapshots: number;
  errorMessage: string;
  contextText: string;
  flags: string;
  score: number;
  scoreReasons: string;
}

export interface LinkFilter {
  jobId: number;
  /** searches SourceURL, TargetDomain, Anchor */
  search: string;
  /** "" = all, or a LinkStatus */
  status: string;
  /** "" = all, or a DomainAvailability */
  domainAvailability: string;
  /** "" = all | "CONTENT" | "BOILERPLATE" */
  placement: string;
  /** "" | "dofollow" | "nofollow" */
  linkType: string;
  /** "" | "NEEDS_ATTENTION" (= status='BLOCKED_WAF' OR domain_availability='MANUAL_CHECK') */
  preset: string;
  /** 1-indexed */
  page: number;
  /** default: 50 (backend clamps 1–100; UI selector {50,100}) */
  pageSize: number;
  /** "scanned_at" | "status" | "target_root_domain" | "score" */
  sortBy: string;
  /** "asc" | "desc" */
  sortDir: string;
}

export interface PaginatedLinks {
  items: OutboundLink[];
  totalCount: number;
  page: number;
  pageSize: number;
}

export interface ProgressPayload {
  jobId: number;
  status: JobStatus;
  currentUrl: string;
  /** "DISCOVERY" | "CRAWLING" | "CHECKING" | "DONE" */
  stage: string;
  pagesDiscovered: number;
  pagesScanned: number;
  queueRemaining: number;
  totalOutbound: number;
  broken404Count: number;
  deadDomainCount: number;
  availableCount: number;
  message: string;
}

export interface LogPayload {
  level: string;
  time: string;
  message: string;
}

/** Frozen shape of the `recheck:updated` event. Field stays `linkId` (B29). */
export interface RecheckUpdatedPayload {
  linkId: number;
  status: LinkStatus;
  domainAvailability: DomainAvailability;
  httpCode: number;
  waybackFirstSeen: string;
}