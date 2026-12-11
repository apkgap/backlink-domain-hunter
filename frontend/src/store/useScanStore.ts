"use client";

/**
 * Zustand store (docs/05 §3): active job, throttled progress, filters,
 * server-side pagination and selected rows.
 *
 * HARD RULE (docs/02 §3.9, docs/00 B5): the full result set NEVER lives here.
 * `links` holds exactly one server page (≤ 100 rows) fetched via QueryLinks;
 * progress events only update counters and trigger a throttled refresh of the
 * current page (at most AND at least every 1.5 s while scanning).
 */
import { create } from "zustand";
import { toast } from "sonner";
import type {
  LinkFilter,
  LogPayload,
  PaginatedLinks,
  ProgressPayload,
  ScanConfig,
  ScanJob,
} from "@/lib/types";
import * as bridge from "@/lib/wails-bridge";
import type { RecheckRowUpdate } from "@/lib/wails-bridge";
import { clampPage, getTotalPages } from "@/lib/pagination";

export type PresetTab = "all" | "available" | "broken404" | "needsAttention";

export interface Filters {
  search: string;
  status: string;
  domainAvailability: string;
  placement: string;
  linkType: string;
  preset: string;
}

const EMPTY_FILTERS: Filters = {
  search: "",
  status: "",
  domainAvailability: "",
  placement: "",
  linkType: "",
  preset: "",
};

/** Filter patch applied by each preset tab (docs/05 §3.4). */
const TAB_FILTERS: Record<PresetTab, Partial<Filters>> = {
  all: { preset: "", status: "", domainAvailability: "", placement: "" },
  available: {
    preset: "",
    status: "",
    domainAvailability: "AVAILABLE",
    placement: "",
  },
  broken404: {
    preset: "",
    status: "BROKEN_404",
    domainAvailability: "",
    placement: "CONTENT",
  },
  // Single QueryLinks call with preset — never two calls merged client-side.
  needsAttention: {
    preset: "NEEDS_ATTENTION",
    status: "",
    domainAvailability: "",
    placement: "",
  },
};

const PROGRESS_MIN_INTERVAL_MS = 250; // contract throttle: max 4 events/s
const TABLE_REFRESH_INTERVAL_MS = 1500; // docs/05 §3.2: refresh ~every 1.5 s while scanning
const RECHECK_LEAK_GUARD_MS = 120_000; // fallback ONLY if a recheck event never arrives
const LOG_CAP = 300;

/* Module-level timers (not React state — they must survive re-renders). */
let lastProgressApply = 0;
let pendingProgress: ProgressPayload | null = null;
let progressTimer: ReturnType<typeof setTimeout> | null = null;
let refreshTimer: ReturnType<typeof setTimeout> | null = null;
let lastRefreshAt = 0;
let querySeq = 0;
let pendingRecheck = new Set<number>();
let recheckSafetyTimer: ReturnType<typeof setTimeout> | null = null;

function clearTimers() {
  if (progressTimer) clearTimeout(progressTimer);
  if (refreshTimer) clearTimeout(refreshTimer);
  progressTimer = null;
  refreshTimer = null;
  pendingProgress = null;
  lastRefreshAt = 0;
}

interface ScanStore {
  // data
  jobs: ScanJob[];
  jobsLoading: boolean;
  activeJobId: number | null;
  progress: ProgressPayload | null;
  logs: LogPayload[];
  links: PaginatedLinks | null;
  linksLoading: boolean;
  browserHealth: Record<string, string> | null;
  watchlist: string[];
  // table control
  filters: Filters;
  presetTab: PresetTab;
  page: number;
  pageSize: number;
  sortBy: string;
  sortDir: "asc" | "desc";
  selectedIds: number[];
  // ui flags
  logOpen: boolean;
  newScanOpen: boolean;
  startingScan: boolean;
  rechecking: boolean;
  exporting: "excel" | "json" | "csv" | null;
  controlPending: boolean;
  initStarted: boolean;
  excludeParked: boolean;
  dofollowOnly: boolean;
  onePerPage: boolean;
  watchlistOnly: boolean;

