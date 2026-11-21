import assert from "node:assert/strict";
import { mkdirSync, writeFileSync } from "node:fs";
import { Client } from "@modelcontextprotocol/sdk/client/index.js";
import { InMemoryTransport } from "@modelcontextprotocol/sdk/inMemory.js";
import { generatedTools } from "../src/generated/tools.js";

// The server reads its configuration on import. Snapshot the unfiltered catalog
// regardless of the builder's environment; discovery never calls the Dokploy API.
process.env.DOKPLOY_URL = "http://127.0.0.1:1";
process.env.DOKPLOY_API_KEY = "build-only";
delete process.env.DOKPLOY_TOOL_PRESET;
delete process.env.DOKPLOY_ENABLED_TAGS;
delete process.env.DOKPLOY_DISABLED_TAGS;
const { createServer, TOOL_PRESETS } = await import("../src/server.js");

const server = createServer();
const client = new Client({ name: "idle-catalog-builder", version: "1" });
const [clientTransport, serverTransport] = InMemoryTransport.createLinkedPair();
try {
  await server.connect(serverTransport);
  await client.connect(clientTransport);
  const tags = new Map(generatedTools.map(({ name, tag }) => [name, tag]));
  const tools = [];
  let cursor: string | undefined;
  do {
    const page = await client.listTools(cursor ? { cursor } : {});
    for (const tool of page.tools) {
      const tag = tags.get(tool.name);
      assert(tag, `Missing generated tag for ${tool.name}`);
      tools.push({ tag, ...tool });
    }
    cursor = page.nextCursor;
  } while (cursor);
  const dir = new URL("../build/internal/", import.meta.url);
  mkdirSync(dir, { recursive: true });
  writeFileSync(
    new URL("catalog.json", dir),
    JSON.stringify({ server: client.getServerVersion(), presets: TOOL_PRESETS, tools }),
  );
} finally {
  await client.close();
  await server.close();
}
