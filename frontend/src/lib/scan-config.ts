/**
 * ScanConfig defaults and form helpers. Defaults are the frozen contract
 * values (docs/03 §1, docs/00 B16, amendments D/F): MaxPagesPerSite=100,
 * MinDelayMs=800, MaxDelayMs=2500, JSRenderWaitMs=2000, CheckWorkers=10,
 * CrawlWorkers Fast=5/JS=2, Mode=HYBRID.
 */
import type { CrawlMode, ScanConfig } from "./types";

export const DEFAULT_SCAN_CONFIG: ScanConfig = {
  seedUrls: [],
  mode: "HYBRID",
  maxPagesPerSite: 100,
  crawlWorkers: 5,
  checkWorkers: 10,
  minDelayMs: 800,
  maxDelayMs: 2500,
  jsRenderWaitMs: 2000,
  autoScroll: true,
  useSitemap: true,
  checkHttpStatus: true,
  checkWhois: true,
  checkWayback: true,
  excludeSocial: true,
  customIgnoreHosts: [],
};

/** One URL per line; keeps only http(s) URLs, trims and dedupes. */
export function parseSeedUrls(text: string): string[] {
  const seen = new Set<string>();
  for (const raw of text.split(/\r?\n/)) {
    const line = raw.trim();
    if (!line) continue;
    if (!/^https?:\/\//i.test(line)) continue;
    seen.add(line);
  }
  return [...seen];
}

/** Hosts separated by newlines or commas; lowercased, deduped. */
export function parseIgnoreHosts(text: string): string[] {
  const seen = new Set<string>();
  for (const raw of text.split(/[\r\n,]+/)) {
    const line = raw.trim().toLowerCase();
    if (line) seen.add(line);
  }
  return [...seen];
}

export function defaultCrawlWorkers(mode: CrawlMode): number {
  return mode === "JS_RENDER" ? 2 : 5;
}