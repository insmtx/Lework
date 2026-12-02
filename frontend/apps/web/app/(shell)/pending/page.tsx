"use client";

import { consoleSessionPath, PendingView } from "@lework/control-ui";
import { useRouter } from "next/navigation";

export default function PendingPage() {
	const router = useRouter();

	return (
		<PendingView
			onOpenSession={(nodeID, sessionID) => router.push(consoleSessionPath(nodeID, sessionID))}
		/>
	);
}
