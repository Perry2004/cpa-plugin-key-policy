import { defineConfig } from "vitest/config";
import react from "@vitejs/plugin-react";

export default defineConfig({
  plugins: [react()],
  test: {
    environment: "jsdom",
    globals: true,
    // Let jsdom provide storage even when Node has its own Web Storage globals.
    poolOptions: { forks: { execArgv: process.allowedNodeEnvironmentFlags.has("--no-experimental-webstorage")
      ? ["--no-experimental-webstorage"] : [] } },
    include: ["src/**/*.{test,spec}.{ts,tsx}"],
  },
});
