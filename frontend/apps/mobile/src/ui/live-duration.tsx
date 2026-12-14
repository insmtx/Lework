import { useEffect, useState } from "react";
import { type StyleProp, Text, type TextStyle } from "react-native";

import { formatDurationLive } from "../usage/format";

/** TICK_MS 每秒推进一次：读数看得见在走，又不至于让整屏消息持续重排。 */
const TICK_MS = 1000;

/**
 * LiveDuration 显示正在增长的时长。
 *
 * 计时器只挂在这个文本上，消息列表和工具卡片本体不跟着每秒重渲染。
 */
export function LiveDuration({
	baseMs = 0,
	startedAt,
	style,
}: {
	baseMs?: number;
	startedAt: number;
	style?: StyleProp<TextStyle>;
}) {
	const [now, setNow] = useState(() => Date.now());
	useEffect(() => {
		const timer = setInterval(() => setNow(Date.now()), TICK_MS);
		return () => clearInterval(timer);
	}, []);
	return <Text style={style}>{formatDurationLive(baseMs + Math.max(0, now - startedAt))}</Text>;
}
