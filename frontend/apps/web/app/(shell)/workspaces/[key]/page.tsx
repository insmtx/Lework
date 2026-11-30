"use client";

import { WorkspaceConsole, consoleRoutes } from "@lework/control-ui";
import { useParams, useRouter, useSearchParams } from "next/navigation";
import { Suspense } from "react";

function WorkspaceConsoleRoute() {
	const params = useParams<{ key: string }>();
	const search = useSearchParams();
	const router = useRouter();
	const key = decodeURIComponent(params.key);

	return (
		<WorkspaceConsole
			projectKey={key}
			initialSessionID={search.get("session")}
			onBack={() => router.push(consoleRoutes.workspaces)}
		/>
	);
}

export default function WorkspaceDetailPage() {
	return (
		<Suspense fallback={null}>
			<WorkspaceConsoleRoute />
		</Suspense>
	);
}
