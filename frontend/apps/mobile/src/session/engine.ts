export type Engine = "opencode" | "dsh" | "codex";

/** sessionEngine 返回会话所属引擎；老控制面/老会话缺省 opencode。 */
export function sessionEngine(session: { engine?: string }): Engine {
	return session.engine === "dsh" ? "dsh" : session.engine === "codex" ? "codex" : "opencode";
}

/** engineLabel 是徽标文案：OpenCode / DSH / Codex。 */
export function engineLabel(engine: Engine): string {
	if (engine === "dsh") return "DSH";
	return engine === "codex" ? "Codex" : "OpenCode";
}

/** availableEngines 列出节点可选引擎，顺序为 opencode、dsh、codex。 */
export function availableEngines(node: { capabilities?: string[] } | null | undefined): Engine[] {
	const engines: Engine[] = ["opencode"];
	if (node?.capabilities?.includes("engine.dsh")) engines.push("dsh");
	if (node?.capabilities?.includes("engine.codex")) engines.push("codex");
	return engines;
}

/** hasAlwaysApproval 表示审批是否提供 always 选项；dsh 只接受 accept/decline。 */
export function hasAlwaysApproval(engine: Engine): boolean {
	return engine !== "dsh";
}

/** hasModelSelection 表示节点上报了模型目录能力；旧节点隐藏入口。 */
export function hasModelSelection(node: { capabilities?: string[] } | null | undefined): boolean {
	return node?.capabilities?.includes("model.list") ?? false;
}
