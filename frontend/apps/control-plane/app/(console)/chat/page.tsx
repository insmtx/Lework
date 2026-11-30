"use client";

import { consoleSessionPath, NewTaskView } from "@lework/control-ui";
import { useRouter } from "next/navigation";

export default function ChatPage() {
	const router = useRouter();

	return (
		<NewTaskView
			onOpenSession={(node, session) => router.push(consoleSessionPath(node, session))}
		/>
	);
}
