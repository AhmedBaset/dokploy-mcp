#!/usr/bin/env node

import { existsSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { createLogger } from "./utils/logger.js";

const logger = createLogger("MCP-Entry");

async function main() {
  // Check if running in HTTP mode
  const args = process.argv.slice(2);
  const httpMode =
    args.includes("--http") ||
    args.includes("--sse") ||
    process.env.MCP_TRANSPORT === "http" ||
    process.env.MCP_TRANSPORT === "sse";

  if (httpMode) {
    // Dynamic import to avoid loading Express dependencies when not needed
    const httpModule = await import("./http-server.js");
    if (typeof httpModule.main === "function") {
      return httpModule.main();
    } else {
      throw new Error("HTTP server module does not export main function");
    }
  }

  // Default: stdio mode
  // Replace this process rather than leaving a Node parent resident between calls.
  if (process.execve && process.argv[2] !== "--internal-worker") {
    const native = fileURLToPath(
      new URL(`./internal/stdio-${process.platform}-${process.arch}`, import.meta.url),
    );
    if (existsSync(native)) {
      process.execve(
        native,
        [native, process.execPath, fileURLToPath(import.meta.url)],
        process.env,
      );
    }
  }
  const { createServer } = await import("./server.js");
  const { StdioServerTransport } = await import("@modelcontextprotocol/sdk/server/stdio.js");
  const server = createServer();
  const transport = new StdioServerTransport();
  await server.connect(transport);
  logger.info("MCP Dokploy CLI server running via stdio");
}

main().catch((error) => {
  logger.error("Fatal error occurred", {
    error: error.message,
    stack: error.stack,
  });
  process.exit(1);
});
