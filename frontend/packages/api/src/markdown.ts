const DIAGRAM_CHAR_RE = /[\u2500-\u257f\u25b2-\u25c4]/;
const ASCII_DIAGRAM_RE = /\+[-=]{2,}\+|-{2,}>|={2,}>|^\s*[|+][-=+]{2,}[|+]\s*$/;
const FENCE_OPEN_RE = /^\s{0,3}(`{3,}|~{3,})/;
const FENCE_CLOSE_RE = /^\s{0,3}(`{3,}|~{3,})\s*$/;

function isDiagramLine(line: string): boolean {
	return DIAGRAM_CHAR_RE.test(line) || ASCII_DIAGRAM_RE.test(line);
}

function fenceAt(line: string): { char: string; length: number } | null {
	const marker = FENCE_OPEN_RE.exec(line)?.[1];
	if (!marker) return null;
	return { char: marker.charAt(0), length: marker.length };
}

function closesFence(line: string, fence: { char: string; length: number }): boolean {
	const marker = FENCE_CLOSE_RE.exec(line)?.[1];
	if (!marker) return false;
	return marker.charAt(0) === fence.char && marker.length >= fence.length;
}

/**
 * preserveMarkdownDiagrams 把未包在围栏里的文本结构图转成围栏代码块。
 *
 * 模型或文档常直接输出由制表符线条、箭头拼出的结构图；Markdown 会把
 * 连续换行折叠成空格，图就毁了。这里只识别含制表符/箭头或 ASCII 框线
 * 的连续非空行块，不碰已围栏代码与普通正文。
 */
export function preserveMarkdownDiagrams(content: string): string {
	if (!DIAGRAM_CHAR_RE.test(content) && !/[-=+>]{2,}/.test(content)) return content;
	const eol = content.includes("\r\n") ? "\r\n" : "\n";
	const lines = content.split(/\r?\n/);
	const out: string[] = [];
	let index = 0;

	while (index < lines.length) {
		const line = lines[index] ?? "";
		const fence = fenceAt(line);
		if (fence) {
			out.push(line);
			index++;
			while (index < lines.length) {
				const current = lines[index] ?? "";
				out.push(current);
				index++;
				if (closesFence(current, fence)) break;
			}
			continue;
		}

		let end = index;
		let hasDiagramLine = false;
		while (end < lines.length) {
			const current = lines[end] ?? "";
			if (current.trim() === "" || fenceAt(current)) break;
			if (isDiagramLine(current)) hasDiagramLine = true;
			end++;
		}
		if (end === index) {
			out.push(line);
			index++;
			continue;
		}

		if (hasDiagramLine && end - index >= 2) {
			if (out.length > 0 && out[out.length - 1] !== "") out.push("");
			out.push("```text", ...lines.slice(index, end), "```");
			if (end < lines.length && lines[end] !== "") out.push("");
		} else {
			out.push(...lines.slice(index, end));
		}
		index = end;
	}

	return out.join(eol);
}
