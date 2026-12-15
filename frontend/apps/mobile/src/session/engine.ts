export type Engine = "opencode" | "dsh" | "pi" | "codex";

/** sessionEngine 返回会话所属引擎；老控制面/老会话缺省 opencode。 */
export function sessionEngine(session: { engine?: string }): Engine {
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
export function availableEngines(node: { capabilities?: string[] } | null | undefined): Engine[] {
	const engines: Engine[] = ["opencode"];
	if (node?.capabilities?.includes("engine.dsh")) engines.push("dsh");
	if (node?.capabilities?.includes("engine.pi")) engines.push("pi");
	if (node?.capabilities?.includes("engine.codex")) engines.push("codex");
	return engines;
}

/** hasAlwaysApproval 表示审批是否提供 always 选项；dsh/pi 只接受一次或拒绝。 */
export function hasAlwaysApproval(engine: Engine): boolean {
	return engine !== "dsh" && engine !== "pi";
}

/** hasModelSelection 表示节点上报了模型目录能力；旧节点隐藏入口。 */
export function hasModelSelection(node: { capabilities?: string[] } | null | undefined): boolean {
	return node?.capabilities?.includes("model.list") ?? false;
}
