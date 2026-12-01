import { describe, expect, it } from "vitest";
import { isCompletionEvent } from "./completion-sound";
import { COMPLETION_SOUND_DATA_URI } from "./completion-sound-data";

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
