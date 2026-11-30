"use client";

import { ControlConsole } from "@lework/control-ui";
import { useSearchParams } from "next/navigation";
import { Suspense } from "react";

function ConsoleWithQuery() {
	const search = useSearchParams();
	return (
		<ControlConsole initialNodeID={search.get("node")} initialSessionID={search.get("session")} />
	);
}

export default function WorkspaceConsolePage() {
	return (
		<Suspense fallback={null}>
			<ConsoleWithQuery />
		</Suspense>
	);
}
