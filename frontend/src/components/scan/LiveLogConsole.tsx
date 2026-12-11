"use client";

/**
 * Collapsible live log console (docs/05 §3.4): shows `scan:log` events such as
 * "Found sitemap.xml (420 URLs)" or "RDAP Rate limit hit, backing off…".
 */
import { useEffect, useRef } from "react";
import { ChevronDownIcon, TerminalIcon } from "lucide-react";
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from "@/components/ui/collapsible";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import { ScrollArea } from "@/components/ui/scroll-area";
import { useScanStore } from "@/store/useScanStore";
import { formatTime } from "@/lib/format";
import { cn } from "@/lib/utils";

function levelVariant(level: string) {
  switch (level.toUpperCase()) {
    case "ERROR":
      return "dead" as const;
    case "WARN":
    case "WARNING":
      return "warning" as const;
    case "INFO":
      return "info" as const;
    default:
      return "secondary" as const;
  }
}

export function LiveLogConsole() {
  const logs = useScanStore((s) => s.logs);
  const open = useScanStore((s) => s.logOpen);
  const setOpen = useScanStore((s) => s.setLogOpen);
  const clearLogs = useScanStore((s) => s.clearLogs);
  const bottomRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (open) bottomRef.current?.scrollIntoView({ block: "nearest" });
  }, [logs.length, open]);

  const last = logs[logs.length - 1];

  return (
    <Collapsible
      open={open}
      onOpenChange={setOpen}
      className="shrink-0 border-t bg-card"
    >
      <div className="flex items-center gap-2 px-4 py-1.5">
        <CollapsibleTrigger asChild>
          <Button variant="ghost" size="sm">
            <TerminalIcon data-icon="inline-start" />
            Live Log
            <ChevronDownIcon
              data-icon="inline-end"
              className={cn("transition-transform", open && "rotate-180")}
            />
          </Button>
        </CollapsibleTrigger>
        <Badge variant="secondary" className="tabular-nums">
          {logs.length}
        </Badge>
        {last && !open && (
          <span className="min-w-0 flex-1 truncate text-xs text-muted-foreground">
            {last.message}
          </span>
        )}
        <Button
          variant="ghost"
          size="sm"
          className="ml-auto"
          disabled={logs.length === 0}
          onClick={clearLogs}
        >
          Clear
        </Button>
      </div>
      <CollapsibleContent>
        <ScrollArea className="h-48">
          <div className="flex flex-col gap-1 px-4 pb-3 font-mono text-xs">
            {logs.length === 0 ? (
              <p className="text-muted-foreground">
                Waiting for events… important crawl/check milestones appear
                here.
              </p>
            ) : (
              logs.map((entry, i) => (
                <div key={`${entry.time}-${i}`} className="flex items-start gap-2">
                  <span className="shrink-0 text-muted-foreground tabular-nums">
                    {formatTime(entry.time)}
                  </span>
                  <Badge variant={levelVariant(entry.level)}>
                    {entry.level}
                  </Badge>
                  <span className="min-w-0 break-words">{entry.message}</span>
                </div>
              ))
            )}
            <div ref={bottomRef} />
          </div>
        </ScrollArea>
      </CollapsibleContent>
    </Collapsible>
  );
}