"use client";

import {
	DEFAULT_PROCESS_DISPLAY,
	DEFAULT_TOOL_DISPLAY,
	type ProcessDisplay,
	type ToolDisplay,
} from "@lework/api";
import { useEffect, useState } from "react";

/** FontSize 是界面正文的档位；控制面 UI 用 rem，改根字号即可整体缩放。 */
export type FontSize = "small" | "standard" | "large";

const FONT_PX: Record<FontSize, string> = {
	small: "14px",
	standard: "16px",
	large: "18px",
};

/** DisplayPreferences 是只影响本机展示的偏好，不进控制面数据库。 */
export interface DisplayPreferences {
	processDisplay: ProcessDisplay;
	toolDisplay: ToolDisplay;
	fontSize: FontSize;
}

export const DISPLAY_PREFERENCES_KEY = "lework-display-prefs";

export const DEFAULT_DISPLAY_PREFERENCES: DisplayPreferences = {
	processDisplay: DEFAULT_PROCESS_DISPLAY,
	toolDisplay: DEFAULT_TOOL_DISPLAY,
	fontSize: "standard",
};

const PROCESS_DISPLAYS: readonly ProcessDisplay[] = ["hidden", "brief", "full"];
const TOOL_DISPLAYS: readonly ToolDisplay[] = ["hidden", "collapsed", "expanded"];
const FONT_SIZES: readonly FontSize[] = ["small", "standard", "large"];

function pick<T extends string>(value: unknown, allowed: readonly T[], fallback: T): T {
	return typeof value === "string" && (allowed as readonly string[]).includes(value)
		? (value as T)
		: fallback;
}

/** 存储可能来自旧版本或被手改，读到什么都收敛成合法值。 */
export function normalizeDisplayPreferences(value: unknown): DisplayPreferences {
	const record =
		typeof value === "object" && value !== null ? (value as Record<string, unknown>) : {};
	return {
		processDisplay: pick(
			record.processDisplay,
			PROCESS_DISPLAYS,
			DEFAULT_DISPLAY_PREFERENCES.processDisplay,
		),
		toolDisplay: pick(record.toolDisplay, TOOL_DISPLAYS, DEFAULT_DISPLAY_PREFERENCES.toolDisplay),
		fontSize: pick(record.fontSize, FONT_SIZES, DEFAULT_DISPLAY_PREFERENCES.fontSize),
	};
}

export function readDisplayPreferences(): DisplayPreferences {
	if (typeof window === "undefined") return DEFAULT_DISPLAY_PREFERENCES;
	try {
		return normalizeDisplayPreferences(
			JSON.parse(window.localStorage.getItem(DISPLAY_PREFERENCES_KEY) ?? "null"),
		);
	} catch {
		return DEFAULT_DISPLAY_PREFERENCES;
	}
}

export function writeDisplayPreferences(preferences: DisplayPreferences): void {
	try {
		window.localStorage.setItem(DISPLAY_PREFERENCES_KEY, JSON.stringify(preferences));
	} catch {
		// 隐私模式下 localStorage 可能不可写；保留本次会话内的内存值即可。
	}
}

export function useDisplayPreferences(): {
	prefs: DisplayPreferences;
	setPrefs: (next: DisplayPreferences) => void;
} {
	const [prefs, setPrefs] = useState<DisplayPreferences>(DEFAULT_DISPLAY_PREFERENCES);

	// 只在挂载时读，避免 SSR 与客户端首帧不一致。
	useEffect(() => setPrefs(readDisplayPreferences()), []);

	// 根字号驱动全局缩放；每个使用方都设同一个值，顺序无关。
	useEffect(() => {
		if (typeof document !== "undefined") {
			document.documentElement.style.fontSize = FONT_PX[prefs.fontSize];
		}
	}, [prefs.fontSize]);

	const update = (next: DisplayPreferences) => {
		setPrefs(next);
		writeDisplayPreferences(next);
	};

	return { prefs, setPrefs: update };
}
