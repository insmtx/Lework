"use client";

import {
	consoleRoutes,
	WorkspacesView,
	workspaceFilesPath,
	workspacePath,
} from "@lework/control-ui";
import { useRouter } from "next/navigation";

export default function WorkspacesPage() {
	const router = useRouter();

	return (
		<WorkspacesView
			onOpenWorkspace={(key) => router.push(workspacePath(key))}
			onOpenNodes={() => router.push(consoleRoutes.nodes)}
			onBrowseWorkspace={(key) => router.push(workspaceFilesPath(key))}
		/>
	);
}
