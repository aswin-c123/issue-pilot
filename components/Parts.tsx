"use client";
import Link from "next/link";
import { useIssues } from "@/lib/issues-context";
import { money, shortName } from "@/lib/format";
import { STEPS } from "@/lib/run-steps";
import { useSession } from "@/lib/session-context";
import type { Run } from "@/lib/types";

// Small pieces that several pages use.

export function Switch({ on, disabled, onChange, children }: { on: boolean; disabled?: boolean; onChange: (on: boolean) => void; children: React.ReactNode }) {
  return <button type="button" className="sw" role="switch" aria-checked={on} disabled={disabled} onClick={() => onChange(!on)}>{children}</button>;
}

/** Opens the issue, and marks its alerts as read. */
export function OpenIssue({ issueId, children }: { issueId: string; children: React.ReactNode }) {
  const { select } = useIssues();
  const { alerts, readAlerts } = useSession();
  function open() {
    select(issueId);
    if (alerts?.some((a) => a.issueId === issueId && !a.read)) readAlerts(issueId).catch(() => {});
  }
  return <Link className="btn" href="/issues" onClick={open}>{children}</Link>;
}

/** The places where runs work at the same time. Everyone shares them, so some can be busy with another person's run. */
export function Slots({ runs, places, busy }: { runs: Run[]; places: number; busy: number }) {
  const working = runs.filter((r) => r.status === "running");
  const others = Math.max(0, busy - working.length);
  return (
    <div className="slots">
      {working.map((run) => (
        <div key={run.id} className="slot">
          <strong>{run.title}</strong>
          <span className="note">{shortName(run.repo)} #{run.number}, {money(run.cost)}</span>
          <div className="ticks" aria-hidden="true">{STEPS.slice(0, 5).map((s, i) => <i key={s} className={i < run.step ? "done" : i === run.step ? "now" : ""} />)}</div>
          <span className="status">{run.stopping ? "Stopping" : STEPS[run.step]}</span>
        </div>
      ))}
      {Array.from({ length: others }, (_, i) => <div key={`other${i}`} className="slot free">Busy with another person&apos;s run.</div>)}
      {Array.from({ length: Math.max(0, places - working.length - others) }, (_, i) => <div key={i} className="slot free">Free. The next run starts at once.</div>)}
    </div>
  );
}

/** A choice between amounts. The current amount is always in the list. */
export function MoneySelect({ value, options, ...rest }: { value: number; options: number[] } & Omit<React.ComponentProps<"select">, "value">) {
  return <select value={value} {...rest}>{[...new Set([...options, value])].sort((a, b) => a - b).map((n) => <option key={n} value={n}>{money(n)}</option>)}</select>;
}
