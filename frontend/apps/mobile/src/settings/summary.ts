import type { FontSize, Preferences, ProcessDisplay, ToolDisplay } from "./preferences";

const THEME_LABELS = {
	system: "跟随系统",
	light: "亮色",
	dark: "暗色",
} as const;

const FONT_LABELS: Record<FontSize, string> = {
	small: "小字号",
	standard: "标准字号",
	large: "大字号",
};

const PROCESS_LABELS: Record<ProcessDisplay, string> = {
	hidden: "思考隐藏",
	brief: "思考摘要",
	full: "思考完整",
};

const TOOL_LABELS: Record<ToolDisplay, string> = {
	hidden: "工具隐藏",
	collapsed: "工具折叠",
	expanded: "工具展开",
};

/**
 * describeAppearance 生成「界面」菜单行的当前值。
 *
 * 设置首页只列一行，把两个偏好压成一句，用户不用进二级页就知道现在是什么。
 */
export function describeAppearance(preferences: Preferences): string {
	return `${THEME_LABELS[preferences.themeMode]} · ${FONT_LABELS[preferences.fontSize]}`;
}

/** describeProcess 生成「过程展示」菜单行的当前值。 */
export function describeProcess(preferences: Preferences): string {
	return `${PROCESS_LABELS[preferences.processDisplay]} · ${TOOL_LABELS[preferences.toolDisplay]}`;
}

/**
 * describeReminder 生成「提醒」菜单行的当前值。
 *
 * 没连接控制面时推送根本登记不了，此时优先说明连接状态，而不是给出一个
 * 用户无法操作的「推送关闭」。
 */
export function describeReminder(
	preferences: Preferences,
	notifications: boolean,
	connected: boolean,
): string {
	if (!connected) return "未连接";
	// 声音开关与推送是两件事：推送登记失败时也要让用户看到声音是开还是关，
	// 否则「没声音」会变成一个查不到的状态。
	const sound = preferences.soundEnabled ? "声音开启" : "声音关闭";
	return notifications ? `推送开启 · ${sound}` : `推送关闭 · ${sound}`;
}

/** describeServer 生成「服务器设置」菜单行的当前值。 */
export function describeServer(baseUrl: string | undefined): string {
	return baseUrl && baseUrl !== "" ? baseUrl : "未连接";
}

/** describeAccount 生成「账号」菜单行的当前值。 */
export function describeAccount(email: string | undefined): string {
	return email && email !== "" ? email : "登录 / 注册";
}

const SPEECH_RATE_LABELS: Record<string, string> = {
	"0.75": "慢",
	"1": "标准",
	"1.25": "较快",
	"1.5": "快",
};

/** describeSpeech 生成「语音」菜单行的当前值；音色标识太长，只说明是否自定义。 */
export function describeSpeech(preferences: Preferences): string {
	const voice = preferences.speechVoiceID ? "自定义音色" : "系统默认";
	return `${voice} · ${SPEECH_RATE_LABELS[String(preferences.speechRate)] ?? "标准"}`;
}
