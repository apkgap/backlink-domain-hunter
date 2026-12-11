/**
 * Mock backend fallback — used ONLY by `wails-bridge.ts` when the app runs in a
 * plain browser (`npm run dev` outside Wails). Clearly separated from the bridge
 * so the real Wails path never touches this data.
 *
 * Simulates the frozen contract surface (docs/03 §2): 15 RPC methods, 4 events,
 * server-side pagination/filtering/sorting, throttled progress (250 ms), and
 * `recheck:updated` payloads keyed by `linkId`.
 *
 * No `window` access and no timers at module import — safe for `next build`
 * prerender. Timers start on `attach()` (first event subscription) or explicit
 * scan actions, and stop on `detach()`.
 */
import type {
  DomainAvailability,
  LinkFilter,
  LinkPlacement,
  LinkStatus,
  LogPayload,
  OutboundLink,
  PaginatedLinks,
  ProgressPayload,
  RecheckUpdatedPayload,
  ScanConfig,
  ScanJob,
} from "./types";
import { DEFAULT_SCAN_CONFIG } from "./scan-config";

export type MockEventName =
  | "scan:progress"
  | "scan:log"
  | "scan:finished"
  | "recheck:updated";

type Handler = (payload: never) => void;

/* ------------------------------------------------------------------ */
/* Deterministic RNG + data pools                                      */
/* ------------------------------------------------------------------ */

