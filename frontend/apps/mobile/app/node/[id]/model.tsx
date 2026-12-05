import {
	ApiError,
	type NodeModelConfig,
	type NodeModelProvider,
	type NodeProviderInput,
} from "@lework/api";
import { router, useLocalSearchParams } from "expo-router";
import { useCallback, useEffect, useMemo, useState } from "react";
import {
	Alert,
	Modal,
	Pressable,
	ScrollView,
	StyleSheet,
	Text,
	TextInput,
	View,
} from "react-native";

import { createClient } from "../../../src/api/client";
import {
	canEditConfig,
	defaultModelLabel,
	modelOptions,
	providerBadges,
	snapshotNotice,
	validateKey,
	validateProviderForm,
} from "../../../src/nodes/model";
import {
	createSettingsStyles,
	SettingsMenuRow,
	SettingsPage,
	SettingsSection,
} from "../../../src/settings/components";
import type { Theme } from "../../../src/theme/theme";
import { useTheme, useThemedStyles } from "../../../src/theme/use-theme";
import { useAppShell, useScreenTitle } from "../../../src/ui/app-shell-context";
import { BrandSpinner, LoadingScreen } from "../../../src/ui/loading";
import { OptionSheet } from "../../../src/ui/option-sheet";

interface ProviderForm {
	id: string;
	name: string;
	baseURL: string;
	modelID: string;
	modelName: string;
	key: string;
}

const emptyForm: ProviderForm = {
	id: "",
	name: "",
	baseURL: "",
	modelID: "",
	modelName: "",
	key: "",
};

function delay(ms: number) {
	return new Promise((resolve) => setTimeout(resolve, ms));
}

function errorMessage(caught: unknown): string {
	if (caught instanceof ApiError) {
		if (caught.code === "capability_unavailable") return "节点 agent 版本过旧，请升级";
		if (caught.code === "node_offline") return "电脑离线，无法读取配置";
		if (caught.status === 401) return "登录已过期，请重新登录";
		return caught.message || "操作失败";
	}
	return caught instanceof Error ? caught.message : "网络不通，请检查服务器地址";
}

