import { fileBaseDirectory, MAX_FILE_PREVIEW_BYTES } from "@lework/api";
import { highlightCode } from "@lework/code-highlight";
import * as Clipboard from "expo-clipboard";
import { router, useLocalSearchParams } from "expo-router";
import { Check, Copy } from "lucide-react-native";
import { useEffect, useMemo, useState } from "react";
import { Image, Pressable, ScrollView, StyleSheet, Text, View } from "react-native";
import ImageView from "react-native-image-viewing";
import { createClient } from "../../src/api/client";
import { fileRoute } from "../../src/config";
import { downloadFile, fileDownloadUrl, previewCachePath } from "../../src/files/download";
import { syntaxColor } from "../../src/files/syntax";
import {
	formatFileSize,
	mimeTypeFor,
	openWithSystemApp,
	previewKind,
	truncationNotice,
} from "../../src/files/viewer";
import { MarkdownBody } from "../../src/session/markdown";
import type { Settings } from "../../src/settings/settings";
import { useSpeech } from "../../src/speech/use-speech";
import type { Theme } from "../../src/theme/theme";
import { useTheme, useThemedStyles } from "../../src/theme/use-theme";
import { useAppShell, useScreenTitle } from "../../src/ui/app-shell-context";
import { LoadingScreen } from "../../src/ui/loading";

type Preview =
	| { kind: "markdown" | "text"; content: string; size: number; truncated: boolean }
	| { kind: "image" | "binary"; uri: string; size: number }
	| { kind: "too-large"; size: number };

function param(value: string | string[] | undefined): string {
	return Array.isArray(value) ? (value[0] ?? "") : (value ?? "");
}

function fileName(path: string): string {
	const split = Math.max(path.lastIndexOf("/"), path.lastIndexOf("\\"));
	return path.slice(split + 1) || path;
}

async function downloadToCache(
	settings: Settings,
	nodeID: string,
	directory: string,
	path: string,
	onProgress?: (percent: number) => void,
): Promise<string> {
	const { cacheDirectory } = await import("expo-file-system/legacy");
	if (!cacheDirectory) {
		throw new Error("当前设备没有可用的缓存目录");
	}
	return downloadFile({
		url: fileDownloadUrl(settings, nodeID, directory, path),
		headers: { Authorization: `Bearer ${settings.sessionToken}` },
		destination: previewCachePath(cacheDirectory, nodeID, path),
		onProgress,
	});
}

async function localFileSize(uri: string): Promise<number> {
	try {
		const { getInfoAsync } = await import("expo-file-system/legacy");
		const info = await getInfoAsync(uri);
		return info.exists && !info.isDirectory ? (info.size ?? 0) : 0;
	} catch {
		return 0;
	}
}

/**
 * 文件预览页：文本与 Markdown 由节点按块读出后应用内渲染，图片与 PDF 等
 * 二进制下载到缓存，后者交给系统查看器。只读，不写回节点。
 */
