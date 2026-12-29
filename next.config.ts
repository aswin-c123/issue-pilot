import type { NextConfig } from "next";
import { PHASE_DEVELOPMENT_SERVER } from "next/constants";

// The screens are built as plain files in out/. The Go server sends them to the browser.
export default (phase: string): NextConfig => ({
  output: "export",
  turbopack: { root: __dirname },
  // This is always set, so the build can remove the demo from the real app. While you work on the screens with "npm run dev", they use the made-up data from lib/demo.ts.
  env: { NEXT_PUBLIC_DEMO: process.env.NEXT_PUBLIC_DEMO ?? (phase === PHASE_DEVELOPMENT_SERVER ? "1" : "0") },
});
