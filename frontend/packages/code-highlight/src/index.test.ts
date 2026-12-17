import { describe, expect, it } from "vitest";
import { highlightCode, languageForPath, MAX_HIGHLIGHT_CHARS } from "./index";

describe("code-highlight", () => {
	it("maps common code and config extensions", () => {
		expect(languageForPath("src/App.tsx")).toBe("typescript");
		expect(languageForPath("main.go")).toBe("go");
		expect(languageForPath("config.yml")).toBe("yaml");
		expect(languageForPath("Makefile")).toBe("makefile");
		expect(languageForPath("README.txt")).toBeUndefined();
	});

	it("tags keywords, strings and comments", () => {
		const tokens = highlightCode('const name = "lework"; // note', "demo.ts");
		expect(tokens.map((token) => token.text).join("")).toBe('const name = "lework"; // note');
		expect(tokens.find((token) => token.text === "const")?.scope).toBe("keyword");
		expect(tokens.find((token) => token.text.includes("lework"))?.scope).toBe("string");
		expect(tokens.find((token) => token.text.includes("note"))?.scope).toBe("comment");
	});

	it("falls back to plain text for unknown files or large files", () => {
		const plain = highlightCode("const a = 1;", "notes.txt");
		expect(plain).toEqual([{ text: "const a = 1;" }]);

		const huge = "x".repeat(MAX_HIGHLIGHT_CHARS + 1);
		expect(highlightCode(huge, "huge.ts")).toEqual([{ text: huge }]);
	});
});
