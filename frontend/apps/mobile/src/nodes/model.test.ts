import type { NodeModelConfig } from "@lework/api";
import { describe, expect, it } from "vitest";

import {
	canEditConfig,
	defaultModelLabel,
	modelOptions,
	providerBadges,
	snapshotNotice,
	validateKey,
	validateProviderForm,
} from "./model";

const base: NodeModelConfig = {
	service: {
		running: true,
		mode: "managed",
		overlayActive: true,
		managedConfig: true,
		attachOnly: false,
	},
	default: null,
	providers: [],
	models: [],
	credentials: [],
	integrations: [],
};

describe("snapshotNotice", () => {
	it("未运行时提示启动", () => {
		expect(snapshotNotice({ ...base, service: { ...base.service, running: false } })).toBe(
			"OpenCode 未运行",
		);
	});

	it("外部实例已停止时提示重启 agent", () => {
		expect(
			snapshotNotice({
				...base,
				service: { ...base.service, running: false, attachOnly: true },
			}),
		).toContain("重启 lework agent");
	});

	it("attach 实例未加载 overlay 时只给指引", () => {
		const notice = snapshotNotice({
			...base,
			service: { ...base.service, overlayActive: false, attachOnly: true },
		});
		expect(notice).toContain("不会接管");
	});

	it("外部 OPENCODE_CONFIG 时提示无法接管", () => {
		const notice = snapshotNotice({
			...base,
			service: { ...base.service, overlayActive: false, managedConfig: false },
		});
		expect(notice).toContain("OPENCODE_CONFIG");
	});

	it("overlay 未接管且可自启时给出重启提示", () => {
		const notice = snapshotNotice({
			...base,
			service: { ...base.service, overlayActive: false, managedConfig: true },
		});
		expect(notice).toContain("重启 OpenCode");
	});

	it("正常时不提示", () => {
		expect(snapshotNotice(base)).toBeNull();
	});
});

describe("canEditConfig", () => {
	it("只有已接管的运行实例可编辑", () => {
		expect(canEditConfig(base)).toBe(true);
		expect(canEditConfig({ ...base, service: { ...base.service, running: false } })).toBe(false);
		expect(canEditConfig({ ...base, service: { ...base.service, overlayActive: false } })).toBe(
			false,
		);
		expect(canEditConfig({ ...base, service: { ...base.service, attachOnly: true } })).toBe(false);
	});
});

describe("defaultModelLabel", () => {
	it("无默认时跟随全局", () => {
		expect(defaultModelLabel(base)).toBe("跟随全局");
	});

	it("匹配到模型时使用展示名", () => {
		const snapshot: NodeModelConfig = {
			...base,
			default: { providerID: "p", modelID: "m" },
			models: [{ id: "p/m", providerID: "p", name: "Model M" }],
		};
		expect(defaultModelLabel(snapshot)).toBe("Model M");
	});
});

describe("modelOptions", () => {
	it("按 Provider 分组排序并标记当前默认", () => {
		const snapshot: NodeModelConfig = {
			...base,
			default: { providerID: "b", modelID: "x" },
			models: [
				{ id: "b/x", providerID: "b", name: "BX" },
				{ id: "a/y", providerID: "a", name: "AY" },
			],
		};
		expect(modelOptions(snapshot)).toEqual([
			{ key: "a/y", label: "AY", detail: "a", selected: false },
			{ key: "b/x", label: "BX", detail: "b", selected: true },
		]);
	});

	it("用 Provider 展示名作为分组说明", () => {
		const snapshot: NodeModelConfig = {
			...base,
			providers: [{ id: "p", name: "Proxy", activation: "enabled", managed: true, hasKey: true }],
			models: [{ id: "p/m", providerID: "p", name: "M" }],
		};
		expect(modelOptions(snapshot)[0]?.detail).toBe("Proxy");
	});
});

describe("providerBadges", () => {
	it("标出自定义、密钥与停用状态", () => {
		expect(
			providerBadges({
				id: "p",
				name: "P",
				activation: "disabled",
				managed: true,
				hasKey: true,
			}),
		).toEqual(["自定义", "已配置密钥", "已停用"]);
		expect(
			providerBadges({
				id: "p",
				name: "P",
				activation: "auto",
				managed: false,
				hasKey: false,
			}),
		).toEqual(["未配置密钥"]);
	});
});

describe("validateProviderForm", () => {
	const valid = {
		id: "proxy",
		name: "Proxy",
		baseURL: "https://x/v1",
		modelID: "m",
		modelName: "M",
	};

	it("合法表单通过", () => {
		expect(validateProviderForm(valid)).toBeNull();
	});

	it("空字段分别给出提示", () => {
		expect(validateProviderForm({ ...valid, id: "" })).toContain("Provider ID");
		expect(validateProviderForm({ ...valid, name: " " })).toContain("显示名称");
		expect(validateProviderForm({ ...valid, baseURL: "" })).toContain("Base URL");
		expect(validateProviderForm({ ...valid, modelID: "" })).toContain("模型 ID");
		expect(validateProviderForm({ ...valid, modelName: "" })).toContain("模型显示名");
	});

	it("拒绝非法 ID 与非 http(s) URL", () => {
		expect(validateProviderForm({ ...valid, id: "My_Proxy" })).toContain("Provider ID");
		expect(validateProviderForm({ ...valid, baseURL: "ftp://x" })).toContain("http");
	});
});

describe("validateKey", () => {
	it("空值与超长都拒绝", () => {
		expect(validateKey(" ")).toContain("API Key");
		expect(validateKey("a".repeat(513))).toContain("过长");
		expect(validateKey("sk-x")).toBeNull();
	});
});
