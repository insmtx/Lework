"use client";

import { consoleRoutes, ProjectFilesView } from "@lework/control-ui";
import { useParams, useRouter } from "next/navigation";

export default function ProjectFilesPage() {
	const params = useParams<{ key: string }>();
	const router = useRouter();
	const key = decodeURIComponent(params.key);

	return <ProjectFilesView projectKey={key} onBack={() => router.push(consoleRoutes.workspaces)} />;
}
