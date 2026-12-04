import { spawn } from "node:child_process";
import { rmSync } from "node:fs";
import { dirname, join } from "node:path";
import process from "node:process";
import { fileURLToPath } from "node:url";

const appDir = dirname(dirname(fileURLToPath(import.meta.url)));

export function run(command, args) {
	return new Promise((resolve, reject) => {
		const child = spawn(command, args, {
			stdio: "inherit",
			shell: process.platform === "win32",
			env: process.env,
		});

		child.on("error", reject);
		child.on("close", (code) => {
			if (code === 0) {
				resolve();
				return;
			}

			reject(new Error(`${command} ${args.join(" ")} exited with code ${code}`));
		});
	});
}

function privateArtifactNameArgs() {
	if (process.env.VITE_LEWORK_DEPLOYMENT_MODE !== "private") {
		return [];
	}

	// 中文注释：私有化安装包文件名加 -private，避免和 SaaS 包同名无法区分。
	return [
		"-c.mac.artifactName=${productName}-${version}-mac-${arch}-private.${ext}",
		"-c.win.artifactName=${productName}-${version}-win-${arch}-private.${ext}",
		"-c.linux.artifactName=${productName}-${version}-linux-${arch}-private.${ext}",
	];
}

export async function runDesktopDist(builderArgs) {
	await run("pnpm", ["run", "icons"]);
	await run("pnpm", ["run", "compile"]);
	// 中文注释：这些流程不编译 sidecar，清掉上一次遗留的架构不匹配产物。
	rmSync(join(appDir, "build-bin"), { recursive: true, force: true });
	await run("electron-builder", [
		...builderArgs,
		...privateArtifactNameArgs(),
		"--publish",
		"never",
	]);
}
