"use client";

import { CommandsView, consoleRoutes } from "@lework/control-ui";
import { useRouter, useSearchParams } from "next/navigation";
import { Suspense } from "react";

function CommandsWithQuery() {
	const router = useRouter();
	const nodeID = useSearchParams().get("node") ?? "";

	return <CommandsView nodeID={nodeID} onBack={() => router.push(consoleRoutes.nodes)} />;
}

export default function CommandsPage() {
	return (
		<Suspense fallback={null}>
			<CommandsWithQuery />
		</Suspense>
	);
}
