import { defineConfig } from "@playwright/test";
import base from "./playwright.config";

// The corrections measurement (docs/latency.md, "Corrections over a
// distance"). It is a measurement, not a test: it is run by hand with
//
//   E2E_BASE_URL=http://127.0.0.1:8080 npm run corrections
//
// against a local stack whose gateway serves the built client, and writes
// its numbers to bench-out/corrections.json. It starts its own browser and
// its own delaying proxies.
export default defineConfig({
  ...base,
  testDir: "bench",
  testMatch: "corrections.spec.ts",
  timeout: 1_800_000,
});
