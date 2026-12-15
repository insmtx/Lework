import {
	applyCommandToken,
	applySkillToken,
	applySlashMenuItem,
	type Catalog,
	findSlashMenuTrigger,
	matchingSlashMenuItems,
	type SlashMenuItem,
	type SlashMenuTrigger,
} from "@lework/api";
import { type ComponentRef, type Ref, useCallback, useEffect, useRef, useState } from "react";
import {
	Keyboard,
	type KeyboardEvent,
	Platform,
	Pressable,
	ScrollView,
	StyleSheet,
	Text,
	TextInput,
	View,
} from "react-native";
import { useSafeAreaInsets } from "react-native-safe-area-context";

import type { PickedAttachment } from "../composer/attachments";
import { keyboardOverlap } from "../composer/keyboard";
import { SkillCommandSheet } from "../composer/skill-command-sheet";
import type { Theme } from "../theme/theme";
import { useTheme, useThemedStyles } from "../theme/use-theme";
import { BrandSpinner } from "./loading";

/** ComposerTarget 是当前输入要发往的项目/节点。 */
export interface ComposerTarget {
	projectKey: string;
	projectName: string;
	nodeID: string | null;
	nodeName?: string;
	/** 会话页只知道节点，传 false 时 chip 只显示 projectName。 */
	showNode?: boolean;
}

export interface GlobalComposerProps {
	/** null 表示没有可用目标（没有项目或没有在线节点）。 */
	target: ComposerTarget | null;
	disabledReason?: string;
	value: string;
	onChangeText: (text: string) => void;
	onSend: () => Promise<void>;
	/** 会话执行中时提供，渲染「立即发送 / 排队发送」双按钮。 */
	onQueueSend?: () => Promise<void>;
	/** busy 表示会话正在执行，提交时需要让用户选择立即或排队。 */
	busy?: boolean;
	sending: boolean;
	/** 待上传附件；发送成功前一直保留，失败时不清空。 */
	attachments: PickedAttachment[];
	onPickAttachments: () => void;
	onRemoveAttachment: (index: number) => void;
	/** 非会话页可切项目/节点；会话页不传，目标只读。 */
	onPickTarget?: () => void;
	/** 会话页标题已经写明了对象，再显示 chip 就是重复信息。 */
	showChip?: boolean;
	/** 可选引擎名；仅在当前节点支持多个引擎时传入。 */
	engineLabel?: string;
	onPickEngine?: () => void;
	/** 当前模型名；未手选时显示「默认」。仅在节点支持模型选择时传入 onPickModel。 */
	modelLabel?: string;
	onPickModel?: () => void;
	/** 会话页用它把光标预置到输入框；其它页面不传。 */
	inputRef?: Ref<ComponentRef<typeof TextInput>>;
	/** 当前目录的技能与命令；没有时隐藏选择按钮。 */
	catalog?: Catalog;
}

/**
 * GlobalComposer 是全页面常驻的底部输入栏（豆包风格）。
 *
 * 它不拥有发送逻辑：父页面决定目标节点与失败后是否保留草稿，这样
 * 「发送失败不清空」只在一个地方实现。
 */
