import { describe, expect, it } from "vitest";
import {
	dayLabel,
	formatCosts,
	formatDuration,
	formatDurationLive,
	formatTokens,
	usageRange,
} from "./format";

describe("mobile usage formatting", () => {
	it("formats durations and tokens", () => {
		expect(formatDuration(0)).toBe("—");
		expect(formatDuration(125_000)).toBe("2m5s");
		expect(formatDuration(3 * 3_600_000 + 42 * 60_000)).toBe("3h42m");
		expect(formatTokens(12_400)).toBe("12k");
	});

	it("keeps seconds while a value is ticking", () => {
		expect(formatDurationLive(0)).toBe("0ms");
		expect(formatDurationLive(820)).toBe("820ms");
		expect(formatDurationLive(3_200)).toBe("3.2s");
		expect(formatDurationLive(125_000)).toBe("2m5s");
		expect(formatDurationLive(3 * 3_600_000 + 42 * 60_000 + 8_000)).toBe("3h42m8s");
	});

	it("keeps currencies separate", () => {
		expect(
			formatCosts([
				{ currency: "EUR", micros: 1_000_000 },
				{ currency: "USD", micros: 2_000_000 },
			]),
		).toBe("€1.00 + $2.00");
	});

	it("shortens day bucket keys", () => {
		expect(dayLabel("2026-12-13")).toBe("12/13");
		expect(dayLabel("2026-01-05T00:00:00Z")).toBe("1/5");
	});

	it("covers whole days", () => {
		const range = usageRange("today", new Date(2026, 11, 13, 15, 30));
		expect(new Date(range.from).getHours()).toBe(0);
		expect(new Date(range.to).getDate()).toBe(14);
	});
});
