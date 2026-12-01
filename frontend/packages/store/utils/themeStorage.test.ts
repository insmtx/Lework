import { beforeEach, describe, expect, it, vi } from "vitest";

import {
	readStoredThemeMode,
	resolveThemeScheme,
	THEME_MODE_STORAGE_KEY,
	writeStoredThemeMode,
} from "./themeStorage";

describe("themeStorage", () => {
	beforeEach(() => {
		window.localStorage.clear();
	});

	it("默认跟随系统", () => {
		expect(readStoredThemeMode()).toBe("system");
	});

	it("非法值回退到 system", () => {
		window.localStorage.setItem(THEME_MODE_STORAGE_KEY, "sepia");
		expect(readStoredThemeMode()).toBe("system");
	});

	it("写入后可读回", () => {
		writeStoredThemeMode("dark");
		expect(readStoredThemeMode()).toBe("dark");
	});

	it("system 跟随系统配色，显式模式不受系统影响", () => {
		expect(resolveThemeScheme("system", true)).toBe("dark");
		expect(resolveThemeScheme("system", false)).toBe("light");
		expect(resolveThemeScheme("light", true)).toBe("light");
		expect(resolveThemeScheme("dark", false)).toBe("dark");
	});

	it("localStorage 抛错时不崩溃", () => {
		const spy = vi.spyOn(window.localStorage, "getItem").mockImplementation(() => {
			throw new Error("denied");
		});
		expect(readStoredThemeMode()).toBe("system");
		spy.mockRestore();
	});
});
