import { describe, expect, it } from "vitest";

import {
	enterSpeechSource,
	speechSourceVisible,
	subscribeSpeechVisibility,
} from "./speech-visibility";

describe("speech visibility", () => {
	it("进入/离开成对增减，归零后通知订阅者", () => {
		const seen: boolean[] = [];
		const unsubscribe = subscribeSpeechVisibility(() => seen.push(speechSourceVisible()));
		const leaveA = enterSpeechSource();
		const leaveB = enterSpeechSource();
		leaveA();
		leaveB();
		leaveB(); // 重复离开不再减
		expect(speechSourceVisible()).toBe(false);
		expect(seen).toEqual([true, true, true, false]);
		unsubscribe();
	});
});
