import { common, createLowlight } from "lowlight";

export type SyntaxScope =
	| "comment"
	| "keyword"
	| "string"
	| "number"
	| "function"
	| "type"
	| "variable"
	| "attr"
	| "tag"
	| "meta"
	| "operator"
	| "addition"
	| "deletion";

export type CodeToken = {
	text: string;
	scope?: SyntaxScope;
};

type HighlightNode = {
	type: string;
	value?: string;
	properties?: { className?: unknown };
	children?: HighlightNode[];
};

const lowlight = createLowlight(common);

/** 大文件预览仍可滚动查看，但不做语法分析，避免主线程长时间卡顿。 */
export const MAX_HIGHLIGHT_CHARS = 200_000;

const EXTENSION_LANGUAGE: Record<string, string> = {
	js: "javascript",
	jsx: "javascript",
	mjs: "javascript",
	cjs: "javascript",
	ts: "typescript",
	tsx: "typescript",
	mts: "typescript",
	cts: "typescript",
	json: "json",
	jsonc: "json",
	json5: "json",
	html: "xml",
	htm: "xml",
	xml: "xml",
	svg: "xml",
	vue: "xml",
	css: "css",
	scss: "scss",
	less: "less",
	md: "markdown",
	markdown: "markdown",
	mdx: "markdown",
	py: "python",
	pyw: "python",
	go: "go",
	rs: "rust",
	c: "c",
	h: "c",
	cc: "cpp",
	cpp: "cpp",
	cxx: "cpp",
	hpp: "cpp",
	hh: "cpp",
	hxx: "cpp",
	java: "java",
	kt: "kotlin",
	kts: "kotlin",
	swift: "swift",
	cs: "csharp",
	php: "php",
	rb: "ruby",
	pl: "perl",
	lua: "lua",
	r: "r",
	sh: "bash",
	bash: "bash",
	zsh: "bash",
	yml: "yaml",
	yaml: "yaml",
	toml: "ini",
	ini: "ini",
	cfg: "ini",
	conf: "ini",
	properties: "ini",
	env: "ini",
	sql: "sql",
	diff: "diff",
	patch: "diff",
	graphql: "graphql",
	gql: "graphql",
	mk: "makefile",
	mak: "makefile",
	vb: "vbnet",
	wasm: "wasm",
	wat: "wasm",
};

const FILENAME_LANGUAGE: Record<string, string> = {
	makefile: "makefile",
	gnumakefile: "makefile",
	".env": "ini",
	".bashrc": "bash",
	".zshrc": "bash",
};

function fileName(path: string): string {
	const slash = Math.max(path.lastIndexOf("/"), path.lastIndexOf("\\"));
	return path.slice(slash + 1);
}

/** languageForPath 按文件名映射到 lowlight 语法名；未知类型返回 undefined。 */
export function languageForPath(path: string): string | undefined {
	const name = fileName(path).toLowerCase();
	if (FILENAME_LANGUAGE[name]) return FILENAME_LANGUAGE[name];
	const dot = name.lastIndexOf(".");
	if (dot <= 0) return undefined;
	return EXTENSION_LANGUAGE[name.slice(dot + 1)];
}

function scopeOf(classes: string[]): SyntaxScope | undefined {
	if (classes.includes("hljs-comment") || classes.includes("hljs-quote")) return "comment";
	if (classes.includes("hljs-keyword") || classes.includes("hljs-doctag")) return "keyword";
	if (
		classes.includes("hljs-string") ||
		classes.includes("hljs-regexp") ||
		classes.includes("hljs-template-tag")
	) {
		return "string";
	}
	if (classes.includes("hljs-number")) return "number";
	if (classes.includes("hljs-title")) {
		if (classes.includes("function_")) return "function";
		if (classes.includes("class_")) return "type";
		return "function";
	}
	if (classes.includes("hljs-built_in") || classes.includes("hljs-type")) return "type";
	if (classes.includes("hljs-variable") || classes.includes("hljs-params")) return "variable";
	if (
		classes.includes("hljs-attr") ||
		classes.includes("hljs-attribute") ||
		classes.includes("hljs-property")
	) {
		return "attr";
	}
	if (classes.includes("hljs-tag") || classes.includes("hljs-name")) return "tag";
	if (classes.includes("hljs-meta")) return "meta";
	if (classes.includes("hljs-operator")) return "operator";
	if (classes.includes("hljs-addition")) return "addition";
	if (classes.includes("hljs-deletion")) return "deletion";
	if (classes.includes("hljs-literal") || classes.includes("hljs-section")) return "keyword";
	return undefined;
}

function flatten(nodes: HighlightNode[], inherited: SyntaxScope | undefined, tokens: CodeToken[]) {
	for (const node of nodes) {
		if (node.type === "text") {
			if (node.value) tokens.push({ text: node.value, scope: inherited });
			continue;
		}
		if (!node.children) continue;
		const rawClasses = node.properties?.className;
		const classes = Array.isArray(rawClasses)
			? rawClasses.filter((item): item is string => typeof item === "string")
			: typeof rawClasses === "string"
				? rawClasses.split(/\s+/)
				: [];
		flatten(node.children, scopeOf(classes) ?? inherited, tokens);
	}
}

/** highlightCode 把文本切成带语义作用域的 token；不支持的类型或超长内容退化为纯文本。 */
export function highlightCode(code: string, path: string): CodeToken[] {
	const language = languageForPath(path);
	if (!language || code.length > MAX_HIGHLIGHT_CHARS) return [{ text: code }];
	try {
		const tree = lowlight.highlight(language, code) as unknown as HighlightNode;
		const tokens: CodeToken[] = [];
		flatten(tree.children ?? [], undefined, tokens);
		return tokens.length > 0 ? tokens : [{ text: code }];
	} catch {
		return [{ text: code }];
	}
}
