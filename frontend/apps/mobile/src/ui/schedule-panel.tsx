import type { ProjectSummary, Schedule, ScheduleRun } from "@lework/api";
import {
	cadenceLabel,
	lastRunLabel,
	runErrorLabel,
	runOutcome,
	runStatusLabel,
	triggerLabel,
} from "@lework/schedule-model";
import { useCallback, useMemo, useState } from "react";
import {
	Alert,
	KeyboardAvoidingView,
	Modal,
	Platform,
	Pressable,
	ScrollView,
	StyleSheet,
	Text,
	TextInput,
	View,
} from "react-native";
import { projectDisplayName } from "../projects/model";
import {
	emptyScheduleForm,
	type ScheduleForm,
	scheduleFormFrom,
	toScheduleInput,
	toScheduleUpdate,
	validateScheduleForm,
} from "../schedules/model";
import type { ProjectSchedulesState } from "../schedules/use-project-schedules";
import { createSettingsStyles, Segmented, ToggleRow } from "../settings/components";
import { formatRelativeTime } from "../sidebar/model";
import type { Theme } from "../theme/theme";
import { useTheme, useThemedStyles } from "../theme/use-theme";

const WEEKDAY_ORDER = [1, 2, 3, 4, 5, 6, 0];
const WEEKDAY_NAMES = ["日", "一", "二", "三", "四", "五", "六"];

type Editing = { kind: "create" } | { kind: "edit"; schedule: Schedule };

type RunHistory = {
	scheduleID: string;
	runs: ScheduleRun[];
	loading: boolean;
	error: string | null;
};

/**
 * SchedulePanel 是定时计划入口：列表、立即运行与完整增删改。
 *
 * 传 projectKey 时用于项目页；不传时用于「计划任务」汇总页，此时 projects
 * 提供项目名称与新建时的项目选择。两种模式共用同一套表单、删除与历史。
 */
