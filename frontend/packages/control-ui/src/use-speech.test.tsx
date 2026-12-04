// @vitest-environment jsdom
import { act, renderHook } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

// 浏览器语音引擎在 jsdom 里不可用：桩成“等人手动结束”，朗读中不会同步清空来源。
const engine = vi.hoisted(() => ({
	calls: [] as Array<{ done: () => void }>,
	speak: vi.fn((_text: string, _settings: unknown, done: () => void) => {
		engine.calls.push({ done });
	}),
	stop: vi.fn(),
}));

vi.mock("./speech-engine", () => ({ createBrowserSpeechEngine: () => engine }));
vi.mock("@lework/store", () => ({
	readStoredSpeechRate: () => null,
	readStoredSpeechVoice: () => null,
}));

import { useActiveSpeech, useSpeech } from "./use-speech";

afterEach(() => {
	engine.calls.length = 0;
	engine.speak.mockClear();
	engine.stop.mockClear();
});

describe("useSpeech", () => {
	it("toggle 把来源交给全局提示条，停止后清空", () => {
		const source = { href: "/workspaces/console?node=n&session=s", label: "会话回复" };
		const { result } = renderHook(() => {
			const speech = useSpeech({ key: "a", text: "一。", done: true, source });
			return { speech, active: useActiveSpeech() };
		});

		expect(result.current.active.source).toBeNull();
		act(() => result.current.speech.toggle());
		expect(result.current.active.source).toEqual(source);
		act(() => result.current.active.stop());
		expect(result.current.active.source).toBeNull();
	});
});
