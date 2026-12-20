import { ApiError, type CommandScope, type NodeCommand } from "@lework/api";
import { router } from "expo-router";
import { useCallback, useEffect, useMemo, useState } from "react";
import { Alert, Pressable, StyleSheet, Text, TextInput, View } from "react-native";

import { createClient } from "../src/api/client";
import {
	commandHint,
	commandNotice,
	validateCommandName,
	validateCommandPrompt,
} from "../src/commands/model";
import { projectDirectoryOnNode, projectDisplayName, projectsOnNode } from "../src/projects/model";
import { availableEngines, type Engine, engineLabel } from "../src/session/engine";
import {
	createSettingsStyles,
	Segmented,
	SettingsMenuCard,
	SettingsMenuRow,
	SettingsPage,
	SettingsSection,
} from "../src/settings/components";
import type { Theme } from "../src/theme/theme";
import { useTheme, useThemedStyles } from "../src/theme/use-theme";
import { useAppShell, useScreenTitle } from "../src/ui/app-shell-context";
import { LoadingScreen } from "../src/ui/loading";
import { OptionSheet } from "../src/ui/option-sheet";

type Sheet = "node" | "engine" | "project" | null;

function errorMessage(caught: unknown): string {
	if (caught instanceof ApiError) {
		if (caught.code === "capability_unavailable") return "节点 agent 版本过旧，请升级";
		if (caught.code === "command_exists") return "同名命令已存在";
		if (caught.code === "not_found") return "命令不存在或已被删除";
		if (caught.code === "node_offline") return "电脑离线，无法读取命令";
		if (caught.status === 401) return "登录已过期，请重新登录";
		return caught.message || "操作失败";
	}
	return caught instanceof Error ? caught.message : "网络不通，请检查服务器地址";
}

