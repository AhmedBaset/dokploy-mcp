import { execFileSync } from "node:child_process";

// npm ships one tarball. A local build only needs the host binary.
const host = `${process.platform}-${process.arch}`;
const all = process.argv.includes("--all");
for (const os of ["linux", "darwin"]) {
  for (const [arch, goarch] of Object.entries({ x64: "amd64", arm64: "arm64" })) {
    const target = `${os}-${arch}`;
    if (!all && target !== host) continue;
    execFileSync(
      "go",
      [
        "-C", "native", "build", "-trimpath", "-ldflags=-s -w",
        "-o", `../build/internal/stdio-${target}`, ".",
      ],
      {
        env: { ...process.env, GOOS: os, GOARCH: goarch, CGO_ENABLED: "0" },
        stdio: "inherit",
      },
    );
  }
}
