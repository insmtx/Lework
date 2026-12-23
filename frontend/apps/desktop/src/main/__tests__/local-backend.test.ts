import { existsSync, mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { describe, expect, it, vi } from "vitest";
import {
	buildDesktopConfigYAML,
	buildLocalBackendArgs,
	ensureDesktopConfigFile,
	LOCAL_BACKEND_PORT,
	LOCAL_BACKEND_URL,
	probeOpenCode,
	resolveLocalBackendBinary,
	startLocalBackend,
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
		expect(text).toContain("  workspace_unrestricted: true");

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
		expect(yaml).toContain("  workspace_unrestricted: true");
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

describe("startLocalBackend", () => {
	const tempDir = () => mkdtempSync(join(tmpdir(), "lework-sidecar-"));
	const silence = async () => undefined;

	it("reuses a healthy sidecar recorded in sidecar.pid", async () => {
		const dir = tempDir();
		writeFileSync(join(dir, "sidecar.pid"), " 123\n");
		const spawnProcess = vi.fn(() => ({ pid: 456 }));
		const backend = await startLocalBackend({
			binary: "/bin/lework",
			userDataDir: dir,
			isAlive: () => true,
			probeHealth: async () => true,
			killTree: vi.fn(async () => undefined),
			spawnProcess,
			sleep: silence,
		});

		expect(backend.baseURL).toBe(LOCAL_BACKEND_URL);
		expect(spawnProcess).not.toHaveBeenCalled();
		expect(readFileSync(join(dir, "sidecar.pid"), "utf8").trim()).toBe("123");
	});

	it("kills an unhealthy recorded sidecar and spawns again", async () => {
		const dir = tempDir();
		writeFileSync(join(dir, "sidecar.pid"), "123");
		const killTree = vi.fn(async () => undefined);
		const spawnProcess = vi.fn(() => ({ pid: 456 }));
		// 第一次探活对应记录的 PID，之后对应新拉起的 sidecar。
		const probeHealth = vi.fn(async () => probeHealth.mock.calls.length > 1);

		await startLocalBackend({
			binary: "/bin/lework",
			userDataDir: dir,
			isAlive: () => true,
			probeHealth,
			killTree,
			spawnProcess,
			sleep: silence,
			healthTimeoutMs: 10,
			pollIntervalMs: 1,
		});

		expect(killTree).toHaveBeenCalledExactlyOnceWith(123);
		expect(spawnProcess).toHaveBeenCalledOnce();
		expect(readFileSync(join(dir, "sidecar.pid"), "utf8").trim()).toBe("456");
	});

	it("refuses to adopt a healthy backend without a pid file", async () => {
		const dir = tempDir();
		const spawnProcess = vi.fn(() => ({ pid: 456 }));

		await expect(
			startLocalBackend({
				binary: "/bin/lework",
				userDataDir: dir,
				isAlive: () => false,
				probeHealth: async () => true,
				spawnProcess,
				sleep: silence,
			}),
		).rejects.toThrow(`端口 ${LOCAL_BACKEND_PORT} 已被其他进程占用`);
		expect(spawnProcess).not.toHaveBeenCalled();
	});

	it("fails with the log path when the spawned sidecar never becomes healthy", async () => {
		const dir = tempDir();
		const killTree = vi.fn(async () => undefined);

		await expect(
			startLocalBackend({
				binary: "/bin/lework",
				userDataDir: dir,
				isAlive: () => false,
				probeHealth: async () => false,
				killTree,
				spawnProcess: () => ({ pid: 456 }),
				sleep: silence,
				healthTimeoutMs: 3,
				pollIntervalMs: 1,
			}),
		).rejects.toThrow(join(dir, "lework-sidecar.log"));

		expect(killTree).toHaveBeenCalledExactlyOnceWith(456);
		expect(existsSync(join(dir, "sidecar.pid"))).toBe(false);
	});

	it("fails with the log path when spawn returns no pid", async () => {
		const dir = tempDir();

		await expect(
			startLocalBackend({
				binary: "/bin/lework",
				userDataDir: dir,
				isAlive: () => false,
				probeHealth: async () => false,
				spawnProcess: () => ({ pid: undefined }),
				sleep: silence,
			}),
		).rejects.toThrow(join(dir, "lework-sidecar.log"));

		expect(existsSync(join(dir, "sidecar.pid"))).toBe(false);
	});

	it("stop is idempotent", async () => {
		const dir = tempDir();
		writeFileSync(join(dir, "sidecar.pid"), "123");
		const killTree = vi.fn(async () => undefined);
		const backend = await startLocalBackend({
			binary: "/bin/lework",
			userDataDir: dir,
			isAlive: () => true,
			probeHealth: async () => true,
			killTree,
			spawnProcess: () => ({ pid: 456 }),
			sleep: silence,
		});

		await backend.stop();
		await backend.stop();

		expect(killTree).toHaveBeenCalledExactlyOnceWith(123);
		expect(existsSync(join(dir, "sidecar.pid"))).toBe(false);
	});
});
