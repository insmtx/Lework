import { afterEach, describe, expect, it, vi } from "vitest";

import {
	readStoredSpeechRate,
	readStoredSpeechVoice,
	SPEECH_RATE_STORAGE_KEY,
	SPEECH_VOICE_STORAGE_KEY,
	writeStoredSpeechRate,
	writeStoredSpeechVoice,
} from "./speechStorage";

afterEach(() => {
	window.localStorage.clear();
	vi.restoreAllMocks();
});

describe("speechStorage", () => {
	it("没有保存过时返回空值", () => {
		expect(readStoredSpeechVoice()).toBeNull();
		expect(readStoredSpeechRate()).toBeNull();
	});

	it("音色与语速可以往返读写", () => {
		writeStoredSpeechVoice("voice-1");
		writeStoredSpeechRate(1.25);
		expect(readStoredSpeechVoice()).toBe("voice-1");
		expect(readStoredSpeechRate()).toBe(1.25);
		expect(window.localStorage.getItem(SPEECH_VOICE_STORAGE_KEY)).toBe("voice-1");
		expect(window.localStorage.getItem(SPEECH_RATE_STORAGE_KEY)).toBe("1.25");
	});

	it("空音色与非法语速读回空值", () => {
		writeStoredSpeechVoice("");
		window.localStorage.setItem(SPEECH_RATE_STORAGE_KEY, "fast");
		expect(readStoredSpeechVoice()).toBeNull();
		expect(readStoredSpeechRate()).toBeNull();
	});

	it("localStorage 抛错时不崩", () => {
		vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
			throw new Error("denied");
		});
		vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
			throw new Error("quota");
		});
		expect(readStoredSpeechVoice()).toBeNull();
		expect(readStoredSpeechRate()).toBeNull();
		expect(() => writeStoredSpeechVoice("v")).not.toThrow();
		expect(() => writeStoredSpeechRate(1)).not.toThrow();
	});
});
