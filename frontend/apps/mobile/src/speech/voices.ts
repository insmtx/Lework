import * as Speech from "expo-speech";

/** SpeechVoice 是设置页需要的最小信息，不把平台对象泄漏出去。 */
export interface SpeechVoice {
	id: string;
	name: string;
	language: string;
}

/** listVoices 读取系统已安装的语音；中文语音排前面，方便中文用户先看到。 */
export async function listVoices(): Promise<SpeechVoice[]> {
	const voices = await Speech.getAvailableVoicesAsync();
	return voices
		.map((voice) => ({
			id: voice.identifier,
			name: voice.name,
			language: voice.language,
		}))
		.sort((left, right) => {
			const leftZh = left.language.startsWith("zh") ? 0 : 1;
			const rightZh = right.language.startsWith("zh") ? 0 : 1;
			return leftZh - rightZh || left.name.localeCompare(right.name);
		});
}
