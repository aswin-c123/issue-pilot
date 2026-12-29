import type { NextConfig } from "next";

const config: NextConfig = {
  turbopack: { root: __dirname },
  serverExternalPackages: ["@anthropic-ai/claude-agent-sdk"], // it starts its own program, so it must not be bundled
};
export default config;
