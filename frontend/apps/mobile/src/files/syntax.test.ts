import { describe, expect, it } from "vitest";
import { syntaxColor } from "./syntax";

describe("syntaxColor", () => {
	it("uses different palettes for light and dark schemes", () => {
		expect(syntaxColor("keyword", "light")).not.toBe(syntaxColor("keyword", "dark"));
		expect(syntaxColor(undefined, "light")).toBeUndefined();
	});
});
