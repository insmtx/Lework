import { describe, expect, it } from "vitest";
import { formatCosts, formatDuration, formatTokens, usageRange } from "./format";

describe("mobile usage formatting", () => {
	it("formats durations and tokens", () => {
		expect(formatDuration(0)).toBe("—");
		expect(formatDuration(125_000)).toBe("2m5s");
		expect(formatDuration(3 * 3_600_000 + 42 * 60_000)).toBe("3h42m");
		expect(formatTokens(12_400)).toBe("12k");
	});

	it("keeps currencies separate", () => {
		expect(
			formatCosts([
				{ currency: "EUR", micros: 1_000_000 },
				{ currency: "USD", micros: 2_000_000 },
			]),
		).toBe("€1.00 + $2.00");
	});

	it("covers whole days", () => {
		const range = usageRange("today", new Date(2026, 11, 13, 15, 30));
		expect(new Date(range.from).getHours()).toBe(0);
		expect(new Date(range.to).getDate()).toBe(14);
	});
});