export function GlobalComposer(props: GlobalComposerProps) {
	const insets = useSafeAreaInsets();
	const theme = useTheme();
	const styles = useThemedStyles(createStyles);
	const disabled = props.target === null;
	const canSend =
		!disabled && !props.sending && (props.value.trim() !== "" || props.attachments.length > 0);
	const baseBottom = Math.max(insets.bottom, 8);
	const [skillOpen, setSkillOpen] = useState(false);
	const hasCatalog = Boolean(
		props.catalog && (props.catalog.skills.length > 0 || props.catalog.commands.length > 0),
	);
	const [menuTrigger, setMenuTrigger] = useState<SlashMenuTrigger | null>(null);
	const [menuIndex, setMenuIndex] = useState(0);
	const dismissedStartRef = useRef<number | null>(null);
	// onChangeText 与 onSelectionChange 之间 props.value 可能还没刷新，用同步快照判定。
	const draftRef = useRef(props.value);
	draftRef.current = props.value;
	const localInputRef = useRef<ComponentRef<typeof TextInput>>(null);
	const assignInputRef = useCallback(
		(node: ComponentRef<typeof TextInput> | null) => {
			localInputRef.current = node;
			const ref = props.inputRef;
			if (typeof ref === "function") ref(node);
			else if (ref) (ref as { current: ComponentRef<typeof TextInput> | null }).current = node;
		},
		[props.inputRef],
	);
	const menuItems = menuTrigger ? matchingSlashMenuItems(props.catalog, menuTrigger) : [];

	const syncMenu = (nextText: string, caret: number) => {
		if (!hasCatalog) {
			setMenuTrigger(null);
			return;
		}
		const next = findSlashMenuTrigger(nextText, caret);
		if (next && dismissedStartRef.current === next.start) {
			setMenuTrigger(null);
			return;
		}
		if (dismissedStartRef.current !== null) {
			const char = nextText[dismissedStartRef.current] ?? "";
			if (char !== "@" && char !== "/") dismissedStartRef.current = null;
		}
		setMenuIndex(0);
		setMenuTrigger(next);
	};

	const pickMenuItem = (item: SlashMenuItem) => {
		if (!menuTrigger) return;
		const next = applySlashMenuItem(draftRef.current, menuTrigger, item);
		draftRef.current = next.text;
		props.onChangeText(next.text);
		setMenuTrigger(null);
		dismissedStartRef.current = null;
		requestAnimationFrame(() => {
			localInputRef.current?.setNativeProps({
				selection: { start: next.caret, end: next.caret },
			});
		});
	};

	useEffect(() => {
		if (!props.value || disabled) {
			setMenuTrigger(null);
			dismissedStartRef.current = null;
		}
	}, [disabled, props.value]);

	// 输入法让出的额外高度。不用 KeyboardAvoidingView：它只在键盘事件到来时更新，
	// 而页面常常是在键盘已经打开时挂载的（首页发送后直接 router.push 到会话页），
	// 这时不会再有 didShow，输入栏就会一直压在输入法下面。直接读当前键盘 metrics，
	// 并在输入框聚焦时补同步，与页面挂载时机无关。
	const [keyboardInset, setKeyboardInset] = useState(0);
	const applyKeyboardHeight = useCallback(
		(keyboardHeight: number | undefined) => {
			setKeyboardInset(
				keyboardOverlap({
					keyboardHeight,
					baseBottom,
					platform: Platform.OS,
				}),
			);
		},
		[baseBottom],
	);
	const syncKeyboardInset = useCallback(() => {
		applyKeyboardHeight(Keyboard.metrics()?.height);
	}, [applyKeyboardHeight]);

	useEffect(() => {
		const handleShow = (event: KeyboardEvent) => {
			// 用事件里的高度：iOS 的 willShow 早于全局 metrics 刷新，读缓存会晚一帧。
			// iOS 按键盘动画时长同步推高；Android 事件时长为 0，直接落位。
			Keyboard.scheduleLayoutAnimation(event);
			applyKeyboardHeight(event.endCoordinates.height);
		};
		const showEvent = Platform.OS === "ios" ? "keyboardWillShow" : "keyboardDidShow";
		const hideEvent = Platform.OS === "ios" ? "keyboardWillHide" : "keyboardDidHide";
		const subscriptions = [
			Keyboard.addListener(showEvent, handleShow),
			Keyboard.addListener(hideEvent, () => setKeyboardInset(0)),
		];
		// 挂载时键盘可能已经打开，先按当前状态对齐一次。
		applyKeyboardHeight(Keyboard.metrics()?.height);
		return () => {
			for (const subscription of subscriptions) subscription.remove();
		};
	}, [applyKeyboardHeight]);

	return (
		<View style={[styles.container, { paddingBottom: baseBottom + keyboardInset }]}>
			{props.disabledReason ? <Text style={styles.reason}>{props.disabledReason}</Text> : null}
			<View style={styles.chips}>
				{props.target && props.showChip !== false ? (
					<Pressable
						disabled={!props.onPickTarget}
						onPress={props.onPickTarget}
						style={styles.chip}
					>
						<Text style={styles.chipText} numberOfLines={1}>
							{props.target.projectName}
							{props.target.showNode === false
								? ""
								: props.target.nodeID
									? ` · ${props.target.nodeName ?? props.target.nodeID}`
									: " · 节点离线"}
							{props.onPickTarget ? "  ▾" : ""}
						</Text>
					</Pressable>
				) : null}
				{props.engineLabel ? (
					<Pressable onPress={props.onPickEngine} style={styles.chip}>
						<Text style={styles.chipText} numberOfLines={1}>
							引擎 · {props.engineLabel} ▾
						</Text>
					</Pressable>
				) : null}
				{props.onPickModel ? (
					<Pressable onPress={props.onPickModel} style={styles.chip}>
						<Text style={styles.chipText} numberOfLines={1}>
							模型 · {props.modelLabel ?? "默认"} ▾
						</Text>
					</Pressable>
				) : null}
			</View>
			{props.attachments.length > 0 ? (
				<View style={styles.attachments}>
					{props.attachments.map((attachment, index) => (
						<View key={`${attachment.name}:${attachment.uri}`} style={styles.attachment}>
							<Text style={styles.attachmentName} numberOfLines={1}>
								{attachment.name}
							</Text>
							<Pressable
								accessibilityLabel={`移除 ${attachment.name}`}
								onPress={() => props.onRemoveAttachment(index)}
								style={styles.attachmentRemove}
							>
								<Text style={styles.attachmentRemoveText}>×</Text>
							</Pressable>
						</View>
					))}
				</View>
			) : null}
			{menuTrigger ? (
				<View style={styles.menu}>
					{menuItems.length === 0 ? (
						<Text style={styles.menuEmpty}>没有匹配项</Text>
					) : (
						<ScrollView style={styles.menuList} keyboardShouldPersistTaps="handled">
							{menuItems.map((item, index) => (
								<Pressable
									key={item.key}
									onPress={() => pickMenuItem(item)}
									style={[styles.menuItem, index === menuIndex && styles.menuItemActive]}
								>
									<Text style={styles.menuItemLabel}>{item.label}</Text>
									{item.description ? (
										<Text numberOfLines={1} style={styles.menuItemDetail}>
											{item.description}
										</Text>
									) : null}
								</Pressable>
							))}
						</ScrollView>
					)}
				</View>
			) : null}
			<TextInput
				ref={assignInputRef}
				style={styles.input}
				value={props.value}
				onChangeText={(next) => {
					draftRef.current = next;
					props.onChangeText(next);
					syncMenu(next, next.length);
				}}
				onSelectionChange={(event) => syncMenu(draftRef.current, event.nativeEvent.selection.start)}
				onKeyPress={(event) => {
					if (!menuTrigger || menuItems.length === 0) return;
					const key = event.nativeEvent.key;
					if (key === "ArrowDown" || key === "ArrowUp") {
						event.preventDefault();
						const direction = key === "ArrowDown" ? 1 : -1;
						setMenuIndex((current) => (current + direction + menuItems.length) % menuItems.length);
						return;
					}
					if (key === "Enter") {
						const item = menuItems[menuIndex];
						if (item) {
							event.preventDefault();
							pickMenuItem(item);
						}
					}
				}}
				onFocus={syncKeyboardInset}
				editable={!disabled}
				multiline
				placeholder={disabled ? "暂不可发送" : "说点什么…"}
				// 16px 起步：iOS 上更小的字号会在聚焦时自动放大页面。
				placeholderTextColor={theme.colors.placeholder}
				selectionColor={theme.colors.accent}
			/>
			<View style={styles.footer}>
				<Pressable
					disabled={disabled}
					onPress={props.onPickAttachments}
					style={[styles.attach, disabled && styles.sendDisabled]}
					accessibilityLabel="添加附件"
				>
					<Text style={styles.attachText}>＋</Text>
				</Pressable>
				{hasCatalog ? (
					<Pressable
						disabled={disabled}
						onPress={() => setSkillOpen(true)}
						style={[styles.attach, disabled && styles.sendDisabled]}
						accessibilityLabel="选择技能或命令"
					>
						<Text style={styles.commandText}>/</Text>
					</Pressable>
				) : null}
				<View style={styles.spacer} />
				{props.busy && props.onQueueSend ? (
					<>
						<Pressable
							disabled={!canSend}
							onPress={() => void props.onQueueSend?.()}
							style={[styles.queueSend, !canSend && styles.sendDisabled]}
							accessibilityLabel="排队发送"
						>
							<Text style={styles.queueSendText}>排队发送</Text>
						</Pressable>
						<Pressable
							disabled={!canSend}
							onPress={() => void props.onSend()}
							style={[styles.send, !canSend && styles.sendDisabled]}
							accessibilityLabel="立即发送"
						>
							<Text style={styles.sendText}>立即发送</Text>
						</Pressable>
					</>
				) : (
					<Pressable
						disabled={!canSend}
						onPress={() => void props.onSend()}
						style={[styles.send, !canSend && styles.sendDisabled]}
						accessibilityLabel="发送"
					>
						{props.sending ? (
							<BrandSpinner color={theme.colors.actionText} />
						) : (
							<Text style={styles.sendText}>发送</Text>
						)}
					</Pressable>
				)}
			</View>
			<SkillCommandSheet
				visible={skillOpen}
				catalog={props.catalog}
				onPickCommand={(name) =>
					props.onChangeText(applyCommandToken(props.value, name, props.catalog?.commands ?? []))
				}
				onPickSkill={(id) => props.onChangeText(applySkillToken(props.value, id))}
				onClose={() => setSkillOpen(false)}
			/>
		</View>
	);
}

