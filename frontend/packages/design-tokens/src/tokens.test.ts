import { readFileSync } from "node:fs";

import { describe, expect, it } from "vitest";

import { brand, cssVariableByToken, leworkDark, leworkLight, radii } from "./index";

const css = readFileSync(new URL("../../styles/globals.css", import.meta.url), "utf8");

/** cssBlock 取出某个选择器块的内容，避免 :root 与 .dark 同名变量互相干扰。 */
function cssBlock(selector: string): string {
	const start = css.indexOf(`\n${selector} {`);
	if (start === -1) return "";
	const bodyStart = css.indexOf("{", start) + 1;
	const bodyEnd = css.indexOf("\n}", bodyStart);
	return bodyEnd === -1 ? "" : css.slice(bodyStart, bodyEnd);
}

/** cssVariable 从选择器块里读出变量值，读不到时返回 null。 */
function cssVariable(name: string, block = ":root"): string | null {
	const body = cssBlock(block);
	const match = body.match(new RegExp(`${name}:\\s*([^;]+);`));
	return match?.[1]?.trim() ?? null;
}

describe("web token parity", () => {
	for (const [token, cssName] of Object.entries(cssVariableByToken)) {
		it(`${token} 与 ${cssName} 一致`, () => {
			const value = cssVariable(cssName);
			expect(value, `${cssName} 未在 packages/styles/globals.css 定义`).not.toBeNull();
			expect(value?.toLowerCase()).toBe(
				leworkLight[token as keyof typeof leworkLight].toLowerCase(),
			);
		});
	}

	it("暗色块与 leworkDark 一致", () => {
		for (const [token, cssName] of Object.entries(cssVariableByToken)) {
			const value = cssVariable(cssName, ".dark");
			expect(value, `暗色 ${cssName} 未定义`).not.toBeNull();
			expect(value?.toLowerCase()).toBe(leworkDark[token as keyof typeof leworkDark].toLowerCase());
		}
	});

	it("圆角与 Web token 一致", () => {
		expect(cssVariable("--lework-radius-sm")).toBe(`${radii.sm}px`);
		expect(cssVariable("--lework-radius-md")).toBe(`${radii.md}px`);
		expect(cssVariable("--lework-radius-lg")).toBe(`${radii.lg}px`);
	});

	it("品牌主色引用唯一的 indigo", () => {
		expect(leworkLight.primary).toBe(brand.indigo500);
		expect(leworkLight.sidebarBg).toBe(brand.indigo50);
		expect(leworkLight.primarySoft).toBe(brand.indigo100);
		expect(leworkLight.primarySofter).toBe(brand.indigo150);
	});
});
