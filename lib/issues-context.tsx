"use client";
import { createContext, useCallback, useContext, useEffect, useReducer, useRef } from "react";
import * as api from "./api";
import { initialState, issuesReducer, type State } from "./issues-reducer";
import type { Issue, NewIssue } from "./types";

type Value = State & {
  select: (id: string | null) => void;
  refresh: () => Promise<void>;
  create: (issue: NewIssue) => Promise<void>;
  setOpen: (issue: Issue, open: boolean) => Promise<void>;
};

const IssuesContext = createContext<Value | null>(null);

/** Holds the issues above all pages, so they survive moving between pages. */
export function IssuesProvider({ children }: { children: React.ReactNode }) {
  const [state, dispatch] = useReducer(issuesReducer, initialState);
  const latest = useRef(0); // number of the newest request; answers to older ones are ignored

  const refresh = useCallback(async () => {
    const id = ++latest.current;
    dispatch({ type: "loading" });
    try {
      const data = await api.fetchIssues();
      if (id === latest.current) dispatch({ type: "loaded", ...data, at: Date.now() });
    } catch (e) {
      if (id === latest.current) dispatch({ type: "failed", error: api.errorMessage(e) });
    }
  }, []);

  // Load at the start, then every minute, and when you come back to this tab.
  useEffect(() => {
    void refresh();
    const check = () => { if (!document.hidden) void refresh(); };
    const timer = setInterval(check, 60_000);
    document.addEventListener("visibilitychange", check);
    return () => {
      clearInterval(timer);
      document.removeEventListener("visibilitychange", check);
    };
  }, [refresh]);

  function saved(issue: Issue) {
    latest.current++; // a list requested before this change would be out of date
    dispatch({ type: "saved", issue });
  }

  const value: Value = {
    ...state,
    refresh,
    select: (id) => dispatch({ type: "select", id }),
    create: async (issue) => saved(await api.createIssue(issue)),
    setOpen: async (issue, open) => saved(await api.setIssueOpen(issue, open)),
  };
  return <IssuesContext value={value}>{children}</IssuesContext>;
}

export function useIssues() {
  const value = useContext(IssuesContext);
  if (!value) throw new Error("useIssues must be used inside IssuesProvider");
  return value;
}