  // actions
  init: () => Promise<void>;
  loadJobs: () => Promise<void>;
  selectJob: (id: number) => void;
  refreshLinks: () => Promise<void>;
  setFilter: (patch: Partial<Filters>) => void;
  resetFilters: () => void;
  setPresetTab: (tab: PresetTab) => void;
  setPage: (page: number) => void;
  setPageSize: (size: number) => void;
  toggleSort: (sortBy: string) => void;
  toggleRow: (id: number) => void;
  setPageRowsSelected: (ids: number[], selected: boolean) => void;
  clearSelection: () => void;
  setLogOpen: (open: boolean) => void;
  setNewScanOpen: (open: boolean) => void;
  startScan: (cfg: ScanConfig) => Promise<void>;
  pauseActive: () => Promise<void>;
  resumeActive: () => Promise<void>;
  stopActive: () => Promise<void>;
  deleteJob: (id: number) => Promise<void>;
  recheckSelected: () => Promise<void>;
  exportActive: (kind: "excel" | "json" | "csv") => Promise<void>;
  applyProgress: (p: ProgressPayload) => void;
  applyFinished: (p: ProgressPayload) => void;
  pushLog: (l: LogPayload) => void;
  clearLogs: () => void;
  applyRecheckUpdate: (u: RecheckRowUpdate) => void;
  toggleExcludeParked: () => void;
  toggleDofollowOnly: () => void;
  toggleOnePerPage: () => void;
  toggleWatchlistOnly: () => void;
  toggleWatchlist: (rootDomain: string) => Promise<void>;
}

function buildFilter(s: ScanStore): LinkFilter {
  return {
    jobId: s.activeJobId ?? 0,
    search: s.filters.search,
    status: s.filters.status,
    domainAvailability: s.filters.domainAvailability,
    placement: s.filters.placement,
    linkType: s.filters.linkType,
    preset: s.filters.preset,
    page: s.page,
    pageSize: s.pageSize,
    sortBy: s.sortBy,
    sortDir: s.sortDir,
  };
}

function patchJobCounters(
  jobs: ScanJob[],
  p: ProgressPayload,
): ScanJob[] {
  let changed = false;
  const next = jobs.map((j) => {
    if (j.id !== p.jobId) return j;
    // Return the SAME job object (and below, the same array) when nothing
    // actually changed, so 4/s progress events don't re-render the sidebar.
    if (
      j.status === p.status &&
      j.pagesDiscovered === p.pagesDiscovered &&
      j.pagesScanned === p.pagesScanned &&
      j.totalOutbound === p.totalOutbound &&
      j.broken404Count === p.broken404Count &&
      j.deadDomainCount === p.deadDomainCount &&
      j.availableCount === p.availableCount
    ) {
      return j;
    }
    changed = true;
    return {
      ...j,
      status: p.status,
      pagesDiscovered: p.pagesDiscovered,
      pagesScanned: p.pagesScanned,
      totalOutbound: p.totalOutbound,
      broken404Count: p.broken404Count,
      deadDomainCount: p.deadDomainCount,
      availableCount: p.availableCount,
    };
  });
  return changed ? next : jobs;
}

