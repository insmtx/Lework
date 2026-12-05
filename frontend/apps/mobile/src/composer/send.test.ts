import type { ApiClient } from "@lework/api";
import { describe, expect, it, vi } from "vitest";
import { uploadAttachments } from "./attachments";
import { sendToProject } from "./send";

vi.mock("./attachments", () => ({
	uploadAttachments: vi.fn(),
}));

describe("sendToProject", () => {
	it("先上传附件，再建会话并发送", async () => {
		const calls: string[] = [];
		vi.mocked(uploadAttachments).mockImplementation(async () => {
			calls.push("upload");
			return ["a.txt"];
		});
		const client = {
			createSession: vi.fn(async () => {
				calls.push("create");
				return { id: "s1" };
			}),
			sendPrompt: vi.fn(async (_n: string, _s: string, text: string) => {
				calls.push("prompt");
				expect(text).toBe("hi\n\n已上传到项目根目录：a.txt");
			}),
		} as unknown as ApiClient;

		await sendToProject(client, "n1", "/w", "hi", "k1", [{ uri: "file:///a.txt", name: "a.txt" }]);

		expect(calls).toEqual(["upload", "create", "prompt"]);
	});

	it("透传引擎参数，缺省时保持 undefined", async () => {
		vi.mocked(uploadAttachments).mockResolvedValue([]);
		const createSession = vi.fn(async () => ({ id: "s1" }));
		const client = {
			createSession,
			sendPrompt: vi.fn(async () => undefined),
		} as unknown as ApiClient;

		await sendToProject(client, "n1", "/w", "hi", "k1", [], "codex");
		expect(createSession).toHaveBeenLastCalledWith("n1", "/w", "codex", undefined);

		await sendToProject(client, "n1", "/w", "hi", "k1", [], "dsh");
		expect(createSession).toHaveBeenLastCalledWith("n1", "/w", "dsh", undefined);

		await sendToProject(client, "n1", "/w", "hi", "k1");
		expect(createSession).toHaveBeenLastCalledWith("n1", "/w", undefined, undefined);
	});

	it("透传模型参数", async () => {
		vi.mocked(uploadAttachments).mockResolvedValue([]);
		const createSession = vi.fn(async () => ({ id: "s1" }));
		const client = {
			createSession,
			sendPrompt: vi.fn(async () => undefined),
		} as unknown as ApiClient;

		await sendToProject(client, "n1", "/w", "hi", "k1", [], "dsh", undefined, {
			providerID: "p",
			id: "m",
		});
		expect(createSession).toHaveBeenLastCalledWith("n1", "/w", "dsh", {
			providerID: "p",
			id: "m",
		});
	});

	it("正文为空时只发附件提示", async () => {
		vi.mocked(uploadAttachments).mockResolvedValue(["a.txt"]);
		const client = {
			createSession: vi.fn(async () => ({ id: "s1" })),
			sendPrompt: vi.fn(async (_n: string, _s: string, text: string) => {
				expect(text).toBe("\n\n已上传到项目根目录：a.txt");
			}),
		} as unknown as ApiClient;

		await sendToProject(client, "n1", "/w", "", "k1", [{ uri: "file:///a.txt", name: "a.txt" }]);

		expect(client.sendPrompt).toHaveBeenCalledTimes(1);
	});
});

describe("sendToProject 命令", () => {
	it("有命令名时先上传附件，再建会话并调用 sendCommand", async () => {
		vi.mocked(uploadAttachments).mockResolvedValue(["a.txt"]);
		const calls: string[] = [];
		const client = {
			createSession: vi.fn(async () => {
				calls.push("create");
				return { id: "s1" };
			}),
			sendCommand: vi.fn(async (_n: string, _s: string, _c: string, text: string) => {
				calls.push("command");
				expect(text).toBe("HEAD~1\n\n已上传到项目根目录：a.txt");
			}),
			sendPrompt: vi.fn(),
		} as unknown as ApiClient;

		await sendToProject(
			client,
			"n1",
			"/w",
			"HEAD~1",
			"k1",
			[{ uri: "file:///a.txt", name: "a.txt" }],
			"opencode",
			"review",
		);

		expect(calls).toEqual(["create", "command"]);
		expect(client.sendCommand).toHaveBeenCalledWith(
			"n1",
			"s1",
			"review",
			"HEAD~1\n\n已上传到项目根目录：a.txt",
		);
		expect(client.sendPrompt).not.toHaveBeenCalled();
	});
});
