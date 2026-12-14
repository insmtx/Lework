// @vitest-environment jsdom
import "@testing-library/jest-dom/vitest";
import { act, cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { LiveDuration } from "./live-duration";

afterEach(() => {
	cleanup();
	vi.useRealTimers();
});

describe("LiveDuration", () => {
	it("在已完成总量上逐秒加上本轮运行时间", () => {
		vi.useFakeTimers();
		vi.setSystemTime(10_000);
		render(<LiveDuration baseMs={5_000} startedAt={8_000} />);

		expect(screen.getByText("7.0s")).toBeInTheDocument();

		act(() => {
			vi.advanceTimersByTime(2_000);
		});
		expect(screen.getByText("9.0s")).toBeInTheDocument();
	});
});
