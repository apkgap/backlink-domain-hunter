"use client";

/**
 * Wires the 4 Wails events (docs/03 §2) into the Zustand store.
 * Mount once, in the dashboard page. Subscriptions are cleaned up on unmount.
 */
import { useEffect } from "react";
import * as bridge from "@/lib/wails-bridge";
import { useScanStore } from "@/store/useScanStore";

export function useScanEvents() {
  useEffect(() => {
    const store = useScanStore.getState;
    const unsubscribers = [
      bridge.onScanProgress((p) => store().applyProgress(p)),
      bridge.onScanLog((l) => store().pushLog(l)),
      bridge.onScanFinished((p) => store().applyFinished(p)),
      bridge.onRecheckUpdated((u) => store().applyRecheckUpdate(u)),
    ];
    void store().init();
    return () => {
      for (const unsubscribe of unsubscribers) unsubscribe();
    };
  }, []);
}