function mulberry32(seed: number) {
  let a = seed >>> 0;
  return () => {
    a |= 0;
    a = (a + 0x6d2b79f5) | 0;
    let t = Math.imul(a ^ (a >>> 15), 1 | a);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

const rand = mulberry32(20261211);
const pick = <T,>(arr: readonly T[]): T =>
  arr[Math.floor(rand() * arr.length)];
const int = (min: number, max: number) =>
  min + Math.floor(rand() * (max - min + 1));

/** Candidate expired domains (the hunting targets) vs. healthy big sites. */
const EXPIRED_ROOTS = [
  "seo-tools-expired.com",
  "thaihosting-deals.co.th",
  "blognetwork-old.net",
  "webmaster-resources.org",
  "linkbuild-pro.com",
  "chiangmai-review.co.th",
  "gadget-thai.in.th",
  "startup-thailand.or.th",
  "expired-domains-list.net",
  "backlink-market.org",
] as const;

const TAKEN_ROOTS = [
  "google.com",
  "facebook.com",
  "wikipedia.org",
  "github.com",
  "shopee.co.th",
  "pantip.com",
  "sanook.com",
  "thairath.co.th",
  "blognone.com",
  "beartai.com",
  "youtube.com",
  "lazada.co.th",
] as const;

/**
 * Social ignore list — verbatim from docs/04 §2.4 (the real extractor's
 * ExcludeSocial set). Compared at eTLD+1, exactly like the backend.
 */
const SOCIAL_ROOTS = new Set([
  "facebook.com",
  "fb.com",
  "youtube.com",
  "youtu.be",
  "x.com",
  "twitter.com",
  "instagram.com",
  "tiktok.com",
  "line.me",
  "lin.ee",
  "linkedin.com",
  "pinterest.com",
]);

const ANCHORS = [
  "อ่านรีวิวฉบับเต็ม",
  "แหล่งอ้างอิง",
  "SEO tools",
  "expired domain list",
  "ดูราคาโฮสติ้ง",
  "backlink checker",
  "คลิกเลย",
  "reference",
  "Banner Logo",
  "อ่านต่อ",
  "domain appraisal",
  "whois lookup",
  "เครื่องมือวิเคราะห์เว็บ",
  "sponsored link",
] as const;

const PATHS = [
  "/blog/best-seo-tools-2026",
  "/blog/expired-domain-guide",
  "/review/hosting-compare",
  "/articles/backlink-basics",
  "/blog/thai-startup-list",
  "/review/gadget-roundup",
  "/articles/whois-rdap-explained",
  "/blog/wayback-machine-tips",
  "/category/news",
  "/blog/404-hunting-workflow",
] as const;

const STATUS_POOL: LinkStatus[] = [
  ...Array<LinkStatus>(9).fill("ACTIVE_200"),
  ...Array<LinkStatus>(3).fill("BROKEN_404"),
  "DEAD_DOMAIN",
  "DEAD_DOMAIN",
  "BLOCKED_WAF",
  "BLOCKED_WAF",
  "REDIRECT",
  "SERVER_5XX",
  "TIMEOUT",
  "PENDING",
];

function httpCodeFor(status: LinkStatus): number {
  switch (status) {
    case "ACTIVE_200":
      return 200;
    case "REDIRECT":
      return pick([301, 302, 307]);
    case "BROKEN_404":
      return pick([404, 410]);
    case "BLOCKED_WAF":
      return pick([403, 429, 503]);
    case "SERVER_5XX":
      return pick([500, 502, 504]);
    default:
      return 0;
  }
}

function errorFor(status: LinkStatus): string {
  switch (status) {
    case "TIMEOUT":
      return "context deadline exceeded (Client.Timeout exceeded while awaiting headers)";
    case "BLOCKED_WAF":
      return "blocked by WAF (Cloudflare challenge page)";
    case "DEAD_DOMAIN":
      return "DNS lookup failed after 2 retries: no such host";
    case "SERVER_5XX":
      return "upstream returned 502 Bad Gateway";
    default:
      return "";
  }
}

function availabilityFor(
  status: LinkStatus,
  root: string,
): DomainAvailability {
  const isTh = /\.(co|in|or|ac)\.th$|\.th$/.test(root);
  if (status === "DEAD_DOMAIN") {
    const r = rand();
    if (isTh) return r < 0.55 ? "MANUAL_CHECK" : r < 0.85 ? "AVAILABLE" : "UNCHECKED";
    return r < 0.6 ? "AVAILABLE" : r < 0.85 ? "MANUAL_CHECK" : "UNCHECKED";
  }
  // AVAILABLE is gated on DEAD_DOMAIN ONLY — the real pipeline never confirms an
  // available domain on a BROKEN_404 row (the domain still resolves). Every other
  // status falls through to TAKEN / MANUAL_CHECK / ERROR / UNCHECKED below.
  if (status === "PENDING" || status === "TIMEOUT") return "UNCHECKED";
  if (isTh && rand() < 0.12) return "MANUAL_CHECK";
  if (rand() < 0.04) return "ERROR";
  return "TAKEN";
}

/**
 * MOCK-ONLY naive eTLD+1: a hardcoded two-level suffix list, NOT the real
 * publicsuffix.List the backend uses. The constant name advertises this
 * limitation (it will mis-handle unseen multi-label TLDs). Demo data only.
 */
const MOCK_NAIVE_TWO_LEVEL_TLDS = ["co.th", "in.th", "or.th", "ac.th", "com.au", "co.uk"];

/** Naive eTLD+1 for a hostname (real backend uses publicsuffix). */
function rootOfHost(host: string): string {
  const h = host.replace(/^www\./, "").toLowerCase().trim();
  const parts = h.split(".");
  const tail2 = parts.slice(-2).join(".");
  if (MOCK_NAIVE_TWO_LEVEL_TLDS.includes(tail2) && parts.length >= 3) {
    return parts.slice(-3).join(".");
  }
  return tail2;
}

/** Naive eTLD+1 for mock naming only (real backend uses publicsuffix). */
function mockRootDomain(url: string): string {
  try {
    return rootOfHost(new URL(url).hostname);
  } catch {
    return url;
  }
}

/**
 * Target pools filtered exactly like the real extractor: drop customIgnoreHosts
 * (eTLD+1 match) always, and drop social hosts when excludeSocial is on.
 * Deterministic for a given config.
 */
function targetPools(cfg: ScanConfig): {
  expired: readonly string[];
  taken: readonly string[];
} {
  const ignored = new Set(cfg.customIgnoreHosts.map(rootOfHost));
  const expired = EXPIRED_ROOTS.filter((r) => !ignored.has(r));
  const taken = TAKEN_ROOTS.filter(
    (r) => !ignored.has(r) && !(cfg.excludeSocial && SOCIAL_ROOTS.has(r)),
  );
  return { expired, taken };
}

/* ------------------------------------------------------------------ */
/* Mock database                                                       */
/* ------------------------------------------------------------------ */

let nextLinkId = 1;
const jobs: ScanJob[] = [];
const linksByJob = new Map<number, OutboundLink[]>();
const watchlist = new Set<string>([
  "seo-tools-expired.com",
  "thaihosting-deals.co.th",
]);

interface RunningSim {
  timer: ReturnType<typeof setInterval> | null;
  tick: number;
  totalTicks: number;
  revealed: number;
  pool: OutboundLink[];
  paused: boolean;
}
const sims = new Map<number, RunningSim>();
let attached = false;
let handlerCount = 0;

function mockContextText(anchor: string, root: string): string {
  const templates = [
    `In this section the editor cites ${anchor} as a reference, noting that ${root} originally published the material this article relies on for its recommendations.`,
    `Readers looking for ${anchor} can follow the link to ${root}; the surrounding paragraph explains why it was cited as a trusted source before the site lapsed.`,
    `The discussion points to ${anchor} and links out to ${root} for the original details, further reading and the primary data behind this summary.`,
  ];
  const text = templates[anchor.length % templates.length];
  const words = text.split(" ");
  let out = "";
  for (const w of words) {
    if ((out + " " + w).trim().length > 200) break;
    out = (out + " " + w).trim();
  }
  return out;
}

function makeLink(
  jobId: number,
  sourceRoot: string,
  scannedAt: string,
  pools: { expired: readonly string[]; taken: readonly string[] },
): OutboundLink {
  const status = pick(STATUS_POOL);
  const wantExpired = rand() < 0.45;
  const pool = wantExpired
    ? pools.expired.length > 0
      ? pools.expired
      : pools.taken
    : pools.taken.length > 0
      ? pools.taken
      : pools.expired;
  const root = pool.length > 0 ? pick(pool) : "example.com";
  const host = rand() < 0.5 ? `www.${root}` : root;
  const path = pick(PATHS);
  const targetUrl = `https://${host}${path}`;
  const availability = availabilityFor(status, root);
  const placement: LinkPlacement =
    rand() < 0.55 ? "CONTENT" : rand() < 0.8 ? "BOILERPLATE" : "UNKNOWN";
  const nofollow = rand() < 0.3;
  const wayback =
    availability === "AVAILABLE" || status === "DEAD_DOMAIN"
      ? {
          waybackFirstSeen: `${int(2004, 2019)}-${String(int(1, 12)).padStart(2, "0")}-${String(int(1, 28)).padStart(2, "0")}`,
          waybackSnapshots: int(2, 100),
        }
      : { waybackFirstSeen: "", waybackSnapshots: 0 };
  const sourcePath = pick(PATHS);
  const anchorText = pick(ANCHORS);
  const relValue = nofollow
    ? pick(["nofollow", "noopener sponsored", "nofollow ugc"])
    : "-";
  return {
    id: nextLinkId++,
    jobId,
    scannedAt,
    sourceRootDomain: sourceRoot,
    sourceUrl: `https://www.${sourceRoot}${sourcePath}`,
    targetHost: host,
    targetRootDomain: root,
    targetUrl,
    finalUrl:
      status === "REDIRECT" ? `https://${root}/new-home` : "",
    anchorText,
    placement,
    linkType: nofollow ? "nofollow" : "dofollow",
    rel: relValue,
    httpCode: httpCodeFor(status),
    status,
    domainAvailability: availability,
    ...wayback,
    errorMessage: errorFor(status),
    contextText: mockContextText(anchorText, root),
    flags: "",
    score: 0,
    scoreReasons: "",
  };
}

function recomputeCounters(job: ScanJob, visible: OutboundLink[]) {
  job.totalOutbound = visible.length;
  job.broken404Count = visible.filter((l) => l.status === "BROKEN_404").length;
  job.deadDomainCount = visible.filter((l) => l.status === "DEAD_DOMAIN").length;
  job.availableCount = visible.filter(
    (l) => l.domainAvailability === "AVAILABLE",
  ).length;
  job.updatedAt = nowIso();
}

const MOCK_SPAM_WORDS = [
  "casino",
  "slot",
  "พนัน",
  "บาคาร่า",
  "loan",
  "เงินกู้",
  "pharmacy",
  "viagra",
  "replica",
  "escort",
];

const MOCK_KNOWN_FLAGS = ["parked", "soft404", "hijack"];

function mockScore(
  l: OutboundLink,
  inbound: number,
  now: Date,
): { score: number; scoreReasons: string } {
  let score = 50;
  const reasons: string[] = [];
  let ageYears = -1;
  if (l.waybackFirstSeen) {
    const t = new Date(`${l.waybackFirstSeen}T00:00:00Z`);
    if (!Number.isNaN(t.getTime())) {
      ageYears = now.getUTCFullYear() - t.getUTCFullYear();
      if (
        now.getUTCMonth() < t.getUTCMonth() ||
        (now.getUTCMonth() === t.getUTCMonth() &&
          now.getUTCDate() < t.getUTCDate())
      ) {
        ageYears--;
      }
    }
  }
  if (ageYears >= 10) {
    score += 20;
    reasons.push(`age=${ageYears}y`);
  } else if (ageYears >= 5) {
    score += 15;
    reasons.push(`age=${ageYears}y`);
  } else if (ageYears >= 0) {
    reasons.push(`age=${ageYears}y`);
  } else {
    reasons.push("age=none");
  }
  if (l.waybackSnapshots >= 60) score += 15;
  else if (l.waybackSnapshots >= 24) score += 10;
  reasons.push(`months=${l.waybackSnapshots}`);
  if (inbound >= 20) score += 15;
  else if (inbound >= 5) score += 10;
  reasons.push(`injob=${inbound}`);
  const hay = `${l.anchorText} ${l.contextText}`.toLowerCase();
  const spam = MOCK_SPAM_WORDS.find((w) => hay.includes(w));
  if (spam) {
    score -= 20;
    reasons.push(`anchor=spam:${spam}`);
  } else {
    reasons.push("anchor=clean");
  }
  const flags = l.flags
    .split(",")
    .map((f) => f.trim())
    .filter((f) => MOCK_KNOWN_FLAGS.includes(f));
  if (flags.length > 0) {
    score -= Math.min(50, 25 * flags.length);
    reasons.push(`flags=${flags.join(",")}`);
  } else {
    reasons.push("flags=none");
  }
  const avail = l.domainAvailability || "UNCHECKED";
  if (avail === "AVAILABLE") score += 10;
  else if (avail === "MANUAL_CHECK") score -= 5;
  reasons.push(`avail=${avail}`);
  score = Math.max(0, Math.min(100, score));
  return { score, scoreReasons: reasons.join(";") };
}

function applyMockScores(links: OutboundLink[]): void {
  const counts = new Map<string, number>();
  for (const l of links) {
    counts.set(l.targetRootDomain, (counts.get(l.targetRootDomain) ?? 0) + 1);
  }
  const now = new Date();
  for (const l of links) {
    const { score, scoreReasons } = mockScore(
      l,
      counts.get(l.targetRootDomain) ?? 0,
      now,
    );
    l.score = score;
    l.scoreReasons = scoreReasons;
  }
}

function nowIso(): string {
  return new Date().toISOString();
}

function seedJob(
  id: number,
  seedUrl: string,
  status: ScanJob["status"],
  created: string,
  linkCount: number,
  pagesDiscovered: number,
  pagesScanned: number,
  cfgOverride?: ScanConfig,
): ScanJob {
  const root = mockRootDomain(seedUrl);
  const cfg: ScanConfig =
    cfgOverride ?? { ...DEFAULT_SCAN_CONFIG, seedUrls: [seedUrl] };
  const pools = targetPools(cfg);
  const job: ScanJob = {
    id,
    name: `${root} ${created.replace("T", " ").slice(0, 16)}`,
    status,
    configJson: JSON.stringify(cfg),
    pagesDiscovered,
    pagesScanned,
    totalOutbound: 0,
    broken404Count: 0,
    deadDomainCount: 0,
    availableCount: 0,
    createdAt: created,
    updatedAt: created,
  };
  const links: OutboundLink[] = [];
  for (let i = 0; i < linkCount; i++) {
    const minute = String(int(0, 59)).padStart(2, "0");
    const second = String(int(0, 59)).padStart(2, "0");
    links.push(
      makeLink(id, root, `${created.slice(0, 10)}T10:${minute}:${second}Z`, pools),
    );
  }
  linksByJob.set(id, links);
  applyMockScores(links);
  recomputeCounters(job, links);
  jobs.push(job);
  return job;
}

let seeded = false;
function ensureSeeded() {
  if (seeded) return;
  seeded = true;
  const job1 = seedJob(
    1,
    "https://www.siamtechblog.co.th/",
    "COMPLETED",
    "2026-12-10T09:15:00Z",
    236,
    132,
    132,
  );
  const parkedRow: OutboundLink = {
    id: nextLinkId++,
    jobId: 1,
    scannedAt: "2026-12-10T11:00:00Z",
    sourceRootDomain: "siamtechblog.co.th",
    sourceUrl: "https://www.siamtechblog.co.th/blog/expired-domain-guide",
    targetHost: "www.parked-example.com",
    targetRootDomain: "parked-example.com",
    targetUrl: "https://www.parked-example.com/blog/best-seo-tools-2026",
    finalUrl: "",
    anchorText: "expired domain list",
    placement: "CONTENT",
    linkType: "dofollow",
    rel: "-",
    httpCode: 200,
    status: "ACTIVE_200",
    domainAvailability: "TAKEN",
    waybackFirstSeen: "",
    waybackSnapshots: 0,
    errorMessage: "",
    contextText:
      "The roundup of expired domain list resources points readers to this site for the original catalog; the editor cited it as a handy reference before it lapsed.",
    flags: "parked",
    score: 0,
    scoreReasons: "",
  };
  const job1Links = linksByJob.get(1) ?? [];
  job1Links.push(parkedRow);
  linksByJob.set(1, job1Links);
  applyMockScores(job1Links);
  recomputeCounters(job1, job1Links);
  seedJob(
    2,
    "https://marketingoops.com/",
    "RUNNING",
    "2026-12-11T13:40:00Z",
    118,
    210,
    64,
  );
  seedJob(
    3,
    "https://reviewdee.in.th/",
    "STOPPED",
    "2026-12-09T20:05:00Z",
    47,
    60,
    18,
  );
}

/* ------------------------------------------------------------------ */
/* Event bus                                                           */
/* ------------------------------------------------------------------ */

const handlers = new Map<MockEventName, Set<Handler>>();

function emit(name: MockEventName, payload: unknown) {
  handlers.get(name)?.forEach((h) => (h as (p: unknown) => void)(payload));
}

function log(level: string, message: string) {
  const payload: LogPayload = { level, time: nowIso(), message };
  emit("scan:log", payload);
}

/* ------------------------------------------------------------------ */
/* Scan simulation                                                     */
/* ------------------------------------------------------------------ */

function progressFor(job: ScanJob, sim: RunningSim | null): ProgressPayload {
  const visible = visibleLinks(job.id);
  const stage =
    job.status === "COMPLETED" || job.status === "STOPPED"
      ? "DONE"
      : sim && sim.tick < 8
        ? "DISCOVERY"
        : job.pagesScanned < job.pagesDiscovered
          ? "CRAWLING"
          : "CHECKING";
  return {
    jobId: job.id,
    status: job.status,
    currentUrl:
      job.status === "RUNNING" && visible.length > 0
        ? visible[visible.length - 1].sourceUrl
        : "",
    stage,
    pagesDiscovered: job.pagesDiscovered,
    pagesScanned: job.pagesScanned,
    queueRemaining: Math.max(0, job.pagesDiscovered - job.pagesScanned),
    totalOutbound: job.totalOutbound,
    broken404Count: job.broken404Count,
    deadDomainCount: job.deadDomainCount,
    availableCount: job.availableCount,
    message:
      job.status === "RUNNING"
        ? `Scanning ${job.name.split(" ")[0]} — ${job.pagesScanned}/${job.pagesDiscovered} pages`
        : "",
  };
}

/** Links revealed so far (running jobs reveal progressively). */
function visibleLinks(jobId: number): OutboundLink[] {
  const all = linksByJob.get(jobId) ?? [];
  const sim = sims.get(jobId);
  if (!sim) return all;
  return all.slice(0, sim.revealed);
}

function startSim(job: ScanJob) {
  const all = linksByJob.get(job.id) ?? [];
  // Continue from wherever the job row says it is (e.g. seeded RUNNING job).
  const ratio =
    job.pagesDiscovered > 0
      ? Math.min(1, job.pagesScanned / job.pagesDiscovered)
      : 0;
  const sim: RunningSim = {
    timer: null,
    tick: Math.floor(ratio * 48),
    totalTicks: 48, // ~12 s at 250 ms
    revealed: Math.min(all.length, Math.floor(all.length * ratio)),
    pool: all,
    paused: false,
  };
  sims.set(job.id, sim);
  sim.timer = setInterval(() => tickSim(job, sim), 250);
}

function tickSim(job: ScanJob, sim: RunningSim) {
  if (sim.paused) return;
  sim.tick += 1;
  const progressRatio = Math.min(1, sim.tick / sim.totalTicks);
  job.pagesScanned = Math.min(
    job.pagesDiscovered,
    Math.floor(job.pagesDiscovered * progressRatio),
  );
  sim.revealed = Math.min(
    sim.pool.length,
    Math.floor(sim.pool.length * progressRatio),
  );
  recomputeCounters(job, visibleLinks(job.id));

  if (sim.tick === 2) {
    log("INFO", `Found sitemap.xml (${job.pagesDiscovered * 2} URLs)`);
  }
  if (sim.tick === 6) {
    log("INFO", "Browser ready (Chrome) — JS_RENDER available");
  }
  if (sim.tick === 14) {
    log("INFO", `Switched to JS_RENDER for ${job.name.split(" ")[0]}`);
  }
  if (sim.tick === 26) {
    log("WARN", "RDAP rate limit hit, backing off 2s…");
  }
  if (sim.tick === 34) {
    log("ERROR", "whois.thnic.co.th timeout — marked MANUAL_CHECK");
  }

  if (sim.tick >= sim.totalTicks) {
    stopSim(job.id);
    job.status = "COMPLETED";
    job.pagesScanned = job.pagesDiscovered;
    sim.revealed = sim.pool.length;
    recomputeCounters(job, visibleLinks(job.id));
    log("INFO", `Scan finished: ${job.totalOutbound} outbound links`);
    emit("scan:finished", progressFor(job, null));
    return;
  }
  emit("scan:progress", progressFor(job, sim));
}

function stopSim(jobId: number) {
  const sim = sims.get(jobId);
  if (sim?.timer) clearInterval(sim.timer);
  sims.delete(jobId);
}

/* ------------------------------------------------------------------ */
/* Public mock surface (mirrors the 15 RPC methods + events)           */
/* ------------------------------------------------------------------ */

const delay = (ms: number) => new Promise((r) => setTimeout(r, ms));

export const mockBackend = {
  /** Called by the bridge on first event subscription (browser only). */
  attach() {
    ensureSeeded();
    if (attached) return;
    attached = true;
    for (const job of jobs) {
      if (job.status === "RUNNING" && !sims.has(job.id)) startSim(job);
    }
  },
  detach() {
    attached = false;
    for (const jobId of [...sims.keys()]) stopSim(jobId);
  },
  on(name: MockEventName, handler: Handler): () => void {
    this.attach();
    let set = handlers.get(name);
    if (!set) {
      set = new Set();
      handlers.set(name, set);
    }
    set.add(handler);
    handlerCount += 1;
    return () => {
      // Detach when the LAST handler unsubscribes so sim intervals stop
      // instead of ticking to completion in browser mode (docs/05 §3.1).
      if (set.delete(handler)) {
        handlerCount -= 1;
        if (handlerCount === 0) mockBackend.detach();
      }
    };
  },

  async startScan(cfg: ScanConfig): Promise<number> {
    ensureSeeded();
    await delay(150);
    const id = jobs.length ? Math.max(...jobs.map((j) => j.id)) + 1 : 1;
    const created = nowIso();
    const seed = cfg.seedUrls[0] ?? "https://example.com/";
    const job = seedJob(
      id,
      seed,
      "RUNNING",
      created,
      int(90, 160),
      Math.max(10, cfg.maxPagesPerSite),
      0,
      cfg,
    );
    // Fresh scan starts with nothing revealed; the sim reveals rows over time.
    const sim: RunningSim = {
      timer: null,
      tick: 0,
      totalTicks: 48,
      revealed: 0,
      pool: linksByJob.get(id) ?? [],
      paused: false,
    };
    sims.set(id, sim);
    recomputeCounters(job, []);
    sim.timer = setInterval(() => tickSim(job, sim), 250);
    log("INFO", `Job #${id} started (${cfg.mode}, ${cfg.seedUrls.length} seed(s))`);
    emit("scan:progress", progressFor(job, sim));
    return id;
  },

  async resumeScan(jobId: number): Promise<void> {
    ensureSeeded();
    const job = jobs.find((j) => j.id === jobId);
    if (!job) throw new Error(`job ${jobId} not found`);
    job.status = "RUNNING";
    if (!sims.has(jobId)) startSim(job);
    const sim = sims.get(jobId);
    if (sim) sim.paused = false;
    log("INFO", `Job #${jobId} resumed from crawl_queue`);
    emit("scan:progress", progressFor(job, sim ?? null));
  },

  async pauseScan(jobId: number): Promise<void> {
    ensureSeeded();
    const job = jobs.find((j) => j.id === jobId);
    if (!job) throw new Error(`job ${jobId} not found`);
    job.status = "PAUSED";
    const sim = sims.get(jobId);
    if (sim) sim.paused = true;
    log("INFO", `Job #${jobId} paused — queue saved`);
    emit("scan:progress", progressFor(job, sim ?? null));
  },

  async stopScan(jobId: number): Promise<void> {
    ensureSeeded();
    const job = jobs.find((j) => j.id === jobId);
    if (!job) throw new Error(`job ${jobId} not found`);
    stopSim(jobId);
    job.status = "STOPPED";
    log("WARN", `Job #${jobId} stopped by user`);
    emit("scan:finished", progressFor(job, null));
  },

  async getJobs(): Promise<ScanJob[]> {
    ensureSeeded();
    await delay(80);
    return [...jobs]
      .sort((a, b) => b.createdAt.localeCompare(a.createdAt))
      .map((j) => ({ ...j }));
  },

  async deleteJob(jobId: number): Promise<void> {
    ensureSeeded();
    stopSim(jobId);
    const idx = jobs.findIndex((j) => j.id === jobId);
    if (idx >= 0) jobs.splice(idx, 1);
    linksByJob.delete(jobId);
  },

  async queryLinks(filter: LinkFilter): Promise<PaginatedLinks> {
    ensureSeeded();
    await delay(120);
    let rows = visibleLinks(filter.jobId);

    if (filter.preset === "NEEDS_ATTENTION") {
      rows = rows.filter(
        (l) =>
          l.status === "BLOCKED_WAF" ||
          l.domainAvailability === "MANUAL_CHECK",
      );
    }
    if (filter.status) rows = rows.filter((l) => l.status === filter.status);
    if (filter.domainAvailability)
      rows = rows.filter(
        (l) => l.domainAvailability === filter.domainAvailability,
      );
    if (filter.placement)
      rows = rows.filter((l) => l.placement === filter.placement);
    if (filter.linkType)
      rows = rows.filter((l) => l.linkType === filter.linkType);
    if (filter.search) {
      const q = filter.search.toLowerCase();
      rows = rows.filter(
        (l) =>
          l.sourceUrl.toLowerCase().includes(q) ||
          l.targetRootDomain.toLowerCase().includes(q) ||
          l.targetHost.toLowerCase().includes(q) ||
          l.anchorText.toLowerCase().includes(q),
      );
    }

    // Contract SortBy values are SQL column names — map to the camelCase row keys.
    const SORT_KEY: Record<string, keyof OutboundLink> = {
      scanned_at: "scannedAt",
      status: "status",
      target_root_domain: "targetRootDomain",
      score: "score",
    };
    const sortKey = SORT_KEY[filter.sortBy] ?? "scannedAt";
    const dir = filter.sortDir === "asc" ? 1 : -1;
    rows = [...rows].sort((a, b) => {
      const av = String(a[sortKey] ?? "");
      const bv = String(b[sortKey] ?? "");
      return av.localeCompare(bv, undefined, { numeric: true }) * dir;
    });

    const pageSize =
      filter.pageSize > 0 ? Math.min(100, Math.max(1, filter.pageSize)) : 50;
    const page = Math.max(1, filter.page || 1);
    const totalCount = rows.length;
    const items = rows.slice((page - 1) * pageSize, page * pageSize);
    return { items, totalCount, page, pageSize };
  },

  async recheckLinks(linkIds: number[]): Promise<void> {
    ensureSeeded();
    linkIds.forEach((linkId, i) => {
      setTimeout(() => {
        for (const [jobId, rows] of linksByJob) {
          const row = rows.find((l) => l.id === linkId);
          if (!row) continue;
          // Plausible recheck outcome: never invent a false AVAILABLE for a
          // healthy domain; only DEAD_DOMAIN rows may become AVAILABLE.
          if (row.status === "DEAD_DOMAIN") {
            row.domainAvailability =
              row.domainAvailability === "MANUAL_CHECK" ? "AVAILABLE" : row.domainAvailability;
          } else if (
            row.status === "TIMEOUT" ||
            row.status === "PENDING" ||
            row.status === "BLOCKED_WAF"
          ) {
            row.status = rand() < 0.7 ? "ACTIVE_200" : "BROKEN_404";
            row.httpCode = row.status === "ACTIVE_200" ? 200 : 404;
            row.errorMessage = "";
          } else if (row.domainAvailability === "MANUAL_CHECK") {
            row.domainAvailability = rand() < 0.5 ? "TAKEN" : "MANUAL_CHECK";
          }
          applyMockScores(rows);
          const job = jobs.find((j) => j.id === jobId);
          if (job) recomputeCounters(job, visibleLinks(jobId));
          const payload: RecheckUpdatedPayload = {
            linkId: row.id,
            status: row.status,
            domainAvailability: row.domainAvailability,
            httpCode: row.httpCode,
            waybackFirstSeen: row.waybackFirstSeen,
          };
          emit("recheck:updated", payload);
          return;
        }
      }, 350 * (i + 1));
    });
  },

  async exportExcel(jobId: number): Promise<string> {
    await delay(500);
    return `C:\\Users\\dev\\Downloads\\backlink-hunter-job-${jobId}.xlsx`;
  },

  async exportJson(jobId: number): Promise<string> {
    await delay(400);
    return `C:\\Users\\dev\\Downloads\\backlink-hunter-job-${jobId}.json`;
  },

  async exportCsv(jobId: number): Promise<string> {
    await delay(400);
    return `C:\\Users\\dev\\Downloads\\backlink-hunter-job-${jobId}.csv`;
  },

  async checkBrowserHealth(): Promise<Record<string, string>> {
    await delay(100);
    return {
      browser: "Chrome",
      path: "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe",
      status: "ok",
    };
  },

  async addToWatchlist(rootDomain: string): Promise<void> {
    await delay(50);
    watchlist.add(rootDomain);
  },

  async removeFromWatchlist(rootDomain: string): Promise<void> {
    await delay(50);
    watchlist.delete(rootDomain);
  },

  async getWatchlist(): Promise<string[]> {
    await delay(50);
    return [...watchlist];
  },
};