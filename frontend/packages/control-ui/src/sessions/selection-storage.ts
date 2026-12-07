/**
 * 控制台选中会话（节点 + 会话）的本地持久化。
 *
 * 只服务于「回到控制台时恢复上次会话」；URL 中的显式选中优先于这里。
 * 存储损坏、被禁用都按没有处理，不能让侧栏因此崩溃。
 */
export const SELECTION_STORAGE_KEY = "lework.console.selection";

export type ConsoleSelection = {
	nodeID: string;
	sessionID: string;
};

function storage(): Storage | null {
	if (typeof window === "undefined") return null;
	try {
		return window.localStorage;
	} catch {
		return null;
	}
}

export function readPersistedSelection(): ConsoleSelection | null {
	try {
		const raw = storage()?.getItem(SELECTION_STORAGE_KEY);
		if (!raw) return null;
		const parsed: unknown = JSON.parse(raw);
		if (!isSelection(parsed)) return null;
		return parsed;
	} catch {
		return null;
	}
}

export function persistSelection(selection: ConsoleSelection): void {
	try {
		storage()?.setItem(SELECTION_STORAGE_KEY, JSON.stringify(selection));
	} catch {
		// 存储不可用时只是失去恢复能力，不影响当前会话。
	}
}

export function clearPersistedSelection(): void {
	try {
		storage()?.removeItem(SELECTION_STORAGE_KEY);
	} catch {
		// 同上。
	}
}

function isSelection(value: unknown): value is ConsoleSelection {
	if (!value || typeof value !== "object") return false;
	const candidate = value as Record<string, unknown>;
	return (
		typeof candidate.nodeID === "string" &&
		candidate.nodeID.length > 0 &&
		typeof candidate.sessionID === "string" &&
		candidate.sessionID.length > 0
	);
}
