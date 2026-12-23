/**
 * SyntheticBackgroundResult 是 OpenCode 用 <background-result> 包装的后台事件。
 *
 * shell / codemode 的 body 是命令输出；subagent / image / video 的 body 是
 * 可读正文。解析出来后交给两端各自渲染，避免把内部 XML 原样塞进气泡。
 */
export interface SyntheticBackgroundResult {
	/** 标签前的前缀（例如用户执行 shell 时 OpenCode 加的一句说明）。 */
	prefix: string;
	kind: string;
	state: string;
	id?: string;
	sessionID?: string;
	command?: string;
	description?: string;
	body: string;
}

const OPEN_PREFIX = "<background-result";
const CLOSE_TAG = "</background-result>";

function attribute(attrs: string, name: string): string | undefined {
	const match = new RegExp(`(?:^| )${name}="([^"]*)"`).exec(attrs);
	return match?.[1];
}

function trailingAttribute(attrs: string, name: string): string | undefined {
	const match = new RegExp(`(?:^| )${name}="([\\s\\S]*)"$`).exec(attrs);
	return match?.[1];
}

/** backgroundResultKindLabel 把事件类型转成用户看得懂的短标签。 */
export function backgroundResultKindLabel(kind: string): string {
	switch (kind) {
		case "shell":
			return "Shell";
		case "codemode":
			return "脚本";
		case "subagent":
			return "子代理";
		case "image":
			return "图片";
		case "video":
			return "视频";
		default:
			return kind;
	}
}

/** backgroundResultStateLabel 把 OpenCode 的状态词转成中文。 */
export function backgroundResultStateLabel(state: string): string {
	switch (state) {
		case "completed":
			return "完成";
		case "error":
			return "失败";
		case "cancelled":
			return "已取消";
		case "running":
			return "运行中";
		default:
			return state;
	}
}

/**
 * parseBackgroundResult 解析 OpenCode 的 <background-result> 合成消息。
 *
 * 命令/描述可能自带未转义的引号与 `>`，所以属性按「最后一个引号 + > 换行」
 * 定界，最后出现的属性（command / description）取到行尾；不匹配则返回 null，
 * 让调用方继续走普通 Markdown 渲染。
 */
export function parseBackgroundResult(text: string): SyntheticBackgroundResult | null {
	const openIndex = text.indexOf(OPEN_PREFIX);
	if (openIndex < 0) return null;
	const closeIndex = text.lastIndexOf(CLOSE_TAG);
	if (closeIndex < openIndex) return null;
	if (text.slice(closeIndex + CLOSE_TAG.length).trim() !== "") return null;

	const afterOpen = text.slice(openIndex + OPEN_PREFIX.length);
	if (!/^\s/.test(afterOpen)) return null;

	const attrsStart = openIndex + OPEN_PREFIX.length;
	const markerIndex = text.indexOf('">\n', attrsStart);
	let attrsEnd: number;
	let bodyStart: number;
	if (markerIndex >= 0 && markerIndex < closeIndex) {
		// markerIndex 指向最后一个属性值的闭合引号，保留它，属性正则才能闭合。
		attrsEnd = markerIndex + 1;
		bodyStart = markerIndex + 3;
	} else {
		const gtIndex = text.indexOf(">\n", attrsStart);
		if (gtIndex < 0 || gtIndex > closeIndex) return null;
		attrsEnd = gtIndex;
		bodyStart = gtIndex + 2;
	}

	const attrs = text.slice(attrsStart, attrsEnd).trim();
	const kind = attribute(attrs, "kind");
	if (!kind) return null;

	let body = text.slice(bodyStart, closeIndex);
	body = body.replace(/\r?\n$/, "");

	return {
		prefix: text.slice(0, openIndex).trim(),
		kind,
		state: attribute(attrs, "state") ?? "",
		id: attribute(attrs, "id"),
		sessionID: attribute(attrs, "sessionID"),
		command: trailingAttribute(attrs, "command"),
		description: trailingAttribute(attrs, "description"),
		body,
	};
}