/** 自定义斜杠命令管理页：按电脑、引擎、作用域查看、新增、编辑、删除。 */
export default function CommandsScreen() {
	useScreenTitle("自定义命令");
	const theme = useTheme();
	const styles = useThemedStyles(createStyles);
	const settingsStyles = useThemedStyles(createSettingsStyles);
	const { settings, settingsLoading, projects } = useAppShell();
	const client = useMemo(() => (settings ? createClient(settings) : null), [settings]);

	const [selectedNodeID, setSelectedNodeID] = useState("");
	const [engine, setEngine] = useState<Engine>("opencode");
	const [scope, setScope] = useState<CommandScope>("global");
	const [selectedProjectKey, setSelectedProjectKey] = useState("");
	const [sheet, setSheet] = useState<Sheet>(null);
	const [commands, setCommands] = useState<NodeCommand[]>([]);
	const [loading, setLoading] = useState(false);
	const [error, setError] = useState<string | null>(null);
	const [capabilityMissing, setCapabilityMissing] = useState(false);
	const [reloadToken, setReloadToken] = useState(0);
	const [editingName, setEditingName] = useState<string | null>(null);
	const [name, setName] = useState("");
	const [description, setDescription] = useState("");
	const [prompt, setPrompt] = useState("");
	const [formError, setFormError] = useState<string | null>(null);
	const [saving, setSaving] = useState(false);
	const [deleting, setDeleting] = useState<string | null>(null);

	useEffect(() => {
		if (projects.nodes.length === 0) {
			if (selectedNodeID) setSelectedNodeID("");
			return;
		}
		if (!projects.nodes.some((node) => node.id === selectedNodeID)) {
			setSelectedNodeID(projects.nodes[0]?.id ?? "");
		}
	}, [projects.nodes, selectedNodeID]);

	const selectedNode = projects.nodes.find((node) => node.id === selectedNodeID) ?? null;
	const engines = availableEngines(selectedNode);

	useEffect(() => {
		if (!engines.includes(engine)) setEngine("opencode");
	}, [engines, engine]);

	const eligibleProjects = useMemo(
		() => projectsOnNode(projects.projects, selectedNodeID),
		[projects.projects, selectedNodeID],
	);

	useEffect(() => {
		if (eligibleProjects.length === 0) {
			if (selectedProjectKey) setSelectedProjectKey("");
			return;
		}
		if (!eligibleProjects.some((project) => project.key === selectedProjectKey)) {
			setSelectedProjectKey(eligibleProjects[0]?.key ?? "");
		}
	}, [eligibleProjects, selectedProjectKey]);

	const selectedProject =
		eligibleProjects.find((project) => project.key === selectedProjectKey) ??
		eligibleProjects[0] ??
		null;

	const capabilities = selectedNode?.capabilities ?? [];
	const hasList = capabilities.includes("command.list");
	const hasSave = capabilities.includes("command.save");
	const hasDelete = capabilities.includes("command.delete");
	const baseNotice = commandNotice({
		engine,
		scope,
		oldAgent: Boolean(selectedNode && !hasList),
		hasProject: Boolean(selectedProject),
	});
	const canQuery = Boolean(selectedNode && hasList && !baseNotice);
	const notice = capabilityMissing ? "节点 agent 版本过旧，不支持自定义命令管理" : baseNotice;
	const directory =
		scope === "project" && selectedProject && selectedNodeID
			? projectDirectoryOnNode(selectedProject, selectedNodeID)
			: undefined;

	// biome-ignore lint/correctness/useExhaustiveDependencies: reloadToken 只用于新增/删除后触发重拉，不参与请求本身
	useEffect(() => {
		if (!client || !selectedNodeID || !canQuery) {
			setCommands([]);
			setLoading(false);
			setError(null);
			setCapabilityMissing(false);
			return;
		}
		let cancelled = false;
		setLoading(true);
		setError(null);
		setCapabilityMissing(false);
		client
			.listNodeCommands(selectedNodeID, { engine, scope, directory })
			.then((result) => {
				if (!cancelled) setCommands(result.commands);
			})
			.catch((caught) => {
				if (cancelled) return;
				if (caught instanceof ApiError && caught.code === "capability_unavailable") {
					setCapabilityMissing(true);
				} else {
					setError(errorMessage(caught));
				}
				setCommands([]);
			})
			.finally(() => {
				if (!cancelled) setLoading(false);
			});
		return () => {
			cancelled = true;
		};
	}, [client, selectedNodeID, canQuery, engine, scope, directory, reloadToken]);

	const refresh = useCallback(() => {
		setReloadToken((value) => value + 1);
	}, []);

	// biome-ignore lint/correctness/useExhaustiveDependencies: 切换节点/引擎/作用域/项目时清除编辑态
	useEffect(() => {
		setEditingName(null);
	}, [selectedNodeID, engine, scope, directory]);

	const resetForm = () => {
		setEditingName(null);
		setName("");
		setDescription("");
		setPrompt("");
		setFormError(null);
	};

	const startEdit = (command: NodeCommand) => {
		setEditingName(command.name);
		setName(command.name);
		setDescription(command.description);
		setPrompt(command.prompt ?? "");
		setFormError(null);
	};

	const submit = async () => {
		if (!client || !selectedNode) return;
		const editing = editingName !== null;
		const invalid = (editing ? null : validateCommandName(name)) ?? validateCommandPrompt(prompt);
		if (invalid) {
			setFormError(invalid);
			return;
		}
		setSaving(true);
		setFormError(null);
		try {
			await client.saveNodeCommand(selectedNode.id, {
				engine,
				scope,
				directory,
				name: editing ? editingName : name.trim(),
				description: description.trim(),
				prompt,
				...(editing ? { overwrite: true } : {}),
			});
			resetForm();
			refresh();
		} catch (caught) {
			setFormError(errorMessage(caught));
		} finally {
			setSaving(false);
		}
	};

	const confirmDelete = (command: NodeCommand) => {
		if (!client || !selectedNode || !command.editable) return;
		const node = selectedNode;
		const api = client;
		Alert.alert(`删除 /${command.name}？`, "会删除这台电脑上的命令文件，无法恢复。", [
			{ text: "取消", style: "cancel" },
			{
				text: "删除",
				style: "destructive",
				onPress: () => {
					setDeleting(command.name);
					void (async () => {
						try {
							await api.deleteNodeCommand(node.id, {
								engine,
								scope,
								directory,
								name: command.name,
							});
							refresh();
						} catch (caught) {
							Alert.alert("删除失败", errorMessage(caught));
						} finally {
							setDeleting(null);
						}
					})();
				},
			},
		]);
	};

	const sheetItems = useMemo(() => {
		if (sheet === "node") {
			return projects.nodes.map((node) => ({
				key: node.id,
				label: node.name,
				detail: node.connected ? "在线" : "离线",
				selected: node.id === selectedNodeID,
			}));
		}
		if (sheet === "engine") {
			return engines.map((item) => ({
				key: item,
				label: engineLabel(item),
				selected: item === engine,
			}));
		}
		if (sheet === "project") {
			return eligibleProjects.map((project) => ({
				key: project.key,
				label: projectDisplayName(project),
				detail: projectDirectoryOnNode(project, selectedNodeID),
				selected: project.key === selectedProject?.key,
			}));
		}
		return [];
	}, [
		sheet,
		projects.nodes,
		selectedNodeID,
		engines,
		engine,
		eligibleProjects,
		selectedProject?.key,
	]);

	const onSelectSheet = (key: string) => {
		if (sheet === "node") setSelectedNodeID(key);
		else if (sheet === "engine") setEngine(key as Engine);
		else if (sheet === "project") setSelectedProjectKey(key);
		setSheet(null);
	};

	if (settingsLoading) return <LoadingScreen text="正在加载配置…" />;

	if (!settings?.sessionToken) {
		return (
			<View style={styles.center}>
				<Text style={styles.centerTitle}>请先登录</Text>
				<Pressable style={settingsStyles.button} onPress={() => router.push("/login")}>
					<Text style={settingsStyles.buttonText}>登录 / 注册</Text>
				</Pressable>
			</View>
		);
	}

	if (projects.loading && projects.nodes.length === 0) {
		return <LoadingScreen text="正在加载电脑…" />;
	}

	return (
		<>
			<SettingsPage>
				<SettingsSection
					title="范围"
					hint={
						notice ??
						(projects.nodes.length === 0
							? "还没有节点，请先在「我的电脑」配对。"
							: commandHint(engine))
					}
				>
					{projects.nodes.length > 0 ? (
						<>
							<SettingsMenuCard>
								<SettingsMenuRow
									label="电脑"
									value={selectedNode?.name ?? "请选择"}
									onPress={() => setSheet("node")}
								/>
								<SettingsMenuRow
									label="引擎"
									value={engineLabel(engine)}
									onPress={() => setSheet("engine")}
									last={scope !== "project"}
								/>
								{scope === "project" ? (
									<SettingsMenuRow
										label="项目"
										value={selectedProject ? projectDisplayName(selectedProject) : "无可用项目"}
										onPress={() => setSheet("project")}
										last
									/>
								) : null}
							</SettingsMenuCard>
							<Text style={styles.fieldLabel}>作用域</Text>
							<Segmented
								options={[
									{ value: "global", label: "全局" },
									{ value: "project", label: "项目" },
								]}
								value={scope}
								onChange={setScope}
							/>
						</>
					) : null}
				</SettingsSection>

				{error ? <Text style={styles.error}>{error}</Text> : null}

				{canQuery ? (
					<SettingsSection
						title="命令列表"
						hint={loading ? "正在读取…" : `共 ${commands.length} 条`}
					>
						{commands.length === 0 && !loading ? (
							<Text style={styles.hint}>还没有自定义命令。</Text>
						) : (
							commands.map((command) => (
								<View key={`${command.source}:${command.name}`} style={styles.commandRow}>
									<View style={styles.commandInfo}>
										<Text style={styles.commandName}>/{command.name}</Text>
										{command.description ? (
											<Text style={styles.hint}>{command.description}</Text>
										) : null}
										<Text style={styles.badge}>{command.editable ? "自定义" : "内置只读"}</Text>
									</View>
									{command.editable ? (
										<View style={styles.actions}>
											{hasSave ? (
												<Pressable
													accessibilityRole="button"
													accessibilityLabel={`编辑 ${command.name}`}
													style={styles.editButton}
													disabled={saving}
													onPress={() => startEdit(command)}
												>
													<Text style={styles.editText}>编辑</Text>
												</Pressable>
											) : null}
											{hasDelete ? (
												<Pressable
													accessibilityRole="button"
													accessibilityLabel={`删除 ${command.name}`}
													style={styles.deleteButton}
													disabled={deleting === command.name}
													onPress={() => confirmDelete(command)}
												>
													<Text style={styles.deleteText}>删除</Text>
												</Pressable>
											) : null}
										</View>
									) : null}
								</View>
							))
						)}
					</SettingsSection>
				) : null}

				{canQuery && hasSave ? (
					<SettingsSection
						title={editingName ? `编辑 /${editingName}` : "新建命令"}
						hint={commandHint(engine)}
					>
						<Text style={styles.fieldLabel}>命令名称</Text>
						<TextInput
							style={settingsStyles.input}
							value={name}
							editable={editingName === null}
							onChangeText={setName}
							placeholder="例如 review"
							placeholderTextColor={theme.colors.placeholder}
							selectionColor={theme.colors.accent}
							autoCapitalize="none"
							autoCorrect={false}
						/>
						<Text style={styles.fieldLabel}>描述</Text>
						<TextInput
							style={settingsStyles.input}
							value={description}
							onChangeText={setDescription}
							placeholder="可选，显示在命令列表里"
							placeholderTextColor={theme.colors.placeholder}
							selectionColor={theme.colors.accent}
						/>
						<Text style={styles.fieldLabel}>提示词正文</Text>
						<TextInput
							style={[settingsStyles.input, styles.promptInput]}
							value={prompt}
							onChangeText={setPrompt}
							placeholder="命令执行的提示词内容"
							placeholderTextColor={theme.colors.placeholder}
							selectionColor={theme.colors.accent}
							multiline
							textAlignVertical="top"
						/>
						{formError ? <Text style={styles.error}>{formError}</Text> : null}
						<Pressable
							style={[settingsStyles.button, saving && settingsStyles.buttonDisabled]}
							disabled={saving}
							onPress={() => void submit()}
						>
							<Text style={settingsStyles.buttonText}>
								{saving ? "保存中…" : editingName ? "保存修改" : "保存命令"}
							</Text>
						</Pressable>
						{editingName ? (
							<Pressable style={settingsStyles.button} disabled={saving} onPress={resetForm}>
								<Text style={settingsStyles.buttonText}>取消编辑</Text>
							</Pressable>
						) : null}
					</SettingsSection>
				) : null}
			</SettingsPage>

			<OptionSheet
				visible={sheet !== null}
				title={sheet === "node" ? "选择电脑" : sheet === "engine" ? "选择引擎" : "选择项目"}
				items={sheetItems}
				emptyText="没有可用选项"
				onSelect={onSelectSheet}
				onClose={() => setSheet(null)}
			/>
		</>
	);
}

