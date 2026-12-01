export type CodeBlockTheme = "light" | "dark";

export const CODE_BLOCK_THEME_STORAGE_KEY = "lework-code-block-theme";
export const CODE_BLOCK_THEME_EVENT = "lework-code-block-theme-change";

export function readCodeBlockTheme(): CodeBlockTheme {
	if (typeof window === "undefined") return "light";
	try {
		const stored = window.localStorage.getItem(CODE_BLOCK_THEME_STORAGE_KEY);
		if (stored === "dark" || stored === "light") return stored;
	} catch {
		// 读不到存储时跟随页面主题。
	}
	return window.document.documentElement.classList.contains("dark") ? "dark" : "light";
}

export function writeCodeBlockTheme(theme: CodeBlockTheme): void {
	if (typeof window === "undefined") return;
	try {
		window.localStorage.setItem(CODE_BLOCK_THEME_STORAGE_KEY, theme);
	} catch {
		// ignore quota / private mode
	}
	window.dispatchEvent(new CustomEvent<CodeBlockTheme>(CODE_BLOCK_THEME_EVENT, { detail: theme }));
}
