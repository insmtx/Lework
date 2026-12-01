"use client";

import {
	type ColorScheme,
	readStoredThemeMode,
	resolveThemeScheme,
	type ThemeMode,
	writeStoredThemeMode,
} from "@lework/store";
import {
	createContext,
	type ReactNode,
	useCallback,
	useContext,
	useEffect,
	useMemo,
	useState,
} from "react";

type ThemeContextValue = {
	mode: ThemeMode;
	scheme: ColorScheme;
	setMode: (mode: ThemeMode) => void;
};

const ThemeContext = createContext<ThemeContextValue | null>(null);

function applyScheme(scheme: ColorScheme): void {
	const root = document.documentElement;
	root.classList.toggle("dark", scheme === "dark");
	root.style.colorScheme = scheme;
}

/**
 * ThemeProvider 只负责把偏好解析成 html.dark。
 *
 * 颜色本身仍由 CSS 变量切换；系统配色只在 mode=system 时跟随，
 * 显式选择亮/暗后就不再响应系统变化。
 */
export function ThemeProvider({ children }: { children: ReactNode }) {
	const [mode, setModeState] = useState<ThemeMode>("system");
	const [systemDark, setSystemDark] = useState(false);
	const [hydrated, setHydrated] = useState(false);

	useEffect(() => {
		const matches =
			typeof window.matchMedia === "function"
				? window.matchMedia("(prefers-color-scheme: dark)").matches
				: false;
		setSystemDark(matches);
		setModeState(readStoredThemeMode());
		setHydrated(true);
	}, []);

	useEffect(() => {
		if (typeof window.matchMedia !== "function") return;
		const media = window.matchMedia("(prefers-color-scheme: dark)");
		const onChange = (event: MediaQueryListEvent) => setSystemDark(event.matches);
		media.addEventListener("change", onChange);
		return () => media.removeEventListener("change", onChange);
	}, []);

	const scheme = resolveThemeScheme(mode, systemDark);

	// 首帧交给 layout 里的内联脚本；这里只处理 hydration 之后的变化，避免抖动。
	useEffect(() => {
		if (hydrated) applyScheme(scheme);
	}, [hydrated, scheme]);

	const setMode = useCallback((next: ThemeMode) => {
		setModeState(next);
		writeStoredThemeMode(next);
	}, []);

	const value = useMemo(() => ({ mode, scheme, setMode }), [mode, scheme, setMode]);

	return <ThemeContext.Provider value={value}>{children}</ThemeContext.Provider>;
}

/** 共享视图（如设置页）可能运行在没有 provider 的旧宿主里，用可选读取避免抛错。 */
export function useThemeMode(): ThemeContextValue | null {
	return useContext(ThemeContext);
}
