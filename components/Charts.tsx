"use client";
import { useState } from "react";
import { count, money, shortDate, shortName } from "@/lib/format";
import type { Day, RepoStat } from "@/lib/types";

// The charts are plain HTML and SVG, so there is no chart library to load.

/** Round numbers for the lines behind a chart, from 0 to just above the highest value. */
export function scale(highest: number, smallestStep: number) {
  const steps = [1, 2, 5, 10, 20, 50, 100, 200, 500, 1000, 2000, 5000].map((s) => s * smallestStep);
  const step = steps.find((s) => highest / s <= 4) ?? highest / 4;
  const lines = Math.max(1, Math.ceil(highest / step));
  return { top: lines * step, ticks: Array.from({ length: lines + 1 }, (_, i) => i * step) };
}

/** Finds the bar or point under the mouse or finger. The arrow keys do the same. */
function usePick(length: number) {
  const [picked, setPicked] = useState<number | null>(null);
  const active = picked !== null && picked < length ? picked : null;
  return {
    active,
    handlers: {
      tabIndex: 0,
      onPointerMove: (e: React.PointerEvent<HTMLElement>) => {
        const box = e.currentTarget.getBoundingClientRect();
        setPicked(Math.min(length - 1, Math.max(0, Math.floor(((e.clientX - box.left) / box.width) * length))));
      },
      onPointerLeave: () => setPicked(null),
      onBlur: () => setPicked(null),
      onFocus: (e: React.FocusEvent<HTMLElement>) => { if (e.currentTarget.matches(":focus-visible")) setPicked(length - 1); },
      onKeyDown: (e: React.KeyboardEvent) => {
        const move = { ArrowLeft: -1, ArrowRight: 1 }[e.key];
        if (!move) return;
        e.preventDefault();
        setPicked(Math.min(length - 1, Math.max(0, (active ?? length) + move)));
      },
    },
  };
}

function Grid({ ticks, top, label }: { ticks: number[]; top: number; label: (n: number) => string }) {
  return <div className="grid" aria-hidden="true">{ticks.map((t) => <span key={t} style={{ bottom: `${(t / top) * 100}%` }}>{label(t)}</span>)}</div>;
}

function Tip({ at, children }: { at: number; children: React.ReactNode }) {
  return <div className="tip" role="status" style={{ left: `clamp(104px, ${at * 100}%, calc(100% - 104px))` }}>{children}</div>;
}

/** 90 thin bars are hard to read, so long periods are shown by week. */
function byWeek(days: Day[]) {
  const weeks: Day[] = [];
  for (let end = days.length; end > 0; end -= 7) {
    const week = days.slice(Math.max(0, end - 7), end);
    const sum = (key: "opened" | "needed" | "cost") => week.reduce((total, d) => total + d[key], 0);
    weeks.unshift({ date: week[0].date, opened: sum("opened"), needed: sum("needed"), cost: sum("cost") });
  }
  return weeks;
}

export function RunsChart({ days }: { days: Day[] }) {
  const weekly = days.length > 31;
  const bars = weekly ? byWeek(days) : days;
  const { top, ticks } = scale(Math.max(...bars.map((b) => b.opened + b.needed), 1), 1);
  const { active, handlers } = usePick(bars.length);
  const picked = active === null ? null : bars[active];
  const every = Math.ceil(bars.length / 6); // enough dates to read, never so many that they touch
  const empty = bars.every((b) => b.opened + b.needed === 0);

  return (
    <>
      <div className="key"><span className="k1">Pull request opened</span><span className="k2">Needed a person</span></div>
      <div className="plot">
        <Grid ticks={ticks} top={top} label={String} />
        <div className="area" role="group" aria-label={`Runs each ${weekly ? "week" : "day"}. Use the left and right arrow keys to read the bars.`} {...handlers}>
          <div className="cols" key={days.length}>
            {bars.map((b, i) => (
              <div key={b.date} className={i === active ? "col on" : "col"}>
                {b.needed > 0 && <i className="needed" style={{ height: `${(b.needed / top) * 100}%` }} />}
                {b.opened > 0 && <i className="opened" style={{ height: `${(b.opened / top) * 100}%` }} />}
              </div>
            ))}
          </div>
          {empty && <p className="nodata">No finished runs in this period yet.</p>}
          {picked && (
            <Tip at={(active! + 0.5) / bars.length}>
              <span>{weekly ? "Week from " : ""}{shortDate(picked.date)}</span>
              <span className="k1"><b>{picked.opened}</b> opened a pull request</span>
              <span className="k2"><b>{picked.needed}</b> needed a person</span>
              <span><b>{money(picked.cost)}</b> spent</span>
            </Tip>
          )}
        </div>
        <div className="dates" aria-hidden="true">{bars.map((b, i) => <span key={b.date}>{(bars.length - 1 - i) % every === 0 && shortDate(b.date)}</span>)}</div>
      </div>
      <details className="table">
        <summary>Show as a table</summary>
        <div><table>
          <thead><tr><th>{weekly ? "Week from" : "Day"}</th><th>Opened</th><th>Needed a person</th><th>Spent</th></tr></thead>
          <tbody>{[...bars].reverse().map((b) => <tr key={b.date}><td>{shortDate(b.date)}</td><td>{b.opened}</td><td>{b.needed}</td><td>{money(b.cost)}</td></tr>)}</tbody>
        </table></div>
      </details>
    </>
  );
}

