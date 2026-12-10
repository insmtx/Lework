import { describe, expect, it } from "vitest";

import { clampOffset, clampScale, stepScale } from "./zoomable-image-model";

describe("clampScale", () => {
	it("keeps scale inside 100%-800%", () => {
		expect(clampScale(0)).toBe(1);
		expect(clampScale(9)).toBe(8);
		expect(clampScale(2.5)).toBe(2.5);
	});
});

describe("stepScale", () => {
	it("walks the zoom steps and stops at the limits", () => {
		expect(stepScale(1, 1)).toBe(1.5);
		expect(stepScale(6, 1)).toBe(8);
		expect(stepScale(8, 1)).toBe(8);
		expect(stepScale(1, -1)).toBe(1);
		expect(stepScale(1.5, -1)).toBe(1);
	});
});

describe("clampOffset", () => {
	const container = { width: 400, height: 200 };

	it("resets the offset at 100%", () => {
		expect(clampOffset({ x: 40, y: -40 }, 1, container, container)).toEqual({
			x: 0,
			y: 0,
		});
	});

	it("limits panning to the overflow of the zoomed content", () => {
		expect(clampOffset({ x: 999, y: -999 }, 2, container, container)).toEqual({
			x: 200,
			y: -100,
		});
	});

	it("does not pan in an axis where the zoomed image still fits", () => {
		// 竖长截图在抽屉里高度接近撑满、宽度远小于容器，横向没有可平移的溢出。
		expect(
			clampOffset({ x: 999, y: 999 }, 2, { width: 480, height: 700 }, { width: 81, height: 600 }),
		).toEqual({ x: 0, y: 250 });
	});

	it("stops at the real overflow on the short axis", () => {
		expect(
			clampOffset({ x: 999, y: -999 }, 2, { width: 480, height: 700 }, { width: 480, height: 360 }),
		).toEqual({ x: 240, y: -10 });
	});
});
