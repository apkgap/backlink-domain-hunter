"use client";

/**
 * Links table (docs/05 §2 table/LinksDataTable + §3.2–3.4):
 * - Preset tabs: All Links / Available Domains / Broken 404 (In-Content) /
 *   Needs Manual Check. The last one sends `preset: "NEEDS_ATTENTION"` in a
 *   SINGLE QueryLinks call (never two merged calls — pagination would break).
 * - Server-side pagination: only the current page (50 or 100 rows) is held.
 * - Row selection drives Recheck Selected; EVERY row has quick actions that
 *   open the external browser (AVAILABLE / DEAD_DOMAIN stay badge-emphasized).
 */
import { useState, type MouseEvent, type ReactNode } from "react";
import {
  ArrowDownIcon,
  ArrowUpDownIcon,
  ArrowUpIcon,
  ChevronsLeftIcon,
  ChevronsRightIcon,
  CopyIcon,
  ExternalLinkIcon,
  GlobeIcon,
  HistoryIcon,
  InboxIcon,
  InfoIcon,
  StarIcon,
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
import { Input } from "@/components/ui/input";
import {
  Pagination,
  PaginationContent,
  PaginationEllipsis,
  PaginationItem,
  PaginationLink,
  PaginationNext,
  PaginationPrevious,
} from "@/components/ui/pagination";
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
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import { LinksFilterBar } from "@/components/table/LinksFilterBar";
import {
  AvailabilityBadge,
  FlagsBadges,
  LinkStatusBadge,
  LinkTypeBadge,
  PlacementBadge,
  ScoreBadge,
  hasParkedFlag,
} from "@/components/table/StatusBadges";
import type { OutboundLink } from "@/lib/types";
import {
  useScanStore,
  selectTotalPages,
  type PresetTab,
} from "@/store/useScanStore";
import { clampPage, paginationWindow } from "@/lib/pagination";
import { copyText, openExternal } from "@/lib/wails-bridge";
import {
  ahrefsCheckerUrl,
  registrarUrl,
  waybackUrl,
} from "@/lib/quick-actions";
import { formatDateTime } from "@/lib/format";
import { cn } from "@/lib/utils";

const COLUMNS = 11;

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

function DetailField({
  label,
  children,
}: {
  label: string;
  children: ReactNode;
}) {
  return (
    <div className="flex flex-col gap-1">
      <span className="text-xs font-medium text-muted-foreground">{label}</span>
      <div className="text-sm">{children}</div>
    </div>
  );
}

function LinkDetailDrawer({
  row,
  open,
  onOpenChange,
}: {
  row: OutboundLink;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent side="right">
        <SheetHeader>
          <SheetTitle>{row.targetRootDomain}</SheetTitle>
          <SheetDescription>
            Why they linked, plus link health details.
          </SheetDescription>
        </SheetHeader>
        <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto px-4 pb-4">
          <DetailField label="Context — why they linked">
            {row.contextText ? (
              <p className="whitespace-pre-wrap">{row.contextText}</p>
            ) : (
              <span className="text-muted-foreground">
                No surrounding text captured.
              </span>
            )}
          </DetailField>
          <DetailField label="Flags">
            {row.flags ? (
              <FlagsBadges flags={row.flags} />
            ) : (
              <span className="text-muted-foreground">None</span>
            )}
          </DetailField>
          <DetailField label="Domain score (0–100, not DR/DA)">
            <div className="flex flex-col items-start gap-1">
              <ScoreBadge score={row.score} reasons={row.scoreReasons} />
              {row.scoreReasons ? (
                <span className="break-all text-xs text-muted-foreground">
                  {row.scoreReasons}
                </span>
              ) : null}
            </div>
          </DetailField>
          <DetailField label="Anchor text">
            {row.anchorText || "—"}
          </DetailField>
          <DetailField label="Source URL">
            <span className="break-all">{row.sourceUrl}</span>
          </DetailField>
          <DetailField label="Target URL">
            <span className="break-all">{row.targetUrl}</span>
          </DetailField>
          {row.finalUrl ? (
            <DetailField label="Final URL">
              <span className="break-all">{row.finalUrl}</span>
            </DetailField>
          ) : null}
          <DetailField label="Status">
            <LinkStatusBadge status={row.status} />
          </DetailField>
          <DetailField label="Availability">
            <AvailabilityBadge availability={row.domainAvailability} />
          </DetailField>
        </div>
      </SheetContent>
    </Sheet>
  );
}

function QuickActions({
  row,
  onDetails,
}: {
  row: OutboundLink;
  onDetails: () => void;
}) {
  const domain = row.targetRootDomain;
  const watched = useScanStore((s) => s.watchlist.includes(domain));
  const toggleWatchlist = useScanStore((s) => s.toggleWatchlist);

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
            aria-label={
              watched
                ? `Remove ${domain} from watchlist`
                : `Add ${domain} to watchlist`
            }
            aria-pressed={watched}
            onClick={() => void toggleWatchlist(domain)}
          >
            <StarIcon className={cn(watched && "fill-current text-status-warning")} />
          </Button>
        </TooltipTrigger>
        <TooltipContent>
          {watched ? "Remove from watchlist" : "Add to watchlist"}
        </TooltipContent>
      </Tooltip>
      <Tooltip>
        <TooltipTrigger asChild>
          <Button
            variant="ghost"
            size="icon-xs"
            aria-label={`Details for ${domain}`}
            onClick={onDetails}
          >
            <InfoIcon />
          </Button>
        </TooltipTrigger>
        <TooltipContent>View context and link details</TooltipContent>
      </Tooltip>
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
        <TooltipContent>View archived history on the Wayback Machine</TooltipContent>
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
        <TooltipContent>Copy domain to clipboard</TooltipContent>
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
        <TooltipContent>
          Open Ahrefs backlink checker (copies domain first)
        </TooltipContent>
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
          {domain.endsWith(".th")
            ? "Check registration via THNIC whois"
            : "Check registration on Namecheap"}
        </TooltipContent>
      </Tooltip>
    </div>
  );
}