function createStyles(theme: Theme) {
	const { colors } = theme;
	return StyleSheet.create({
		container: {
			borderTopWidth: 1,
			borderTopColor: colors.border,
			backgroundColor: colors.surface,
			paddingHorizontal: 12,
			paddingTop: 8,
			gap: 6,
		},
		reason: { fontSize: 12, color: colors.warning },
		chips: { flexDirection: "row", flexWrap: "wrap", alignItems: "center", gap: 12 },
		chip: { paddingVertical: 2 },
		chipText: { fontSize: 12, color: colors.textSecondary, maxWidth: 280 },
		footer: { flexDirection: "row", alignItems: "center", gap: 8 },
		spacer: { flex: 1 },
		attachments: { flexDirection: "row", flexWrap: "wrap", gap: 6 },
		attachment: {
			flexDirection: "row",
			alignItems: "center",
			gap: 4,
			maxWidth: 200,
			borderRadius: 10,
			paddingLeft: 8,
			paddingRight: 2,
			paddingVertical: 2,
			backgroundColor: colors.surfaceMuted,
		},
		attachmentName: { flexShrink: 1, fontSize: 12, color: colors.textSecondary },
		attachmentRemove: { paddingHorizontal: 4, paddingVertical: 2 },
		attachmentRemoveText: { fontSize: 14, color: colors.textMuted },
		menu: {
			borderWidth: 1,
			borderColor: colors.borderSubtle,
			borderRadius: 10,
			maxHeight: 180,
			backgroundColor: colors.surface,
			padding: 4,
		},
		menuList: { flexShrink: 1 },
		menuItem: {
			flexDirection: "row",
			alignItems: "baseline",
			gap: 8,
			paddingVertical: 8,
			paddingHorizontal: 8,
			borderRadius: 8,
		},
		menuItemActive: { backgroundColor: colors.surfaceMuted },
		menuItemLabel: { fontSize: 13, color: colors.text },
		menuItemDetail: { flexShrink: 1, fontSize: 11, color: colors.textSecondary },
		menuEmpty: { paddingVertical: 10, fontSize: 12, color: colors.textMuted, textAlign: "center" },
		attach: {
			width: 40,
			height: 40,
			borderRadius: 20,
			alignItems: "center",
			justifyContent: "center",
			backgroundColor: colors.surfaceMuted,
		},
		attachText: { fontSize: 20, lineHeight: 22, color: colors.textSecondary },
		commandText: { fontSize: 18, lineHeight: 22, color: colors.textSecondary },
		input: {
			minHeight: 44,
			maxHeight: 120,
			borderWidth: 1,
			borderColor: colors.inputBorder,
			borderRadius: 22,
			paddingHorizontal: 16,
			paddingVertical: 10,
			fontSize: 16,
			backgroundColor: colors.inputBackground,
			color: colors.text,
		},
		send: {
			height: 40,
			minWidth: 64,
			paddingHorizontal: 16,
			borderRadius: 20,
			backgroundColor: colors.action,
			alignItems: "center",
			justifyContent: "center",
		},
		sendDisabled: { opacity: 0.4 },
		sendText: { color: colors.actionText, fontWeight: "600" },
		queueSend: {
			height: 40,
			paddingHorizontal: 12,
			borderRadius: 20,
			backgroundColor: colors.surfaceMuted,
			alignItems: "center",
			justifyContent: "center",
		},
		queueSendText: { fontSize: 13, color: colors.textSecondary, fontWeight: "600" },
	});
}
