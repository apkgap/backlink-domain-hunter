"use client";

/**
 * Sidebar (docs/05 §2 layout/SidebarJobs): job history, new-scan button,
 * delete job, and the Browser Health indicator (docs/05 §3.4).
 */
import { useEffect, useState } from "react";
import { InboxIcon, PlusIcon, Trash2Icon } from "lucide-react";
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarMenu,
  SidebarMenuAction,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarMenuSkeleton,
  SidebarSeparator,
} from "@/components/ui/sidebar";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import { JobStatusBadge } from "@/components/table/StatusBadges";
import { useScanStore } from "@/store/useScanStore";
import { isWailsRuntime } from "@/lib/wails-bridge";
import { formatDateTime } from "@/lib/format";
import { cn } from "@/lib/utils";

function BrowserHealth() {
  const browserHealth = useScanStore((s) => s.browserHealth);
  const ok = browserHealth?.status === "ok";
  const browserName = browserHealth?.browser || "Browser";
  const path = browserHealth?.path ?? "";
  return (
    <div className="flex flex-col gap-1 px-2 py-1.5">
      <div className="flex items-center gap-2">
        <span
          aria-hidden
          className={cn(
            "size-2 shrink-0 rounded-full",
            ok ? "bg-status-available" : "bg-status-dead",
          )}
        />
        <span className="truncate text-xs font-medium">
          {browserHealth == null
            ? "Checking browser…"
            : ok
              ? `${browserName} detected`
              : "Chrome/Edge not found"}
        </span>
      </div>
      <p className="truncate text-xs text-muted-foreground" title={path}>
        {browserHealth == null
          ? "JS_RENDER status unknown"
          : ok
            ? path
            : "JS_RENDER mode unavailable"}
      </p>
    </div>
  );
}

export function SidebarJobs() {
  const jobs = useScanStore((s) => s.jobs);
  const jobsLoading = useScanStore((s) => s.jobsLoading);
  const activeJobId = useScanStore((s) => s.activeJobId);
  const selectJob = useScanStore((s) => s.selectJob);
  const deleteJob = useScanStore((s) => s.deleteJob);
  const setNewScanOpen = useScanStore((s) => s.setNewScanOpen);

  // Mock-mode badge is decided after mount to avoid a hydration mismatch
  // (window.go exists only inside Wails).
  const [mockMode, setMockMode] = useState(false);
  useEffect(() => {
    setMockMode(!isWailsRuntime());
  }, []);

  return (
    <Sidebar collapsible="none">
      <SidebarHeader>
        <div className="flex flex-col gap-0.5 px-2 py-1.5">
          <span className="font-heading text-sm font-semibold">
            Backlink Domain Hunter
          </span>
          <span className="text-xs text-muted-foreground">
            Outbound links · 404s · expired domains
          </span>
        </div>
        <Button onClick={() => setNewScanOpen(true)}>
          <PlusIcon data-icon="inline-start" />
          New Scan
        </Button>
      </SidebarHeader>
      <SidebarSeparator />
      <SidebarContent>
        <SidebarGroup>
          <SidebarGroupLabel>Scan Jobs</SidebarGroupLabel>
          <SidebarGroupContent>
            {jobsLoading && jobs.length === 0 ? (
              <SidebarMenu>
                {Array.from({ length: 3 }).map((_, i) => (
                  <SidebarMenuItem key={i}>
                    <SidebarMenuSkeleton showIcon />
                  </SidebarMenuItem>
                ))}
              </SidebarMenu>
            ) : jobs.length === 0 ? (
              <Empty>
                <EmptyHeader>
                  <EmptyMedia variant="icon">
                    <InboxIcon />
                  </EmptyMedia>
                  <EmptyTitle>No jobs yet</EmptyTitle>
                  <EmptyDescription>
                    Start a scan to hunt backlinks and expired domains.
                  </EmptyDescription>
                </EmptyHeader>
              </Empty>
            ) : (
              <SidebarMenu>
                {jobs.map((job) => (
                  <SidebarMenuItem key={job.id}>
                    <SidebarMenuButton
                      isActive={job.id === activeJobId}
                      onClick={() => selectJob(job.id)}
                      className="h-auto py-2"
                    >
                      <div className="flex min-w-0 flex-1 flex-col gap-1">
                        <span className="truncate text-sm">{job.name}</span>
                        <span className="flex items-center gap-2">
                          <JobStatusBadge status={job.status} />
                          <span className="truncate text-xs text-muted-foreground">
                            {formatDateTime(job.createdAt)}
                          </span>
                        </span>
                      </div>
                    </SidebarMenuButton>
                    <AlertDialog>
                      <AlertDialogTrigger asChild>
                        <SidebarMenuAction
                          showOnHover
                          aria-label={`Delete job ${job.name}`}
                        >
                          <Trash2Icon />
                        </SidebarMenuAction>
                      </AlertDialogTrigger>
                      <AlertDialogContent>
                        <AlertDialogHeader>
                          <AlertDialogTitle>Delete this job?</AlertDialogTitle>
                          <AlertDialogDescription>
                            “{job.name}” and all of its outbound links will be
                            permanently removed from the database.
                          </AlertDialogDescription>
                        </AlertDialogHeader>
                        <AlertDialogFooter>
                          <AlertDialogCancel>Cancel</AlertDialogCancel>
                          <AlertDialogAction
                            variant="destructive"
                            onClick={() => void deleteJob(job.id)}
                          >
                            Delete
                          </AlertDialogAction>
                        </AlertDialogFooter>
                      </AlertDialogContent>
                    </AlertDialog>
                  </SidebarMenuItem>
                ))}
              </SidebarMenu>
            )}
          </SidebarGroupContent>
        </SidebarGroup>
      </SidebarContent>
      <SidebarFooter>
        <SidebarSeparator />
        <BrowserHealth />
        {mockMode && (
          <Badge variant="outline" className="mx-2 mb-1 w-fit">
            Browser mock mode
          </Badge>
        )}
      </SidebarFooter>
    </Sidebar>
  );
}