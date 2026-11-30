"use client";

import { consoleSessionPath, NewTaskView } from "@lework/control-ui";
import { useRouter } from "next/navigation";

// 静态导出没有服务端 redirect，根路径直接就是新任务。
export default function Page() {
	const router = useRouter();

	return (
		<NewTaskView
			onOpenSession={(node, session) => router.push(consoleSessionPath(node, session))}
		/>
	);
}
