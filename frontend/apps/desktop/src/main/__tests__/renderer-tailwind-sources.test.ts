import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, expect, it } from "vitest";

const desktopRoot = resolve(__dirname, "../../..");
const rendererStyles = readFileSync(resolve(desktopRoot, "src/renderer/src/globals.css"), "utf8");

describe("renderer tailwind sources", () => {
	it("scans the control-ui package so console layout utilities exist", () => {
		// 漏掉这个 @source 时 control-ui 独占的工具类不会生成，会话页 aside 会
		// 吃满宽度把会话面板压成 0，点击会话看起来“没反应”。
		expect(rendererStyles).toContain(
			'@source "../../../../../packages/control-ui/src/**/*.{ts,tsx}"',
		);
	});
});