export function SchedulePanel({
	projectKey,
	projects,
	archived,
	schedules,
	onlineOf,
	projectNames,
	onOpenSession,
}: {
	projectKey?: string;
	projects?: ProjectSummary[];
	archived?: boolean;
	schedules: ProjectSchedulesState;
	onlineOf: (schedule: Schedule) => boolean;
	projectNames?: Record<string, string>;
	onOpenSession: (nodeID: string, sessionID: string) => void;
}) {
	const theme = useTheme();
	const styles = useThemedStyles(createStyles);
	const formStyles = useThemedStyles(createSettingsStyles);
	const [editing, setEditing] = useState<Editing | null>(null);
	const [draft, setDraft] = useState<ScheduleForm>(() => emptyScheduleForm());
	const [selectedProject, setSelectedProject] = useState("");
	const [history, setHistory] = useState<RunHistory | null>(null);
	const [formError, setFormError] = useState<string | null>(null);
	const [saving, setSaving] = useState(false);
	const [runningID, setRunningID] = useState<string | null>(null);

	const loadHistory = (schedule: Schedule) => {
		setHistory({ scheduleID: schedule.id, runs: [], loading: true, error: null });
		schedules
			.runs(schedule.id, 20)
			.then((runs) => setHistory({ scheduleID: schedule.id, runs, loading: false, error: null }))
			.catch((caught: unknown) =>
				setHistory({
					scheduleID: schedule.id,
					runs: [],
					loading: false,
					error: caught instanceof Error ? caught.message : "无法加载执行记录",
				}),
			);
	};

	const projectArchived = useMemo(
		() => new Map((projects ?? []).map((project) => [project.key, Boolean(project.archived)])),
		[projects],
	);
	const archivedOf = useCallback(
		(schedule: Schedule) =>
			projectKey ? Boolean(archived) : (projectArchived.get(schedule.project_key) ?? false),
		[archived, projectArchived, projectKey],
	);

	const openCreate = () => {
		setDraft(emptyScheduleForm());
		const activeProjects = (projects ?? []).filter((project) => !project.archived);
		setSelectedProject(activeProjects.length === 1 ? (activeProjects[0]?.key ?? "") : "");
		setFormError(null);
		setHistory(null);
		setEditing({ kind: "create" });
	};

	const openEdit = (schedule: Schedule) => {
		setDraft(scheduleFormFrom(schedule));
		setFormError(null);
		setEditing({ kind: "edit", schedule });
		loadHistory(schedule);
	};

	const closeForm = () => {
		if (saving) return;
		setEditing(null);
		setHistory(null);
		setFormError(null);
	};

	const save = async () => {
		if (!editing || saving) return;
		const message = validateScheduleForm(draft);
		if (message) {
			setFormError(message);
			return;
		}
		const targetProject = projectKey || selectedProject;
		if (editing.kind === "create" && !targetProject) {
			setFormError("请选择项目");
			return;
		}
		if (editing.kind === "create" && projectArchived.get(targetProject)) {
			setFormError("已归档项目不能新建计划，请先取消归档");
			return;
		}
		setSaving(true);
		setFormError(null);
		try {
			if (editing.kind === "create") {
				await schedules.create(toScheduleInput(draft, targetProject));
			} else {
				await schedules.update(editing.schedule.id, toScheduleUpdate(draft));
			}
			setEditing(null);
			setHistory(null);
		} catch (caught) {
			setFormError(caught instanceof Error ? caught.message : "无法保存计划");
		} finally {
			setSaving(false);
		}
	};

	const confirmDelete = () => {
		if (editing?.kind !== "edit" || saving) return;
		const { schedule } = editing;
		Alert.alert("删除计划", `确定删除「${schedule.name}」？该计划的执行记录会一并删除。`, [
			{ text: "取消", style: "cancel" },
			{
				text: "删除",
				style: "destructive",
				onPress: () => {
					setSaving(true);
					schedules
						.remove(schedule.id)
						.then(() => setEditing(null))
						.catch((caught: unknown) => {
							setFormError(caught instanceof Error ? caught.message : "无法删除计划");
						})
						.finally(() => setSaving(false));
				},
			},
		]);
	};

	const run = useCallback(
		async (schedule: Schedule) => {
			setRunningID(schedule.id);
			try {
				const result = await schedules.run(schedule.id);
				const outcome = runOutcome(result);
				if (outcome.open) {
					onOpenSession(outcome.open.nodeID, outcome.open.sessionID);
				} else if (outcome.message) {
					Alert.alert("定时计划", outcome.message);
				}
			} catch (caught) {
				Alert.alert("运行失败", caught instanceof Error ? caught.message : "请稍后重试");
			} finally {
				setRunningID(null);
			}
		},
		[onOpenSession, schedules],
	);

	const toggleDay = (day: number) => {
		setDraft((current) => ({
			...current,
			daysOfWeek: current.daysOfWeek.includes(day)
				? current.daysOfWeek.filter((item) => item !== day)
				: [...current.daysOfWeek, day],
		}));
	};

	const editable = editing !== null;
	const aggregate = !projectKey;
	const showDays = editable && draft.cadence === "weekly";
	const showTime = editable && draft.cadence !== "interval";
	const showInterval = editable && draft.cadence === "interval";
	const showKeyword = editable && draft.notifyMode === "keyword";

	return (
		<View style={styles.section}>
			<View style={styles.headingRow}>
				<Text style={styles.heading}>定时计划</Text>
				<Pressable
					accessibilityRole="button"
					hitSlop={6}
					disabled={Boolean(projectKey && archived)}
					onPress={openCreate}
				>
					<Text style={[styles.add, projectKey && archived && styles.addDisabled]}>新建</Text>
				</Pressable>
			</View>
			{projectKey && archived ? (
				<Text style={styles.hint}>
					项目已归档，计划到期会自动跳过，取消归档后恢复；归档期间不能新建或立即运行。
				</Text>
			) : null}

			{schedules.error ? <Text style={styles.error}>{schedules.error}</Text> : null}

			{schedules.schedules.length === 0 ? (
				<Text style={styles.hint}>
					{schedules.loading ? "正在加载计划…" : "还没有定时计划，点右上角新建。"}
				</Text>
			) : (
				<View style={styles.card}>
					{schedules.schedules.map((schedule, index) => {
						const meta = [
							projectNames?.[schedule.project_key] ?? "",
							cadenceLabel(schedule),
							lastRunLabel(schedule.last_run ?? undefined),
							schedule.last_run?.at ? formatRelativeTime(schedule.last_run.at) : "",
						]
							.filter(Boolean)
							.join(" · ");
						const running = runningID === schedule.id;
						const disabled = !onlineOf(schedule) || archivedOf(schedule) || running;
						return (
							<View key={schedule.id} style={[styles.row, index > 0 && styles.rowDivider]}>
								<Pressable
									accessibilityRole="button"
									style={styles.rowBody}
									onPress={() => openEdit(schedule)}
								>
									<Text style={styles.rowTitle} numberOfLines={1}>
										{schedule.name}
										{schedule.enabled ? "" : "（已暂停）"}
									</Text>
									<Text style={styles.rowMeta} numberOfLines={2}>
										{meta}
									</Text>
								</Pressable>
								<Pressable
									accessibilityRole="button"
									accessibilityLabel={`运行 ${schedule.name}`}
									disabled={disabled}
									style={[styles.runButton, disabled && styles.runButtonDisabled]}
									onPress={() => void run(schedule)}
								>
									<Text style={[styles.runText, disabled && styles.runTextDisabled]}>
										{running ? "运行中" : "运行"}
									</Text>
								</Pressable>
							</View>
						);
					})}
				</View>
			)}

			<Modal
				visible={editable}
				animationType="slide"
				onRequestClose={closeForm}
				transparent={false}
			>
				<View style={styles.modal}>
					<View style={styles.modalHeader}>
						<Pressable accessibilityRole="button" hitSlop={8} onPress={closeForm}>
							<Text style={styles.modalAction}>取消</Text>
						</Pressable>
						<Text style={styles.modalTitle}>
							{editing?.kind === "edit" ? "编辑计划" : "新建计划"}
						</Text>
						<Pressable
							accessibilityRole="button"
							hitSlop={8}
							disabled={saving}
							onPress={() => void save()}
						>
							<Text style={[styles.modalSave, saving && styles.modalSaveDisabled]}>
								{saving ? "保存中…" : "保存"}
							</Text>
						</Pressable>
					</View>

					<KeyboardAvoidingView
						style={styles.modalBody}
						behavior={Platform.OS === "ios" ? "padding" : undefined}
					>
						<ScrollView contentContainerStyle={styles.form} keyboardShouldPersistTaps="handled">
							{aggregate && editing?.kind === "create" ? (
								<>
									<Text style={formStyles.fieldLabel}>项目</Text>
									<View style={styles.projectPicker}>
										{(projects ?? []).map((project) => {
											const active = selectedProject === project.key;
											return (
												<Pressable
													key={project.key}
													accessibilityRole="button"
													accessibilityState={{
														selected: active,
														disabled: Boolean(project.archived),
													}}
													disabled={Boolean(project.archived)}
													style={[
														styles.dayChip,
														active && styles.dayChipActive,
														project.archived && styles.chipDisabled,
													]}
													onPress={() => setSelectedProject(project.key)}
												>
													<Text style={[styles.dayText, active && styles.dayTextActive]}>
														{projectDisplayName(project)}
														{project.archived ? "（已归档）" : ""}
													</Text>
												</Pressable>
											);
										})}
									</View>
								</>
							) : null}

							<Text style={formStyles.fieldLabel}>名称</Text>
							<TextInput
								style={formStyles.input}
								value={draft.name}
								onChangeText={(name) => setDraft((current) => ({ ...current, name }))}
								placeholder="例如：每日日记检查"
								placeholderTextColor={theme.colors.placeholder}
								selectionColor={theme.colors.accent}
								editable={!saving}
							/>

							<Text style={formStyles.fieldLabel}>Prompt</Text>
							<TextInput
								style={[formStyles.input, styles.promptInput]}
								value={draft.instruction}
								onChangeText={(instruction) => setDraft((current) => ({ ...current, instruction }))}
								placeholder="到点后发给 agent 的指令"
								placeholderTextColor={theme.colors.placeholder}
								selectionColor={theme.colors.accent}
								multiline
								textAlignVertical="top"
								editable={!saving}
							/>

							<Text style={formStyles.fieldLabel}>频率</Text>
							<Segmented
								options={[
									{ value: "daily", label: "每天" },
									{ value: "weekly", label: "每周" },
									{ value: "interval", label: "间隔" },
								]}
								value={draft.cadence}
								onChange={(cadence) => setDraft((current) => ({ ...current, cadence }))}
							/>

							{showDays ? (
								<View style={styles.days}>
									{WEEKDAY_ORDER.map((day) => {
										const active = draft.daysOfWeek.includes(day);
										return (
											<Pressable
												key={day}
												accessibilityRole="button"
												accessibilityState={{ selected: active }}
												style={[styles.dayChip, active && styles.dayChipActive]}
												onPress={() => toggleDay(day)}
											>
												<Text style={[styles.dayText, active && styles.dayTextActive]}>
													周{WEEKDAY_NAMES[day]}
												</Text>
											</Pressable>
										);
									})}
								</View>
							) : null}

							{showTime ? (
								<>
									<Text style={formStyles.fieldLabel}>时间（计划时区）</Text>
									<View style={styles.timeRow}>
										<TextInput
											style={[formStyles.input, styles.timeInput]}
											value={draft.hour}
											onChangeText={(hour) => setDraft((current) => ({ ...current, hour }))}
											keyboardType="number-pad"
											maxLength={2}
											placeholder="09"
											placeholderTextColor={theme.colors.placeholder}
											selectionColor={theme.colors.accent}
											editable={!saving}
										/>
										<Text style={styles.colon}>:</Text>
										<TextInput
											style={[formStyles.input, styles.timeInput]}
											value={draft.minute}
											onChangeText={(minute) => setDraft((current) => ({ ...current, minute }))}
											keyboardType="number-pad"
											maxLength={2}
											placeholder="00"
											placeholderTextColor={theme.colors.placeholder}
											selectionColor={theme.colors.accent}
											editable={!saving}
										/>
									</View>
								</>
							) : null}

							{showInterval ? (
								<>
									<Text style={formStyles.fieldLabel}>间隔（分钟）</Text>
									<TextInput
										style={formStyles.input}
										value={draft.intervalMinutes}
										onChangeText={(intervalMinutes) =>
											setDraft((current) => ({ ...current, intervalMinutes }))
										}
										keyboardType="number-pad"
										maxLength={5}
										placeholder="60"
										placeholderTextColor={theme.colors.placeholder}
										selectionColor={theme.colors.accent}
										editable={!saving}
									/>
								</>
							) : null}

							<Text style={formStyles.fieldLabel}>时区</Text>
							<TextInput
								style={formStyles.input}
								value={draft.timezone}
								onChangeText={(timezone) => setDraft((current) => ({ ...current, timezone }))}
								autoCapitalize="none"
								autoCorrect={false}
								placeholder="Asia/Shanghai"
								placeholderTextColor={theme.colors.placeholder}
								selectionColor={theme.colors.accent}
								editable={!saving}
							/>

							<Text style={formStyles.fieldLabel}>手机推送</Text>
							<Segmented
								options={[
									{ value: "always", label: "每次都推送" },
									{ value: "keyword", label: "含关键词才推送" },
								]}
								value={draft.notifyMode}
								onChange={(notifyMode) => setDraft((current) => ({ ...current, notifyMode }))}
							/>

							{showKeyword ? (
								<TextInput
									style={formStyles.input}
									value={draft.notifyKeyword}
									onChangeText={(notifyKeyword) =>
										setDraft((current) => ({ ...current, notifyKeyword }))
									}
									placeholder="回复里包含这个词才推送"
									placeholderTextColor={theme.colors.placeholder}
									selectionColor={theme.colors.accent}
									editable={!saving}
								/>
							) : null}

							<ToggleRow
								label="启用"
								hint="暂停后不再按计划触发，手动运行仍然可用。"
								value={draft.enabled}
								onValueChange={(enabled) => setDraft((current) => ({ ...current, enabled }))}
								disabled={saving}
							/>

							{editing?.kind === "edit" ? (
								<View style={styles.history}>
									<Text style={formStyles.fieldLabel}>执行记录</Text>
									{history?.loading ? (
										<Text style={styles.hint}>正在加载执行记录…</Text>
									) : history?.error ? (
										<Text style={styles.error}>{history.error}</Text>
									) : !history || history.runs.length === 0 ? (
										<Text style={styles.hint}>还没有执行记录</Text>
									) : (
										history.runs.map((item, index) => {
											const meta = [
												runStatusLabel(item.status),
												triggerLabel(item.trigger),
												item.at ? formatRelativeTime(item.at) : "",
											]
												.filter(Boolean)
												.join(" · ");
											const openable = item.status === "sent" && item.node_id && item.session_id;
											return (
												<Pressable
													key={item.id ?? `${item.at}-${index}`}
													accessibilityRole={openable ? "button" : undefined}
													disabled={!openable}
													style={styles.historyRow}
													onPress={() => {
														if (!openable) return;
														closeForm();
														onOpenSession(item.node_id ?? "", item.session_id ?? "");
													}}
												>
													<Text style={styles.rowTitle}>{meta}</Text>
													{item.error ? (
														<Text style={styles.rowMeta}>{runErrorLabel(item.error)}</Text>
													) : null}
													{openable ? <Text style={styles.add}>打开会话</Text> : null}
												</Pressable>
											);
										})
									)}
								</View>
							) : null}

							{formError ? <Text style={styles.formError}>{formError}</Text> : null}

							{editing?.kind === "edit" ? (
								<Pressable
									accessibilityRole="button"
									disabled={saving}
									style={styles.deleteButton}
									onPress={confirmDelete}
								>
									<Text style={styles.deleteText}>删除计划</Text>
								</Pressable>
							) : null}
						</ScrollView>
					</KeyboardAvoidingView>
				</View>
			</Modal>
		</View>
	);
}

