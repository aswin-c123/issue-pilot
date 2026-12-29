"use client";
import { createContext, useCallback, useContext, useEffect, useState } from "react";
import * as api from "./api";
import { isActive } from "./run-steps";
import type { Issue, Run } from "./types";

type Value = {
  runs: Run[]; // newest first
  loaded: boolean;
  start: (issue: Issue, detail: string) => Promise<void>;
  change: (id: string, action: api.RunAction) => Promise<void>;
};

const RunsContext = createContext<Value | null>(null);

/** Runs are kept apart from issues, because issues are replaced every time GitHub is asked again. */
export function RunsProvider({ children }: { children: React.ReactNode }) {
  const [runs, setRuns] = useState<Run[]>([]);
  const [loaded, setLoaded] = useState(false);

  const refresh = useCallback(async () => {
    try {
      setRuns((await api.fetchRuns()).runs);
      setLoaded(true);
    } catch {
      // Keep what is on screen. The next check tries again.
    }
  }, []);

  // Ask often while the agent works, and less often when it does not. Automatic runs can start at any time.
  const working = runs.some(isActive);
  useEffect(() => {
    void refresh();
    const timer = setInterval(() => { if (!document.hidden) void refresh(); }, working ? 2000 : 10_000);
    return () => clearInterval(timer);
  }, [refresh, working]);

  const value: Value = {
    runs,
    loaded,
    start: async (issue, detail) => { await api.startRun(issue, detail); await refresh(); },
    change: async (id, action) => {
      try {
        await api.changeRun(id, action);
      } finally {
        await refresh(); // also after an error, because part of the work may be done
      }
    },
  };
  return <RunsContext value={value}>{children}</RunsContext>;
}

export function useRuns() {
  const value = useContext(RunsContext);
  if (!value) throw new Error("useRuns must be used inside RunsProvider");
  return value;
}

/** The newest run of each issue. */
export const latestRuns = (runs: Run[]) => runs.filter((run, index) => runs.findIndex((r) => r.issueId === run.issueId) === index);
