"use client";

import {
	consoleRoutes,
	consoleSessionPath,
	ProjectView,
	workspaceFilesPath,
} from "@lework/control-ui";
import { useParams, useRouter } from "next/navigation";

export default function ProjectPage() {
	const params = useParams<{ key: string }>();
	const router = useRouter();
	const key = decodeURIComponent(params.key);

	return (
		<ProjectView
			projectKey={key}
			onBack={() => router.push(consoleRoutes.workspaces)}
			onOpenSession={(node, session) => router.push(consoleSessionPath(node, session))}
			onOpenFiles={() => router.push(workspaceFilesPath(key))}
		/>
	);
}