/** 电脑模型设置：默认模型、Provider 与 API Key。 */
export default function NodeModelScreen() {
	const params = useLocalSearchParams<{ id?: string | string[] }>();
	const nodeID = useMemo(
		() => (Array.isArray(params.id) ? params.id[0] : params.id) ?? "",
		[params.id],
	);
	const theme = useTheme();
	const styles = useThemedStyles(createStyles);
	const settingsStyles = useThemedStyles(createSettingsStyles);
	const { settings, settingsLoading, projects } = useAppShell();
	const node = projects.nodes.find((item) => item.id === nodeID);
	useScreenTitle(node ? `${node.name} · 模型` : "模型与 Provider");

	const client = useMemo(() => (settings ? createClient(settings) : null), [settings]);

	const [snapshot, setSnapshot] = useState<NodeModelConfig | null>(null);
	const [loading, setLoading] = useState(true);
	const [busy, setBusy] = useState(false);
	const [error, setError] = useState<string | null>(null);
	const [modelSheet, setModelSheet] = useState(false);
	const [integrationSheet, setIntegrationSheet] = useState(false);
	const [keyTarget, setKeyTarget] = useState<{ id: string; title: string } | null>(null);
	const [keyValue, setKeyValue] = useState("");
	const [customOpen, setCustomOpen] = useState(false);
	const [editingID, setEditingID] = useState<string | null>(null);
	const [form, setForm] = useState<ProviderForm>(emptyForm);

	const load = useCallback(async () => {
		if (!client || !nodeID) return;
		setLoading(true);
		setError(null);
		try {
			setSnapshot(await client.getNodeModelConfig(nodeID));
		} catch (caught) {
			setSnapshot(null);
			setError(errorMessage(caught));
		} finally {
			setLoading(false);
		}
	}, [client, nodeID]);

	useEffect(() => {
		void load();
	}, [load]);

	const canEdit = snapshot ? canEditConfig(snapshot) : false;
	const notice = snapshot ? snapshotNotice(snapshot) : null;

	const run = async (action: () => Promise<NodeModelConfig>) => {
		setBusy(true);
		try {
			setSnapshot(await action());
			return true;
		} catch (caught) {
			Alert.alert("保存失败", errorMessage(caught));
			return false;
		} finally {
			setBusy(false);
		}
	};

	const saveDefault = async (model: string | null) => {
		if (!client) return;
		await run(() => client.setNodeDefaultModel(nodeID, model));
	};

	const startOpenCode = async () => {
		if (!client) return;
		setBusy(true);
		try {
			await client.startOpenCode(nodeID);
			await delay(1500);
			await load();
		} catch (caught) {
			Alert.alert("启动失败", errorMessage(caught));
		} finally {
			setBusy(false);
		}
	};

	const restartOpenCode = () => {
		if (!client) return;
		Alert.alert("重启 OpenCode？", "正在运行的会话会中断，之后新建的会话使用新配置。", [
			{ text: "取消", style: "cancel" },
			{
				text: "重启",
				style: "destructive",
				onPress: () => {
					void (async () => {
						setBusy(true);
						try {
							await client.restartOpenCode(nodeID);
							await delay(2000);
							await load();
						} catch (caught) {
							Alert.alert("重启失败", errorMessage(caught));
						} finally {
							setBusy(false);
						}
					})();
				},
			},
		]);
	};

	const openKey = (providerID: string, title: string) => {
		setKeyValue("");
		setKeyTarget({ id: providerID, title });
	};

	// 每次关闭都清空输入框，密钥不会留在页面状态里。
	const closeKey = () => {
		setKeyValue("");
		setKeyTarget(null);
	};

	const saveKey = async () => {
		if (!client || !keyTarget) return;
		const invalid = validateKey(keyValue);
		if (invalid) {
			Alert.alert("无法保存", invalid);
			return;
		}
		setBusy(true);
		try {
			setSnapshot(await client.saveNodeCredential(nodeID, keyTarget.id, keyValue));
			closeKey();
		} catch (caught) {
			Alert.alert("保存失败", errorMessage(caught));
		} finally {
			setBusy(false);
		}
	};

	const removeKey = (provider: NodeModelProvider) => {
		if (!client || !snapshot) return;
		const credential = snapshot.credentials.find(
			(item) => item.integrationID === provider.id && item.active,
		);
		if (!credential) return;
		Alert.alert("移除当前密钥？", "删除后需要重新输入 API Key 才能使用该 Provider。", [
			{ text: "取消", style: "cancel" },
			{
				text: "移除",
				style: "destructive",
				onPress: () => {
					void (async () => {
						setBusy(true);
						try {
							setSnapshot(await client.deleteNodeCredential(nodeID, credential.id));
						} catch (caught) {
							Alert.alert("移除失败", errorMessage(caught));
						} finally {
							setBusy(false);
						}
					})();
				},
			},
		]);
	};

	const openCustom = (provider?: NodeModelProvider) => {
		if (provider) {
			setEditingID(provider.id);
			setForm({
				id: provider.id,
				name: provider.name,
				baseURL: provider.baseURL ?? "",
				modelID: provider.modelID ?? "",
				modelName: provider.modelName ?? "",
				key: "",
			});
		} else {
			setEditingID(null);
			setForm(emptyForm);
		}
		setCustomOpen(true);
	};

	const submitCustom = async () => {
		if (!client) return;
		const invalid = validateProviderForm(form);
		if (invalid) {
			Alert.alert("请检查表单", invalid);
			return;
		}
		if (!editingID) {
			const keyInvalid = validateKey(form.key);
			if (keyInvalid) {
				Alert.alert("请检查表单", keyInvalid);
				return;
			}
		}
		const input: NodeProviderInput = {
			name: form.name.trim(),
			baseURL: form.baseURL.trim(),
			modelID: form.modelID.trim(),
			modelName: form.modelName.trim(),
			key: form.key,
		};
		const ok = await run(() => client.saveNodeProvider(nodeID, editingID ?? form.id.trim(), input));
		if (ok) {
			setCustomOpen(false);
			setEditingID(null);
			setForm(emptyForm);
		}
	};

	const deleteProvider = (provider: NodeModelProvider) => {
		if (!client) return;
		Alert.alert(
			`删除 ${provider.name}？`,
			"会移除 lework 管理的 Provider 配置，并尽力删除它的密钥。",
			[
				{ text: "取消", style: "cancel" },
				{
					text: "删除",
					style: "destructive",
					onPress: () => {
						void run(() => client.deleteNodeProvider(nodeID, provider.id));
					},
				},
			],
		);
	};

	const chooseIntegration = (id: string) => {
		const integration = snapshot?.integrations.find((item) => item.id === id);
		setIntegrationSheet(false);
		openKey(id, integration?.name ?? id);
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

	if (!snapshot) {
		if (loading) return <LoadingScreen text="正在读取模型配置…" />;
		return (
			<SettingsPage>
				<SettingsSection title="无法读取" hint={error ?? undefined}>
					<Pressable style={settingsStyles.button} onPress={() => void load()}>
						<Text style={settingsStyles.buttonText}>重试</Text>
					</Pressable>
				</SettingsSection>
			</SettingsPage>
		);
	}

	return (
		<>
			<SettingsPage>
				<SettingsSection
					title="状态"
					hint={notice ?? "已接管：默认模型只对之后创建的会话生效，项目配置可以覆盖它。"}
				>
					<View style={styles.statusActions}>
						{notice && !snapshot.service.running && !snapshot.service.attachOnly ? (
							<Pressable
								style={styles.primaryButton}
								disabled={busy}
								onPress={() => void startOpenCode()}
							>
								<Text style={styles.primaryText}>启动 OpenCode</Text>
							</Pressable>
						) : null}
						{notice &&
						snapshot.service.running &&
						!snapshot.service.overlayActive &&
						snapshot.service.managedConfig &&
						!snapshot.service.attachOnly ? (
							<Pressable style={styles.primaryButton} disabled={busy} onPress={restartOpenCode}>
								<Text style={styles.primaryText}>重启 OpenCode</Text>
							</Pressable>
						) : null}
						<Pressable style={styles.secondaryButton} disabled={busy} onPress={() => void load()}>
							<Text style={styles.secondaryText}>刷新</Text>
						</Pressable>
					</View>
				</SettingsSection>

				{snapshot.service.running ? (
					<>
						<SettingsSection title="默认模型">
							<SettingsMenuRow
								label="默认模型"
								value={defaultModelLabel(snapshot)}
								onPress={() => {
									if (!canEdit) return;
									setModelSheet(true);
								}}
								last
							/>
						</SettingsSection>

						<SettingsSection title="Provider" hint="密钥只保存在这台电脑的 OpenCode 中。">
							{snapshot.providers.length === 0 ? (
								<Text style={styles.hint}>还没有可用的 Provider。</Text>
							) : (
								snapshot.providers.map((provider, index) => (
									<View
										key={provider.id}
										style={[
											styles.provider,
											index < snapshot.providers.length - 1 && styles.providerDivider,
										]}
									>
										<View style={styles.providerHead}>
											<Text style={styles.providerName}>{provider.name}</Text>
											<Text style={styles.providerMeta}>
												{providerBadges(provider).join(" · ")}
											</Text>
										</View>
										<View style={styles.providerActions}>
											<Pressable
												style={styles.smallButton}
												disabled={busy}
												onPress={() => openKey(provider.id, provider.name)}
											>
												<Text style={styles.smallText}>
													{provider.hasKey ? "更换密钥" : "设置密钥"}
												</Text>
											</Pressable>
											{provider.hasKey ? (
												<Pressable
													style={styles.smallButton}
													disabled={busy}
													onPress={() => removeKey(provider)}
												>
													<Text style={styles.smallText}>移除密钥</Text>
												</Pressable>
											) : null}
											{provider.managed && canEdit ? (
												<Pressable
													style={styles.smallButton}
													disabled={busy}
													onPress={() => openCustom(provider)}
												>
													<Text style={styles.smallText}>编辑</Text>
												</Pressable>
											) : null}
											{provider.managed && canEdit ? (
												<Pressable
													style={styles.smallButton}
													disabled={busy}
													onPress={() => deleteProvider(provider)}
												>
													<Text style={styles.smallDanger}>删除</Text>
												</Pressable>
											) : null}
										</View>
									</View>
								))
							)}
						</SettingsSection>

						<SettingsSection
							title="添加 Provider"
							hint="官方 Provider 只需 API Key；自建服务需要 Base URL 与模型 ID。"
						>
							<Pressable
								style={styles.secondaryButton}
								disabled={busy || snapshot.integrations.length === 0}
								onPress={() => setIntegrationSheet(true)}
							>
								<Text style={styles.secondaryText}>接入官方 Provider</Text>
							</Pressable>
							<Pressable
								style={[styles.primaryButton, !canEdit && styles.disabled]}
								disabled={busy || !canEdit}
								onPress={() => openCustom()}
							>
								<Text style={styles.primaryText}>自定义 OpenAI 兼容</Text>
							</Pressable>
						</SettingsSection>
					</>
				) : null}
			</SettingsPage>

			<OptionSheet
				visible={modelSheet}
				title="默认模型"
				subtitle="只对之后创建的会话生效"
				items={modelOptions(snapshot).map((option) => ({
					key: option.key,
					label: option.label,
					detail: option.detail,
					selected: option.selected,
				}))}
				emptyText="没有可用模型"
				footerAction={{
					label: "跟随全局",
					detail: "清除这台电脑由 lework 设置的默认模型",
					onPress: () => {
						setModelSheet(false);
						void saveDefault(null);
					},
				}}
				onSelect={(key) => {
					setModelSheet(false);
					void saveDefault(key);
				}}
				onClose={() => setModelSheet(false)}
			/>

			<OptionSheet
				visible={integrationSheet}
				title="选择官方 Provider"
				searchable
				items={snapshot.integrations.map((item) => ({ key: item.id, label: item.name }))}
				emptyText="没有支持 API Key 的内置 Provider"
				onSelect={chooseIntegration}
				onClose={() => setIntegrationSheet(false)}
			/>

			<Modal
				transparent
				visible={keyTarget !== null}
				animationType="fade"
				onRequestClose={closeKey}
			>
				<View style={styles.backdrop}>
					<View style={styles.sheet}>
						<Text style={styles.sheetTitle}>{keyTarget?.title ?? "API Key"}</Text>
						<Text style={styles.hint}>密钥只写入这台电脑的 OpenCode，lework 不保存。</Text>
						<TextInput
							style={settingsStyles.input}
							value={keyValue}
							onChangeText={setKeyValue}
							secureTextEntry
							autoCapitalize="none"
							autoCorrect={false}
							placeholder="API Key"
							placeholderTextColor={theme.colors.placeholder}
							selectionColor={theme.colors.accent}
						/>
						<Pressable
							style={[styles.primaryButton, busy && styles.disabled]}
							disabled={busy}
							onPress={() => void saveKey()}
						>
							{busy ? (
								<BrandSpinner color={theme.colors.actionText} />
							) : (
								<Text style={styles.primaryText}>保存</Text>
							)}
						</Pressable>
						<Pressable style={styles.secondaryButton} onPress={closeKey} disabled={busy}>
							<Text style={styles.secondaryText}>取消</Text>
						</Pressable>
					</View>
				</View>
			</Modal>

			<Modal
				transparent
				visible={customOpen}
				animationType="fade"
				onRequestClose={() => setCustomOpen(false)}
			>
				<View style={styles.backdrop}>
					<ScrollView
						style={styles.sheet}
						contentContainerStyle={styles.sheetContent}
						keyboardShouldPersistTaps="handled"
					>
						<Text style={styles.sheetTitle}>
							{editingID ? "编辑 Provider" : "自定义 OpenAI 兼容"}
						</Text>
						{editingID ? null : (
							<>
								<Text style={styles.fieldLabel}>Provider ID</Text>
								<TextInput
									style={settingsStyles.input}
									value={form.id}
									onChangeText={(id) => setForm({ ...form, id })}
									autoCapitalize="none"
									autoCorrect={false}
									placeholder="proxy"
									placeholderTextColor={theme.colors.placeholder}
									selectionColor={theme.colors.accent}
								/>
							</>
						)}
						<Text style={styles.fieldLabel}>显示名称</Text>
						<TextInput
							style={settingsStyles.input}
							value={form.name}
							onChangeText={(name) => setForm({ ...form, name })}
							placeholder="我的中转"
							placeholderTextColor={theme.colors.placeholder}
							selectionColor={theme.colors.accent}
						/>
						<Text style={styles.fieldLabel}>Base URL</Text>
						<TextInput
							style={settingsStyles.input}
							value={form.baseURL}
							onChangeText={(baseURL) => setForm({ ...form, baseURL })}
							autoCapitalize="none"
							autoCorrect={false}
							keyboardType="url"
							placeholder="https://example.com/v1"
							placeholderTextColor={theme.colors.placeholder}
							selectionColor={theme.colors.accent}
						/>
						<Text style={styles.fieldLabel}>模型 ID</Text>
						<TextInput
							style={settingsStyles.input}
							value={form.modelID}
							onChangeText={(modelID) => setForm({ ...form, modelID })}
							autoCapitalize="none"
							autoCorrect={false}
							placeholder="deepseek-chat"
							placeholderTextColor={theme.colors.placeholder}
							selectionColor={theme.colors.accent}
						/>
						<Text style={styles.fieldLabel}>模型显示名</Text>
						<TextInput
							style={settingsStyles.input}
							value={form.modelName}
							onChangeText={(modelName) => setForm({ ...form, modelName })}
							placeholder="DeepSeek Chat"
							placeholderTextColor={theme.colors.placeholder}
							selectionColor={theme.colors.accent}
						/>
						<Text style={styles.fieldLabel}>API Key{editingID ? "（留空则不修改）" : ""}</Text>
						<TextInput
							style={settingsStyles.input}
							value={form.key}
							onChangeText={(key) => setForm({ ...form, key })}
							secureTextEntry
							autoCapitalize="none"
							autoCorrect={false}
							placeholder="sk-..."
							placeholderTextColor={theme.colors.placeholder}
							selectionColor={theme.colors.accent}
						/>
						<Pressable
							style={[styles.primaryButton, busy && styles.disabled]}
							disabled={busy}
							onPress={() => void submitCustom()}
						>
							{busy ? (
								<BrandSpinner color={theme.colors.actionText} />
							) : (
								<Text style={styles.primaryText}>保存</Text>
							)}
						</Pressable>
						<Pressable
							style={styles.secondaryButton}
							onPress={() => setCustomOpen(false)}
							disabled={busy}
						>
							<Text style={styles.secondaryText}>取消</Text>
						</Pressable>
					</ScrollView>
				</View>
			</Modal>
		</>
	);
}

function createStyles(theme: Theme) {
	const { colors } = theme;
	return StyleSheet.create({
		center: { flex: 1, alignItems: "center", justifyContent: "center", padding: 24, gap: 12 },
		centerTitle: { fontSize: 18, fontWeight: "600", color: colors.text },
		hint: { fontSize: 12, color: colors.textMuted, lineHeight: 18 },
		statusActions: { flexDirection: "row", flexWrap: "wrap", gap: 8 },
		primaryButton: {
			backgroundColor: colors.action,
			borderRadius: 8,
			paddingHorizontal: 14,
			paddingVertical: 10,
			alignItems: "center",
		},
		primaryText: { color: colors.actionText, fontSize: 14, fontWeight: "600" },
		secondaryButton: {
			borderWidth: 1,
			borderColor: colors.borderStrong,
			borderRadius: 8,
			paddingHorizontal: 14,
			paddingVertical: 10,
			alignItems: "center",
		},
		secondaryText: { color: colors.text, fontSize: 14, fontWeight: "600" },
		disabled: { opacity: 0.5 },
		provider: { gap: 8, paddingVertical: 2 },
		providerDivider: {
			borderBottomWidth: 1,
			borderBottomColor: colors.borderSubtle,
			paddingBottom: 12,
		},
		providerHead: { gap: 2 },
		providerName: { fontSize: 15, fontWeight: "600", color: colors.text },
		providerMeta: { fontSize: 12, color: colors.textMuted },
		providerActions: { flexDirection: "row", flexWrap: "wrap", gap: 8 },
		smallButton: {
			borderWidth: 1,
			borderColor: colors.borderStrong,
			borderRadius: 6,
			paddingHorizontal: 10,
			paddingVertical: 6,
		},
		smallText: { fontSize: 12, fontWeight: "600", color: colors.text },
		smallDanger: { fontSize: 12, fontWeight: "600", color: colors.danger },
		backdrop: {
			flex: 1,
			backgroundColor: "rgba(0,0,0,0.45)",
			justifyContent: "flex-end",
		},
		sheet: {
			backgroundColor: colors.surface,
			borderTopLeftRadius: 16,
			borderTopRightRadius: 16,
			padding: 16,
			gap: 10,
			maxHeight: "88%",
		},
		sheetContent: { gap: 10, paddingBottom: 8 },
		sheetTitle: { fontSize: 17, fontWeight: "700", color: colors.text },
		fieldLabel: { fontSize: 12, fontWeight: "600", color: colors.textSecondary },
	});
}
