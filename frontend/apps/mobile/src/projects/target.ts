import type { TaskSelection } from "./model";

/** StoredTarget 是本机记住的新任务目标；projectKey 为 null 表示「我的目录」。 */
export interface StoredTarget {
	nodeID: string;
	projectKey: string | null;
}

/** TargetKV 是目标持久化的最小接口，便于在测试里注入内存实现。 */
export interface TargetKV {
	getItem(key: string): Promise<string | null>;
	setItem(key: string, value: string): Promise<void>;
}

export const TARGET_STORAGE_KEY = "lework.newtask.target.v1";

/** parseStoredTarget 解析本地记录；坏数据一律当作没记过，避免把界面卡死。 */
export function parseStoredTarget(raw: string | null): StoredTarget | null {
	if (!raw) return null;
	try {
		const value: unknown = JSON.parse(raw);
		if (typeof value !== "object" || value === null) return null;
		const record = value as Record<string, unknown>;
		const nodeID = record.nodeID;
		const projectKey = record.projectKey;
		if (typeof nodeID !== "string" || nodeID === "") return null;
		if (projectKey !== null && typeof projectKey !== "string") return null;
		return { nodeID, projectKey: projectKey === "" ? null : projectKey };
	} catch {
		return null;
	}
}

/** storedTargetSelection 只在目标节点仍可新建会话时恢复；项目失效交给解析函数回落。 */
export function storedTargetSelection(
	stored: StoredTarget | null,
	usableNodeIDs: string[],
): TaskSelection | null {
	if (!stored || !usableNodeIDs.includes(stored.nodeID)) return null;
	return { nodeID: stored.nodeID, projectKey: stored.projectKey };
}

export interface TargetStore {
	load(): Promise<StoredTarget | null>;
	save(target: StoredTarget): Promise<void>;
}

export function createTargetStore(kv: TargetKV): TargetStore {
	return {
		async load() {
			try {
				return parseStoredTarget(await kv.getItem(TARGET_STORAGE_KEY));
			} catch {
				return null;
			}
		},
		async save(target) {
			await kv.setItem(TARGET_STORAGE_KEY, JSON.stringify(target));
		},
	};
}
