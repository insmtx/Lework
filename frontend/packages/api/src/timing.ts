import type { ContentPart, EventTiming, Message } from "./types";

/** timingDurationMs 优先使用显式耗时，否则只在起止时间合法时计算差值，不猜 0。 */
export function timingDurationMs(timing?: EventTiming | null): number | undefined {
	if (!timing) return undefined;
	if (
		typeof timing.duration_ms === "number" &&
		Number.isFinite(timing.duration_ms) &&
		timing.duration_ms >= 0
	) {
		return timing.duration_ms;
	}
	const startedAt = timing.started_at ?? 0;
	const completedAt = timing.completed_at ?? 0;
	if (startedAt > 0 && completedAt > 0 && completedAt >= startedAt) {
		return completedAt - startedAt;
	}
	return undefined;
}

/** formatDuration 用人类尺度的时长替代原始毫秒数。 */
export function formatDuration(ms: number): string {
	if (ms < 1000) return `${Math.round(ms)}ms`;
	if (ms < 60_000) return `${(ms / 1000).toFixed(1)}s`;
	const minutes = Math.floor(ms / 60_000);
	const seconds = Math.round((ms % 60_000) / 1000);
	return `${minutes}m${seconds}s`;
}

/** formatTimingDuration 统一展示耗时文案；有 timing 但无法计算时明确标为未知。 */
export function formatTimingDuration(timing?: EventTiming | null): string | undefined {
	if (!timing) return undefined;
	const ms = timingDurationMs(timing);
	return ms === undefined ? "耗时未知" : formatDuration(ms);
}

/** timingKey 是实时 timing map 与 part 匹配共用的稳定键。 */
export function timingKey(timing: Pick<EventTiming, "kind" | "id">): string {
	return `${timing.kind}:${timing.id ?? ""}`;
}

/** applyTimingEvent 把带 id 的实时 timing 合并进不可变 map；空事件保持原引用。 */
export function applyTimingEvent(
	timings: ReadonlyMap<string, EventTiming>,
	timing?: EventTiming,
): ReadonlyMap<string, EventTiming> {
	if (!timing?.id) return timings;
	const next = new Map(timings);
	next.set(timingKey(timing), timing);
	return next;
}

function partTimingKey(
	messageID: string,
	part: ContentPart,
	ordinals: Record<"reasoning" | "text", number>,
): string | undefined {
	if (part.type === "tool") {
		return timingKey({ kind: "tool", id: part.callID });
	}
	if (part.type !== "reasoning" && part.type !== "text") return undefined;
	const kind = part.type;
	const ordinal = ordinals[kind];
	ordinals[kind] += 1;
	return timingKey({ kind, id: `${messageID}:${kind}:${ordinal}` });
}

/**
 * overlayTimings 用实时 derived timing 补齐快照中缺失的 part timing。
 *
 * 快照里已有的 timing 是最终权威值；实时 engine timing 不补，避免把未落历史的值
 * 伪装成持久数据。未改动的消息与 part 保持原对象引用，避免 React memo 失效。
 */
export function overlayTimings(
	messages: readonly Message[],
	timings: ReadonlyMap<string, EventTiming>,
): Message[] {
	const index = new Map<string, EventTiming>();
	for (const timing of timings.values()) {
		if (timing.id) index.set(timingKey(timing), timing);
	}

	let anyChanged = false;
	const result = messages.map((message) => {
		if (!message.parts || message.parts.length === 0) return message;
		const ordinals: Record<"reasoning" | "text", number> = { reasoning: 0, text: 0 };
		let changed = false;
		const parts = message.parts.map((part) => {
			const key = partTimingKey(message.id, part, ordinals);
			if (part.timing !== undefined || !key) return part;
			const candidate = index.get(key);
			if (candidate?.source !== "derived") return part;
			changed = true;
			return { ...part, timing: candidate };
		});
		if (!changed) return message;
		anyChanged = true;
		return { ...message, parts };
	});
	if (!anyChanged) return messages as Message[];
	return result;
}

/** summarizeTimings 汇总一组同层 timing；运行中优先显示最早开始时间，否则累计已知时长。 */
export function summarizeTimings(timings: readonly EventTiming[]): {
	startedAt?: number;
	label?: string;
	unknown: boolean;
} {
	if (timings.length === 0) return { unknown: false };

	let earliestRunning: number | undefined;
	let sum = 0;
	let known = 0;
	for (const timing of timings) {
		if (
			timing.status === "running" &&
			typeof timing.started_at === "number" &&
			timing.started_at > 0 &&
			(earliestRunning === undefined || timing.started_at < earliestRunning)
		) {
			earliestRunning = timing.started_at;
		}
		const ms = timingDurationMs(timing);
		if (ms !== undefined) {
			sum += ms;
			known += 1;
		}
	}

	const unknown = known < timings.length;
	if (earliestRunning !== undefined) return { startedAt: earliestRunning, unknown };
	if (!unknown) return { label: formatDuration(sum), unknown: false };
	if (known > 0) return { label: `${formatDuration(sum)} · 耗时未知`, unknown: true };
	return { label: "耗时未知", unknown: true };
}
