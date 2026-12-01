import type { ApiClient } from "@lework/api";
import { afterEach, describe, expect, it, vi } from "vitest";
import { uploadAttachments } from "./attachments";

// expo-file-system 是原生模块，node 测试环境用内存替身拦截函数体内的动态 import。
vi.mock("expo-file-system", () => ({
	File: class {
		readonly type = "application/octet-stream";

		constructor(readonly uri: string) {}

		async bytes(): Promise<Uint8Array> {
			return new Uint8Array([104, 105]);
		}
	},
}));

class FakeFormData {
	entries: Array<[string, unknown, string?]> = [];
	append(key: string, value: unknown, filename?: string) {
		this.entries.push([key, value, filename]);
	}
}

afterEach(() => {
	vi.unstubAllGlobals();
});

describe("uploadAttachments", () => {
	it("逐个上传并返回最终路径", async () => {
		vi.stubGlobal("FormData", FakeFormData);
		const uploadFile = vi
			.fn()
			.mockResolvedValueOnce({ path: "a (1).pdf", size: 1 })
			.mockResolvedValueOnce({ path: "b.png", size: 2 });
		const client = { uploadFile } as unknown as ApiClient;

		const paths = await uploadAttachments(client, "n1", "/w", [
			{ uri: "file:///a.pdf", name: "a.pdf", mimeType: "application/pdf" },
			{ uri: "file:///b.png", name: "b.png", mimeType: "image/png" },
		]);

		expect(paths).toEqual(["a (1).pdf", "b.png"]);
		expect(uploadFile).toHaveBeenNthCalledWith(1, "n1", "/w", expect.any(FakeFormData));
	});

	it("把本地文件包成 expo/fetch 支持的 bytes 形态并保留原文件名", async () => {
		vi.stubGlobal("FormData", FakeFormData);
		const uploadFile = vi.fn().mockResolvedValueOnce({ path: "a.pdf", size: 2 });
		const client = { uploadFile } as unknown as ApiClient;

		await uploadAttachments(client, "n1", "/w", [
			{ uri: "file:///cache/uuid.pdf", name: "a.pdf", mimeType: "application/pdf" },
		]);

		const form = uploadFile.mock.calls[0]?.[2] as FakeFormData;
		const [key, value, filename] = form.entries[0] ?? [];
		expect(key).toBe("file");
		expect(filename).toBe("a.pdf");
		const part = value as {
			name: string;
			type: string;
			bytes: () => Promise<Uint8Array>;
		};
		expect(part.name).toBe("a.pdf");
		expect(part.type).toBe("application/pdf");
		expect(new TextDecoder().decode(await part.bytes())).toBe("hi");
	});
});
