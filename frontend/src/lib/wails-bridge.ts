"use client";

/**
 * Safe client-only wrapper around the Wails v2 runtime (docs/05 §3.1, docs/00 B29).
 *
 * - Every call guards `typeof window !== "undefined" && Boolean((window as any).go)`
 *   so `next build` prerender never touches the Wails runtime.
 * - Outside Wails (plain `npm run dev` in a browser) every method falls back to
 *   `mock-backend.ts`, which simulates the frozen contract surface.
 * - RPC names, event names and payload shapes match docs/03 §2 exactly.
 * - `recheck:updated` keeps the frozen `linkId` field; this bridge maps it to the
 *   row's `id` explicitly (B29) and hands the store a `RecheckRowUpdate`.
 *
 * Wails-generated bindings (`src/lib/wailsjs/`) are intentionally NOT imported:
 * they do not exist until `wails dev`/`wails build` generates them. The runtime
 * exposes the same methods on `window.go.main.App` and events on
 * `window.runtime`, which is what we call here.
 */
import type {
  LogPayload,
  PaginatedLinks,
  ProgressPayload,
  RecheckUpdatedPayload,
  ScanConfig,
  ScanJob,
  LinkFilter,
  LinkStatus,
  DomainAvailability,
} from "./types";
import { mockBackend, type MockEventName } from "./mock-backend";

export type Unsubscribe = () => void;

/** Row-level update after the bridge mapped frozen `linkId` → row `id` (B29). */
export interface RecheckRowUpdate {
  id: number;
  status: LinkStatus;
  domainAvailability: DomainAvailability;
  httpCode: number;
  waybackFirstSeen: string;
}

/* eslint-disable @typescript-eslint/no-explicit-any */
function wailsReady(): boolean {
  return typeof window !== "undefined" && Boolean((window as any).go);
}

function app(): any {
  return (window as any).go.main.App;
}

function runtime(): any {
  return (window as any).runtime;
}
/* eslint-enable @typescript-eslint/no-explicit-any */

/* ------------------------------------------------------------------ */
/* RPC methods (docs/03 §2 — 15 methods)                               */
/* ------------------------------------------------------------------ */

export async function startScan(cfg: ScanConfig): Promise<number> {
  if (wailsReady()) return app().StartScan(cfg);
  return mockBackend.startScan(cfg);
}

export async function resumeScan(jobId: number): Promise<void> {
  if (wailsReady()) return app().ResumeScan(jobId);
  return mockBackend.resumeScan(jobId);
}

export async function pauseScan(jobId: number): Promise<void> {
  if (wailsReady()) return app().PauseScan(jobId);
  return mockBackend.pauseScan(jobId);
}

export async function stopScan(jobId: number): Promise<void> {
  if (wailsReady()) return app().StopScan(jobId);
  return mockBackend.stopScan(jobId);
}

export async function getJobs(): Promise<ScanJob[]> {
  if (wailsReady()) return app().GetJobs();
  return mockBackend.getJobs();
}

export async function deleteJob(jobId: number): Promise<void> {
  if (wailsReady()) return app().DeleteJob(jobId);
  return mockBackend.deleteJob(jobId);
}

export async function queryLinks(filter: LinkFilter): Promise<PaginatedLinks> {
  if (wailsReady()) return app().QueryLinks(filter);
  return mockBackend.queryLinks(filter);
}

export async function recheckLinks(linkIds: number[]): Promise<void> {
  if (wailsReady()) return app().RecheckLinks(linkIds);
  return mockBackend.recheckLinks(linkIds);
}

export async function exportExcel(jobId: number): Promise<string> {
  if (wailsReady()) return app().ExportExcel(jobId);
  return mockBackend.exportExcel(jobId);
}

export async function exportJson(jobId: number): Promise<string> {
  if (wailsReady()) return app().ExportJSON(jobId);
  return mockBackend.exportJson(jobId);
}

export async function exportCsv(jobId: number): Promise<string> {
  if (wailsReady()) return app().ExportCSV(jobId);
  return mockBackend.exportCsv(jobId);
}

export async function checkBrowserHealth(): Promise<Record<string, string>> {
  if (wailsReady()) return app().CheckBrowserHealth();
  return mockBackend.checkBrowserHealth();
}

export async function addToWatchlist(rootDomain: string): Promise<void> {
  if (wailsReady()) return app().AddToWatchlist(rootDomain);
  return mockBackend.addToWatchlist(rootDomain);
}

export async function removeFromWatchlist(rootDomain: string): Promise<void> {
  if (wailsReady()) return app().RemoveFromWatchlist(rootDomain);
  return mockBackend.removeFromWatchlist(rootDomain);
}

export async function getWatchlist(): Promise<string[]> {
  if (wailsReady()) return app().GetWatchlist();
  return mockBackend.getWatchlist();
}

/* ------------------------------------------------------------------ */
/* Events (docs/03 §2 — 4 events)                                      */
/* ------------------------------------------------------------------ */

function subscribe(
  event: MockEventName,
  handler: (payload: never) => void,
): Unsubscribe {
  if (wailsReady()) {
    runtime().EventsOn(event, handler);
    return () => runtime().EventsOff(event);
  }
  return mockBackend.on(event, handler);
}

export function onScanProgress(
  cb: (payload: ProgressPayload) => void,
): Unsubscribe {
  return subscribe("scan:progress", cb as (payload: never) => void);
}

export function onScanLog(cb: (payload: LogPayload) => void): Unsubscribe {
  return subscribe("scan:log", cb as (payload: never) => void);
}

export function onScanFinished(
  cb: (payload: ProgressPayload) => void,
): Unsubscribe {
  return subscribe("scan:finished", cb as (payload: never) => void);
}

/**
 * Subscribes to `recheck:updated`. The frozen payload field is `linkId`
 * (RecheckUpdatedPayload); we map it to the row's `id` here — never rename
 * the frozen field itself (B29).
 */
export function onRecheckUpdated(
  cb: (update: RecheckRowUpdate) => void,
): Unsubscribe {
  const handler = (payload: RecheckUpdatedPayload) => {
    cb({
      id: payload.linkId, // explicit linkId → row id mapping (B29)
      status: payload.status,
      domainAvailability: payload.domainAvailability,
      httpCode: payload.httpCode,
      waybackFirstSeen: payload.waybackFirstSeen,
    });
  };
  return subscribe("recheck:updated", handler as (payload: never) => void);
}

/* ------------------------------------------------------------------ */
/* Browser helpers (quick actions)                                     */
/* ------------------------------------------------------------------ */

/** Opens a URL in the user's external browser (Wails BrowserOpenURL). */
export function openExternal(url: string): void {
  if (wailsReady() && typeof runtime()?.BrowserOpenURL === "function") {
    runtime().BrowserOpenURL(url);
    return;
  }
  if (typeof window !== "undefined") {
    window.open(url, "_blank", "noopener,noreferrer");
  }
}

/** Copies text to the clipboard; resolves false when unavailable. */
export async function copyText(text: string): Promise<boolean> {
  if (typeof window === "undefined" || !navigator?.clipboard) return false;
  try {
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    return false;
  }
}

/** True when running inside Wails (used for the dev-mode indicator). */
export function isWailsRuntime(): boolean {
  return wailsReady();
}