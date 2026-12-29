"use client";
import { createContext, useCallback, useContext, useEffect, useRef, useState } from "react";
import * as api from "./api";
import type { Alert, EmailChoices, Me } from "./types";

type Value = {
  me: Me;
  alerts: Alert[] | null; // null until the first answer
  saveMe: (choices: EmailChoices) => Promise<void>;
  readAlerts: (issueId?: string) => Promise<void>;
  say: (message: string) => void; // a short message at the bottom of the screen
};

const SessionContext = createContext<Value | null>(null);

/** Knows who is signed in. Nothing inside it is shown until the server has confirmed that. */
export function SessionProvider({ children }: { children: React.ReactNode }) {
  const [me, setMe] = useState<Me | null>(null);
  const [alerts, setAlerts] = useState<Alert[] | null>(null);
  const [error, setError] = useState("");
  const [message, setMessage] = useState("");
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);

  const load = useCallback(() => {
    setError("");
    api.fetchMe().then(setMe, (e) => setError(api.errorMessage(e)));
  }, []);
  useEffect(load, [load]);

  const refreshAlerts = useCallback(async () => {
    try {
      setAlerts((await api.fetchAlerts()).alerts);
    } catch {
      // Keep what is on screen. The next check tries again.
    }
  }, []);
  const signedIn = me !== null;
  useEffect(() => {
    if (!signedIn) return;
    void refreshAlerts();
    const every = setInterval(() => { if (!document.hidden) void refreshAlerts(); }, 10_000);
    return () => clearInterval(every);
  }, [signedIn, refreshAlerts]);

  const say = useCallback((text: string) => {
    setMessage(text);
    clearTimeout(timer.current);
    timer.current = setTimeout(() => setMessage(""), 4500);
  }, []);

  if (!me) {
    return (
      <div className="page">
        {error ? <><p className="error" role="alert">{error}</p><br /><button className="btn" onClick={load}>Try again</button></> : <p className="note">Loading</p>}
      </div>
    );
  }
  const value: Value = {
    me,
    alerts,
    say,
    saveMe: async (choices) => setMe(await api.saveMe(choices)),
    readAlerts: async (issueId) => { await api.readAlerts(issueId); await refreshAlerts(); },
  };
  return <SessionContext value={value}>{children}<div className="toast" role="status">{message}</div></SessionContext>;
}

export function useSession() {
  const value = useContext(SessionContext);
  if (!value) throw new Error("useSession must be used inside SessionProvider");
  return value;
}
