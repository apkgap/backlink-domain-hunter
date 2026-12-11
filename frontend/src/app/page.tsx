"use client";

/**
 * Single dashboard page (docs/05 §2, docs/02 §3.2): NO dynamic route segments —
 * static export (`output: "export"`) cannot serve them. Job selection lives in
 * the Zustand store, not in the URL.
 */
import { SidebarInset, SidebarProvider } from "@/components/ui/sidebar";
import { SidebarJobs } from "@/components/layout/SidebarJobs";
import { TopActionBar } from "@/components/layout/TopActionBar";
import { NewScanModal } from "@/components/scan/NewScanModal";
import { ProgressBanner } from "@/components/scan/ProgressBanner";
import { StatsOverview } from "@/components/scan/StatsOverview";
import { LiveLogConsole } from "@/components/scan/LiveLogConsole";
import { LinksDataTable } from "@/components/table/LinksDataTable";
import { useScanEvents } from "@/hooks/use-scan-events";

export default function DashboardPage() {
  useScanEvents();

  return (
    <SidebarProvider className="h-svh overflow-hidden">
      <SidebarJobs />
      <SidebarInset className="overflow-hidden">
        <TopActionBar />
        <div className="flex flex-1 flex-col gap-4 overflow-y-auto p-4">
          <ProgressBanner />
          <StatsOverview />
          <LinksDataTable />
        </div>
        <LiveLogConsole />
      </SidebarInset>
      <NewScanModal />
    </SidebarProvider>
  );
}