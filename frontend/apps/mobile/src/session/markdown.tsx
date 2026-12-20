import { preserveMarkdownDiagrams, resolveFileLink } from "@lework/api";
import * as Clipboard from "expo-clipboard";
import { router } from "expo-router";
import { memo, useCallback, useMemo, useState } from "react";
import { Pressable, ScrollView, StyleSheet, Text, View } from "react-native";
import Markdown, { type RenderRules, renderRules } from "react-native-markdown-display";
import { fileRoute } from "../config";
import { type ColorScheme, darkTheme, lightTheme, type Theme } from "../theme/theme";
import { useFontScale } from "../theme/use-theme";
import { withFilePathLinks } from "./path-link-rules";
import { withSelectableText } from "./selectable-rules";

/**
 * createMarkdownStyles 把主题色板映射成 Markdown 样式。
 *
 * 代码块不再固定深色：亮色主题用浅灰底 + 深色字，暗色主题才用深色底，
 * 避免整页亮色里突然出现一块黑色区域。字号按 scale 整体缩放，
 * 标题、代码块跟着正文一起变，不会出现正文放大而代码仍很小的割裂感。
 */
function createMarkdownStyles(theme: Theme, scale: number) {
	const { colors } = theme;
	const size = (value: number) => Math.round(value * scale);
	return StyleSheet.create({
		body: { color: colors.text, fontSize: size(15), lineHeight: size(21) },
		paragraph: { marginTop: 0, marginBottom: 6 },
		heading1: {
			color: colors.text,
			fontSize: size(20),
			lineHeight: size(26),
			marginTop: 6,
			marginBottom: 4,
		},
		heading2: {
			color: colors.text,
			fontSize: size(18),
			lineHeight: size(24),
			marginTop: 6,
			marginBottom: 4,
		},
		heading3: {
			color: colors.text,
			fontSize: size(16),
			lineHeight: size(22),
			marginTop: 4,
			marginBottom: 2,
		},
		heading4: {
			color: colors.text,
			fontSize: size(15),
			lineHeight: size(21),
			marginTop: 4,
			marginBottom: 2,
		},
		heading5: {
			color: colors.text,
			fontSize: size(14),
			lineHeight: size(20),
			marginTop: 2,
			marginBottom: 2,
		},
		heading6: {
			color: colors.textSecondary,
			fontSize: size(13),
			lineHeight: size(19),
			marginTop: 2,
			marginBottom: 2,
		},
		strong: { fontWeight: "700" },
		em: { fontStyle: "italic" },
		link: { color: colors.accent, textDecorationLine: "underline" },
		blockquote: {
			backgroundColor: colors.surfaceMuted,
			borderLeftWidth: 3,
			borderColor: colors.borderStrong,
			borderRadius: 6,
			marginLeft: 0,
			paddingHorizontal: 10,
			paddingVertical: 6,
		},
		hr: { backgroundColor: colors.border, height: 1, marginVertical: 8 },
		code_inline: {
			fontFamily: "monospace",
			fontSize: size(13),
			color: colors.inlineCodeText,
			backgroundColor: colors.inlineCodeBackground,
			borderWidth: 0,
			borderRadius: 4,
			paddingHorizontal: 4,
			paddingVertical: 1,
		},
		fence: {
			fontFamily: "monospace",
			fontSize: size(12),
			lineHeight: size(18),
			color: colors.codeText,
			paddingHorizontal: 10,
			paddingTop: 4,
			paddingBottom: 10,
		},
		fenceBlock: {
			backgroundColor: colors.codeBackground,
			borderRadius: 8,
			marginVertical: 4,
			overflow: "hidden",
		},
		fenceCopyBar: {
			alignItems: "flex-end",
			paddingHorizontal: 10,
			paddingTop: 6,
		},
		fenceCopy: { fontSize: size(12), color: colors.textSecondary },
		code_block: {
			fontFamily: "monospace",
			fontSize: size(12),
			lineHeight: size(18),
			color: colors.codeText,
			backgroundColor: colors.codeBackground,
			borderWidth: 0,
			borderRadius: 8,
			padding: 10,
			marginVertical: 4,
		},
		bullet_list_icon: { marginLeft: 2, marginRight: 6, color: colors.textSecondary },
		ordered_list_icon: { marginLeft: 2, marginRight: 6, color: colors.textSecondary },
		list_item: { marginBottom: 2 },
		table: { borderWidth: 1, borderColor: colors.border, borderRadius: 6 },
		th: { flex: 1, padding: 6, backgroundColor: colors.surfaceMuted },
		td: { flex: 1, padding: 6 },
		tr: { borderBottomWidth: 1, borderColor: colors.border, flexDirection: "row" },
	});
}

