"use client";

/**
 * Status badges — colors follow the mandated token table in docs/05 §4.2:
 * available=green (AVAILABLE domain), active=normal (ACTIVE_200/REDIRECT),
 * broken=orange (BROKEN_404), blocked=purple (BLOCKED_WAF/SERVER_5XX/TIMEOUT —
 * inconclusive, never shown as dead), manual=MANUAL_CHECK, boilerplate=gray
 * (BOILERPLATE/UNKNOWN placement), dead=red (DEAD_DOMAIN). No raw palette.
 */
import { Badge } from "@/components/ui/badge";
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "@/components/ui/tooltip";
import type {
  DomainAvailability,
  JobStatus,
  LinkPlacement,
  LinkStatus,
} from "@/lib/types";

type BadgeVariant = React.ComponentProps<typeof Badge>["variant"];

const LINK_STATUS_META: Record<
  LinkStatus,
  { label: string; variant: BadgeVariant }
> = {
  PENDING: { label: "Pending", variant: "pending" },
  ACTIVE_200: { label: "Active 200", variant: "active" },
  REDIRECT: { label: "Redirect", variant: "active" },
  BROKEN_404: { label: "Broken 404", variant: "broken" },
  BLOCKED_WAF: { label: "Blocked WAF", variant: "blocked" },
  SERVER_5XX: { label: "Server 5xx", variant: "blocked" },
  TIMEOUT: { label: "Timeout", variant: "blocked" },
  DEAD_DOMAIN: { label: "Dead Domain", variant: "dead" },
};

const AVAILABILITY_META: Record<
  DomainAvailability,
  { label: string; variant: BadgeVariant }
> = {
  UNCHECKED: { label: "Unchecked", variant: "pending" },
  TAKEN: { label: "Taken", variant: "boilerplate" },
  AVAILABLE: { label: "Available", variant: "available" },
  MANUAL_CHECK: { label: "Manual Check", variant: "manual" },
  ERROR: { label: "Error", variant: "dead" },
};

const PLACEMENT_META: Record<
  LinkPlacement,
  { label: string; variant: BadgeVariant }
> = {
  CONTENT: { label: "Content", variant: "info" },
  BOILERPLATE: { label: "Boilerplate", variant: "boilerplate" },
  UNKNOWN: { label: "Unknown", variant: "boilerplate" },
};

const JOB_STATUS_META: Record<
  JobStatus,
  { label: string; variant: BadgeVariant }
> = {
  PENDING: { label: "Pending", variant: "pending" },
  RUNNING: { label: "Running", variant: "info" },
  PAUSED: { label: "Paused", variant: "warning" },
  COMPLETED: { label: "Completed", variant: "available" },
  STOPPED: { label: "Stopped", variant: "boilerplate" },
  FAILED: { label: "Failed", variant: "dead" },
};

export function LinkStatusBadge({ status }: { status: LinkStatus }) {
  const meta = LINK_STATUS_META[status];
  return <Badge variant={meta.variant}>{meta.label}</Badge>;
}

export function AvailabilityBadge({
  availability,
}: {
  availability: DomainAvailability;
}) {
  const meta = AVAILABILITY_META[availability];
  return <Badge variant={meta.variant}>{meta.label}</Badge>;
}

export function PlacementBadge({ placement }: { placement: LinkPlacement }) {
  const meta = PLACEMENT_META[placement];
  return <Badge variant={meta.variant}>{meta.label}</Badge>;
}

export function JobStatusBadge({ status }: { status: JobStatus }) {
  const meta = JOB_STATUS_META[status];
  return <Badge variant={meta.variant}>{meta.label}</Badge>;
}

export function LinkTypeBadge({ linkType }: { linkType: string }) {
  return (
    <Badge variant={linkType === "nofollow" ? "outline" : "secondary"}>
      {linkType}
    </Badge>
  );
}

export function scoreBand(score: number): "strong" | "ok" | "weak" {
  if (score >= 70) return "strong";
  if (score >= 40) return "ok";
  return "weak";
}

const SCORE_BAND_VARIANT: Record<"strong" | "ok" | "weak", BadgeVariant> = {
  strong: "available",
  ok: "warning",
  weak: "dead",
};

export function ScoreBadge({
  score,
  reasons,
}: {
  score: number;
  reasons: string;
}) {
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <Badge
          variant={SCORE_BAND_VARIANT[scoreBand(score)]}
          className="tabular-nums"
          aria-label={`Domain score ${score} of 100`}
        >
          {score}
        </Badge>
      </TooltipTrigger>
      <TooltipContent className="max-w-80">
        {reasons || "No score reasons recorded."}
      </TooltipContent>
    </Tooltip>
  );
}

const FLAG_META: Record<
  string,
  { label: string; variant: BadgeVariant; description: string }
> = {
  parked: {
    label: "Parked",
    variant: "parked",
    description:
      "The page shows domain-parking / for-sale markers — not a live site.",
  },
  soft404: {
    label: "Soft 404",
    variant: "soft404",
    description:
      "Returns HTTP 200 but the title or body says the page was not found.",
  },
  hijack: {
    label: "Hijack",
    variant: "hijack",
    description:
      "The redirect chain ends at a different root's homepage or a parking page.",
  },
};

export function parseFlags(flags: string): string[] {
  return flags
    .split(",")
    .map((f) => f.trim())
    .filter((f) => f in FLAG_META);
}

export function hasParkedFlag(flags: string): boolean {
  return parseFlags(flags).includes("parked");
}

export function FlagsBadges({ flags }: { flags: string }) {
  const list = parseFlags(flags);
  if (list.length === 0) return null;
  return (
    <span className="inline-flex flex-wrap items-center gap-1">
      {list.map((flag) => {
        const meta = FLAG_META[flag];
        return (
          <Tooltip key={flag}>
            <TooltipTrigger asChild>
              <Badge variant={meta.variant}>{meta.label}</Badge>
            </TooltipTrigger>
            <TooltipContent>{meta.description}</TooltipContent>
          </Tooltip>
        );
      })}
    </span>
  );
}