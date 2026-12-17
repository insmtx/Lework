import type { UsageBucket, UsageCost } from "@lework/api";

/** UsagePreset 是顶部时间范围快捷项。 */
export type UsagePreset = "today" | "7d" | "30d";

/**
 * usageRange 返回整天的查询窗口：结束取明天 0 点，避免「今天」只剩半天。
 * 时间按设备本地时区，接口的 tz 用同一个时区。
 */
export function usageRange(
	preset: UsagePreset,
	now: Date = new Date(),
): { from: string; to: string } {
	const start = new Date(now.getFullYear(), now.getMonth(), now.getDate());
	if (preset === "7d") start.setDate(start.getDate() - 6);
	if (preset === "30d") start.setDate(start.getDate() - 29);
	const end = new Date(now.getFullYear(), now.getMonth(), now.getDate() + 1);
	return { from: start.toISOString(), to: end.toISOString() };
}

/** dayLabel 把日期分桶键压成 M/D，用作趋势图刻度。 */
export function dayLabel(key: string): string {
	const match = /^(\d{4})-(\d{2})-(\d{2})/.exec(key);
	return match ? `${Number(match[2])}/${Number(match[3])}` : key;
}

/** hourLabel 把 2026-12-13T14:00 这类小时桶压成 14:00。 */
export function hourLabel(key: string): string {
	const match = /T(\d{2}):/.exec(key);
	return match ? `${match[1]}:00` : key;
}

/** hourlyBuckets 补齐当天 00:00–23:00 共 24 个桶，没有用量的时段也占位。 */
export function hourlyBuckets(buckets: UsageBucket[], now: Date = new Date()): UsageBucket[] {
	const byKey = new Map(buckets.map((bucket) => [bucket.key, bucket]));
	const date = `${now.getFullYear()}-${String(now.getMonth() + 1).padStart(2, "0")}-${String(now.getDate()).padStart(2, "0")}`;
	return Array.from({ length: 24 }, (_, hour) => {
		const key = `${date}T${String(hour).padStart(2, "0")}:00`;
		return byKey.get(key) ?? { key, turns: 0, runtime_ms: 0, sessions: 0, costs: [] };
	});
}

/** localTimezone 给出接口需要的 IANA 时区名。 */
export function localTimezone(): string {
	return Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
}

/** formatDuration 把毫秒压成 3h42m / 42m / 42s。 */
export function formatDuration(ms: number): string {
	if (!Number.isFinite(ms) || ms <= 0) return "—";
	const total = Math.round(ms / 1000);
	const hours = Math.floor(total / 3600);
	const minutes = Math.floor((total % 3600) / 60);
	const seconds = total % 60;
	if (hours > 0) return `${hours}h${minutes}m`;
	if (minutes > 0) return `${minutes}m${seconds}s`;
	return `${seconds}s`;
}

/**
 * formatDurationLive 给运行中的读数保留秒，调秒级刷新才看得出在走。
 *
 * 十秒内保留一位小数、一秒内用毫秒，工具调用这种短过程也有可见变化；
 * 读数静止后仍用 formatDuration。
 */
export function formatDurationLive(ms: number): string {
	if (!Number.isFinite(ms) || ms < 0) return "0ms";
	if (ms < 1000) return `${Math.round(ms)}ms`;
	if (ms < 10_000) return `${(ms / 1000).toFixed(1)}s`;
	const total = Math.round(ms / 1000);
	const hours = Math.floor(total / 3600);
	const minutes = Math.floor((total % 3600) / 60);
	const seconds = total % 60;
	if (hours > 0) return `${hours}h${minutes}m${seconds}s`;
	if (minutes > 0) return `${minutes}m${seconds}s`;
	return `${seconds}s`;
}

/** formatDurationTick 给坐标轴用更短的时长刻度。 */
export function formatDurationTick(ms: number): string {
	if (!Number.isFinite(ms) || ms <= 0) return "0";
	const total = ms / 1000;
	if (total >= 3600) return `${trimTick(total / 3600)}h`;
	if (total >= 60) return `${trimTick(total / 60)}m`;
	return `${trimTick(total)}s`;
}

function trimTick(value: number): string {
	const rounded = Math.round(value * 10) / 10;
	return Number.isInteger(rounded) ? String(rounded) : rounded.toFixed(1);
}

/** sharePercent 返回整数占比；总量为 0 时返回 0。 */
export function sharePercent(value: number, total: number): number {
	if (!Number.isFinite(value) || !Number.isFinite(total) || total <= 0) return 0;
	return Math.round((value / total) * 100);
}

/**
 * durationAxis 把峰值抬到整段时长，避免坐标轴出现 27m、1.4h 这类刻度。
 */
export function durationAxis(maxMs: number, sections = 4): { maxValue: number; labels: string[] } {
	const steps = [
		1000, 2000, 5000, 10_000, 15_000, 30_000, 60_000, 300_000, 600_000, 900_000, 1_800_000,
		3_600_000, 7_200_000, 10_800_000, 21_600_000, 43_200_000, 86_400_000,
	];
	const raw = Math.max(maxMs, 1) / sections;
	const step =
		steps.find((candidate) => candidate >= raw) ?? Math.ceil(raw / 86_400_000) * 86_400_000;
	const top = step * sections;
	return axisOf(top, sections, formatDurationTick);
}

/** countAxis 给轮次坐标轴取整数刻度；峰值很小时自动减少分段。 */
export function countAxis(max: number, sections = 4): { maxValue: number; labels: string[] } {
	const safeSections = Math.max(1, Math.min(sections, Math.ceil(max)));
	const top = Math.ceil(Math.max(max, 1) / safeSections) * safeSections;
	return axisOf(top, safeSections, (value) => String(Math.round(value)));
}

function axisOf(
	top: number,
	sections: number,
	format: (value: number) => string,
): { maxValue: number; labels: string[] } {
	return {
		maxValue: top,
		labels: Array.from({ length: sections + 1 }, (_, index) => format((top * index) / sections)),
	};
}

/** totalInputTokens 合成实际输入；引擎的 input 不含缓存读写，缓存读只是输入的一部分。 */
export function totalInputTokens(input: number, cacheRead = 0, cacheWrite = 0): number {
	return input + cacheRead + cacheWrite;
}

/** formatTokens 用 万/亿 缩写。 */
export function formatTokens(value: number): string {
	if (!Number.isFinite(value) || value <= 0) return "0";
	if (value >= 100_000_000) return `${trimTokenUnit(value / 100_000_000)}亿`;
	if (value >= 10_000) return `${trimTokenUnit(value / 10_000)}万`;
	return String(value);
}

function trimTokenUnit(value: number): number {
	return Number(value.toFixed(1));
}

const symbols: Record<string, string> = { USD: "$", EUR: "€", CNY: "¥", GBP: "£", JPY: "¥" };

/** formatCost 把微单位金额按币种展示。 */
export function formatCost(currency: string, micros: number): string {
	const amount = micros / 1_000_000;
	const symbol = symbols[currency];
	if (symbol) return `${symbol}${amount.toFixed(2)}`;
	return currency ? `${amount.toFixed(2)} ${currency}` : amount.toFixed(2);
}

/** formatCosts 并行展示多币种；没有成本时返回破折号。 */
export function formatCosts(costs: UsageCost[] | undefined): string {
	if (!costs || costs.length === 0) return "—";
	return costs.map((cost) => formatCost(cost.currency, cost.micros)).join(" + ");
}
