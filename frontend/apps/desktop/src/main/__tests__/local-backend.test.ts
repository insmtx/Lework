import { mkdtempSync, readFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { describe, expect, it } from "vitest";
import {
	buildDesktopConfigYAML,
	buildLocalBackendArgs,
	ensureDesktopConfigFile,
	LOCAL_BACKEND_PORT,
	LOCAL_BACKEND_URL,
	probeOpenCode,
	resolveLocalBackendBinary,
} from "../local-backend";

describe("local backend helpers", () => {
	it("builds the fixed sidecar arguments", () => {
		expect(
			buildLocalBackendArgs({ configPath: "/u/desktop.yaml", dbPath: "/u/controlplane.db" }),
		).toEqual(["--local", "--config", "/u/desktop.yaml", "--db", "/u/controlplane.db"]);
	});

	it("uses the fixed loopback port", () => {
		expect(LOCAL_BACKEND_PORT).toBe(47831);
		expect(LOCAL_BACKEND_URL).toBe("http://127.0.0.1:47831");
	});

	it("writes an isolated desktop.yaml and never overwrites it", () => {
		const dir = mkdtempSync(join(tmpdir(), "lework-desktop-"));
		ensureDesktopConfigFile(dir, { hostname: "box", homeDir: "/home/u" });
		const text = readFileSync(join(dir, "desktop.yaml"), "utf8");
		expect(text).toContain('listen: "127.0.0.1:47831"');
		expect(text).toContain("ws://127.0.0.1:47831/api/agent/connect");
		expect(text).toContain("node.credential");
		expect(text).toContain('node_name: "box"');
		expect(text).toContain('- "/home/u"');

		ensureDesktopConfigFile(dir, { hostname: "other", homeDir: "/other" });
		expect(readFileSync(join(dir, "desktop.yaml"), "utf8")).toBe(text);
	});

	it("creates a missing userData directory", () => {
		const dir = join(mkdtempSync(join(tmpdir(), "lework-desktop-")), "nested", "userData");
		ensureDesktopConfigFile(dir, { hostname: "box", homeDir: "/home/u" });
		expect(readFileSync(join(dir, "desktop.yaml"), "utf8")).toContain('node_name: "box"');
	});

	it("serializes every yaml value as a quoted JSON string", () => {
		const yaml = buildDesktopConfigYAML({
			listen: "127.0.0.1:47831",
			tokenFile: "/u/enrollment.token",
			controlPlaneURL: "ws://127.0.0.1:47831/api/agent/connect",
			credentialFile: "/u/node.credential",
			nodeName: 'desk"top',
			workspaceRoots: ["C:\\Users\\u"],
		});
		expect(yaml).toContain('node_name: "desk\\"top"');
		expect(yaml).toContain('    - "C:\\\\Users\\\\u"');
	});

	it("resolves the packaged sidecar and the dev override", () => {
		expect(
			resolveLocalBackendBinary({
				isPackaged: true,
				resourcesPath: "/r",
				platform: "win32",
				env: {},
			}),
		).toBe(join("/r", "bin", "lework.exe"));
		expect(
			resolveLocalBackendBinary({
				isPackaged: false,
				resourcesPath: "/r",
				platform: "linux",
				env: {},
			}),
		).toBeNull();
		expect(
			resolveLocalBackendBinary({
				isPackaged: false,
				resourcesPath: "/r",
				platform: "linux",
				env: { LEWORK_LOCAL_BINARY: "/tmp/lework" },
			}),
		).toBe("/tmp/lework");
	});

	it("never ships a sidecar on macOS", () => {
		expect(
			resolveLocalBackendBinary({
				isPackaged: true,
				resourcesPath: "/r",
				platform: "darwin",
				env: { LEWORK_LOCAL_BINARY: "/tmp/lework" },
			}),
		).toBeNull();
	});

	it("ignores the dev override in a packaged build", () => {
		expect(
			resolveLocalBackendBinary({
				isPackaged: true,
				resourcesPath: "/r",
				platform: "linux",
				env: { LEWORK_LOCAL_BINARY: "/tmp/lework" },
			}),
		).toBe(join("/r", "bin", "lework"));
	});

	it("classifies opencode probe results", async () => {
		expect(await probeOpenCode("opencode", async () => undefined)).toBe("ok");
		expect(
			await probeOpenCode("opencode", async () => {
				throw Object.assign(new Error("x"), { code: "ENOENT" });
			}),
		).toBe("missing");
		expect(
			await probeOpenCode("opencode", async () => {
				throw new Error("boom");
			}),
		).toBe("warn");
	});
});
