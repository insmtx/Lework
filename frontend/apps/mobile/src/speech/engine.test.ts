import { afterEach, describe, expect, it, vi } from "vitest";

const speech = vi.hoisted(() => ({
	getAvailableVoicesAsync: vi.fn(),
	speak: vi.fn(),
	stop: vi.fn(),
}));

vi.mock("expo-speech", () => speech);

const settle = () => new Promise((resolve) => setTimeout(resolve, 0));

async function loadEngine() {
	vi.resetModules();
	return import("./engine");
}

afterEach(() => {
	speech.getAvailableVoicesAsync.mockReset();
	speech.speak.mockReset();
	speech.stop.mockReset();
});

describe("createMobileSpeechEngine", () => {
	it("首次取语音列表为空时仍使用已选音色", async () => {
		speech.getAvailableVoicesAsync.mockResolvedValue([]);
		const { createMobileSpeechEngine } = await loadEngine();
		await settle();

		createMobileSpeechEngine().speak("你好。", { voiceID: "zh-voice", rate: 1 }, () => undefined);

		expect(speech.speak).toHaveBeenCalledWith(
			"你好。",
			expect.objectContaining({ voice: "zh-voice" }),
		);
	});

	it("列表里没有已选音色时回退系统默认", async () => {
		speech.getAvailableVoicesAsync.mockResolvedValue([
			{ identifier: "other", name: "Other", language: "zh-CN" },
		]);
		const { createMobileSpeechEngine } = await loadEngine();
		await settle();

		createMobileSpeechEngine().speak("你好。", { voiceID: "gone", rate: 1 }, () => undefined);

		const options = speech.speak.mock.calls[0]?.[1] as Record<string, unknown>;
		expect(options.voice).toBeUndefined();
		expect(options.language).toBe("zh-CN");
	});
});
