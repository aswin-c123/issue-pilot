import { Sidebar } from "@/components/Sidebar";
import { IssuesProvider } from "@/lib/issues-context";
import { RunsProvider } from "@/lib/runs-context";
import { SessionProvider } from "@/lib/session-context";

// Everything in this folder needs a signed-in person. The folder name in brackets is not part of the address.
export default function AppLayout({ children }: { children: React.ReactNode }) {
  return (
    <SessionProvider><IssuesProvider><RunsProvider>
      <div className="app">
        <Sidebar />
        <main>{children}</main>
      </div>
    </RunsProvider></IssuesProvider></SessionProvider>
  );
}