export default function FilePreviewScreen() {
	const params = useLocalSearchParams<{ node: string; directory?: string; path?: string }>();
	const nodeID = param(params.node);
	const directory = param(params.directory);
	const path = param(params.path);
	const { settings, settingsLoading } = useAppShell();
	const theme = useTheme();
	const styles = useThemedStyles(createStyles);
	useScreenTitle(fileName(path) || "文件预览");

	const [preview, setPreview] = useState<Preview | null>(null);
	const [loading, setLoading] = useState(true);
	const [progress, setProgress] = useState<number | null>(null);
	const [error, setError] = useState<string | null>(null);
	const [busy, setBusy] = useState(false);
	const [imageViewerOpen, setImageViewerOpen] = useState(false);
	const [copied, setCopied] = useState(false);
	const previewText =
		preview && (preview.kind === "markdown" || preview.kind === "text") ? preview.content : "";
	const textTokens = useMemo(
		() => (preview?.kind === "text" ? highlightCode(preview.content, path) : []),
		[preview, path],
	);
	const speech = useSpeech({
		key: `${nodeID}:${path}`,
		text: previewText,
		done: true,
		markdown: preview?.kind === "markdown",
		source:
			previewText !== ""
				? { href: fileRoute(nodeID, directory, path), label: fileName(path) }
				: undefined,
	});

	useEffect(() => {
		if (!settings) return;
		if (!nodeID || !path || !directory) {
			setError("文件路径不完整，请从会话里重新打开。");
			setLoading(false);
			return;
		}
		let cancelled = false;
		setLoading(true);
		setPreview(null);
		setError(null);
		setProgress(null);

		const load = async () => {
			const client = createClient(settings);
			const kind = previewKind(path);
			if (kind === "image" || kind === "binary") {
				// 媒体只需探测总大小，超过 50 MB 就不下载、不内联渲染。
				const probe = await client.readFile(nodeID, directory, path, 1);
				if (cancelled) return;
				if (probe.size > MAX_FILE_PREVIEW_BYTES) {
					setPreview({ kind: "too-large", size: probe.size });
					setLoading(false);
					return;
				}
				const uri = await downloadToCache(settings, nodeID, directory, path, (percent) => {
					if (!cancelled) setProgress(percent);
				});
				if (cancelled) return;
				setPreview({
					kind: kind === "image" ? "image" : "binary",
					uri,
					size: await localFileSize(uri),
				});
				setLoading(false);
				return;
			}

			if (kind === "auto") {
				// 未知扩展名先用小样本判断文本/二进制，避免把大文件整份读成 base64。
				const probe = await client.readFile(nodeID, directory, path, 4096);
				if (cancelled) return;
				if (probe.size > MAX_FILE_PREVIEW_BYTES) {
					setPreview({ kind: "too-large", size: probe.size });
					setLoading(false);
					return;
				}
				if (probe.encoding !== "utf-8") {
					const uri = await downloadToCache(settings, nodeID, directory, path, (percent) => {
						if (!cancelled) setProgress(percent);
					});
					if (cancelled) return;
					setPreview({ kind: "binary", uri, size: await localFileSize(uri) });
					setLoading(false);
					return;
				}
			}

			const result = await client.readFile(nodeID, directory, path);
			if (cancelled) return;
			if (result.size > MAX_FILE_PREVIEW_BYTES) {
				setPreview({ kind: "too-large", size: result.size });
				setLoading(false);
				return;
			}
			if (result.encoding === "utf-8") {
				setPreview({
					kind: kind === "markdown" ? "markdown" : "text",
					content: result.content,
					size: result.size,
					truncated: result.truncated,
				});
				setLoading(false);
				return;
			}
			// base64 说明节点判断为二进制，落到下面的下载分支。
			const uri = await downloadToCache(settings, nodeID, directory, path, (percent) => {
				if (!cancelled) setProgress(percent);
			});
			if (cancelled) return;
			setPreview({ kind: "binary", uri, size: await localFileSize(uri) });
			setLoading(false);
		};

		load().catch((caught: unknown) => {
			if (cancelled) return;
			setError(caught instanceof Error ? caught.message : "打开文件失败");
			setLoading(false);
		});

		return () => {
			cancelled = true;
		};
	}, [settings, nodeID, directory, path]);

	const copyContent = async () => {
		await Clipboard.setStringAsync(previewText);
		setCopied(true);
		setTimeout(() => setCopied(false), 1500);
	};

	// 图片和二进制预览已经落在缓存里，直接复用；文本/Markdown 才需要整份下载。
	const openFullFile = async () => {
		if (!settings || !nodeID) return;
		setBusy(true);
		setError(null);
		try {
			const uri =
				preview && "uri" in preview
					? preview.uri
					: await downloadToCache(settings, nodeID, directory, path, setProgress);
			await openWithSystemApp(uri, path, "保存或分享文件");
		} catch (caught) {
			setError(caught instanceof Error ? caught.message : "下载文件失败");
		} finally {
			setBusy(false);
			setProgress(null);
		}
	};

	if (settingsLoading) {
		return <LoadingScreen text="正在打开文件…" />;
	}

	if (!settings) {
		return (
			<View style={styles.center}>
				<Text style={styles.title}>未连接</Text>
				<Text style={styles.hint}>先在设置里填写控制面地址与令牌。</Text>
				<Pressable
					accessibilityRole="button"
					style={styles.button}
					onPress={() => router.push("/settings")}
				>
					<Text style={styles.buttonText}>打开设置</Text>
				</Pressable>
			</View>
		);
	}

	if (loading) {
		return <LoadingScreen text={progress === null ? "正在打开文件…" : `正在下载 ${progress}%`} />;
	}

	const shownSize = preview && "size" in preview ? preview.size : 0;
	// 只有文本/Markdown 预读会知道是否被截断；图片和二进制总是完整下载。
	const truncatedText =
		preview && (preview.kind === "markdown" || preview.kind === "text")
			? truncationNotice(preview.truncated)
			: null;
	// 头部下载按钮覆盖所有已加载的预览，避免每种卡片各放一个等价入口。
	const downloadable = preview !== null;
	let tokenOffset = 0;
	const textTokenNodes = textTokens.map((token) => {
		const key = `${tokenOffset}:${token.scope ?? "plain"}`;
		tokenOffset += token.text.length;
		return (
			<Text
				key={key}
				style={token.scope ? { color: syntaxColor(token.scope, theme.scheme) } : undefined}
			>
				{token.text}
			</Text>
		);
	});

	return (
		<View style={styles.screen}>
			<View style={styles.header}>
				<View style={styles.headerTop}>
					<Text style={styles.fileName} numberOfLines={2}>
						{fileName(path)}
					</Text>
					{previewText !== "" ? (
						<Pressable
							accessibilityRole="button"
							accessibilityLabel={copied ? "已复制文件内容" : "复制文件内容"}
							style={styles.headerButton}
							onPress={copyContent}
						>
							{copied ? (
								<Check size={16} color={theme.colors.textMuted} />
							) : (
								<Copy size={16} color={theme.colors.textMuted} />
							)}
						</Pressable>
					) : null}
					{previewText !== "" ? (
						<Pressable
							accessibilityRole="button"
							accessibilityLabel={speech.speaking ? "停止朗读" : "朗读此文件"}
							style={styles.headerButton}
							onPress={speech.toggle}
						>
							{/* 与会话页一致：朗读用播放/停止字形，保持单色。 */}
							<Text style={styles.headerIcon}>{speech.speaking ? "⏹" : "▶"}</Text>
						</Pressable>
					) : null}
					{downloadable ? (
						<Pressable
							accessibilityRole="button"
							accessibilityLabel="下载文件"
							disabled={busy}
							style={[styles.headerButton, busy && styles.disabled]}
							onPress={() => void openFullFile()}
						>
							{/* 与 PC 端 lucide Download 同义：向下箭头落到托盘，不引入图标依赖。 */}
							<Text style={styles.headerIcon}>
								{busy && progress !== null ? `${progress}%` : "⤓"}
							</Text>
						</Pressable>
					) : null}
				</View>
				<Text selectable style={styles.path} numberOfLines={2}>
					{directory}
				</Text>
				{shownSize > 0 ? <Text style={styles.meta}>{formatFileSize(shownSize)}</Text> : null}
			</View>

			{error ? <Text style={styles.error}>{error}</Text> : null}

			{preview?.kind === "markdown" ? (
				<ScrollView contentContainerStyle={styles.content}>
					<MarkdownBody
						content={preview.content}
						scheme={theme.scheme}
						nodeID={nodeID}
						directory={fileBaseDirectory(directory, path)}
					/>
				</ScrollView>
			) : null}

			{preview?.kind === "text" ? (
				<ScrollView contentContainerStyle={styles.content}>
					<Text selectable style={styles.mono}>
						{textTokenNodes}
					</Text>
				</ScrollView>
			) : null}

			{truncatedText ? (
				<View style={styles.truncatedBar}>
					<Text style={styles.truncatedText}>{truncatedText}</Text>
					<Pressable
						accessibilityRole="button"
						disabled={busy}
						style={[styles.secondaryButton, busy && styles.disabled]}
						onPress={() => void openFullFile()}
					>
						<Text style={styles.secondaryButtonText}>
							{busy && progress !== null ? `下载中 ${progress}%` : "打开完整文件"}
						</Text>
					</Pressable>
				</View>
			) : null}

			{preview?.kind === "image" ? (
				<View style={styles.content}>
					<Pressable
						accessibilityRole="button"
						accessibilityLabel="放大查看图片"
						style={styles.imagePressable}
						onPress={() => setImageViewerOpen(true)}
					>
						<Image source={{ uri: preview.uri }} resizeMode="contain" style={styles.image} />
						<View style={styles.zoomHint}>
							<Text style={styles.zoomHintText}>点击放大</Text>
						</View>
					</Pressable>
				</View>
			) : null}

			{preview?.kind === "too-large" ? (
				<View style={styles.content}>
					<View style={styles.binaryCard}>
						<Text style={styles.binaryName}>{fileName(path)}</Text>
						<Text style={styles.meta}>
							{formatFileSize(preview.size)} · 超过 50 MB，未预览，点右上角 ⤓ 下载
						</Text>
					</View>
				</View>
			) : null}

			{preview?.kind === "binary" ? (
				<View style={styles.content}>
					<View style={styles.binaryCard}>
						<Text style={styles.binaryName}>{fileName(path)}</Text>
						<Text style={styles.meta}>
							{[formatFileSize(preview.size), mimeTypeFor(path) ?? "未知类型"]
								.filter((part) => part !== "" && part !== "0 B")
								.join(" · ")}
						</Text>
						<Text style={styles.meta}>点右上角 ⤓ 下载，或交给系统应用打开</Text>
					</View>
				</View>
			) : null}

			{!preview && error ? (
				<View style={styles.center}>
					<Pressable accessibilityRole="button" style={styles.button} onPress={() => router.back()}>
						<Text style={styles.buttonText}>返回</Text>
					</Pressable>
				</View>
			) : null}

			<ImageView
				images={preview?.kind === "image" ? [{ uri: preview.uri }] : []}
				imageIndex={0}
				visible={imageViewerOpen}
				onRequestClose={() => setImageViewerOpen(false)}
				swipeToCloseEnabled
				doubleTapToZoomEnabled
				FooterComponent={() => (
					<View style={styles.viewerFooter}>
						<Text style={styles.viewerHint}>双指缩放 · 双击放大 · 下滑关闭</Text>
					</View>
				)}
			/>
		</View>
	);
}

