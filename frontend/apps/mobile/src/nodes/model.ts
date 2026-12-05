import type { NodeModelConfig, NodeModelProvider } from "@lework/api";

/** ProviderFormInput 是自定义 Provider 表单的字段，不含 API key。 */
export interface ProviderFormInput {
	id: string;
	name: string;
	baseURL: string;
	modelID: string;
	modelName: string;
}

/** defaultModelLabel 显示当前默认模型的展示名，没有默认时为「跟随全局」。 */
export function defaultModelLabel(snapshot: NodeModelConfig): string {
	const current = snapshot.default;
	if (!current) return "跟随全局";
	const id = `${current.providerID}/${current.modelID}`;
	const model = snapshot.models.find((item) => item.id === id);
	return model?.name || id;
}

/** modelOptions 按 Provider 分组排序，并标出当前默认项。 */
export function modelOptions(
	snapshot: NodeModelConfig,
): { key: string; label: string; detail: string; selected: boolean }[] {
	const current = snapshot.default;
	const providerNames = new Map(snapshot.providers.map((provider) => [provider.id, provider.name]));
	return snapshot.models
		.map((model) => ({
			key: model.id,
			label: model.name || model.id,
			detail: providerNames.get(model.providerID) ?? model.providerID,
			providerID: model.providerID,
			selected:
				current !== null &&
				model.providerID === current.providerID &&
				model.id === `${current.providerID}/${current.modelID}`,
		}))
		.sort((a, b) => a.providerID.localeCompare(b.providerID) || a.key.localeCompare(b.key))
		.map(({ key, label, detail, selected }) => ({ key, label, detail, selected }));
}

/** providerBadges 给 Provider 行提供简短状态标签。 */
export function providerBadges(provider: NodeModelProvider): string[] {
	const badges: string[] = [];
	if (provider.managed) badges.push("自定义");
	badges.push(provider.hasKey ? "已配置密钥" : "未配置密钥");
	if (provider.activation === "disabled") badges.push("已停用");
	return badges;
}

/** snapshotNotice 返回页面顶部提示；null 表示可以正常编辑。 */
export function snapshotNotice(snapshot: NodeModelConfig): string | null {
	const service = snapshot.service;
	if (!service.running) {
		return service.attachOnly
			? "OpenCode 已停止，lework 不会接管外部实例；请重启 lework agent"
			: "OpenCode 未运行";
	}
	if (service.overlayActive) return null;
	if (service.attachOnly) {
		return "OpenCode 由你手动启动，lework 不会接管；请停止它并重启 lework agent，让 OpenCode 由 lework 启动";
	}
	if (!service.managedConfig) {
		return "OpenCode 配置由外部 OPENCODE_CONFIG 控制，lework 无法接管；请移除该环境变量后重启 OpenCode";
	}
	return "配置尚未接入，重启 OpenCode 后生效";
}

/** canEditConfig 判断默认模型与自定义 Provider 是否可写。 */
export function canEditConfig(snapshot: NodeModelConfig): boolean {
	const service = snapshot.service;
	return service.running && service.overlayActive && service.managedConfig && !service.attachOnly;
}

/** validateProviderForm 校验自定义 Provider 表单，返回首个错误文案。 */
export function validateProviderForm(input: ProviderFormInput): string | null {
	const id = input.id.trim();
	if (!id) return "请填写 Provider ID";
	if (id.length > 64 || !/^[a-z0-9][a-z0-9-]*$/.test(id)) {
		return "Provider ID 只能使用小写字母、数字和 -，且以字母或数字开头";
	}
	if (!input.name.trim()) return "请填写显示名称";
	if (!input.baseURL.trim()) return "请填写 Base URL";
	if (!/^https?:\/\/[^/\s]+/i.test(input.baseURL.trim())) {
		return "Base URL 必须以 http:// 或 https:// 开头";
	}
	if (!input.modelID.trim()) return "请填写模型 ID";
	if (!input.modelName.trim()) return "请填写模型显示名";
	return null;
}

/** validateKey 校验 API key；空值与超长都拒绝。 */
export function validateKey(key: string): string | null {
	if (!key.trim()) return "请填写 API Key";
	if (key.length > 512) return "API Key 过长";
	return null;
}
