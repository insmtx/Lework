// 会话归档是写在用户偏好里的逻辑标记：控制面与移动端共用同一组键格式，
// 否则一端归档的会话在另一端会消失或串台。
export const SESSION_ARCHIVED_PREFIX = "session.archived.";

/** sessionArchiveKey 用节点 + 会话拼完整键，避免不同节点的同名会话互相影响。 */
export function sessionArchiveKey(nodeID: string, sessionID: string): string {
	return `${SESSION_ARCHIVED_PREFIX}${nodeID}.${sessionID}`;
}

/** archivedSessionKeys 从偏好里收集已归档会话的完整键；空值表示已取消归档。 */
export function archivedSessionKeys(preferences: Record<string, string>): Set<string> {
	const keys = new Set<string>();
	for (const [key, value] of Object.entries(preferences)) {
		if (key.startsWith(SESSION_ARCHIVED_PREFIX) && value.trim() !== "") {
			keys.add(key);
		}
	}
	return keys;
}

/** isSessionArchived 按完整键判断某个节点上的会话是否已归档。 */
export function isSessionArchived(
	keys: ReadonlySet<string>,
	nodeID: string,
	sessionID: string,
): boolean {
	return keys.has(sessionArchiveKey(nodeID, sessionID));
}

/** sessionArchiveValue 给出归档标记的偏好值：归档写 "1"，取消写空串。 */
export function sessionArchiveValue(archived: boolean): string {
	return archived ? "1" : "";
}

/** withSessionArchived 返回并入归档结果的新偏好对象，取消时直接删除键。 */
export function withSessionArchived(
	preferences: Record<string, string>,
	nodeID: string,
	sessionID: string,
	archived: boolean,
): Record<string, string> {
	const next = { ...preferences };
	const key = sessionArchiveKey(nodeID, sessionID);
	if (archived) {
		next[key] = sessionArchiveValue(true);
	} else {
		delete next[key];
	}
	return next;
}
