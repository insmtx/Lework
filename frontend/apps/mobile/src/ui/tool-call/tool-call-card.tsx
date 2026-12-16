import { type ContentPart, formatTimingDuration } from "@lework/api";
import { toolView } from "@lework/tool-view";
import { useEffect, useMemo, useRef, useState } from "react";
import { Pressable, Text, View } from "react-native";

import { useTheme } from "../../theme/use-theme";
import { LiveDuration } from "../live-duration";
import { BrandSpinner } from "../loading";
import { resolveExpanded } from "./collapse";
import { RawJson } from "./raw-json";
import { SubagentSheet } from "./subagent-sheet";
import { ToolBlocks } from "./tool-blocks";
import { useToolStyles } from "./use-tool-styles";

/**
 * ToolCallCard 是一条工具调用的入口。
 *
 * 普通工具点开在原地展开，内容由展示模型决定；子代理直接弹全屏页，因为它的
 * prompt 和结果长度不适合放在消息流里。运行中的调用自动展开并显示 loading，
 * 完成且后面出现新内容后自动折叠，把空间让给下一段。
 */
export function ToolCallCard({
	part,
	defaultExpanded,
	isLast,
	nodeID,
	sessionID,
	directory,
}: {
	part: ContentPart;
	defaultExpanded: boolean;
	/** 是否为本轮最后一段内容；完成后仍处于末尾时先保持展开。 */
	isLast: boolean;
	nodeID: string;
	/** 所属会话 id：子代理全屏页据此查它创建的子会话。 */
	sessionID: string;
	/** 会话工作目录：子代理消息里的相对文件链接按它解析。 */
	directory: string;
}) {
	const theme = useTheme();
	const styles = useToolStyles();
	const view = useMemo(() => toolView(part), [part]);
	const running = view?.tone === "running";
	const timing = part.timing;
	// 只有运行中且带 started_at 才走实时增长；其余情况展示统一格式化的耗时。
	const startedAt =
		running && typeof timing?.started_at === "number" && timing.started_at > 0
			? timing.started_at
			: 0;
	const [expanded, setExpanded] = useState(defaultExpanded || running);
	const [sheetOpen, setSheetOpen] = useState(false);
	// 手动开合优先于自动行为：用户收起后不该被流式更新重新弹开。
	const manual = useRef(false);
	const ranDuringMount = useRef(running);

	useEffect(() => {
		if (!view) return;
		if (view.tone === "running") ranDuringMount.current = true;
		setExpanded((current) =>
			resolveExpanded({
				tone: view.tone,
				hasFollowingContent: !isLast,
				preferExpanded: defaultExpanded,
				manual: manual.current,
				expanded: current,
				ranDuringMount: ranDuringMount.current,
			}),
		);
	}, [view, isLast, defaultExpanded]);

	if (!view) return null;

	const detail = view.subagent;
	const expandable = detail ? true : view.blocks.length > 0 || view.raw !== "";
	const toneColor =
		view.tone === "error"
			? theme.colors.danger
			: view.tone === "ok"
				? theme.colors.success
				: theme.colors.accent;

	const toggle = () => {
		if (!expandable) return;
		manual.current = true;
		if (detail) {
			setSheetOpen(true);
			return;
		}
		setExpanded((open) => !open);
	};

	return (
		<>
			<View style={[styles.card, running && styles.cardRunning]}>
				<Pressable
					style={styles.header}
					disabled={!expandable}
					onPress={toggle}
					accessibilityLabel={
						detail
							? "打开子代理详情"
							: running
								? "工具运行中，展开或收起输出"
								: "展开或收起工具调用"
					}
				>
					<Text style={styles.chevron}>
						{expandable ? (detail ? "›" : expanded ? "▾" : "▸") : "•"}
					</Text>
					<Text style={styles.toolName} numberOfLines={1}>
						{view.tool}
					</Text>
					<Text style={[styles.status, running && styles.statusRunning, { color: toneColor }]}>
						{view.status}
					</Text>
					{startedAt > 0 ? (
						<LiveDuration startedAt={startedAt} style={styles.elapsed} />
					) : timing ? (
						<Text style={styles.elapsed}>{formatTimingDuration(timing)}</Text>
					) : null}
					{running ? (
						<BrandSpinner size={14} color={theme.colors.accent} style={styles.spinner} />
					) : null}
				</Pressable>

				{(detail || !expanded) && view.summary !== "" ? (
					<Text style={styles.summary} numberOfLines={1}>
						{view.summary}
					</Text>
				) : null}

				{!detail && expanded ? (
					<View style={styles.body}>
						<ToolBlocks blocks={view.blocks} />
						<RawJson text={view.raw} />
					</View>
				) : null}
			</View>

			{detail ? (
				<SubagentSheet
					visible={sheetOpen}
					detail={detail}
					tool={view.tool}
					status={view.status}
					running={running}
					blocks={view.blocks}
					raw={view.raw}
					nodeID={nodeID}
					sessionID={sessionID}
					directory={directory}
					onClose={() => setSheetOpen(false)}
				/>
			) : null}
		</>
	);
}