export const useScanStore = create<ScanStore>((set, get) => ({
  jobs: [],
  jobsLoading: false,
  activeJobId: null,
  progress: null,
  logs: [],
  links: null,
  linksLoading: false,
  browserHealth: null,
  watchlist: [],
  filters: EMPTY_FILTERS,
  presetTab: "all",
  page: 1,
  pageSize: 50,
  sortBy: "scanned_at",
  sortDir: "desc",
  selectedIds: [],
  logOpen: false,
  newScanOpen: false,
  startingScan: false,
  rechecking: false,
  exporting: null,
  controlPending: false,
  initStarted: false,
  excludeParked: false,
  dofollowOnly: false,
  onePerPage: false,
  watchlistOnly: false,

  init: async () => {
    if (get().initStarted) return;
    set({ initStarted: true });
    await get().loadJobs();
    bridge
      .checkBrowserHealth()
      .then((health) => set({ browserHealth: health }))
      .catch(() => set({ browserHealth: { status: "not_found" } }));
    bridge
      .getWatchlist()
      .then((list) => set({ watchlist: list }))
      .catch(() => set({ watchlist: [] }));
    const first = get().jobs[0];
    if (first) get().selectJob(first.id);
  },

  loadJobs: async () => {
    set({ jobsLoading: true });
    try {
      const jobs = await bridge.getJobs();
      set({ jobs, jobsLoading: false });
    } catch (err) {
      set({ jobsLoading: false });
      toast.error(`Failed to load jobs: ${String(err)}`);
    }
  },

  selectJob: (id) => {
    clearTimers();
    querySeq++; // invalidate any in-flight page request
    set({
      activeJobId: id,
      progress: null,
      links: null,
      page: 1,
      selectedIds: [],
      linksLoading: true,
    });
    void get().refreshLinks();
  },

  refreshLinks: async () => {
    const { activeJobId } = get();
    if (activeJobId == null) {
      set({ links: null, linksLoading: false });
      return;
    }
    const seq = ++querySeq;
    set({ linksLoading: true });
    try {
      const result = await bridge.queryLinks(buildFilter(get()));
      if (seq !== querySeq) return; // stale response — a newer request won
      const s = get();
      const clamped = clampPage(
        s.page,
        getTotalPages(result.totalCount, s.pageSize),
      );
      if (clamped !== s.page) {
        set({ page: clamped });
        void get().refreshLinks();
        return;
      }
      // Only ONE page (≤ 100 rows) ever enters the store.
      set({ links: result, linksLoading: false });
    } catch (err) {
      if (seq !== querySeq) return;
      set({ linksLoading: false });
      toast.error(`QueryLinks failed: ${String(err)}`);
    }
  },

  setFilter: (patch) => {
    set((s) => ({
      filters: { ...s.filters, ...patch },
      page: 1,
      selectedIds: [],
    }));
    void get().refreshLinks();
  },

  resetFilters: () => {
    set({
      filters: EMPTY_FILTERS,
      presetTab: "all",
      page: 1,
      selectedIds: [],
    });
    void get().refreshLinks();
  },

  setPresetTab: (tab) => {
    set((s) => ({
      presetTab: tab,
      filters: { ...s.filters, ...TAB_FILTERS[tab] },
      page: 1,
      selectedIds: [],
    }));
    void get().refreshLinks();
  },

  setPage: (page) => {
    const s = get();
    const clamped = clampPage(page, selectTotalPages(s));
    if (clamped === s.page) return;
    set({ page: clamped });
    void get().refreshLinks();
  },

  setPageSize: (size) => {
    set({ pageSize: size, page: 1 });
    void get().refreshLinks();
  },

  toggleSort: (sortBy) => {
    set((s) => ({
      sortBy,
      sortDir: s.sortBy === sortBy && s.sortDir === "desc" ? "asc" : "desc",
      page: 1,
    }));
    void get().refreshLinks();
  },

  toggleRow: (id) => {
    set((s) => ({
      selectedIds: s.selectedIds.includes(id)
        ? s.selectedIds.filter((x) => x !== id)
        : [...s.selectedIds, id],
    }));
  },

  setPageRowsSelected: (ids, selected) => {
    set((s) => {
      const rest = s.selectedIds.filter((id) => !ids.includes(id));
      return { selectedIds: selected ? [...rest, ...ids] : rest };
    });
  },

  clearSelection: () => set({ selectedIds: [] }),
  setLogOpen: (open) => set({ logOpen: open }),
  setNewScanOpen: (open) => set({ newScanOpen: open }),

  startScan: async (cfg) => {
    set({ startingScan: true });
    try {
      const id = await bridge.startScan(cfg);
      set({ newScanOpen: false });
      await get().loadJobs();
      get().selectJob(id);
      toast.success("Scan started");
    } catch (err) {
      toast.error(`StartScan failed: ${String(err)}`);
    } finally {
      set({ startingScan: false });
    }
  },

  pauseActive: async () => {
    const id = get().activeJobId;
    if (id == null || get().controlPending) return;
    set({ controlPending: true });
    try {
      await bridge.pauseScan(id);
      await get().loadJobs();
    } catch (err) {
      toast.error(`PauseScan failed: ${String(err)}`);
    } finally {
      set({ controlPending: false });
    }
  },

  resumeActive: async () => {
    const id = get().activeJobId;
    if (id == null || get().controlPending) return;
    set({ controlPending: true });
    try {
      await bridge.resumeScan(id);
      await get().loadJobs();
    } catch (err) {
      toast.error(`ResumeScan failed: ${String(err)}`);
    } finally {
      set({ controlPending: false });
    }
  },

  stopActive: async () => {
    const id = get().activeJobId;
    if (id == null || get().controlPending) return;
    set({ controlPending: true });
    try {
      await bridge.stopScan(id);
      await get().loadJobs();
    } catch (err) {
      toast.error(`StopScan failed: ${String(err)}`);
    } finally {
      set({ controlPending: false });
    }
  },

  deleteJob: async (id) => {
    try {
      await bridge.deleteJob(id);
      await get().loadJobs();
      const s = get();
      if (s.activeJobId === id) {
        const next = s.jobs[0];
        if (next) {
          get().selectJob(next.id);
        } else {
          clearTimers();
          set({ activeJobId: null, links: null, progress: null });
        }
      }
      toast.success("Job deleted");
    } catch (err) {
      toast.error(`DeleteJob failed: ${String(err)}`);
    }
  },

  recheckSelected: async () => {
    const ids = get().selectedIds;
    if (ids.length === 0 || get().rechecking) return;
    pendingRecheck = new Set(ids);
    set({ rechecking: true });
    // Toast when the RPC STARTS (backend returns promptly and streams events).
    toast.info(`Rechecking ${ids.length} link(s)…`);
    // Completion is driven by recheck:updated events (applyRecheckUpdate clears
    // selection when every pending id has reported). This long timer is ONLY a
    // leak guard for the case where an event never arrives.
    if (recheckSafetyTimer) clearTimeout(recheckSafetyTimer);
    recheckSafetyTimer = setTimeout(() => {
      pendingRecheck.clear();
      recheckSafetyTimer = null;
      set({ rechecking: false });
    }, RECHECK_LEAK_GUARD_MS);
    try {
      await bridge.recheckLinks(ids);
    } catch (err) {
      pendingRecheck.clear();
      if (recheckSafetyTimer) {
        clearTimeout(recheckSafetyTimer);
        recheckSafetyTimer = null;
      }
      set({ rechecking: false });
      toast.error(`RecheckLinks failed: ${String(err)}`);
    }
  },

  exportActive: async (kind) => {
    const id = get().activeJobId;
    if (id == null) return;
    set({ exporting: kind });
    try {
      const path =
        kind === "excel"
          ? await bridge.exportExcel(id)
          : kind === "json"
            ? await bridge.exportJson(id)
            : await bridge.exportCsv(id);
      // app.go returns ("", nil) when the user cancels the Save dialog.
      if (!path) {
        toast.info("Export cancelled");
      } else {
        toast.success(`Saved: ${path}`);
      }
    } catch (err) {
      toast.error(`Export failed: ${String(err)}`);
    } finally {
      set({ exporting: null });
    }
  },

  applyProgress: (p) => {
    const s = get();
    if (p.jobId !== s.activeJobId) return;
    // Counters update on every (already backend-throttled) event.
    set({ jobs: patchJobCounters(s.jobs, p) });

    const apply = (payload: ProgressPayload) => {
      lastProgressApply = Date.now();
      set({ progress: payload });
    };
    const now = Date.now();
    if (now - lastProgressApply >= PROGRESS_MIN_INTERVAL_MS) {
      apply(p);
    } else {
      // Store-side throttle: keep only the latest payload, flush on trailing edge.
      pendingProgress = p;
      if (!progressTimer) {
        progressTimer = setTimeout(() => {
          progressTimer = null;
          if (pendingProgress) {
            apply(pendingProgress);
            pendingProgress = null;
          }
        }, PROGRESS_MIN_INTERVAL_MS - (now - lastProgressApply));
      }
    }

    // Throttled refresh of the CURRENT page only (never fetch the full set):
    // at most every 1.5 s AND guaranteed at least every 1.5 s while RUNNING.
    // A trailing debounce reset on every event would starve (progress is 4/s),
    // so use a leading fire + trailing flush keyed off lastRefreshAt.
    if (p.status === "RUNNING") {
      const elapsed = Date.now() - lastRefreshAt;
      if (elapsed >= TABLE_REFRESH_INTERVAL_MS) {
        lastRefreshAt = Date.now();
        void get().refreshLinks();
      } else if (!refreshTimer) {
        refreshTimer = setTimeout(() => {
          refreshTimer = null;
          lastRefreshAt = Date.now();
          void get().refreshLinks();
        }, TABLE_REFRESH_INTERVAL_MS - elapsed);
      }
    }
  },

  applyFinished: (p) => {
    clearTimers();
    const s = get();
    set({
      jobs: patchJobCounters(s.jobs, p),
      progress: p.jobId === s.activeJobId ? p : s.progress,
    });
    if (p.jobId === s.activeJobId) void get().refreshLinks();
    void get().loadJobs();
  },

  pushLog: (l) => {
    set((s) => ({ logs: [...s.logs.slice(-(LOG_CAP - 1)), l] }));
  },

  clearLogs: () => set({ logs: [] }),

  applyRecheckUpdate: (u) => {
    set((s) => {
      if (!s.links) return {};
      let changed = false;
      const items = s.links.items.map((row) => {
        if (row.id !== u.id) return row;
        changed = true;
        return {
          ...row,
          status: u.status,
          domainAvailability: u.domainAvailability,
          httpCode: u.httpCode,
          waybackFirstSeen: u.waybackFirstSeen,
        };
      });
      return changed ? { links: { ...s.links, items } } : {};
    });
    if (pendingRecheck.delete(u.id) && pendingRecheck.size === 0) {
      if (recheckSafetyTimer) clearTimeout(recheckSafetyTimer);
      recheckSafetyTimer = null;
      set({ rechecking: false, selectedIds: [] });
      void get().loadJobs(); // sync counters after recheck
    }
  },

  toggleExcludeParked: () =>
    set((s) => ({ excludeParked: !s.excludeParked })),

  toggleDofollowOnly: () =>
    set((s) => ({ dofollowOnly: !s.dofollowOnly })),

  toggleOnePerPage: () => set((s) => ({ onePerPage: !s.onePerPage })),

  toggleWatchlistOnly: () =>
    set((s) => ({ watchlistOnly: !s.watchlistOnly })),

  toggleWatchlist: async (rootDomain) => {
    const watched = get().watchlist.includes(rootDomain);
    try {
      if (watched) {
        await bridge.removeFromWatchlist(rootDomain);
        set((s) => ({
          watchlist: s.watchlist.filter((d) => d !== rootDomain),
        }));
        toast.success(`Removed ${rootDomain} from watchlist`);
      } else {
        await bridge.addToWatchlist(rootDomain);
        set((s) => ({ watchlist: [...s.watchlist, rootDomain] }));
        toast.success(`Added ${rootDomain} to watchlist`);
      }
    } catch (err) {
      toast.error(`Watchlist update failed: ${String(err)}`);
    }
  },
}));

export function selectTotalPages(s: {
  links: PaginatedLinks | null;
  pageSize: number;
}): number {
  return getTotalPages(s.links?.totalCount ?? 0, s.pageSize);
}

/** Derived helper: the active ScanJob object (or null). */
export function selectActiveJob(s: {
  jobs: ScanJob[];
  activeJobId: number | null;
}): ScanJob | null {
  return s.jobs.find((j) => j.id === s.activeJobId) ?? null;
}