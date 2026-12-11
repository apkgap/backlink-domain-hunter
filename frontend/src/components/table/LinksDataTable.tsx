"use client";

/**
 * Links table (docs/05 §2 table/LinksDataTable + §3.2–3.4):
 * - Preset tabs: All Links / Available Domains / Broken 404 (In-Content) /
 *   Needs Manual Check. The last one sends `preset: "NEEDS_ATTENTION"` in a
 *   SINGLE QueryLinks call (never two merged calls — pagination would break).
 * - Server-side pagination: only the current page (50 or 100 rows) is held.
 * - Row selection drives Recheck Selected; quick actions for
 *   AVAILABLE / DEAD_DOMAIN rows open the external browser.
 */
import {
  ArrowDownIcon,
  ArrowUpDownIcon,
  ArrowUpIcon,
  ChevronLeftIcon,
  ChevronRightIcon,
  CopyIcon,
  ExternalLinkIcon,
  GlobeIcon,
  HistoryIcon,
  InboxIcon,
} from "lucide-react";
import { toast } from "sonner";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Checkbox } from "@/components/ui/checkbox";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import { Skeleton } from "@/components/ui/skeleton";
import { Separator } from "@/components/ui/separator";
import {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "@/components/ui/tooltip";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { LinksFilterBar } from "@/components/table/LinksFilterBar";
import {
  AvailabilityBadge,
  LinkStatusBadge,
  LinkTypeBadge,
  PlacementBadge,
} from "@/components/table/StatusBadges";
import type { OutboundLink } from "@/lib/types";
import {
  useScanStore,
  type PresetTab,
} from "@/store/useScanStore";
import { copyText, openExternal } from "@/lib/wails-bridge";
import {
  ahrefsCheckerUrl,
  registrarUrl,
  waybackUrl,
} from "@/lib/quick-actions";
import { formatDateTime } from "@/lib/format";
import { cn } from "@/lib/utils";

const COLUMNS = 10;

function SortableHead({
  label,
  column,
  className,
}: {
  label: string;
  column: string;
  className?: string;
}) {
  const sortBy = useScanStore((s) => s.sortBy);
  const sortDir = useScanStore((s) => s.sortDir);
  const toggleSort = useScanStore((s) => s.toggleSort);
  const active = sortBy === column;
  return (
    <TableHead className={className}>
      <Button
        variant="ghost"
        size="sm"
        className="-ml-2"
        onClick={() => toggleSort(column)}
      >
        {label}
        {active ? (
          sortDir === "asc" ? (
            <ArrowUpIcon data-icon="inline-end" />
          ) : (
            <ArrowDownIcon data-icon="inline-end" />
          )
        ) : (
          <ArrowUpDownIcon data-icon="inline-end" />
        )}
      </Button>
    </TableHead>
  );
}

function QuickActions({ row }: { row: OutboundLink }) {
  const domain = row.targetRootDomain;

  async function copyDomain() {
    const ok = await copyText(domain);
    if (ok) toast.success(`Copied ${domain}`);
    else toast.error("Clipboard unavailable");
  }

  async function openAhrefs() {
    const ok = await copyText(domain);
    openExternal(ahrefsCheckerUrl());
    toast.info(
      ok
        ? `${domain} copied — paste it into the Ahrefs checker`
        : "Opened Ahrefs checker (clipboard unavailable)",
    );
  }

  return (
    <div className="flex items-center justify-end gap-0.5">
      <Tooltip>
        <TooltipTrigger asChild>
          <Button
            variant="ghost"
            size="icon-xs"
            aria-label={`Wayback history for ${domain}`}
            onClick={() => openExternal(waybackUrl(domain))}
          >
            <HistoryIcon />
          </Button>
        </TooltipTrigger>
        <TooltipContent>Wayback history</TooltipContent>
      </Tooltip>
      <Tooltip>
        <TooltipTrigger asChild>
          <Button
            variant="ghost"
            size="icon-xs"
            aria-label={`Copy domain ${domain}`}
            onClick={() => void copyDomain()}
          >
            <CopyIcon />
          </Button>
        </TooltipTrigger>
        <TooltipContent>Copy domain</TooltipContent>
      </Tooltip>
      <Tooltip>
        <TooltipTrigger asChild>
          <Button
            variant="ghost"
            size="icon-xs"
            aria-label={`Ahrefs backlink checker for ${domain}`}
            onClick={() => void openAhrefs()}
          >
            <ExternalLinkIcon />
          </Button>
        </TooltipTrigger>
        <TooltipContent>Ahrefs checker (copies domain)</TooltipContent>
      </Tooltip>
      <Tooltip>
        <TooltipTrigger asChild>
          <Button
            variant="ghost"
            size="icon-xs"
            aria-label={`Registrar check for ${domain}`}
            onClick={() => openExternal(registrarUrl(domain))}
          >
            <GlobeIcon />
          </Button>
        </TooltipTrigger>
        <TooltipContent>
          {domain.endsWith(".th") ? "THNIC whois" : "Namecheap registrar"}
        </TooltipContent>
      </Tooltip>
    </div>
  );
}

function LinkRow({ row }: { row: OutboundLink }) {
  const selectedIds = useScanStore((s) => s.selectedIds);
  const toggleRow = useScanStore((s) => s.toggleRow);
  const selected = selectedIds.includes(row.id);
  const huntTarget =
    row.domainAvailability === "AVAILABLE" || row.status === "DEAD_DOMAIN";

  return (
    <TableRow data-state={selected ? "selected" : undefined}>
      <TableCell>
        <Checkbox
          checked={selected}
          onCheckedChange={() => toggleRow(row.id)}
          aria-label={`Select link to ${row.targetRootDomain}`}
        />
      </TableCell>
      <TableCell className="max-w-64">
        <div className="flex min-w-0 flex-col gap-0.5">
          <span className="truncate text-sm font-medium">
            {row.targetRootDomain}
          </span>
          <span className="truncate text-xs text-muted-foreground" title={row.targetUrl}>
            {row.anchorText ? `“${row.anchorText}”` : row.targetUrl}
          </span>
        </div>
      </TableCell>
      <TableCell className="max-w-64">
        <div className="flex min-w-0 flex-col gap-0.5">
          <span className="truncate text-xs" title={row.sourceUrl}>
            {row.sourceUrl}
          </span>
          <span className="truncate text-xs text-muted-foreground">
            {formatDateTime(row.scannedAt)}
          </span>
        </div>
      </TableCell>
      <TableCell>
        <PlacementBadge placement={row.placement} />
      </TableCell>
      <TableCell>
        <span title={row.rel}>
          <LinkTypeBadge linkType={row.linkType} />
        </span>
      </TableCell>
      <TableCell className="tabular-nums">
        {row.httpCode > 0 ? row.httpCode : "—"}
      </TableCell>
      <TableCell>
        {row.errorMessage ? (
          <Tooltip>
            <TooltipTrigger asChild>
              <span className="inline-flex">
                <LinkStatusBadge status={row.status} />
              </span>
            </TooltipTrigger>
            <TooltipContent>{row.errorMessage}</TooltipContent>
          </Tooltip>
        ) : (
          <LinkStatusBadge status={row.status} />
        )}
      </TableCell>
      <TableCell>
        <AvailabilityBadge availability={row.domainAvailability} />
      </TableCell>
      <TableCell>
        {row.waybackFirstSeen ? (
          <Tooltip>
            <TooltipTrigger asChild>
              <span className="flex flex-col gap-0.5 text-xs tabular-nums">
                <span>{row.waybackFirstSeen}</span>
                <span className="text-muted-foreground">
                  {row.waybackSnapshots} mo
                </span>
              </span>
            </TooltipTrigger>
            <TooltipContent>
              First seen {row.waybackFirstSeen} · {row.waybackSnapshots} months
              with a snapshot (max 100)
            </TooltipContent>
          </Tooltip>
        ) : (
          <span className="text-muted-foreground">—</span>
        )}
      </TableCell>
      <TableCell>
        {huntTarget ? (
          <QuickActions row={row} />
        ) : (
          <span className="block text-right text-xs text-muted-foreground">
            —
          </span>
        )}
      </TableCell>
    </TableRow>
  );
}

function SkeletonRows() {
  return (
    <>
      {Array.from({ length: 8 }).map((_, i) => (
        <TableRow key={i}>
          {Array.from({ length: COLUMNS }).map((__, j) => (
            <TableCell key={j}>
              <Skeleton className={cn(j === 0 ? "size-4" : "h-4 w-full")} />
            </TableCell>
          ))}
        </TableRow>
      ))}
    </>
  );
}

export function LinksDataTable() {
  // Primitive selectors only: progress events fire 4×/s and must not
  // re-render the whole table unless a number it shows actually changed.
  const hasJob = useScanStore(
    (s) => s.activeJobId != null && s.jobs.some((j) => j.id === s.activeJobId),
  );
  const availableCount = useScanStore((s) => {
    const job = s.jobs.find((j) => j.id === s.activeJobId);
    const live =
      s.progress && s.progress.jobId === s.activeJobId ? s.progress : null;
    return live?.availableCount ?? job?.availableCount ?? 0;
  });
  const links = useScanStore((s) => s.links);
  const linksLoading = useScanStore((s) => s.linksLoading);
  const presetTab = useScanStore((s) => s.presetTab);
  const setPresetTab = useScanStore((s) => s.setPresetTab);
  const page = useScanStore((s) => s.page);
  const pageSize = useScanStore((s) => s.pageSize);
  const setPage = useScanStore((s) => s.setPage);
  const setPageSize = useScanStore((s) => s.setPageSize);
  const selectedIds = useScanStore((s) => s.selectedIds);
  const setPageRowsSelected = useScanStore((s) => s.setPageRowsSelected);
  const resetFilters = useScanStore((s) => s.resetFilters);
  const setNewScanOpen = useScanStore((s) => s.setNewScanOpen);

  const items = links?.items ?? [];
  const totalCount = links?.totalCount ?? 0;
  const totalPages = Math.max(1, Math.ceil(totalCount / pageSize));
  const pageIds = items.map((row) => row.id);
  const allPageSelected =
    pageIds.length > 0 && pageIds.every((id) => selectedIds.includes(id));
  const somePageSelected =
    !allPageSelected && pageIds.some((id) => selectedIds.includes(id));
  const rangeStart = totalCount === 0 ? 0 : (page - 1) * pageSize + 1;
  const rangeEnd = Math.min(totalCount, page * pageSize);

  return (
    <section aria-label="Outbound links" className="flex flex-col gap-3">
      <Tabs
        value={presetTab}
        onValueChange={(value) => setPresetTab(value as PresetTab)}
      >
        <TabsList>
          <TabsTrigger value="all">All Links</TabsTrigger>
          <TabsTrigger value="available">
            Available Domains
            <Badge variant="available" className="tabular-nums">
              {availableCount}
            </Badge>
          </TabsTrigger>
          <TabsTrigger value="broken404">Broken 404 (In-Content)</TabsTrigger>
          <TabsTrigger value="needsAttention">Needs Manual Check</TabsTrigger>
        </TabsList>
      </Tabs>

      <LinksFilterBar />

      {!hasJob ? (
        <Empty>
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <InboxIcon />
            </EmptyMedia>
            <EmptyTitle>No job selected</EmptyTitle>
            <EmptyDescription>
              Pick a job from the sidebar or start a new scan to see outbound
              links.
            </EmptyDescription>
          </EmptyHeader>
          <EmptyContent>
            <Button onClick={() => setNewScanOpen(true)}>New Scan</Button>
          </EmptyContent>
        </Empty>
      ) : (
        <>
          <div
            className="overflow-x-auto rounded-lg border"
            aria-busy={linksLoading}
          >
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead className="w-8">
                    <Checkbox
                      checked={
                        allPageSelected
                          ? true
                          : somePageSelected
                            ? "indeterminate"
                            : false
                      }
                      onCheckedChange={(checked) =>
                        setPageRowsSelected(pageIds, checked === true)
                      }
                      aria-label="Select all rows on this page"
                      disabled={pageIds.length === 0}
                    />
                  </TableHead>
                  <SortableHead label="Target" column="target_root_domain" />
                  <SortableHead label="Source" column="scanned_at" />
                  <TableHead>Placement</TableHead>
                  <TableHead>Type</TableHead>
                  <TableHead>HTTP</TableHead>
                  <SortableHead label="Status" column="status" />
                  <TableHead>Availability</TableHead>
                  <TableHead>Wayback</TableHead>
                  <TableHead className="text-right">Actions</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {links == null && linksLoading ? (
                  <SkeletonRows />
                ) : items.length === 0 ? (
                  <TableRow>
                    <TableCell colSpan={COLUMNS}>
                      <Empty>
                        <EmptyHeader>
                          <EmptyMedia variant="icon">
                            <InboxIcon />
                          </EmptyMedia>
                          <EmptyTitle>No links match</EmptyTitle>
                          <EmptyDescription>
                            {linksLoading
                              ? "Loading…"
                              : "Try another preset tab or clear the filters."}
                          </EmptyDescription>
                        </EmptyHeader>
                        <EmptyContent>
                          <Button variant="outline" onClick={resetFilters}>
                            Clear filters
                          </Button>
                        </EmptyContent>
                      </Empty>
                    </TableCell>
                  </TableRow>
                ) : (
                  items.map((row) => <LinkRow key={row.id} row={row} />)
                )}
              </TableBody>
            </Table>
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <span className="text-sm text-muted-foreground tabular-nums">
              Showing {rangeStart}–{rangeEnd} of {totalCount}
            </span>
            <div className="ml-auto flex items-center gap-2">
              <span className="text-sm text-muted-foreground">Rows</span>
              <ToggleGroup
                type="single"
                size="sm"
                variant="outline"
                value={String(pageSize)}
                onValueChange={(value) => {
                  if (value) setPageSize(Number(value));
                }}
                aria-label="Rows per page"
              >
                <ToggleGroupItem value="50">50</ToggleGroupItem>
                <ToggleGroupItem value="100">100</ToggleGroupItem>
              </ToggleGroup>
              <Separator orientation="vertical" className="h-6" />
              <Button
                variant="outline"
                size="sm"
                disabled={page <= 1 || linksLoading}
                onClick={() => setPage(page - 1)}
              >
                <ChevronLeftIcon data-icon="inline-start" />
                Prev
              </Button>
              <span className="text-sm tabular-nums">
                Page {page} / {totalPages}
              </span>
              <Button
                variant="outline"
                size="sm"
                disabled={page >= totalPages || linksLoading}
                onClick={() => setPage(page + 1)}
              >
                Next
                <ChevronRightIcon data-icon="inline-end" />
              </Button>
            </div>
          </div>
        </>
      )}
    </section>
  );
}