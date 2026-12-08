"use client";

import { consoleRoutes, ModelsView } from "@lework/control-ui";
import { useRouter, useSearchParams } from "next/navigation";
import { Suspense } from "react";

function ModelsWithQuery() {
	const router = useRouter();
	const nodeID = useSearchParams().get("node") ?? "";

	return <ModelsView nodeID={nodeID} onBack={() => router.push(consoleRoutes.nodes)} />;
}

export default function ModelsPage() {
	return (
		<Suspense fallback={null}>
			<ModelsWithQuery />
		</Suspense>
	);
}
