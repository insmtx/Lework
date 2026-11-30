import {
	ControlConsole,
	ControlSettingsView,
	consoleRoutes,
	consoleSessionPath,
	NodesView,
	PendingView,
	ProjectFilesView,
	WorkspaceConsole,
	WorkspacesView,
	workspaceFilesPath,
	workspacePath,
} from "@lework/control-ui";
import { Navigate, Route, Routes, useNavigate, useParams, useSearchParams } from "react-router-dom";

import { reloadDesktopRenderer } from "./utils/reload";

export function AppRoutes() {
	return (
		<Routes>
			<Route path="/" element={<Navigate to={consoleRoutes.chat} replace />} />
			<Route path={consoleRoutes.chat} element={<ControlConsole />} />
			<Route path={consoleRoutes.workspaces} element={<WorkspacesRoute />} />
			<Route path={consoleRoutes.workspaces + "/:key/files"} element={<ProjectFilesRoute />} />
			<Route path={consoleRoutes.workspaces + "/:key"} element={<WorkspaceConsoleRoute />} />
			<Route path={consoleRoutes.workspacesConsole} element={<ConsoleRoute />} />
			<Route path={consoleRoutes.nodes} element={<NodesView />} />
			<Route path={consoleRoutes.pending} element={<PendingRoute />} />
			<Route
				path={consoleRoutes.settings}
				element={<ControlSettingsView editableAddress onReload={reloadDesktopRenderer} />}
			/>
			<Route path="/projects" element={<Navigate to={consoleRoutes.workspaces} replace />} />
			<Route path="/projects/*" element={<Navigate to={consoleRoutes.workspaces} replace />} />
			<Route path="*" element={<Navigate to={consoleRoutes.chat} replace />} />
		</Routes>
	);
}

function WorkspacesRoute() {
	const navigate = useNavigate();

	return (
		<WorkspacesView
			onOpenWorkspace={(key) => navigate(workspacePath(key))}
			onOpenNodes={() => navigate(consoleRoutes.nodes)}
			onBrowseWorkspace={(key) => navigate(workspaceFilesPath(key))}
		/>
	);
}

function ProjectFilesRoute() {
	const { key = "" } = useParams();
	const navigate = useNavigate();

	return <ProjectFilesView projectKey={key} onBack={() => navigate(consoleRoutes.workspaces)} />;
}

function WorkspaceConsoleRoute() {
	const { key = "" } = useParams();
	const [search] = useSearchParams();
	const navigate = useNavigate();

	return (
		<WorkspaceConsole
			projectKey={key}
			initialSessionID={search.get("session")}
			onBack={() => navigate(consoleRoutes.workspaces)}
		/>
	);
}

function ConsoleRoute() {
	const [search] = useSearchParams();

	return (
		<ControlConsole initialNodeID={search.get("node")} initialSessionID={search.get("session")} />
	);
}

function PendingRoute() {
	const navigate = useNavigate();

	return (
		<PendingView
			onOpenSession={(nodeID, sessionID) => navigate(consoleSessionPath(nodeID, sessionID))}
		/>
	);
}
