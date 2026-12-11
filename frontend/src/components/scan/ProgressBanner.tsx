"use client";

/**
 * Real-time progress banner (docs/05 §2 scan/ProgressBanner): stage, current
 * URL, page progress bar. Values come from throttled `scan:progress` events.
 */
import { Badge } from "@/components/ui/badge";
import { Progress } from "@/components/ui/progress";
import { selectActiveJob, useScanStore } from "@/store/useScanStore";

const STAGE_LABEL: Record<string, string> = {
  DISCOVERY: "Discovery",
  CRAWLING: "Crawling",
  CHECKING: "Checking links",
  DONE: "Done",
};

export function ProgressBanner() {
  const job = useScanStore(selectActiveJob);
  const progress = useScanStore((s) => s.progress);

  const status = progress?.status ?? job?.status;
  if (!job || (status !== "RUNNING" && status !== "PAUSED")) return null;

  const pagesScanned = progress?.pagesScanned ?? job.pagesScanned;
  const pagesDiscovered = progress?.pagesDiscovered ?? job.pagesDiscovered;
  const pct =
    pagesDiscovered > 0
      ? Math.min(100, Math.round((pagesScanned / pagesDiscovered) * 100))
      : 0;
  const stage = progress?.stage ?? "CRAWLING";
  const paused = status === "PAUSED";

  return (
    <section
      aria-label="Scan progress"
      className="flex flex-col gap-2 rounded-lg border bg-card px-4 py-3"
    >
      <div className="flex items-center gap-2">
        <Badge variant={paused ? "warning" : "info"}>
          {paused ? "Paused" : (STAGE_LABEL[stage] ?? stage)}
        </Badge>
        <span className="min-w-0 flex-1 truncate text-sm text-muted-foreground">
          {progress?.currentUrl || progress?.message || job.name}
        </span>
        <span className="shrink-0 text-xs text-muted-foreground tabular-nums">
          {pagesScanned}/{pagesDiscovered} pages · queue{" "}
          {progress?.queueRemaining ?? 0}
        </span>
      </div>
      <Progress value={pct} aria-label="Pages scanned" />
    </section>
  );
}