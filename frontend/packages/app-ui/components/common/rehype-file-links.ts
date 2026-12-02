import { findFilePathSpans, resolveWorkspaceTarget } from "@lework/api";

/**
 * rehypeFileLinks 把正文与行内代码里的裸文件路径包成链接，交给
 * MarkdownRenderer 的 a 组件处理。
 *
 * 只改 text 节点：代码块（pre）和已有链接（a）整棵子树跳过，行内 code
 * 保留——和移动端 path-link-rules 的取舍一致。只认能落回会话目录的路径，
 * 越界路径保持纯文本，点不动也不会误导。
 */
export function rehypeFileLinks(options: { directory: string }) {
	return (tree: HastNode) => {
		rewrite(tree, options.directory);
	};
}

interface HastText {
	type: "text";
	value: string;
}

interface HastElement {
	type: "element";
	tagName: string;
	properties: Record<string, unknown>;
	children: HastNode[];
}

type HastNode = HastText | HastElement | { type: string; [key: string]: unknown };

function childrenOf(node: HastNode): HastNode[] | null {
	const children = (node as { children?: unknown }).children;
	return Array.isArray(children) ? (children as HastNode[]) : null;
}

function rewrite(node: HastNode, directory: string): void {
	const children = childrenOf(node);
	if (!children) return;
	// 链接标签里的文字属于链接本身；代码块里的路径改了会破坏复制与高亮。
	if (node.type === "element" && (node.tagName === "a" || node.tagName === "pre")) return;

	const next: HastNode[] = [];
	for (const child of children) {
		if (child.type === "text") {
			next.push(...linkify((child as HastText).value, directory));
			continue;
		}
		rewrite(child, directory);
		next.push(child);
	}
	(node as HastElement).children = next;
}

function linkify(value: string, directory: string): HastNode[] {
	const spans = findFilePathSpans(value);
	if (spans.length === 0) return [{ type: "text", value }];

	const nodes: HastNode[] = [];
	let cursor = 0;
	for (const span of spans) {
		const target = resolveWorkspaceTarget(span.path, directory);
		if (!target) continue;
		if (span.start > cursor) {
			nodes.push({ type: "text", value: value.slice(cursor, span.start) });
		}
		nodes.push({
			type: "element",
			tagName: "a",
			properties: { href: target, className: ["lework-file-link"] },
			children: [{ type: "text", value: span.path }],
		});
		cursor = span.end;
	}
	if (nodes.length === 0) return [{ type: "text", value }];
	if (cursor < value.length) nodes.push({ type: "text", value: value.slice(cursor) });
	return nodes;
}
