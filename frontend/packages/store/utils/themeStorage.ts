export const THEME_MODE_STORAGE_KEY = "lework-theme-mode";

/** ThemeMode 是用户偏好；实际配色由系统配色解析得到。 */
export type ThemeMode = "system" | "light" | "dark";

export type ColorScheme = "light" | "dark";

const MODES: readonly ThemeMode[] = ["system", "light", "dark"];

export function isThemeMode(value: unknown): value is ThemeMode {
	return typeof value === "string" && (MODES as readonly string[]).includes(value);
}

/** 非法或读取失败都回退到 system，避免一个坏值把界面锁死在暗色。 */
export function readStoredThemeMode(): ThemeMode {
	if (typeof window === "undefined") return "system";
	try {
		const saved = window.localStorage.getItem(THEME_MODE_STORAGE_KEY);
		return isThemeMode(saved) ? saved : "system";
	} catch {
		return "system";
	}
}

export function writeStoredThemeMode(mode: ThemeMode): void {
	if (typeof window === "undefined") return;
	try {
		window.localStorage.setItem(THEME_MODE_STORAGE_KEY, mode);
	} catch {
		// 隐私模式或配额满时保持内存态即可。
	}
}

export function resolveThemeScheme(mode: ThemeMode, systemDark: boolean): ColorScheme {
	if (mode === "system") return systemDark ? "dark" : "light";
	return mode;
}
