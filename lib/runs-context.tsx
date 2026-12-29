"use client";
import { createContext, useCallback, useContext, useEffect, useState } from "react";
import * as api from "./api";
import type { Issue, Run } from "./types";

type Value = {
  runs: Run[]; // newest first
  hasLogin: boolean | null; // null until we know
  start: (issue: Issue, detail: string) => Promise<void>;
  change: (id: string, action: api.RunAction) => Promise<void>;
};

const RunsContext = createContext<Value | null>(null);

/** Runs are kept apart from issues, because issues are replaced every time GitHub is asked again. */
export function RunsProvider({ children }: { children: React.ReactNode }) {
  const [runs, setRuns] = useState<Run[]>([]);
  const [hasLogin, setHasLogin] = useState<boolean | null>(null);

  const refresh = useCallback(async () => {
    try {
      const data = await api.fetchRuns();
      setRuns(data.runs);
      setHasLogin(data.hasLogin);
    } catch {
      // Keep what is on screen. The next check tries again.
    }
  }, []);

  // Ask often while the agent works, and rarely when it does not.
  const working = runs.some((r) => r.status === "running");
  useEffect(() => {
    void refresh();
    const timer = setInterval(() => void refresh(), working ? 1500 : 15_000);
    return () => clearInterval(timer);
  }, [refresh, working]);

  const value: Value = {
    runs,
    hasLogin,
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
