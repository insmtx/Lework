import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { isCompletionEvent } from "./completion-sound";
import { COMPLETION_SOUND_DATA_URI } from "./completion-sound-data";

const play = vi.fn<() => Promise<void>>();
class FakeAudio {
	currentTime = 0;
	play = play;
}

beforeEach(() => {
	play.mockReset();
	play.mockResolvedValue(undefined);
	vi.stubGlobal("Audio", FakeAudio);
	vi.resetModules();
});

afterEach(() => {
	vi.unstubAllGlobals();
});

describe("isCompletionEvent", () => {
	it("treats succeeded and failed as completion", () => {
		expect(isCompletionEvent("session.execution.succeeded")).toBe(true);
		expect(isCompletionEvent("session.execution.failed")).toBe(true);
	});

	it("ignores interrupted and non-terminal events", () => {
		expect(isCompletionEvent("session.execution.interrupted")).toBe(false);
		expect(isCompletionEvent("session.execution.started")).toBe(false);
		expect(isCompletionEvent("session.text.delta")).toBe(false);
	});

	it("bundles the mobile done.wav as a wav data URI", () => {
		expect(COMPLETION_SOUND_DATA_URI.startsWith("data:audio/wav;base64,")).toBe(true);
	});
});

describe("playCompletionSound", () => {
	it("plays once per completion key inside the dedupe window", async () => {
		const { playCompletionSound } = await import("./completion-sound");
		playCompletionSound("node:ses_a:succeeded", 1_000);
		playCompletionSound("node:ses_a:succeeded", 2_000);
		expect(play).toHaveBeenCalledTimes(1);
	});

	it("keeps distinct sessions audible even when they finish together", async () => {
		const { playCompletionSound } = await import("./completion-sound");
		playCompletionSound("node:ses_a:succeeded", 1_000);
		playCompletionSound("node:ses_b:succeeded", 1_100);
		expect(play).toHaveBeenCalledTimes(2);
	});

	it("plays again after the dedupe window", async () => {
		const { playCompletionSound } = await import("./completion-sound");
		playCompletionSound("node:ses_a:succeeded", 1_000);
		playCompletionSound("node:ses_a:succeeded", 121_000);
		expect(play).toHaveBeenCalledTimes(2);
	});

	it("stays silent when the browser rejects autoplay", async () => {
		play.mockRejectedValue(new Error("NotAllowedError"));
		const { playCompletionSound } = await import("./completion-sound");
		expect(() => playCompletionSound("node:ses_a:succeeded", 1_000)).not.toThrow();
		await Promise.resolve();
	});

	it("survives a play() that does not return a promise", async () => {
		play.mockImplementation((() => undefined) as unknown as () => Promise<void>);
		const { playCompletionSound } = await import("./completion-sound");
		expect(() => playCompletionSound("node:ses_a:succeeded", 1_000)).not.toThrow();
	});

	it("does nothing when Audio is unavailable", async () => {
		vi.stubGlobal("Audio", undefined);
		const { playCompletionSound } = await import("./completion-sound");
		expect(() => playCompletionSound("node:ses_a:succeeded", 1_000)).not.toThrow();
		expect(play).not.toHaveBeenCalled();
	});
});