function createStyles(theme: Theme) {
	const { colors } = theme;
	return StyleSheet.create({
		screen: { flex: 1, backgroundColor: colors.background },
		header: {
			paddingHorizontal: 16,
			paddingTop: 12,
			paddingBottom: 8,
			gap: 2,
			borderBottomWidth: 1,
			borderBottomColor: colors.borderSubtle,
		},
		fileName: { flex: 1, fontSize: 16, fontWeight: "600", color: colors.text },
		headerTop: { flexDirection: "row", alignItems: "flex-start", gap: 8 },
		headerButton: { paddingHorizontal: 4, paddingVertical: 2 },
		headerIcon: { fontSize: 16, color: colors.textMuted },
		path: { fontFamily: "monospace", fontSize: 11, color: colors.textMuted },
		meta: { fontSize: 12, color: colors.textSecondary },
		content: { padding: 16 },
		mono: { fontFamily: "monospace", fontSize: 12, lineHeight: 18, color: colors.text },
		image: { width: "100%", height: 360, borderRadius: 8 },
		imagePressable: { borderRadius: 8, overflow: "hidden" },
		zoomHint: {
			position: "absolute",
			right: 8,
			bottom: 8,
			backgroundColor: "rgba(15, 23, 42, 0.72)",
			borderRadius: 999,
			paddingHorizontal: 10,
			paddingVertical: 4,
		},
		zoomHintText: { color: "#ffffff", fontSize: 11 },
		viewerFooter: { alignItems: "center", paddingBottom: 32 },
		viewerHint: { color: "rgba(255,255,255,0.75)", fontSize: 12 },
		error: { color: colors.danger, paddingHorizontal: 16, paddingTop: 8 },
		center: { flex: 1, alignItems: "center", justifyContent: "center", padding: 24, gap: 8 },
		title: { fontSize: 18, fontWeight: "600", color: colors.text },
		hint: { color: colors.textSecondary, textAlign: "center" },
		button: {
			marginTop: 8,
			backgroundColor: colors.action,
			borderRadius: 8,
			paddingHorizontal: 16,
			paddingVertical: 10,
			alignItems: "center",
		},
		buttonText: { color: colors.actionText, fontWeight: "600" },
		secondaryButton: {
			borderWidth: 1,
			borderColor: colors.borderStrong,
			borderRadius: 8,
			paddingHorizontal: 12,
			paddingVertical: 8,
			alignItems: "center",
		},
		secondaryButtonText: { color: colors.text, fontWeight: "600" },
		disabled: { opacity: 0.5 },
		truncatedBar: {
			flexDirection: "row",
			alignItems: "center",
			justifyContent: "space-between",
			gap: 12,
			paddingHorizontal: 16,
			paddingVertical: 8,
			backgroundColor: colors.surfaceMuted,
			borderTopWidth: 1,
			borderTopColor: colors.borderSubtle,
		},
		truncatedText: { flex: 1, fontSize: 12, color: colors.textSecondary },
		binaryCard: {
			borderWidth: 1,
			borderColor: colors.borderSubtle,
			backgroundColor: colors.surface,
			borderRadius: 12,
			padding: 16,
			gap: 6,
		},
		binaryName: { fontFamily: "monospace", fontSize: 14, color: colors.text },
	});
}
