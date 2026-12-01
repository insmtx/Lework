/** SpeechVoice 是设置页需要的最小信息，不把平台的 SpeechSynthesisVoice 泄漏出去。 */
export interface SpeechVoice {
	id: string;
	name: string;
	language: string;
}

function synth(): SpeechSynthesis | undefined {
	return typeof window === "undefined" ? undefined : window.speechSynthesis;
}

/**
 * listSpeechVoices 只列系统本地语音。
 *
 * 浏览器可能提供 localService=false 的云端音色；本功能承诺走系统 TTS，
 * 把它们过滤掉，避免悄悄把待朗读内容发给第三方。
 */
export function listSpeechVoices(): SpeechVoice[] {
	return (
		synth()
			?.getVoices()
			.filter((voice) => voice.localService !== false)
			.map((voice) => ({ id: voice.voiceURI, name: voice.name, language: voice.lang }))
			.sort((left, right) => {
				const leftZh = left.language.startsWith("zh") ? 0 : 1;
				const rightZh = right.language.startsWith("zh") ? 0 : 1;
				return leftZh - rightZh || left.name.localeCompare(right.name);
			}) ?? []
	);
}

/** subscribeSpeechVoices 在语音列表异步就绪后通知设置页重读。 */
export function subscribeSpeechVoices(listener: () => void): () => void {
	const target = synth();
	if (!target?.addEventListener) return () => undefined;
	target.addEventListener("voiceschanged", listener);
	return () => target.removeEventListener("voiceschanged", listener);
}
