// @vitest-environment jsdom
import { afterEach, describe, expect, it } from "vitest";
import {
	DEFAULT_DISPLAY_PREFERENCES,
	DISPLAY_PREFERENCES_KEY,
	normalizeDisplayPreferences,
	readDisplayPreferences,
	writeDisplayPreferences,
} from "./display-preferences";

afterEach(() => window.localStorage.clear());

describe("normalizeDisplayPreferences", () => {
	it("保留合法取值", () => {
		expect(
			normalizeDisplayPreferences({ processDisplay: "full", toolDisplay: "expanded", fontSize: "large" }),
		).toEqual({ processDisplay: "full", toolDisplay: "expanded", fontSize: "large" });
	});

	it("非法值回落到默认", () => {
		expect(normalizeDisplayPreferences({ processDisplay: "loud", toolDisplay: 1, fontSize: "huge" })).toEqual(
			DEFAULT_DISPLAY_PREFERENCES,
		);
		expect(normalizeDisplayPreferences(null)).toEqual(DEFAULT_DISPLAY_PREFERENCES);
	});
});

describe("display preferences storage", () => {
	it("写入后能读回", () => {
		writeDisplayPreferences({ processDisplay: "hidden", toolDisplay: "hidden", fontSize: "small" });
		expect(JSON.parse(window.localStorage.getItem(DISPLAY_PREFERENCES_KEY) ?? "null")).toEqual({
			processDisplay: "hidden",
			toolDisplay: "hidden",
			fontSize: "small",
		});
		expect(readDisplayPreferences()).toEqual({
			processDisplay: "hidden",
			toolDisplay: "hidden",
			fontSize: "small",
		});
	});

	it("损坏的存储回落到默认", () => {
		window.localStorage.setItem(DISPLAY_PREFERENCES_KEY, "{oops");
		expect(readDisplayPreferences()).toEqual(DEFAULT_DISPLAY_PREFERENCES);
	});
});
