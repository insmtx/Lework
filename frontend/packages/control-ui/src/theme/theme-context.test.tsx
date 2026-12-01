// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import { act } from "react";
import { afterEach, beforeEach, describe, expect, it } from "vitest";

import { ThemeProvider, useThemeMode } from "./theme-context";

function Switcher() {
	const theme = useThemeMode();
	if (!theme) return null;
	return (
		<div>
			<span data-testid="mode">{theme.mode}</span>
			<button type="button" onClick={() => theme.setMode("dark")}>
				dark
			</button>
			<button type="button" onClick={() => theme.setMode("light")}>
				light
			</button>
		</div>
	);
}

beforeEach(() => {
	window.localStorage.clear();
	document.documentElement.className = "";
});

afterEach(() => {
	cleanup();
});

describe("ThemeProvider", () => {
	it("按存储的暗色偏好给 html 加 dark", () => {
		window.localStorage.setItem("lework-theme-mode", "dark");
		render(
			<ThemeProvider>
				<Switcher />
			</ThemeProvider>,
		);
		expect(screen.getByTestId("mode").textContent).toBe("dark");
		expect(document.documentElement.classList.contains("dark")).toBe(true);
	});

	it("切换模式立即改写 html 与存储", () => {
		render(
			<ThemeProvider>
				<Switcher />
			</ThemeProvider>,
		);
		act(() => screen.getByText("dark").click());
		expect(document.documentElement.classList.contains("dark")).toBe(true);
		expect(window.localStorage.getItem("lework-theme-mode")).toBe("dark");

		act(() => screen.getByText("light").click());
		expect(document.documentElement.classList.contains("dark")).toBe(false);
		expect(window.localStorage.getItem("lework-theme-mode")).toBe("light");
	});
});
