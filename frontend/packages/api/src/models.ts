import type { ModelCatalog, ModelOption, ModelRef } from "./types";

/** 当前模型是否就是该选项；providerID 为空时只比 id（Codex）。 */
export function isCurrentModel(option: ModelOption, current: ModelRef | null | undefined): boolean {
	if (!current) return false;
	return option.providerID
		? option.providerID === current.providerID && option.id === current.id
		: option.id === current.id;
}

/** 按 providerID 分组；没有 provider 的模型归入「默认」。 */
export function groupModels(catalog: ModelCatalog): { group: string; models: ModelOption[] }[] {
	const order: string[] = [];
	const groups = new Map<string, ModelOption[]>();
	for (const model of catalog.models) {
		const key = model.providerID || "默认";
		if (!groups.has(key)) {
			groups.set(key, []);
			order.push(key);
		}
		groups.get(key)!.push(model);
	}
	return order.map((group) => ({ group, models: groups.get(group)! }));
}
