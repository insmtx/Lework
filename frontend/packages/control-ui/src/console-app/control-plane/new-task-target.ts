export const NEW_TASK_TARGET_STORAGE_KEY = "lework-newtask-target";

/** NewTaskTarget 是本机记住的新任务目标；projectKey 为空串表示「我的目录」。 */
export interface NewTaskTarget {
	nodeID: string;
	projectKey: string;
}

/** parseNewTaskTarget 容错解析本地记录；坏数据视为没有记录。 */
export function parseNewTaskTarget(raw: string | null): NewTaskTarget | null {
	if (!raw) return null;
	try {
		const value: unknown = JSON.parse(raw);
		if (typeof value !== "object" || value === null) return null;
		const record = value as Record<string, unknown>;
		const nodeID = record.nodeID;
		const projectKey = record.projectKey;
		if (typeof nodeID !== "string" || nodeID === "") return null;
		if (typeof projectKey !== "string") return null;
		return { nodeID, projectKey };
	} catch {
		return null;
	}
}

export function readNewTaskTarget(): NewTaskTarget | null {
	if (typeof window === "undefined") return null;
	try {
		return parseNewTaskTarget(window.localStorage.getItem(NEW_TASK_TARGET_STORAGE_KEY));
	} catch {
		return null;
	}
}

export function writeNewTaskTarget(target: NewTaskTarget): void {
	if (typeof window === "undefined") return;
	try {
		window.localStorage.setItem(NEW_TASK_TARGET_STORAGE_KEY, JSON.stringify(target));
	} catch {
		// 隐私模式或配额满时保持内存态即可。
	}
}
