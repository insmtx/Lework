import type { UsageBucket, UsageCost } from "@lework/api";

/** UsagePreset 是顶部时间范围快捷项。 */
export type UsagePreset = "today" | "7d" | "30d";

/**
 * usageRange 返回整天的查询窗口：结束取明天 0 点，避免「今天」只剩半天。
 *
 * 时间以浏览器本地时区为准，接口的 tz 也用同一个时区，分桶因此和用户
 * 看到的日期一致。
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

/** formatDuration 把毫秒压成 3h42m / 42m / 42s 这类一读就懂的长度。 */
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
 * 读数静止后仍用 formatDuration，避免历史数据一直挂着秒。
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

/**
 * formatDurationTick 给坐标轴用更短的时长刻度，2h42m 会挤坏窄轴。
 */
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

/** sharePercent 返回整数占比；总量为 0 时不显示百分比而不是算出 NaN。 */
export function sharePercent(value: number, total: number): number {
	if (!Number.isFinite(value) || !Number.isFinite(total) || total <= 0) return 0;
	return Math.round((value / total) * 100);
}

/** totalInputTokens 合成实际输入；引擎的 input 不含缓存读写，缓存读只是输入的一部分。 */
export function totalInputTokens(input: number, cacheRead = 0, cacheWrite = 0): number {
	return input + cacheRead + cacheWrite;
}

/** formatTokens 用 万/亿 缩写，避免数字把卡片撑破。 */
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

/** formatCost 把微单位金额按币种展示；未知币种带代码后缀。 */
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

/** totalMicros 只用于单币种排序；多币种时调用方不应展示这个数。 */
export function totalMicros(costs: UsageCost[] | undefined): number {
	return (costs ?? []).reduce((sum, cost) => sum + cost.micros, 0);
}
