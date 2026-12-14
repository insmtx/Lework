"use client";

import { useEffect, useState } from "react";

import { formatDurationLive } from "../console-app/control-plane/usage-format";

/** TICK_MS 每秒推进一次：读数看得见在走，又不至于把一秒拆成几十次重排。 */
const TICK_MS = 1000;

/**
 * LiveDuration 显示正在增长的时长。
 *
 * 计时器挂在这个叶子节点上，会话消息列表和工具卡片本体不跟着每秒重渲染。
 */
export function LiveDuration({ baseMs = 0, startedAt }: { baseMs?: number; startedAt: number }) {
	const [now, setNow] = useState(() => Date.now());
	useEffect(() => {
		const timer = setInterval(() => setNow(Date.now()), TICK_MS);
		return () => clearInterval(timer);
	}, []);
	return (
		<span className="tabular-nums">
			{formatDurationLive(baseMs + Math.max(0, now - startedAt))}
		</span>
	);
}
