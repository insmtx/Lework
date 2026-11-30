"use client";

import { ControlConsole, consoleRoutes } from "@lework/control-ui";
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
			onOpenProject={(key) =>
				router.push(`${consoleRoutes.workspaces}?project=${encodeURIComponent(key)}`)
			}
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
