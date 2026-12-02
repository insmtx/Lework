"use client";

import {
	advance,
	parseWatermarks,
	pruneWatermarks,
	READ_KEY,
	serializeWatermarks,
	type Watermarks,
	watermarkKey,
} from "@lework/api";

/**
 * 已读水位存在 localStorage：单设备偏好，不需要进控制面。
 *
 * shortcut: 只保留最近 40 条；被挤掉的旧会话最坏多亮一次未读圆点，
 * 需要更长期的历史时再换 IndexedDB。
 */
export function readWatermarks(): Watermarks {
	if (typeof window === "undefined") return {};
	try {
		return parseWatermarks(window.localStorage.getItem(READ_KEY));
	} catch {
		return {};
	}
}

export function writeWatermarks(watermarks: Watermarks): void {
	try {
		window.localStorage.setItem(READ_KEY, serializeWatermarks(watermarks));
	} catch {
		// 隐私模式下写不进去，本轮未读计算照常使用内存值。
	}
}

/** markRead 返回只前进过的水位；没有变化时返回同一个引用。 */
export function markRead(
	watermarks: Watermarks,
	nodeID: string,
	sessionID: string,
	at = Date.now(),
): Watermarks {
	const next = advance(watermarks, watermarkKey(nodeID, sessionID), at);
	if (next === watermarks) return watermarks;
	const pruned = pruneWatermarks(next, []);
	writeWatermarks(pruned);
	return pruned;
}
