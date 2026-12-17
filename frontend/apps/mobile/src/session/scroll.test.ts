import { describe, expect, it } from "vitest";

import { isFarFromBottom, isNearBottom, isNearTop } from "./scroll";

describe("isNearBottom", () => {
	it("停在最底部时算贴底", () => {
		expect(isNearBottom({ offsetY: 600, contentHeight: 1000, viewportHeight: 400 })).toBe(true);
	});

	it("差一屏余量以内也算贴底", () => {
		expect(isNearBottom({ offsetY: 580, contentHeight: 1000, viewportHeight: 400 })).toBe(true);
	});

	it("向上翻得比较远时不贴底，流式更新不能把用户拽回去", () => {
		expect(isNearBottom({ offsetY: 400, contentHeight: 1000, viewportHeight: 400 })).toBe(false);
	});

	it("内容不足一屏时视为贴底", () => {
		expect(isNearBottom({ offsetY: 0, contentHeight: 120, viewportHeight: 400 })).toBe(true);
	});

	it("余量恰好等于阈值时仍算贴底", () => {
		expect(isNearBottom({ offsetY: 552, contentHeight: 1000, viewportHeight: 400 })).toBe(true);
	});
});

describe("isNearTop", () => {
	it("滚到顶部附近时触发加载更早历史", () => {
		expect(isNearTop({ offsetY: 40, contentHeight: 1000, viewportHeight: 400 })).toBe(true);
		expect(isNearTop({ offsetY: 80, contentHeight: 1000, viewportHeight: 400 })).toBe(true);
	});

	it("还没滚到顶部时不触发", () => {
		expect(isNearTop({ offsetY: 120, contentHeight: 1000, viewportHeight: 400 })).toBe(false);
	});
});

describe("isFarFromBottom", () => {
	it("离底部超过半屏时露出回到底部", () => {
		expect(isFarFromBottom({ offsetY: 0, contentHeight: 1000, viewportHeight: 400 })).toBe(true);
	});

	it("离底部不足半屏时不弹按钮", () => {
		expect(isFarFromBottom({ offsetY: 700, contentHeight: 1000, viewportHeight: 400 })).toBe(false);
	});

	it("恰好半屏不弹，避免临界抖动", () => {
		expect(isFarFromBottom({ offsetY: 400, contentHeight: 1000, viewportHeight: 400 })).toBe(false);
	});

	it("内容不足一屏时不弹", () => {
		expect(isFarFromBottom({ offsetY: 0, contentHeight: 120, viewportHeight: 400 })).toBe(false);
	});
});
