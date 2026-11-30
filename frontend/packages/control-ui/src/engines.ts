import type { NodeView, Session } from "./types";

export type Engine = "opencode" | "codex";

/** sessionEngine 返回会话所属引擎；老控制面/老会话缺省 opencode。 */
export function sessionEngine(session: Pick<Session, "engine">): Engine {
	return session.engine === "codex" ? "codex" : "opencode";
}

/** engineLabel 是徽标文案：OpenCode / Codex。 */
export function engineLabel(engine: Engine): string {
	return engine === "codex" ? "Codex" : "OpenCode";
}

/** availableEngines 列出节点可选引擎；含 engine.codex capability 时才加 codex。 */
export function availableEngines(
	node: Pick<NodeView, "capabilities"> | null | undefined,
): Engine[] {
	// opencode 是默认引擎，老 agent 不上报 capability 也始终可选。
	if (node?.capabilities?.includes("engine.codex")) return ["opencode", "codex"];
	return ["opencode"];
}

/** hasTerminal 表示该引擎会话是否有终端入口（codex 无 PTY）。 */
export function hasTerminal(engine: Engine): boolean {
	return engine !== "codex";
}
