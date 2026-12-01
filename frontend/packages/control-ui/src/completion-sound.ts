import { COMPLETION_SOUND_DATA_URI } from "./completion-sound-data";

/** 只有这两个终态才提示；interrupted 表示用户自己点了停止。 */
export function isCompletionEvent(type: string): boolean {
	return type === "session.execution.succeeded" || type === "session.execution.failed";
}

let audio: HTMLAudioElement | null = null;
let lastPlayedAt = 0;

/**
 * playCompletionSound 在页面内播放一次完成提示音。
 *
 * 2 秒去重挡住节点重投递的重复终态事件；浏览器按自动播放策略拒绝时静默，
 * 声音只是提示，不能影响事件处理。
 */
export function playCompletionSound(now = Date.now()): void {
	if (now - lastPlayedAt < 2_000) return;
	lastPlayedAt = now;
	if (typeof Audio === "undefined") return;
	audio ??= new Audio(COMPLETION_SOUND_DATA_URI);
	audio.currentTime = 0;
	void audio.play().catch((_error) => {
		// 自动播放策略拒绝时静默：声音只是提示，不影响事件处理。
	});
}
