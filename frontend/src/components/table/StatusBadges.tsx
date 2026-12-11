"use client";

/**
 * Status badges — colors follow the mandated token table in docs/05 §4.2:
 * available=green (AVAILABLE domain), active=normal (ACTIVE_200/REDIRECT),
 * broken=orange (BROKEN_404), blocked=purple (BLOCKED_WAF/SERVER_5XX/TIMEOUT —
 * inconclusive, never shown as dead), manual=MANUAL_CHECK, boilerplate=gray
 * (BOILERPLATE/UNKNOWN placement), dead=red (DEAD_DOMAIN). No raw palette.
 */
import { Badge } from "@/components/ui/badge";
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