"use client";

import { ControlConsole, consoleRoutes, workspacePath } from "@lework/control-ui";
import { useRouter, useSearchParams } from "next/navigation";
import { Suspense } from "react";

function ConsoleWithQuery() {
	const router = useRouter();
	const search = useSearchParams();
	return (
		<ControlConsole
			initialNodeID={search.get("node")}
			initialSessionID={search.get("session")}
			onNewTask={() => router.push(consoleRoutes.chat)}
			onOpenProject={(key) => router.push(workspacePath(key))}
		/>
	);
}

export default function WorkspaceConsolePage() {
	return (
		<Suspense fallback={null}>
			<ConsoleWithQuery />
		</Suspense>
	);
}
