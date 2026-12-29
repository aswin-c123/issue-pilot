"use client";
import Link from "next/link";
import { usePathname } from "next/navigation";
import { useEffect, useRef } from "react";
import { DEMO } from "@/lib/api";
import { isActive } from "@/lib/run-steps";
import { useRuns } from "@/lib/runs-context";
import { useSession } from "@/lib/session-context";

const LINKS = [
  { href: "/dashboard", label: "Dashboard" },
  { href: "/issues", label: "Issues" },
  { href: "/runs", label: "Agent runs" },
  { href: "/repos", label: "Repositories" },
  { href: "/alerts", label: "Alerts" },
  { href: "/people", label: "People", admin: true },
  { href: "/settings", label: "Settings" },
];

export function Sidebar() {
  const path = usePathname();
  const { runs } = useRuns();
  const { me, alerts } = useSession();
  const active = runs.filter(isActive).length;
  const unread = alerts?.filter((a) => !a.read).length ?? 0;

  // On a phone the menu scrolls sideways, so bring the current page into view.
  const nav = useRef<HTMLElement>(null);
  useEffect(() => {
    // The braces matter: newer browsers return a promise here, and React would take it for a clean-up function.
    nav.current?.querySelector("[aria-current]")?.scrollIntoView({ block: "nearest", inline: "center" });
  }, [path]);

  return (
    <nav ref={nav} className="side" aria-label="Main">
      <b>IssuePilot</b>
      {LINKS.filter((l) => !l.admin || me.role === "admin").map(({ href, label }) => (
        <Link key={href} href={href} aria-current={path === href ? "page" : undefined}>
          {label}
          {href === "/runs" && active > 0 && <span aria-label={`${active} working or waiting`}>{active}</span>}
          {href === "/alerts" && unread > 0 && <span className="badge" aria-label={`${unread} new`}>{unread}</span>}
        </Link>
      ))}
      <small>
        {DEMO ? "Demo with made-up data. Nothing is connected to GitHub." : <>Signed in as {me.username}{me.sampleGitHub && ". Using sample GitHub data"}{me.pretendAgent && " and a pretend agent"}</>}
      </small>
    </nav>
  );
}
