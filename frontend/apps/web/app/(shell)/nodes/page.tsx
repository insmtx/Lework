"use client";

import { NodesView, nodeModelsPath } from "@lework/control-ui";
import { useRouter } from "next/navigation";

export default function NodesPage() {
	const router = useRouter();

	return <NodesView onOpenModels={(id) => router.push(nodeModelsPath(id))} />;
}
