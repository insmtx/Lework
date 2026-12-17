import type { SyntaxScope } from "@lework/code-highlight";
import type { ColorScheme } from "../theme/theme";

const LIGHT_SYNTAX_COLORS: Record<SyntaxScope, string> = {
	comment: "#6b7280",
	keyword: "#7c3aed",
	string: "#047857",
	number: "#b45309",
	function: "#1d4ed8",
	type: "#0e7490",
	variable: "#be123c",
	attr: "#0f766e",
	tag: "#be123c",
	meta: "#6d28d9",
	operator: "#475569",
	addition: "#15803d",
	deletion: "#b91c1c",
};

const DARK_SYNTAX_COLORS: Record<SyntaxScope, string> = {
	comment: "#94a3b8",
	keyword: "#c4b5fd",
	string: "#86efac",
	number: "#fdba74",
	function: "#93c5fd",
	type: "#67e8f9",
	variable: "#fda4af",
	attr: "#5eead4",
	tag: "#fda4af",
	meta: "#d8b4fe",
	operator: "#cbd5e1",
	addition: "#86efac",
	deletion: "#fca5a5",
};

export function syntaxColor(
	scope: SyntaxScope | undefined,
	scheme: ColorScheme,
): string | undefined {
	if (!scope) return undefined;
	return (scheme === "dark" ? DARK_SYNTAX_COLORS : LIGHT_SYNTAX_COLORS)[scope];
}
