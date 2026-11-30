"use client";

import {
	consoleRoutes,
	ProjectFilesView,
	WorkspaceConsole,
	WorkspacesView,
} from "@lework/control-ui";
import { useRouter, useSearchParams } from "next/navigation";
import { Suspense } from "react";

// 静态导出无法预渲染 /workspaces/[key]，工作区详情改用查询参数承载。
const workspacePath = (key: string) => `${consoleRoutes.workspaces}?project=${encodeURIComponent(key)}`;

function WorkspacesWithQuery() {
	const router = useRouter();
	const search = useSearchParams();
	const projectKey = search.get("project");
	const back = () => router.push(consoleRoutes.workspaces);

	if (projectKey && search.get("files") === "1") {
		return <ProjectFilesView projectKey={projectKey} onBack={back} />;
	}
	if (projectKey) {
		return <WorkspaceConsole projectKey={projectKey} onBack={back} />;
	}
	return (
		<WorkspacesView
			onOpenWorkspace={(key) => router.push(workspacePath(key))}
			onOpenNodes={() => router.push(consoleRoutes.nodes)}
			onBrowseWorkspace={(key) => router.push(`${workspacePath(key)}&files=1`)}
		/>
	);
}

export default function WorkspacesPage() {
	return (
		<Suspense fallback={null}>
			<WorkspacesWithQuery />
		</Suspense>
	);
}
