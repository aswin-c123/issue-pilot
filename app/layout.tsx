import type { Metadata } from "next";
import { Schibsted_Grotesk } from "next/font/google";
import { Sidebar } from "@/components/Sidebar";
import { IssuesProvider } from "@/lib/issues-context";
import { RunsProvider } from "@/lib/runs-context";
import "./globals.css";

const font = Schibsted_Grotesk({ subsets: ["latin"] });
export const metadata: Metadata = { title: "IssuePilot" };

export default function Layout({ children }: { children: React.ReactNode }) {
  return (
    <html lang="en">
      <body className={font.className}>
        <IssuesProvider><RunsProvider><div className="app">
          <Sidebar />
          <main>{children}</main>
        </div></RunsProvider></IssuesProvider>
      </body>
    </html>
  );
}
