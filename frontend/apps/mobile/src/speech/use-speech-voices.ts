import { useEffect, useState } from "react";

import { listVoices, type SpeechVoice } from "./voices";

/** useSpeechVoices 异步拉系统语音列表；失败时退回空列表，设置页显示空态。 */
export function useSpeechVoices(): SpeechVoice[] {
	const [voices, setVoices] = useState<SpeechVoice[]>([]);

	useEffect(() => {
		let cancelled = false;
		void listVoices().then(
			(next) => {
				if (!cancelled) setVoices(next);
			},
			() => {
				if (!cancelled) setVoices([]);
			},
		);
		return () => {
			cancelled = true;
		};
	}, []);

	return voices;
}
