import { describe, expect, it, vi } from "vitest";
import type { ApiClient } from "../types";
import { createSessionAndSend } from "./create-and-send";

function input(overrides: Partial<Parameters<typeof createSessionAndSend>[1]> = {}) {
	return {
		nodeID: "n1",
		directory: "/work/demo",
		text: "修复登录",
		files: [new File(["abc"], "a.txt")],
		idempotencyKey: "key-1",
		...overrides,
	};
}

describe("createSessionAndSend", () => {
	it("先上传附件，再建会话，最后发 prompt", async () => {
		const calls: string[] = [];
		const client = {
			uploadFile: vi.fn(async () => {
				calls.push("upload");
				return { path: "a.txt" };
			}),
			createSession: vi.fn(async () => {
				calls.push("create");
				return { id: "s1", directory: "/work/demo" };
			}),
			sendPrompt: vi.fn(async () => {
				calls.push("send");
				return "ok";
			}),
		} as unknown as ApiClient;

		const session = await createSessionAndSend(client, input());

		expect(calls).toEqual(["upload", "create", "send"]);
		expect(client.createSession).toHaveBeenCalledWith("n1", "/work/demo", undefined);
		expect(client.sendPrompt).toHaveBeenCalledWith(
			"n1",
			"s1",
			expect.stringContaining("a.txt"),
			"key-1",
		);
		expect(session.id).toBe("s1");
	});

	it("上传失败时不建会话", async () => {
		const client = {
			uploadFile: vi.fn(async () => {
				throw new Error("upload failed");
			}),
			createSession: vi.fn(),
			sendPrompt: vi.fn(),
		} as unknown as ApiClient;

		await expect(createSessionAndSend(client, input())).rejects.toThrow("upload failed");
		expect(client.createSession).not.toHaveBeenCalled();
	});

	it("传了引擎就透传", async () => {
		const client = {
			uploadFile: vi.fn(async () => ({ path: "a.txt" })),
			createSession: vi.fn(async () => ({ id: "s1" })),
			sendPrompt: vi.fn(async () => "ok"),
		} as unknown as ApiClient;

		await createSessionAndSend(client, input({ files: [], engine: "codex" }));
		expect(client.createSession).toHaveBeenCalledWith("n1", "/work/demo", "codex");

		await createSessionAndSend(client, input({ files: [], engine: "dsh" }));
		expect(client.createSession).toHaveBeenLastCalledWith("n1", "/work/demo", "dsh");
	});
});

describe("createSessionAndSend 命令", () => {
	it("有命令名时建会话后调用 sendCommand", async () => {
		const client = {
			uploadFile: vi.fn(async () => ({ path: "a.txt" })),
			createSession: vi.fn(async () => ({ id: "s1" })),
			sendCommand: vi.fn(async () => null),
			sendPrompt: vi.fn(),
		} as unknown as ApiClient;

		await createSessionAndSend(client, input({ files: [], commandName: "review" }));

		expect(client.sendCommand).toHaveBeenCalledWith("n1", "s1", "review", "修复登录");
		expect(client.sendPrompt).not.toHaveBeenCalled();
	});
});