function createStyles(theme: Theme) {
	const { colors } = theme;
	return StyleSheet.create({
		center: { flex: 1, alignItems: "center", justifyContent: "center", gap: 12, padding: 24 },
		centerTitle: { fontSize: 17, fontWeight: "600", color: colors.text },
		fieldLabel: { fontSize: 12, fontWeight: "600", color: colors.textSecondary, marginTop: 2 },
		hint: { fontSize: 12, color: colors.textMuted },
		error: { fontSize: 12, color: colors.danger },
		commandRow: {
			flexDirection: "row",
			alignItems: "center",
			gap: 12,
			paddingVertical: 10,
			borderBottomWidth: 1,
			borderBottomColor: colors.borderSubtle,
		},
		commandInfo: { flex: 1, gap: 2 },
		commandName: { fontSize: 15, fontWeight: "600", color: colors.text },
		badge: { fontSize: 11, color: colors.textMuted },
		actions: { flexDirection: "row", alignItems: "center", gap: 8 },
		editButton: {
			borderWidth: 1,
			borderColor: colors.borderStrong,
			borderRadius: 8,
			paddingHorizontal: 10,
			paddingVertical: 6,
		},
		editText: { fontSize: 13, fontWeight: "600", color: colors.text },
		deleteButton: {
			borderWidth: 1,
			borderColor: colors.borderStrong,
			borderRadius: 8,
			paddingHorizontal: 10,
			paddingVertical: 6,
		},
		deleteText: { fontSize: 13, fontWeight: "600", color: colors.danger },
		promptInput: { minHeight: 120 },
	});
}
