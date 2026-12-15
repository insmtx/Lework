import type { NodeView, Session } from "./types";

export type Engine = "opencode" | "dsh" | "pi" | "codex";

/** sessionEngine 返回会话所属引擎；老控制面/老会话缺省 opencode。 */
export function sessionEngine(session: Pick<Session, "engine">): Engine {
	switch (session.engine) {
		case "dsh":
			return "dsh";
		case "pi":
			return "pi";
		case "codex":
			return "codex";
		default:
			return "opencode";
	}
}

/** engineLabel 是徽标文案：OpenCode / DSH / PI / Codex。 */
export function engineLabel(engine: Engine): string {
	if (engine === "dsh") return "DSH";
	if (engine === "pi") return "PI";
	return engine === "codex" ? "Codex" : "OpenCode";
}

/** availableEngines 列出节点可选引擎，顺序为 opencode、dsh、pi、codex。 */
export function availableEngines(
	node: Pick<NodeView, "capabilities"> | null | undefined,
): Engine[] {
	const engines: Engine[] = ["opencode"];
	if (node?.capabilities?.includes("engine.dsh")) engines.push("dsh");
	if (node?.capabilities?.includes("engine.pi")) engines.push("pi");
	if (node?.capabilities?.includes("engine.codex")) engines.push("codex");
	return engines;
}

/** hasTerminal 表示该引擎会话是否有终端入口（codex/pi 无 PTY，dsh 有原生终端）。 */
export function hasTerminal(engine: Engine): boolean {
	return engine !== "codex" && engine !== "pi";
}

/** hasAlwaysApproval 表示审批是否提供 always 选项；dsh/pi 只接受一次或拒绝。 */
export function hasAlwaysApproval(engine: Engine): boolean {
	return engine !== "dsh" && engine !== "pi";
}

/** hasModelSelection 表示节点上报了模型目录能力；旧节点隐藏入口。 */
export function hasModelSelection(
	node: Pick<NodeView, "capabilities"> | null | undefined,
): boolean {
	return node?.capabilities?.includes("model.list") ?? false;
}

/**
 * hasSessionFork 表示节点支持从历史消息分叉会话。
 *
 * 能力列表为空表示旧 agent 没上报，按「可能支持」处理；显式缺
 * session.fork 时隐藏入口，避免用户点了才收到 409。
 */
export function hasSessionFork(node: Pick<NodeView, "capabilities"> | null | undefined): boolean {
	const capabilities = node?.capabilities;
	if (!capabilities || capabilities.length === 0) return true;
	return capabilities.includes("session.fork");
}
