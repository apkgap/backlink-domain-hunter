"use client";

/**
 * Stats overview (docs/05 §2 scan/StatsOverview): 4 summary cards —
 * Total Outbound, Broken 404, Dead Domains, Available Domains.
 * Live values come from `scan:progress`; otherwise from the job row.
 */
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { selectActiveJob, useScanStore } from "@/store/useScanStore";

export function StatsOverview() {
  const job = useScanStore(selectActiveJob);
  const progress = useScanStore((s) => s.progress);

  const live = progress && job && progress.jobId === job.id ? progress : null;
  const totalOutbound = live?.totalOutbound ?? job?.totalOutbound ?? 0;
  const broken404 = live?.broken404Count ?? job?.broken404Count ?? 0;
  const deadDomains = live?.deadDomainCount ?? job?.deadDomainCount ?? 0;
  const available = live?.availableCount ?? job?.availableCount ?? 0;

  const stats = [
    {
      label: "Total Outbound",
      value: totalOutbound,
      hint: "external links found so far",
    },
    {
      label: "Broken 404",
      value: broken404,
      hint: "pages gone, domain still alive",
    },
    {
      label: "Dead Domains",
      value: deadDomains,
      hint: "DNS failed after 2 retries",
    },
    {
      label: "Available Domains",
      value: available,
      hint: "confirmed by RDAP / WHOIS",
    },
  ];

  return (
    <div className="grid grid-cols-2 gap-4 xl:grid-cols-4">
      {stats.map((stat) => (
        <Card key={stat.label} size="sm">
          <CardHeader>
            <CardDescription>{stat.label}</CardDescription>
            <CardTitle className="tabular-nums">{stat.value}</CardTitle>
          </CardHeader>
          <CardContent>
            <p className="text-xs text-muted-foreground">{stat.hint}</p>
          </CardContent>
        </Card>
      ))}
    </div>
  );
}