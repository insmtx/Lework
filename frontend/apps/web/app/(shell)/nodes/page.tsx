"use client";

import { NodesView, nodeCommandsPath, nodeModelsPath } from "@lework/control-ui";
import { useRouter } from "next/navigation";

export default function NodesPage() {
	const router = useRouter();

	return (
		<NodesView
			onOpenModels={(id) => router.push(nodeModelsPath(id))}
			onOpenCommands={(id) => router.push(nodeCommandsPath(id))}
		/>
	);
}
