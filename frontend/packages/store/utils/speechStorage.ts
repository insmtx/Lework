export const SPEECH_VOICE_STORAGE_KEY = "lework-speech-voice";
export const SPEECH_RATE_STORAGE_KEY = "lework-speech-rate";

/**
 * 朗读偏好是纯本机设置：读失败或隐私模式一律回空，由调用方回落到系统默认。
 * 语速只保留原始数字，范围校验交给 @lework/api 的 normalizeSpeechRate，
 * 避免 store 依赖 api 包、两处各维护一份合法区间。
 */
export function readStoredSpeechVoice(): string | null {
	if (typeof window === "undefined") return null;
	try {
		const saved = window.localStorage.getItem(SPEECH_VOICE_STORAGE_KEY);
		return saved && saved !== "" ? saved : null;
	} catch {
		return null;
	}
}

export function writeStoredSpeechVoice(voiceID: string | null): void {
	if (typeof window === "undefined") return;
	try {
		if (voiceID === null || voiceID === "") {
			window.localStorage.removeItem(SPEECH_VOICE_STORAGE_KEY);
			return;
		}
		window.localStorage.setItem(SPEECH_VOICE_STORAGE_KEY, voiceID);
	} catch {
		// 隐私模式或配额满时保持内存态即可。
	}
}

export function readStoredSpeechRate(): number | null {
	if (typeof window === "undefined") return null;
	try {
		const saved = window.localStorage.getItem(SPEECH_RATE_STORAGE_KEY);
		if (saved === null || saved === "") return null;
		const rate = Number(saved);
		return Number.isFinite(rate) ? rate : null;
	} catch {
		return null;
	}
}

export function writeStoredSpeechRate(rate: number): void {
	if (typeof window === "undefined") return;
	try {
		window.localStorage.setItem(SPEECH_RATE_STORAGE_KEY, String(rate));
	} catch {
		// 同上：写入失败只影响下次启动。
	}
}
