// @vitest-environment jsdom
import { fireEvent, render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { SpeechIndicator } from "./speech-indicator";

const mocks = vi.hoisted(() => ({
	useActiveSpeech: vi.fn(),
	useSpeechSourceVisible: vi.fn(),
	focusSpeechSource: vi.fn(),
}));

vi.mock("../use-speech", () => ({ useActiveSpeech: mocks.useActiveSpeech }));
vi.mock("../speech-visibility", () => ({
	useSpeechSourceVisible: mocks.useSpeechSourceVisible,
}));
vi.mock("../speech-focus", () => ({ focusSpeechSource: mocks.focusSpeechSource }));

describe("SpeechIndicator", () => {
	beforeEach(() => {
		vi.clearAllMocks();
	});

	it("没有来源或来源仍在屏上时不显示", () => {
		mocks.useActiveSpeech.mockReturnValue({ source: null, stop: vi.fn() });
		mocks.useSpeechSourceVisible.mockReturnValue(false);
		const { rerender } = render(<SpeechIndicator onOpen={vi.fn()} />);
		expect(screen.queryByText(/正在朗读/)).toBeNull();

		mocks.useActiveSpeech.mockReturnValue({
			source: { href: "/session/n/s", label: "会话回复" },
			stop: vi.fn(),
		});
		mocks.useSpeechSourceVisible.mockReturnValue(true);
		rerender(<SpeechIndicator onOpen={vi.fn()} />);
		expect(screen.queryByText(/正在朗读/)).toBeNull();
	});

	it("显示来源，点击条身跳回，点击停止停止", () => {
		const stop = vi.fn();
		const onOpen = vi.fn();
		mocks.useActiveSpeech.mockReturnValue({
			source: { href: "/session/n/s", label: "会话回复" },
			stop,
		});
		mocks.useSpeechSourceVisible.mockReturnValue(false);

		render(<SpeechIndicator onOpen={onOpen} />);
		fireEvent.click(screen.getByText(/正在朗读 · 会话回复/));
		expect(mocks.focusSpeechSource).toHaveBeenCalledTimes(1);
		expect(onOpen).toHaveBeenCalledWith("/session/n/s");
		fireEvent.click(screen.getByRole("button", { name: "停止" }));
		expect(stop).toHaveBeenCalledTimes(1);
	});
});
