"use client";
import Link from "next/link";
import { useEffect, useState } from "react";
import { RepoBars, RunsChart, SpendChart } from "@/components/Charts";
import { OpenIssue, Slots } from "@/components/Parts";
import { errorMessage, fetchDashboard } from "@/lib/api";
import { count, money, shortName } from "@/lib/format";
import { useIssues } from "@/lib/issues-context";
import { needsYou, statusLabel } from "@/lib/run-steps";
import { latestRuns, useRuns } from "@/lib/runs-context";
import type { Dashboard, Day } from "@/lib/types";

const PERIODS = [7, 30, 90];
const BUTTON: Partial<Record<string, string>> = { review: "Check and merge", stuck: "Add detail", fixed: "Check the changes" };

export default function DashboardPage() {
  const { runs, loaded } = useRuns();
  const { repos, issues } = useIssues();
  const [period, setPeriod] = useState(30);
  const [data, setData] = useState<Dashboard | null>(null);
  const [month, setMonth] = useState<Day[]>([]);
  const [error, setError] = useState("");

  // Other people's runs also change the numbers, so ask again every 15 seconds while this page is visible.
  const [turn, setTurn] = useState(0);
  useEffect(() => {
    const timer = setInterval(() => { if (!document.hidden) setTurn((n) => n + 1); }, 15_000);
    return () => clearInterval(timer);
  }, []);

  // Ask for new numbers when you choose another period, and each time a run changes its state.
  const states = runs.map((r) => r.id + r.status).join();
  useEffect(() => {
    let current = true; // an answer that arrives after a newer question is ignored
    const zone = Intl.DateTimeFormat().resolvedOptions().timeZone;
    // Monthly limits are counted in UTC, so the spending chart asks in UTC too.
    Promise.all([fetchDashboard(period, zone), fetchDashboard(90, "UTC")]).then(
      ([numbers, days]) => { if (current) { setData(numbers); setMonth(days.days); setError(""); } },
      (e) => { if (current) setError(errorMessage(e)); },
    );
    return () => { current = false; };
  }, [period, states, turn]);

  const open = new Set(issues?.filter((i) => i.open).map((i) => i.id));
  const waiting = latestRuns(runs).filter((r) => needsYou(r) && open.has(r.issueId));
  const queued = runs.filter((r) => r.status === "queued").length;
  const opened = data?.days.reduce((sum, d) => sum + d.opened, 0) ?? 0;
  const finished = opened + (data?.days.reduce((sum, d) => sum + d.needed, 0) ?? 0);

  return (
    <div className="page wide">
      <div className="row sp">
        <h1>Dashboard</h1>
        <div className="seg" role="group" aria-label="Period">
          {PERIODS.map((p) => <button key={p} aria-pressed={p === period} onClick={() => setPeriod(p)}>{p} days</button>)}
        </div>
      </div>
      {error && <p className="error" role="alert">{error}</p>}

      {issues && repos.length === 0 && (
        <section className="need">
          <h2>Connect your first repository</h2>
          <p>IssuePilot then shows its issues, and you can send them to the agent.</p>
          <div className="row"><Link className="btn" href="/repos">Go to repositories</Link></div>
        </section>
      )}
      {waiting.length > 0 && (
        <section className="need">
          <h2>{count(waiting.length, "issue needs", "issues need")} you</h2>
          {waiting.slice(0, 3).map((run) => (
            <div key={run.id} className="runrow">
              <div><strong>{run.title}</strong><p className="note">{shortName(run.repo)} #{run.number}. {statusLabel(run)}</p></div>
              <OpenIssue issueId={run.issueId}>{BUTTON[run.status] ?? "See what happened"}</OpenIssue>
            </div>
          ))}
          {waiting.length > 3 && <p className="note">And {waiting.length - 3} more in <Link href="/runs">Agent runs</Link>.</p>}
        </section>
      )}

      {data && loaded ? (
        <div className="board">
          <section className="card main">
            <div className="nums">
              <div><b>{finished ? `${Math.round((opened / finished) * 100)}%` : "–"}</b>of runs opened a pull request</div>
              <div><b>{finished}</b>finished {finished === 1 ? "run" : "runs"} in {period} days</div>
              <div><b>{data.typicalMinutes === null ? "–" : data.typicalMinutes < 1 ? "under 1 min" : `${Math.round(data.typicalMinutes)} min`}</b>typical time to a pull request</div>
            </div>
            <h2>Runs each {period > 31 ? "week" : "day"}</h2>
            <RunsChart days={data.days} />
          </section>
          <section className="now">
            <h2>Working now</h2>
            <Slots runs={runs} places={data.places} busy={data.busy} />
            <p className="note">{queued ? `${queued} waiting in the queue. ` : "Nothing is waiting. "}<Link href="/runs">See all runs</Link></p>
          </section>
          <section className="card">
            <h2>Spent this month</h2>
            <p className="big"><b>{money(data.spent)}</b> of {money(data.monthlyLimit)}</p>
            {month.length > 0 && <SpendChart days={month} limit={data.monthlyLimit} />}
          </section>
          <section className="card">
            <h2>By repository</h2>
            <p className="note">The last {period} days.</p>
            <RepoBars repos={data.repos} />
          </section>
        </div>
      ) : !error && <p className="note">Loading</p>}
    </div>
  );
}
