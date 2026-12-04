import { spawn } from 'node:child_process'
import { chmodSync, mkdirSync, rmSync } from 'node:fs'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'

const currentDir = dirname(fileURLToPath(import.meta.url))
const appDir = resolve(currentDir, '..')
// 中文注释：脚本位于 frontend/apps/desktop/scripts，上溯四级才是仓库根目录。
const repoRoot = resolve(currentDir, '../../../..')

/**
 * 把桌面打包参数映射成 Go 交叉编译目标。
 * macOS 安装包不内置 sidecar，因此返回 null 让调用方跳过。
 * @param {string[]} args
 * @returns {{ goos: 'windows' | 'linux', goarch: 'amd64' | 'arm64', ext: '' | '.exe' } | null}
 */
function resolveLocalBackendTarget(args) {
  const goos = args.includes('--win') ? 'windows' : args.includes('--linux') ? 'linux' : null
  if (!goos) {
    return null
  }

  const goarch = args.includes('--x64')
    ? 'amd64'
    : args.includes('--arm64')
      ? 'arm64'
      : process.arch === 'arm64'
        ? 'arm64'
        : 'amd64'

  return { goos, goarch, ext: goos === 'windows' ? '.exe' : '' }
}

/**
 * 编译 lework 单文件 sidecar 到 build-bin，交由 electron-builder 复制进安装包。
 * @param {{ goos: 'windows' | 'linux', goarch: 'amd64' | 'arm64', ext: '' | '.exe' }} target
 * @returns {Promise<number>} 进程退出码
 */
function buildLocalBackend(target) {
  const buildDir = join(appDir, 'build-bin')
  const out = join(buildDir, `lework${target.ext}`)
  // 中文注释：清掉上一次的产物，避免残留的其它架构二进制被一起打进安装包。
  rmSync(buildDir, { recursive: true, force: true })
  mkdirSync(buildDir, { recursive: true })

  console.log(`正在编译本地后端：GOOS=${target.goos} GOARCH=${target.goarch} -> ${out}`)

  // shortcut: Windows 下 shell:true 不转义参数中的空格，仓库路径含空格时输出路径会失效，需要改用 shell:false + 自己拼 PATHEXT 时再升级。
  const child = spawn('go', ['build', '-trimpath', '-o', out, './backend/cmd/lework/'], {
    cwd: repoRoot,
    env: { ...process.env, CGO_ENABLED: '0', GOOS: target.goos, GOARCH: target.goarch },
    stdio: 'inherit',
    shell: process.platform === 'win32',
  })

  return new Promise((resolveExit) => {
    child.once('error', (error) => {
      console.error(`本地后端编译失败：无法启动 go（${error.message}），请确认已安装 Go 并加入 PATH。`)
      resolveExit(1)
    })

    child.once('close', (code) => {
      if (code !== 0) {
        console.error(`本地后端编译失败：go build 退出码 ${code}`)
        resolveExit(code ?? 1)
        return
      }

      // 中文注释：Windows 的 .exe 不依赖 Unix 权限位，只给 Linux 产物补可执行权限。
      if (target.goos === 'linux') {
        chmodSync(out, 0o755)
      }
      console.log(`本地后端已生成：${out}`)
      resolveExit(0)
    })
  })
}

// 中文注释：被测试 import 时不应触发编译，只有直接执行才走下面流程。
if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const target = resolveLocalBackendTarget(process.argv.slice(2))

  if (!target) {
    console.log('未识别的打包平台，跳过本地后端准备。')
  } else {
    process.exitCode = await buildLocalBackend(target)
  }
}

export { resolveLocalBackendTarget }
