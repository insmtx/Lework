import { existsSync, mkdirSync, mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { describe, expect, it, vi } from "vitest";
import {
	buildRemoteAgentConfigYAML,
	clearRemoteNode,
	getRemoteNodeState,
	joinRemoteNode,
	remoteNodePaths,
	startExistingRemoteNode,
	stopRemoteNode,
	stopRemoteNodeProcess,
	toAgentConnectURL,
} from "../remote-node";

function tempDir(): string {
	return mkdtempSync(join(tmpdir(), "lework-remote-node-"));
}

describe("remote node helpers", () => {
	it("converts control-plane base URLs to agent websocket URLs", () => {
		expect(toAgentConnectURL("http://host:8787")).toBe("ws://host:8787/api/agent/connect");
		expect(toAgentConnectURL("https://host/lework/")).toBe("wss://host/lework/api/agent/connect");
		expect(toAgentConnectURL("https://host/lework/v1")).toBe("wss://host/lework/api/agent/connect");
		expect(() => toAgentConnectURL("ftp://host")).toThrow("http(s)");
	});

	it("writes an isolated unrestricted agent config", () => {
		const yaml = buildRemoteAgentConfigYAML({
			controlPlaneURL: "wss://host/lework/api/agent/connect",
			credentialFile: "/u/remote/node.credential",
			nodeName: 'desk"top',
			workspaceRoots: ["C:\\Users\\u"],
		});
		expect(yaml).toContain('control_plane_url: "wss://host/lework/api/agent/connect"');
		expect(yaml).toContain('credential_file: "/u/remote/node.credential"');
		expect(yaml).toContain('node_name: "desk\\"top"');
		expect(yaml).toContain('  - "C:\\\\Users\\\\u"');
		expect(yaml).toContain("workspace_unrestricted: true");
	});
});

describe("joinRemoteNode", () => {
	it("overwrites old identity and starts agent with --code", async () => {
		const dir = tempDir();
		const paths = remoteNodePaths(dir);
		mkdirSync(paths.dir, { recursive: true });
		writeFileSync(paths.credentialFile, "old-cred");
		writeFileSync(paths.nodeIDFile, "old-node");
		writeFileSync(paths.pidFile, "99");

		const killTree = vi.fn().mockResolvedValue(undefined);
		const spawnAgent = vi.fn((_command: string, _args: string[], _log: string) => {
			writeFileSync(paths.credentialFile, "new-cred");
			writeFileSync(paths.nodeIDFile, "node_new\n");
			return { pid: 123 };
		});
		const state = await joinRemoteNode({
			binary: "/bin/lework",
			userDataDir: dir,
			controlPlaneBaseURL: "https://cp.example/lework/",
			code: "ABC12",
			nodeName: "box",
			homeDir: "/home/u",
			deps: {
				isAlive: (pid) => pid === 99 || pid === 123,
				killTree,
				spawnAgent,
				sleep: async () => undefined,
			},
		});

		expect(killTree).toHaveBeenCalledWith(99);
		expect(spawnAgent).toHaveBeenCalledWith(
			"/bin/lework",
			["agent", "--config", paths.configPath, "--code", "ABC12"],
			paths.logFile,
		);
		expect(state).toEqual({
			phase: "running",
			nodeID: "node_new",
			server: "https://cp.example/lework",
		});
		const config = readFileSync(paths.configPath, "utf8");
		expect(config).toContain('control_plane_url: "wss://cp.example/lework/api/agent/connect"');
		expect(config).toContain("workspace_unrestricted: true");
		expect(config).toContain('  - "/home/u"');
		expect(JSON.parse(readFileSync(paths.stateFile, "utf8"))).toEqual({
			server: "https://cp.example/lework",
		});
	});

	it("fails fast when the spawned agent exits before pairing", async () => {
		const dir = tempDir();
		const paths = remoteNodePaths(dir);
		const spawnAgent = vi.fn(() => ({ pid: 321 }));
		await expect(
			joinRemoteNode({
				binary: "/bin/lework",
				userDataDir: dir,
				controlPlaneBaseURL: "https://cp.example",
				code: "ABC12",
				nodeName: "box",
				homeDir: "/home/u",
				deps: {
					isAlive: () => false,
					spawnAgent,
					sleep: async () => undefined,
				},
			}),
		).rejects.toThrow(paths.logFile);
	});
});

describe("remote node lifecycle", () => {
	it("starts an existing node only against the same server", async () => {
		const dir = tempDir();
		const paths = remoteNodePaths(dir);
		mkdirSync(paths.dir, { recursive: true });
		writeFileSync(paths.configPath, "config");
		writeFileSync(paths.credentialFile, "cred");
		writeFileSync(paths.nodeIDFile, "node_1");
		writeFileSync(paths.stateFile, JSON.stringify({ server: "https://cp.example" }));

		const spawnAgent = vi.fn(() => ({ pid: 55 }));
		const state = await startExistingRemoteNode({
			binary: "/bin/lework",
			userDataDir: dir,
			controlPlaneBaseURL: "https://cp.example/",
			homeDir: "/home/u",
			deps: { isAlive: (pid) => pid === 55, spawnAgent, sleep: async () => undefined },
		});

		expect(spawnAgent).toHaveBeenCalledWith(
			"/bin/lework",
			["agent", "--config", paths.configPath],
			paths.logFile,
		);
		expect(state).toEqual({ phase: "starting", nodeID: "node_1", server: "https://cp.example" });
	});

	it("clears local identity when the server no longer matches", async () => {
		const dir = tempDir();
		const paths = remoteNodePaths(dir);
		mkdirSync(paths.dir, { recursive: true });
		writeFileSync(paths.configPath, "config");
		writeFileSync(paths.credentialFile, "cred");
		writeFileSync(paths.stateFile, JSON.stringify({ server: "https://old.example" }));

		const spawnAgent = vi.fn(() => ({ pid: 55 }));
		const state = await startExistingRemoteNode({
			binary: "/bin/lework",
			userDataDir: dir,
			controlPlaneBaseURL: "https://new.example",
			homeDir: "/home/u",
			deps: { isAlive: () => false, spawnAgent, killTree: vi.fn(), sleep: async () => undefined },
		});

		expect(spawnAgent).not.toHaveBeenCalled();
		expect(state).toEqual({ phase: "idle" });
		expect(existsSync(paths.credentialFile)).toBe(false);
		expect(existsSync(paths.stateFile)).toBe(false);
	});

	it("stops the process and removes identity files, returning the node id", async () => {
		const dir = tempDir();
		const paths = remoteNodePaths(dir);
		mkdirSync(paths.dir, { recursive: true });
		for (const [path, content] of [
			[paths.configPath, "config"],
			[paths.credentialFile, "cred"],
			[paths.nodeIDFile, "node_1"],
			[paths.stateFile, JSON.stringify({ server: "https://cp.example" })],
			[paths.pidFile, "88"],
		]) {
			writeFileSync(path, content);
		}

		const killTree = vi.fn().mockResolvedValue(undefined);
		const result = await stopRemoteNode(dir, { isAlive: () => true, killTree });
		expect(killTree).toHaveBeenCalledWith(88);
		expect(result).toEqual({ nodeID: "node_1" });
		for (const path of [
			paths.configPath,
			paths.credentialFile,
			paths.nodeIDFile,
			paths.stateFile,
			paths.pidFile,
		]) {
			expect(existsSync(path)).toBe(false);
		}
		expect(getRemoteNodeState(dir)).toEqual({ phase: "idle" });
	});

	it("keeps identity files on exit-only stop and clears them on logout", async () => {
		const dir = tempDir();
		const paths = remoteNodePaths(dir);
		mkdirSync(paths.dir, { recursive: true });
		writeFileSync(paths.configPath, "config");
		writeFileSync(paths.credentialFile, "cred");
		writeFileSync(paths.nodeIDFile, "node_1");
		writeFileSync(paths.stateFile, JSON.stringify({ server: "https://cp.example" }));
		writeFileSync(paths.pidFile, "77");

		const killTree = vi.fn().mockResolvedValue(undefined);
		await stopRemoteNodeProcess(dir, { isAlive: () => true, killTree });
		expect(killTree).toHaveBeenCalledWith(77);
		expect(existsSync(paths.credentialFile)).toBe(true);
		expect(existsSync(paths.stateFile)).toBe(true);
		expect(existsSync(paths.pidFile)).toBe(false);

		await clearRemoteNode(dir, { isAlive: () => false, killTree });
		expect(existsSync(paths.credentialFile)).toBe(false);
		expect(existsSync(paths.stateFile)).toBe(false);
		expect(existsSync(paths.configPath)).toBe(false);
	});
});
