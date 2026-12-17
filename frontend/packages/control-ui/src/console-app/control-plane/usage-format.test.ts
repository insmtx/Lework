import { describe, expect, it } from "vitest";
import {
	dayLabel,
	formatCosts,
	formatDuration,
	formatDurationLive,
	formatDurationTick,
	formatTokens,
	hourLabel,
	hourlyBuckets,
	sharePercent,
	totalInputTokens,
	usageRange,
} from "./usage-format";

describe("usage formatting", () => {
	it("formats durations by magnitude", () => {
		expect(formatDuration(0)).toBe("—");
		expect(formatDuration(42_000)).toBe("42s");
		expect(formatDuration(125_000)).toBe("2m5s");
		expect(formatDuration(3 * 3_600_000 + 42 * 60_000)).toBe("3h42m");
	});

	it("keeps seconds while a value is ticking", () => {
		expect(formatDurationLive(0)).toBe("0ms");
		expect(formatDurationLive(820)).toBe("820ms");
		expect(formatDurationLive(3_200)).toBe("3.2s");
		expect(formatDurationLive(42_000)).toBe("42s");
		expect(formatDurationLive(125_000)).toBe("2m5s");
		expect(formatDurationLive(3 * 3_600_000 + 42 * 60_000 + 8_000)).toBe("3h42m8s");
	});

	it("keeps multi-currency costs separate", () => {
		expect(formatCosts([])).toBe("—");
		expect(formatCosts([{ currency: "USD", micros: 1_230_000 }])).toBe("$1.23");
		expect(
			formatCosts([
				{ currency: "EUR", micros: 1_000_000 },
				{ currency: "USD", micros: 2_000_000 },
			]),
		).toBe("€1.00 + $2.00");
		expect(formatCosts([{ currency: "CHF", micros: 500_000 }])).toBe("0.50 CHF");
	});

	it("formats compact axis ticks", () => {
		expect(formatDurationTick(0)).toBe("0");
		expect(formatDurationTick(42_000)).toBe("42s");
		expect(formatDurationTick(125_000)).toBe("2.1m");
		expect(formatDurationTick(3_600_000)).toBe("1h");
	});

	it("computes integer shares and guards zero totals", () => {
		expect(sharePercent(25, 100)).toBe(25);
		expect(sharePercent(1, 3)).toBe(33);
		expect(sharePercent(1, 0)).toBe(0);
	});

	it("adds cached prompt tokens into total input", () => {
		expect(totalInputTokens(1_000)).toBe(1_000);
		expect(totalInputTokens(1_000, 9_000, 500)).toBe(10_500);
	});

	it("abbreviates tokens in 万/亿", () => {
		expect(formatTokens(999)).toBe("999");
		expect(formatTokens(12_400)).toBe("1.2万");
		expect(formatTokens(1_500_000)).toBe("150万");
		expect(formatTokens(150_000_000)).toBe("1.5亿");
	});

	it("shortens day bucket keys", () => {
		expect(dayLabel("2026-12-13")).toBe("12/13");
		expect(dayLabel("2026-01-05T00:00:00Z")).toBe("1/5");
		expect(dayLabel("not-a-date")).toBe("not-a-date");
	});

	it("labels and fills hourly buckets", () => {
		expect(hourLabel("2026-12-13T14:00")).toBe("14:00");
		expect(hourLabel("2026-12-13")).toBe("2026-12-13");
		const filled = hourlyBuckets(
			[{ key: "2026-12-13T09:00", turns: 2, runtime_ms: 5000, sessions: 1, costs: [] }],
			new Date(2026, 11, 13, 15, 0),
		);
		expect(filled).toHaveLength(24);
		expect(filled[9]).toMatchObject({ key: "2026-12-13T09:00", turns: 2, runtime_ms: 5000 });
		expect(filled[0]).toMatchObject({ key: "2026-12-13T00:00", turns: 0 });
	});

	it("covers whole days for each preset", () => {
		const now = new Date(2026, 11, 13, 15, 30);
		const week = usageRange("7d", now);
		const start = new Date(week.from);
		const end = new Date(week.to);
		expect(start.getDate()).toBe(7);
		expect(start.getHours()).toBe(0);
		expect(end.getDate()).toBe(14);
		expect(end.getHours()).toBe(0);
	});
});
