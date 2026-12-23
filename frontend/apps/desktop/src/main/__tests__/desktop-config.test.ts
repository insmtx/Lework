import { mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { describe, expect, it } from "vitest";
import {
	isModeUnconfigured,
	migrateBackendMode,
	migrateControlPlaneBaseURL,
	readDesktopConfig,
	resolveBackendMode,
	toAPIBaseURL,
	toControlPlaneBaseURL,
	writeDesktopConfig,
} from "../desktop-config";

describe("desktop config", () => {
	it("writes, merges and reads config from the userData directory", () => {
		const dir = mkdtempSync(join(tmpdir(), "lework-desktop-"));

		expect(readDesktopConfig(dir)).toEqual({});
		writeDesktopConfig(dir, { controlPlaneBaseURL: "http://127.0.0.1:8787" });
		writeDesktopConfig(dir, { apiBaseURL: "https://api.example.com/v1" });

		expect(readDesktopConfig(dir)).toEqual({
			controlPlaneBaseURL: "http://127.0.0.1:8787",
			apiBaseURL: "https://api.example.com/v1",
		});
	});

	it("ignores malformed json instead of crashing", () => {
		const dir = mkdtempSync(join(tmpdir(), "lework-desktop-"));
		writeFileSync(join(dir, "desktop-config.json"), "{broken");

		expect(readDesktopConfig(dir)).toEqual({});
	});
});

describe("single control-plane address", () => {
	it("derives the control-plane origin from the legacy api address", () => {
		expect(migrateControlPlaneBaseURL({ apiBaseURL: "https://host.example.com:38081/v1" })).toEqual(
			{
				controlPlaneBaseURL: "https://host.example.com:38081",
			},
		);
		expect(
			migrateControlPlaneBaseURL({
				apiBaseURL: "https://host/v1",
				controlPlaneBaseURL: "https://control",
			}),
		).toBeNull();
	});

	it("keeps the deployment path when deriving the control-plane base", () => {
		expect(
			migrateControlPlaneBaseURL({ apiBaseURL: "https://host.example.com/lework/v1" }),
		).toEqual({ controlPlaneBaseURL: "https://host.example.com/lework" });
		expect(toControlPlaneBaseURL(toAPIBaseURL("https://host.example.com/lework"))).toBe(
			"https://host.example.com/lework",
		);
	});

	it("normalizes a user-entered service root to /v1", () => {
		expect(toAPIBaseURL("https://host.example.com")).toBe("https://host.example.com/v1");
		expect(toAPIBaseURL("https://host.example.com/v1/")).toBe("https://host.example.com/v1");
	});
});

describe("backend mode", () => {
	it("reads and persists the backend mode", () => {
		const dir = mkdtempSync(join(tmpdir(), "lework-desktop-"));
		writeDesktopConfig(dir, { backend: "local" });
		expect(readDesktopConfig(dir)).toEqual({ backend: "local" });
	});

	it("ignores an unknown backend value", () => {
		const dir = mkdtempSync(join(tmpdir(), "lework-desktop-"));
		writeFileSync(join(dir, "desktop-config.json"), JSON.stringify({ backend: "sidecar" }));
		expect(readDesktopConfig(dir)).toEqual({});
	});

	it("migrates legacy remote addresses to remote", () => {
		expect(migrateBackendMode({ apiBaseURL: "https://x/v1" }, true)).toEqual({ backend: "remote" });
		expect(migrateBackendMode({ controlPlaneBaseURL: "https://x" }, false)).toEqual({
			backend: "remote",
		});
		expect(migrateBackendMode({ backend: "local" }, true)).toBeNull();
	});

	it("defaults a fresh install to local only when the sidecar exists", () => {
		expect(migrateBackendMode({}, true)).toEqual({ backend: "local" });
		expect(migrateBackendMode({}, false)).toEqual({ backend: "remote" });
		expect(migrateBackendMode({}, true, true)).toEqual({ backend: "remote" });
	});

	it("treats an empty config as unconfigured and legacy config as configured", () => {
		expect(isModeUnconfigured({})).toBe(true);
		expect(isModeUnconfigured({ backend: "local" })).toBe(false);
		expect(isModeUnconfigured({ apiBaseURL: "https://x/v1" })).toBe(false);
		expect(isModeUnconfigured({ migratedFromFileOrigin: true })).toBe(false);
	});

	it("falls back to remote when local mode is configured but unavailable", () => {
		expect(resolveBackendMode({ backend: "local" }, false)).toBe("remote");
		expect(resolveBackendMode({ backend: "local" }, true)).toBe("local");
		expect(resolveBackendMode({ backend: "remote" }, true)).toBe("remote");
	});
});
