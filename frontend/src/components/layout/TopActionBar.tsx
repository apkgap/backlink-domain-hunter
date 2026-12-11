"use client";

/**
 * Top action bar (docs/05 §2 layout/TopActionBar): Pause/Resume/Stop for the
 * active job plus Export Excel / Export JSON / Export CSV.
 */
import {
  FileJsonIcon,
  FileSpreadsheetIcon,
  FileTextIcon,
  PauseIcon,
  PlayIcon,
  SquareIcon,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import { Separator } from "@/components/ui/separator";
import { Spinner } from "@/components/ui/spinner";
import { JobStatusBadge } from "@/components/table/StatusBadges";
import { selectActiveJob, useScanStore } from "@/store/useScanStore";

export function TopActionBar() {
  const job = useScanStore(selectActiveJob);
  const progress = useScanStore((s) => s.progress);
  const pauseActive = useScanStore((s) => s.pauseActive);
  const resumeActive = useScanStore((s) => s.resumeActive);
  const stopActive = useScanStore((s) => s.stopActive);
  const exportActive = useScanStore((s) => s.exportActive);
  const exporting = useScanStore((s) => s.exporting);
  const controlPending = useScanStore((s) => s.controlPending);

  const status = progress?.status ?? job?.status;
  const running = status === "RUNNING";
  const paused = status === "PAUSED";
  const pagesScanned = progress?.pagesScanned ?? job?.pagesScanned ?? 0;
  const pagesDiscovered =
    progress?.pagesDiscovered ?? job?.pagesDiscovered ?? 0;

  return (
    <header className="flex h-14 shrink-0 items-center gap-3 border-b px-4">
      <div className="flex min-w-0 flex-1 items-center gap-3">
        {job ? (
          <>
            <div className="flex min-w-0 flex-col gap-0.5">
              <span className="truncate text-sm font-medium">{job.name}</span>
              <span className="truncate text-xs text-muted-foreground">
                {pagesScanned}/{pagesDiscovered} pages scanned
              </span>
            </div>
            <JobStatusBadge status={job.status} />
          </>
        ) : (
          <span className="text-sm text-muted-foreground">
            No job selected — create a new scan to begin.
          </span>
        )}
      </div>
      <div className="flex items-center gap-2">
        {job && running && (
          <Button
            variant="outline"
            disabled={controlPending}
            onClick={() => void pauseActive()}
          >
            <PauseIcon data-icon="inline-start" />
            Pause
          </Button>
        )}
        {job && paused && (
          <Button
            variant="outline"
            disabled={controlPending}
            onClick={() => void resumeActive()}
          >
            <PlayIcon data-icon="inline-start" />
            Resume
          </Button>
        )}
        {job && (running || paused) && (
          <Button
            variant="destructive"
            disabled={controlPending}
            onClick={() => void stopActive()}
          >
            <SquareIcon data-icon="inline-start" />
            Stop
          </Button>
        )}
        <Separator orientation="vertical" className="h-6" />
        <Button
          variant="outline"
          disabled={!job || exporting !== null}
          onClick={() => void exportActive("excel")}
        >
          {exporting === "excel" ? (
            <Spinner data-icon="inline-start" />
          ) : (
            <FileSpreadsheetIcon data-icon="inline-start" />
          )}
          Export Excel
        </Button>
        <Button
          variant="outline"
          disabled={!job || exporting !== null}
          onClick={() => void exportActive("json")}
        >
          {exporting === "json" ? (
            <Spinner data-icon="inline-start" />
          ) : (
            <FileJsonIcon data-icon="inline-start" />
          )}
          Export JSON
        </Button>
        <Button
          variant="outline"
          disabled={!job || exporting !== null}
          onClick={() => void exportActive("csv")}
        >
          {exporting === "csv" ? (
            <Spinner data-icon="inline-start" />
          ) : (
            <FileTextIcon data-icon="inline-start" />
          )}
          Export CSV
        </Button>
      </div>
    </header>
  );
}