function createStyles(theme: Theme) {
	const { colors, radii } = theme;
	return StyleSheet.create({
		section: { gap: 6, marginTop: 4 },
		headingRow: { flexDirection: "row", alignItems: "center", justifyContent: "space-between" },
		heading: { fontSize: 12, fontWeight: "700", color: colors.textSecondary },
		add: { fontSize: 13, color: colors.accent },
		addDisabled: { color: colors.textMuted },
		chipDisabled: { opacity: 0.5 },
		hint: { fontSize: 12, color: colors.textMuted },
		error: { fontSize: 12, color: colors.danger },
		card: {
			backgroundColor: colors.surface,
			borderWidth: 1,
			borderColor: colors.border,
			borderRadius: radii.lg,
			overflow: "hidden",
		},
		row: {
			flexDirection: "row",
			alignItems: "center",
			gap: 8,
			paddingHorizontal: 12,
			paddingVertical: 10,
		},
		rowDivider: { borderTopWidth: 1, borderTopColor: colors.borderSubtle },
		rowBody: { flex: 1, gap: 2 },
		rowTitle: { fontSize: 14, fontWeight: "600", color: colors.text },
		rowMeta: { fontSize: 12, color: colors.textMuted },
		runButton: {
			borderWidth: 1,
			borderColor: colors.borderStrong,
			borderRadius: 8,
			paddingHorizontal: 10,
			paddingVertical: 6,
		},
		runButtonDisabled: { opacity: 0.5 },
		runText: { fontSize: 12, fontWeight: "600", color: colors.textStrong },
		runTextDisabled: { color: colors.textMuted },
		modal: { flex: 1, backgroundColor: colors.background },
		modalBody: { flex: 1 },
		modalHeader: {
			flexDirection: "row",
			alignItems: "center",
			justifyContent: "space-between",
			paddingHorizontal: 16,
			paddingTop: 56,
			paddingBottom: 12,
			borderBottomWidth: 1,
			borderBottomColor: colors.borderSubtle,
			backgroundColor: colors.surface,
		},
		modalAction: { fontSize: 15, color: colors.textSecondary },
		modalTitle: { fontSize: 16, fontWeight: "600", color: colors.text },
		modalSave: { fontSize: 15, fontWeight: "600", color: colors.accent },
		modalSaveDisabled: { color: colors.textMuted },
		form: { padding: 16, paddingBottom: 48, gap: 6 },
		promptInput: { minHeight: 96, maxHeight: 220 },
		days: { flexDirection: "row", flexWrap: "wrap", gap: 6 },
		projectPicker: { flexDirection: "row", flexWrap: "wrap", gap: 6 },
		history: { gap: 6, marginTop: 10 },
		historyRow: {
			gap: 2,
			paddingVertical: 8,
			borderTopWidth: 1,
			borderTopColor: colors.borderSubtle,
		},
		dayChip: {
			borderWidth: 1,
			borderColor: colors.border,
			borderRadius: 999,
			paddingHorizontal: 10,
			paddingVertical: 6,
		},
		dayChipActive: { backgroundColor: colors.accent, borderColor: colors.accent },
		dayText: { fontSize: 12, color: colors.textSecondary },
		dayTextActive: { color: colors.actionText, fontWeight: "600" },
		timeRow: { flexDirection: "row", alignItems: "center", gap: 8 },
		timeInput: { width: 64, textAlign: "center" },
		colon: { fontSize: 16, color: colors.textSecondary },
		formError: { fontSize: 12, color: colors.danger },
		deleteButton: { marginTop: 12, alignItems: "center", paddingVertical: 12 },
		deleteText: { fontSize: 14, fontWeight: "600", color: colors.danger },
	});
}
