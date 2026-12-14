"use client";

import { consoleSessionPath, SchedulesView } from "@lework/control-ui";
import { useRouter } from "next/navigation";

export default function SchedulesPage() {
	const router = useRouter();

	return (
		<SchedulesView
			onOpenSession={(nodeID, sessionID) => router.push(consoleSessionPath(nodeID, sessionID))}
		/>
	);
}
