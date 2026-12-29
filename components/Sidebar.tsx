"use client";
import Link from "next/link";
import { usePathname } from "next/navigation";
import { latestRuns, useRuns } from "@/lib/runs-context";

const LINKS = [
  { href: "/issues", label: "Issues" },
  { href: "/runs", label: "Agent runs" },
  { href: "/settings", label: "Settings" },
];

export function Sidebar() {
  const path = usePathname();
  const { runs } = useRuns();
  const waiting = latestRuns(runs).filter((r) => r.status === "fixed" || r.status === "review").length;

  return (
    <nav className="side" aria-label="Main">
      <b>IssuePilot</b>
      {LINKS.map(({ href, label }) => (
        <Link key={href} href={href} aria-current={path === href ? "page" : undefined}>
          {label}
          {href === "/runs" && waiting > 0 && <span className="badge" aria-label={`${waiting} waiting for you`}>{waiting}</span>}
        </Link>
      ))}
      {process.env.NEXT_PUBLIC_DEMO === "1" && <small>Demo with made-up data. Nothing is connected to GitHub.</small>}
    </nav>
  );
}