/** What this month cost so far, added up day by day, against the monthly limit. */
export function SpendChart({ days, limit }: { days: Day[]; limit: number }) {
  const month = days.at(-1)!.date.slice(0, 7);
  const [year, number] = month.split("-").map(Number);
  const length = new Date(Date.UTC(year, number, 0)).getUTCDate(); // days in this month
  let total = 0;
  const totals = days.filter((d) => d.date.startsWith(month)).map((d) => ({ date: d.date, cost: d.cost, total: (total += d.cost) }));
  const { top, ticks } = scale(Math.max(total, limit, 1), 1);
  const x = (i: number) => ((i + 0.5) / length) * 100;
  const y = (value: number) => 100 - (value / top) * 100;
  const { active, handlers } = usePick(length);
  const shown = active === null ? null : Math.min(active, totals.length - 1); // there is nothing to show after today
  const at = shown ?? totals.length - 1;
  const line = totals.map((t, i) => `${x(i)},${y(t.total)}`).join(" ");

  return (
    <div className="plot">
      <Grid ticks={ticks} top={top} label={(n) => `$${n}`} />
      <div className="area" role="group" aria-label={`Spending this month: ${money(total)} of ${money(limit)}. Use the left and right arrow keys to read each day.`} {...handlers}>
        <svg viewBox="0 0 100 100" preserveAspectRatio="none" aria-hidden="true">
          <polygon points={`${x(0)},100 ${line} ${x(totals.length - 1)},100`} />
          <polyline points={line} />
        </svg>
        <div className="limit" style={{ bottom: `${(limit / top) * 100}%` }}><span>Your limit, {money(limit)}</span></div>
        {shown !== null && <div className="cross" style={{ left: `${x(shown)}%` }} />}
        <div className="dot" style={{ left: `${x(at)}%`, top: `${y(totals[at].total)}%` }} />
        {shown !== null && (
          <Tip at={x(shown) / 100}>
            <span>{shortDate(totals[shown].date)}</span>
            <span><b>{money(totals[shown].total)}</b> so far this month</span>
            <span><b>{money(totals[shown].cost)}</b> on this day</span>
          </Tip>
        )}
      </div>
      <div className="dates" aria-hidden="true">{Array.from({ length }, (_, i) => <span key={i}>{i % 7 === 0 && shortDate(`${month}-${String(i + 1).padStart(2, "0")}`)}</span>)}</div>
    </div>
  );
}

export function RepoBars({ repos }: { repos: RepoStat[] }) {
  const most = Math.max(...repos.map((r) => r.opened + r.needed), 1);
  if (repos.length === 0) return <p className="note">No runs in this period yet.</p>;
  return (
    <ul className="repobars">
      {repos.map((r) => (
        <li key={r.repo}>
          <strong>{shortName(r.repo)}</strong><span className="note">{money(r.cost)}</span>
          <div aria-hidden="true">
            {r.opened > 0 && <i className="opened" style={{ width: `${(r.opened / most) * 100}%` }} />}
            {r.needed > 0 && <i className="needed" style={{ width: `${(r.needed / most) * 100}%` }} />}
          </div>
          <p className="note">{count(r.opened, "pull request")}, {r.needed} needed a person</p>
        </li>
      ))}
    </ul>
  );
}
