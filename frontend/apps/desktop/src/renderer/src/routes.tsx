import {
	CommandsView,
	ControlConsole,
	ControlSettingsView,
	consoleRoutes,
	consoleSessionPath,
	ModelsView,
	NewTaskView,
	NodesView,
	nodeCommandsPath,
	nodeModelsPath,
	PendingView,
	ProjectFilesView,
	ProjectView,
	SchedulesView,
	UsageView,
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
			<Route path={consoleRoutes.chat} element={<NewTaskRoute />} />
			<Route path={consoleRoutes.workspaces} element={<WorkspacesRoute />} />
			<Route path={consoleRoutes.workspaces + "/:key/files"} element={<ProjectFilesRoute />} />
			<Route path={consoleRoutes.workspaces + "/:key"} element={<ProjectViewRoute />} />
			<Route path={consoleRoutes.workspacesConsole} element={<ConsoleRoute />} />
			<Route path={consoleRoutes.schedules} element={<SchedulesRoute />} />
			<Route path={consoleRoutes.usage} element={<UsageView />} />
			<Route path={consoleRoutes.nodes} element={<NodesRoute />} />
			<Route path={consoleRoutes.nodeCommands} element={<NodeCommandsRoute />} />
			<Route path={consoleRoutes.nodeModels} element={<NodeModelsRoute />} />
			<Route path="/models" element={<Navigate to={consoleRoutes.nodes} replace />} />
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

function SchedulesRoute() {
	const navigate = useNavigate();

	return (
		<SchedulesView
			onOpenSession={(nodeID, sessionID) => navigate(consoleSessionPath(nodeID, sessionID))}
		/>
	);
}

function NodesRoute() {
	const navigate = useNavigate();

	return (
		<NodesView
			onOpenModels={(id) => navigate(nodeModelsPath(id))}
			onOpenCommands={(id) => navigate(nodeCommandsPath(id))}
		/>
	);
}

function NodeCommandsRoute() {
	const navigate = useNavigate();
	const [search] = useSearchParams();

	return (
		<CommandsView nodeID={search.get("node") ?? ""} onBack={() => navigate(consoleRoutes.nodes)} />
	);
}

function NodeModelsRoute() {
	const navigate = useNavigate();
	const [search] = useSearchParams();

	return (
		<ModelsView nodeID={search.get("node") ?? ""} onBack={() => navigate(consoleRoutes.nodes)} />
	);
}

function ProjectFilesRoute() {
	const { key = "" } = useParams();
	const navigate = useNavigate();

	return <ProjectFilesView projectKey={key} onBack={() => navigate(consoleRoutes.workspaces)} />;
}

function NewTaskRoute() {
	const navigate = useNavigate();

	return (
		<NewTaskView
			onOpenSession={(nodeID, sessionID) => navigate(consoleSessionPath(nodeID, sessionID))}
		/>
	);
}

function ProjectViewRoute() {
	const { key = "" } = useParams();
	const navigate = useNavigate();

	return (
		<ProjectView
			projectKey={key}
			onBack={() => navigate(consoleRoutes.workspaces)}
			onOpenSession={(nodeID, sessionID) => navigate(consoleSessionPath(nodeID, sessionID))}
			onOpenFiles={() => navigate(workspaceFilesPath(key))}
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