// 样式按「配色 + 倍率」缓存：字号只有三档，没必要每次渲染都重建样式表。
const styleCache = new Map<string, ReturnType<typeof createMarkdownStyles>>();

function markdownStyles(scheme: ColorScheme, scale: number) {
	const key = `${scheme}:${scale}`;
	const cached = styleCache.get(key);
	if (cached) return cached;
	const theme = scheme === "dark" ? darkTheme : lightTheme;
	const styles = createMarkdownStyles(theme, scale);
	styleCache.set(key, styles);
	return styles;
}

// markdown-it 的代码内容自带结尾换行；复制时去掉，粘进终端不会直接执行。
function codeText(content: string): string {
	return content.endsWith("\n") ? content.slice(0, -1) : content;
}

/**
 * CopyableCode 在代码块右上角给一个复制入口。
 *
 * 复制的是解析后的代码文本，不含 Markdown 的 ``` 围栏。移动端没有悬浮按钮，
 * 按钮常驻在代码块顶部；代码本体仍可长按选中。
 */
function CopyableCode({
	code,
	styles,
}: {
	code: string;
	styles: ReturnType<typeof createMarkdownStyles>;
}) {
	const [copied, setCopied] = useState(false);
	const copy = async () => {
		await Clipboard.setStringAsync(code);
		setCopied(true);
		setTimeout(() => setCopied(false), 1500);
	};
	return (
		<View style={styles.fenceBlock}>
			<Pressable
				style={styles.fenceCopyBar}
				onPress={copy}
				accessibilityRole="button"
				accessibilityLabel={copied ? "已复制代码" : "复制代码"}
				hitSlop={8}
			>
				<Text style={styles.fenceCopy}>{copied ? "已复制" : "复制"}</Text>
			</Pressable>
			<ScrollView horizontal nestedScrollEnabled>
				<Text selectable style={styles.fence}>
					{code}
				</Text>
			</ScrollView>
		</View>
	);
}

const codeCopyRules: RenderRules = {
	fence: (node, _children, _parents, styles) => (
		<CopyableCode key={node.key} code={codeText(node.content)} styles={styles} />
	),
	code_block: (node, _children, _parents, styles) => (
		<CopyableCode key={node.key} code={codeText(node.content)} styles={styles} />
	),
};

/**
 * MarkdownBody 渲染助手回复的 Markdown。
 *
 * scheme 与全局字号倍率都参与 memo 比较：系统切换亮暗或用户改字号时，
 * 即使消息内容没变也要重新渲染。传了 nodeID 与 directory 时，指向项目
 * 文件的 Markdown 链接和裸路径在应用内打开预览，其余链接仍交给系统浏览器。
 */
export const MarkdownBody = memo(function MarkdownBody({
	content,
	scheme,
	nodeID,
	directory,
}: {
	content: string;
	scheme: ColorScheme;
	nodeID?: string;
	directory?: string;
}) {
	const scale = useFontScale();
	const onLinkPress = useCallback(
		(url: string) => {
			const target = nodeID ? resolveFileLink(url, directory ?? "") : null;
			if (!target || !nodeID) {
				return true;
			}
			router.push(fileRoute(nodeID, target.directory, target.path));
			return false;
		},
		[nodeID, directory],
	);
	// 先包裸路径再套 selectable：含路径的文本不能加 selectable，否则吞掉 onPress。
	const rules = useMemo(() => {
		// 代码块的复制入口替换默认 fence / code_block 规则。
		const base: RenderRules = { ...renderRules, ...codeCopyRules };
		if (!nodeID) return withSelectableText(base);
		const resolve = (token: string) => {
			const target = resolveFileLink(token, directory ?? "");
			return target ? fileRoute(nodeID, target.directory, target.path) : null;
		};
		return withSelectableText(withFilePathLinks(base, resolve, (route) => router.push(route)));
	}, [nodeID, directory]);
	const normalizedContent = useMemo(() => preserveMarkdownDiagrams(content), [content]);
	return (
		<Markdown style={markdownStyles(scheme, scale)} rules={rules} onLinkPress={onLinkPress}>
			{normalizedContent}
		</Markdown>
	);
});
