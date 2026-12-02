/**
 * file-links 只负责把助手回复里的 Markdown 链接翻译成「节点上的哪个文件」。
 * 真正的路径校验在节点侧（workspace 限制 + symlink 检查），这里不做拦截。
 */

export interface FileLinkTarget {
	directory: string;
	path: string;
}

const WINDOWS_ABSOLUTE = /^[A-Za-z]:[\\/]/;
const SCHEME = /^[A-Za-z][A-Za-z0-9+.-]*:/;

function isAbsolutePath(value: string): boolean {
	return value.startsWith("/") || value.startsWith("\\\\") || WINDOWS_ABSOLUTE.test(value);
}

function decode(value: string): string {
	try {
		return decodeURIComponent(value);
	} catch {
		return value;
	}
}

/**
 * resolveFileLink 把链接 href 解析成 (directory, path)。返回 null 表示交给
 * 系统浏览器，包括外链、锚点，以及拿不到会话目录的相对路径。
 */
export function resolveFileLink(href: string, sessionDirectory: string): FileLinkTarget | null {
	const trimmed = href.trim();
	if (!trimmed || trimmed.startsWith("#")) {
		return null;
	}

	const hash = trimmed.indexOf("#");
	const withoutFragment = hash >= 0 ? trimmed.slice(0, hash) : trimmed;
	const query = withoutFragment.indexOf("?");
	const withoutQuery = query >= 0 ? withoutFragment.slice(0, query) : withoutFragment;
	let link = decode(withoutQuery);
	if (!link) {
		return null;
	}

	if (/^file:/i.test(link)) {
		link = link.slice("file:".length);
		const withoutSlashes = link.replace(/^\/+/, "");
		// file:///C:/x 是 Windows 绝对路径，去掉协议带来的全部前导斜杠；
		// POSIX 的 file:///repo/x 只去掉 //，保留根斜杠。
		link = WINDOWS_ABSOLUTE.test(withoutSlashes) ? withoutSlashes : link.replace(/^\/\//, "");
	} else if (link.startsWith("//")) {
		// 协议相对 URL（//cdn.example.com/x.png）是外链，不是 UNC 路径。
		return null;
	} else if (!isAbsolutePath(link) && SCHEME.test(link)) {
		return null;
	}
	if (!link) {
		return null;
	}

	if (isAbsolutePath(link)) {
		const split = Math.max(link.lastIndexOf("/"), link.lastIndexOf("\\"));
		const name = link.slice(split + 1);
		if (!name) {
			return null;
		}
		return { directory: link.slice(0, split + 1), path: name };
	}

	if (!sessionDirectory) {
		return null;
	}
	return { directory: sessionDirectory, path: link.replace(/^\.\//, "") };
}

/**
 * fileBaseDirectory 返回 Markdown 文件里相对链接的基准目录：文件在子目录时
 * 相对的是同一子目录，而不是会话根目录。
 */
export function fileBaseDirectory(directory: string, path: string): string {
	if (!directory) {
		return directory;
	}
	const split = Math.max(path.lastIndexOf("/"), path.lastIndexOf("\\"));
	if (split < 0) {
		return directory;
	}
	const sep = path[split];
	const base = directory.endsWith("/") || directory.endsWith("\\") ? directory : directory + sep;
	return base + path.slice(0, split + 1);
}

// 去掉 `a.ts:12` 的行号后缀；Windows 盘符冒号后面不跟数字串，不会被误伤。
const LINE_SUFFIX = /^(.*):(\d+)$/;

function stripLineSuffix(value: string): string {
	const match = LINE_SUFFIX.exec(value);
	return match ? (match[1] ?? value) : value;
}

/**
 * resolveWorkspaceTarget 把消息里的路径解析成会话目录内的相对路径。
 *
 * 返回 null 表示不跳转：外链、空会话目录、越界路径一律保持原样，
 * 避免把 `/etc/passwd` 之类点成文件预览。行号只用来判定「是同一文件」，
 * 不定位到具体行。
 */
export function resolveWorkspaceTarget(href: string, sessionDirectory: string): string | null {
	if (!sessionDirectory) {
		return null;
	}
	const target = resolveFileLink(stripLineSuffix(href.trim()), sessionDirectory);
	if (!target) {
		return null;
	}
	const root = sessionDirectory.replace(/\\/g, "/").replace(/\/+$/, "");
	const directory = target.directory.replace(/\\/g, "/");
	const prefix = `${root}/`;
	const segments =
		directory === root
			? []
			: directory.startsWith(prefix)
				? directory.slice(prefix.length).split("/")
				: null;
	if (segments === null) {
		return null;
	}
	return normalizeSegments([...segments, ...target.path.replace(/\\/g, "/").split("/")]);
}

// 逐段消化 `.` 与 `..`；越界返回 null，防止链接把请求带出会话目录。
function normalizeSegments(parts: string[]): string | null {
	const stack: string[] = [];
	for (const part of parts) {
		if (part === "" || part === ".") continue;
		if (part === "..") {
			if (stack.length === 0) return null;
			stack.pop();
			continue;
		}
		stack.push(part);
	}
	return stack.length === 0 ? null : stack.join("/");
}