function LinkRow({ row }: { row: OutboundLink }) {
  const selectedIds = useScanStore((s) => s.selectedIds);
  const toggleRow = useScanStore((s) => s.toggleRow);
  const selected = selectedIds.includes(row.id);
  const [detailOpen, setDetailOpen] = useState(false);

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
          {row.contextText ? (
            <Tooltip>
              <TooltipTrigger asChild>
                <span className="truncate text-xs text-muted-foreground">
                  {row.contextText}
                </span>
              </TooltipTrigger>
              <TooltipContent className="max-w-80">
                {row.contextText}
              </TooltipContent>
            </Tooltip>
          ) : null}
        </div>
      </TableCell>
      <TableCell>
        <ScoreBadge score={row.score} reasons={row.scoreReasons} />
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
        <div className="flex flex-col items-start gap-1">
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
          <FlagsBadges flags={row.flags} />
        </div>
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
        <QuickActions row={row} onDetails={() => setDetailOpen(true)} />
      </TableCell>
      <LinkDetailDrawer
        row={row}
        open={detailOpen}
        onOpenChange={setDetailOpen}
      />
    </TableRow>
  );
}

function PageLink({
  target,
  disabled,
  label,
  active = false,
  children,
}: {
  target: number;
  disabled: boolean;
  label: string;
  active?: boolean;
  children: ReactNode;
}) {
  const setPage = useScanStore((s) => s.setPage);
  return (
    <PaginationLink
      href="#"
      size="icon-sm"
      isActive={active}
      aria-label={label}
      aria-disabled={disabled || undefined}
      tabIndex={disabled ? -1 : undefined}
      className={cn("tabular-nums", disabled && "pointer-events-none opacity-50")}
      onClick={(event: MouseEvent<HTMLAnchorElement>) => {
        event.preventDefault();
        if (!disabled) setPage(target);
      }}
    >
      {children}
    </PaginationLink>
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
  const excludeParked = useScanStore((s) => s.excludeParked);
  const dofollowOnly = useScanStore((s) => s.dofollowOnly);
  const onePerPage = useScanStore((s) => s.onePerPage);
  const watchlistOnly = useScanStore((s) => s.watchlistOnly);
  const watchlist = useScanStore((s) => s.watchlist);

  const totalPages = useScanStore(selectTotalPages);
  const [jumpValue, setJumpValue] = useState("");

  const items = links?.items ?? [];
  let visibleItems = excludeParked
    ? items.filter((row) => !hasParkedFlag(row.flags))
    : items;
  if (dofollowOnly) {
    visibleItems = visibleItems.filter((row) => row.linkType === "dofollow");
  }
  if (onePerPage) {
    const seenSources = new Set<string>();
    visibleItems = visibleItems.filter((row) => {
      if (seenSources.has(row.sourceUrl)) return false;
      seenSources.add(row.sourceUrl);
      return true;
    });
  }
  if (watchlistOnly) {
    visibleItems = visibleItems.filter((row) =>
      watchlist.includes(row.targetRootDomain),
    );
  }
  const totalCount = links?.totalCount ?? 0;
  const pageItems = paginationWindow(page, totalPages);
  const pageIds = visibleItems.map((row) => row.id);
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
                  <SortableHead label="Score" column="score" />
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
                ) : visibleItems.length === 0 ? (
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
                  visibleItems.map((row) => <LinkRow key={row.id} row={row} />)
                )}
              </TableBody>
            </Table>
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <span className="text-sm text-muted-foreground tabular-nums">
              Showing {rangeStart}–{rangeEnd} of {totalCount}
            </span>
            <div className="ml-auto flex flex-wrap items-center gap-2">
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
              {totalPages > 1 && (
                <>
                  <Separator orientation="vertical" className="h-6" />
                  <Pagination className="mx-0 w-auto justify-start">
                    <PaginationContent>
                      <PaginationItem>
                        <PageLink
                          target={1}
                          disabled={page <= 1}
                          label="Go to first page"
                        >
                          <ChevronsLeftIcon />
                        </PageLink>
                      </PaginationItem>
                      <PaginationItem>
                        <PaginationPrevious
                          href="#"
                          size="sm"
                          text="Prev"
                          aria-disabled={page <= 1 || undefined}
                          tabIndex={page <= 1 ? -1 : undefined}
                          className={cn(
                            page <= 1 && "pointer-events-none opacity-50",
                          )}
                          onClick={(event: MouseEvent<HTMLAnchorElement>) => {
                            event.preventDefault();
                            if (page > 1) setPage(page - 1);
                          }}
                        />
                      </PaginationItem>
                      {pageItems.map((item) =>
                        typeof item === "number" ? (
                          <PaginationItem key={item}>
                            <PageLink
                              target={item}
                              disabled={false}
                              active={item === page}
                              label={`Go to page ${item}`}
                            >
                              {item}
                            </PageLink>
                          </PaginationItem>
                        ) : (
                          <PaginationItem key={item}>
                            <PaginationEllipsis />
                          </PaginationItem>
                        ),
                      )}
                      <PaginationItem>
                        <PaginationNext
                          href="#"
                          size="sm"
                          text="Next"
                          aria-disabled={page >= totalPages || undefined}
                          tabIndex={page >= totalPages ? -1 : undefined}
                          className={cn(
                            page >= totalPages &&
                              "pointer-events-none opacity-50",
                          )}
                          onClick={(event: MouseEvent<HTMLAnchorElement>) => {
                            event.preventDefault();
                            if (page < totalPages) setPage(page + 1);
                          }}
                        />
                      </PaginationItem>
                      <PaginationItem>
                        <PageLink
                          target={totalPages}
                          disabled={page >= totalPages}
                          label="Go to last page"
                        >
                          <ChevronsRightIcon />
                        </PageLink>
                      </PaginationItem>
                    </PaginationContent>
                  </Pagination>
                  <Separator orientation="vertical" className="h-6" />
                  <form
                    noValidate
                    className="flex items-center gap-1.5"
                    onSubmit={(event) => {
                      event.preventDefault();
                      const parsed = Number(jumpValue);
                      if (jumpValue.trim() === "" || !Number.isFinite(parsed))
                        return;
                      setPage(clampPage(parsed, totalPages));
                      setJumpValue("");
                    }}
                  >
                    <label
                      htmlFor="jump-to-page"
                      className="text-sm text-muted-foreground"
                    >
                      Go to
                    </label>
                    <Input
                      id="jump-to-page"
                      type="number"
                      inputMode="numeric"
                      min={1}
                      max={totalPages}
                      placeholder={String(page)}
                      value={jumpValue}
                      onChange={(event) => setJumpValue(event.target.value)}
                      className="w-16"
                      aria-label={`Jump to page (1–${totalPages})`}
                    />
                    <Button type="submit" variant="outline" size="sm">
                      Go
                    </Button>
                  </form>
                </>
              )}
            </div>
          </div>
        </>
      )}
    </section>
  );
}