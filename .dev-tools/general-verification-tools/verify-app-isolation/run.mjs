#!/usr/bin/env node
import assert from 'node:assert/strict'
import { spawn, spawnSync } from 'node:child_process'
import fs from 'node:fs/promises'
import fssync from 'node:fs'
import http from 'node:http'
import os from 'node:os'
import path from 'node:path'
import process from 'node:process'
import { fileURLToPath, pathToFileURL } from 'node:url'

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url))
const REPO_ROOT = path.resolve(SCRIPT_DIR, '..', '..', '..')
const IS_WINDOWS = process.platform === 'win32'
const APP_EXE_NAME = 'pica_comic.exe'
const DEFAULT_STAGE_DIR = path.join(REPO_ROOT, 'dist-app', 'v5-windows')
const SKIP_COPY_NAMES = new Set(['user-data', 'webview2', 'window-bounds.json', 'single-instance.json', 'launch.local.json'])

const STARTUP_READY_WAIT_MS = 25_000
const SHUTDOWN_EXIT_WAIT_MS = 12_000
const INVALID_EXIT_WAIT_MS = 12_000
const HTTP_CONTROL_WAIT_MS = 6_000
const BOUNDS_EVENT_WAIT_MS = 8_000

const HELP_TEXT = `应用级实机隔离自检器（verify-app-isolation）

用法：
  node .dev-tools/general-verification-tools/verify-app-isolation/run.mjs [选项]

选项：
  --app-dir <dir>       复用指定 Windows 桌面装配目录（含 ${APP_EXE_NAME}）
  --build-if-missing    桌面包缺失时自动调用 stage-app 构建（Windows 默认开启）
  -h, --help            显示本帮助
`

export function parseArgs(argv) {
  const options = {
    appDir: '',
    buildIfMissing: IS_WINDOWS,
    help: false,
  }
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i]
    if (arg === '--app-dir') {
      const val = argv[i + 1]
      if (!val || val.startsWith('-')) throw new Error('参数 --app-dir 缺少取值')
      options.appDir = val
      i += 1
    } else if (arg === '--build-if-missing') {
      options.buildIfMissing = true
    } else if (arg === '-h' || arg === '--help') {
      options.help = true
    } else {
      throw new Error(`未知参数: ${arg}`)
    }
  }
  return options
}

export function parseStdoutJsonLine(line) {
  const trimmed = String(line || '').trim()
  if (!trimmed.startsWith('{')) return null
  try {
    return JSON.parse(trimmed)
  } catch {
    return null
  }
}

function log(message) {
  process.stdout.write(`[verify-app-isolation] ${message}\n`)
}

function killProcessTree(pid) {
  if (!pid) return
  if (IS_WINDOWS) {
    spawnSync('taskkill', ['/PID', String(pid), '/T', '/F'], {
      stdio: 'ignore',
      windowsHide: true,
    })
  } else {
    try {
      process.kill(pid, 'SIGKILL')
    } catch {
      // Ignore already exited processes.
    }
  }
}

async function pathExists(target) {
  try {
    await fs.access(target)
    return true
  } catch {
    return false
  }
}

async function copyAppDirClean(srcDir, dstDir) {
  await fs.mkdir(dstDir, { recursive: true })
  const entries = await fs.readdir(srcDir, { withFileTypes: true })
  for (const entry of entries) {
    if (SKIP_COPY_NAMES.has(entry.name.toLowerCase())) continue
    const src = path.join(srcDir, entry.name)
    const dst = path.join(dstDir, entry.name)
    if (entry.isDirectory()) {
      await fs.cp(src, dst, { recursive: true })
    } else if (entry.isFile()) {
      await fs.copyFile(src, dst)
    }
  }
}

async function createSentinelEnv(baseDir, label, extraEnv = {}) {
  const sentinelRoot = path.join(baseDir, `sentinel-${label}`)
  const dirs = {
    APPDATA: path.join(sentinelRoot, 'appdata'),
    LOCALAPPDATA: path.join(sentinelRoot, 'localappdata'),
    HOME: path.join(sentinelRoot, 'home'),
    XDG_CONFIG_HOME: path.join(sentinelRoot, 'xdg-config'),
    XDG_DATA_HOME: path.join(sentinelRoot, 'xdg-data'),
    XDG_CACHE_HOME: path.join(sentinelRoot, 'xdg-cache'),
  }
  for (const dir of Object.values(dirs)) {
    await fs.mkdir(dir, { recursive: true })
  }
  const env = { ...process.env, ...dirs, ...extraEnv }
  return { sentinelRoot, dirs, env }
}

async function assertSentinelEmpty(dirs, label) {
  for (const [key, dir] of Object.entries(dirs)) {
    const entries = await fs.readdir(dir)
    assert.equal(
      entries.length,
      0,
      `${label} 越界写入哨兵目录 ${key} (${dir}): ${entries.join(', ')}`,
    )
  }
}

function postControl(url, token, body) {
  return new Promise((resolve, reject) => {
    const parsed = new URL('/control', url)
    const payload = Buffer.from(JSON.stringify(body), 'utf8')
    const headers = {
      'Content-Type': 'application/json',
      'Content-Length': payload.length,
      Connection: 'close',
    }
    if (token !== null && token !== undefined) {
      headers['X-FW-Control-Token'] = token
    }
    const req = http.request(
      {
        hostname: parsed.hostname,
        port: Number(parsed.port),
        path: parsed.pathname,
        method: 'POST',
        headers,
      },
      res => {
        const chunks = []
        res.on('data', chunk => chunks.push(chunk))
        res.on('end', () => {
          const text = Buffer.concat(chunks).toString('utf8')
          resolve({ status: res.statusCode, body: text ? JSON.parse(text) : null })
        })
      },
    )
    req.setTimeout(HTTP_CONTROL_WAIT_MS, () => {
      req.destroy(new Error('控制请求超时'))
    })
    req.on('error', reject)
    req.write(payload)
    req.end()
  })
}

function spawnTrackedApp(exePath, args, { cwd, env, activePids }) {
  const child = spawn(exePath, args, {
    cwd,
    env,
    stdio: ['ignore', 'pipe', 'pipe'],
    windowsHide: true,
  })
  if (child.pid) activePids.add(child.pid)
  const events = []
  const listeners = new Set()
  const stderrChunks = []
  let stdoutBuf = ''

  child.stderr.on('data', chunk => stderrChunks.push(chunk.toString('utf8')))
  child.stdout.on('data', chunk => {
    stdoutBuf += chunk.toString('utf8')
    let idx = stdoutBuf.indexOf('\n')
    while (idx >= 0) {
      const line = stdoutBuf.slice(0, idx)
      stdoutBuf = stdoutBuf.slice(idx + 1)
      const parsed = parseStdoutJsonLine(line)
      if (parsed) {
        events.push(parsed)
        for (const fn of [...listeners]) fn(parsed)
      }
      idx = stdoutBuf.indexOf('\n')
    }
  })

  child.once('exit', () => {
    if (child.pid) activePids.delete(child.pid)
  })

  return {
    child,
    events,
    stderrText: () => stderrChunks.join(''),
    waitForEvent(predicate, label, timeoutMs = STARTUP_READY_WAIT_MS) {
      const existing = events.find(predicate)
      if (existing) return Promise.resolve(existing)
      return new Promise((resolve, reject) => {
        const timer = setTimeout(() => {
          cleanup()
          reject(new Error(`等待 ${label} 超时；stderr=${stderrChunks.join('')}`))
        }, timeoutMs)
        const onExit = code => {
          cleanup()
          reject(new Error(`等待 ${label} 前进程退出 (code=${code})；stderr=${stderrChunks.join('')}`))
        }
        const onEvent = evt => {
          if (predicate(evt)) {
            cleanup()
            resolve(evt)
          }
        }
        const cleanup = () => {
          clearTimeout(timer)
          child.off('exit', onExit)
          listeners.delete(onEvent)
        }
        listeners.add(onEvent)
        child.once('exit', onExit)
      })
    },
    waitExit(timeoutMs = SHUTDOWN_EXIT_WAIT_MS) {
      if (child.exitCode !== null) return Promise.resolve(child.exitCode)
      return new Promise((resolve, reject) => {
        const timer = setTimeout(() => {
          killProcessTree(child.pid)
          reject(new Error(`等待进程退出超时 (${timeoutMs}ms)`))
        }, timeoutMs)
        child.once('exit', code => {
          clearTimeout(timer)
          resolve(code)
        })
      })
    },
  }
}

async function resolveAppDir(options) {
  if (options.appDir) {
    const dir = path.resolve(options.appDir)
    if (!fssync.existsSync(path.join(dir, APP_EXE_NAME))) {
      throw new Error(`--app-dir 未包含 ${APP_EXE_NAME}: ${dir}`)
    }
    return dir
  }
  if (fssync.existsSync(path.join(DEFAULT_STAGE_DIR, APP_EXE_NAME))) {
    return DEFAULT_STAGE_DIR
  }
  if (!options.buildIfMissing) {
    throw new Error(`找不到已装配的 ${APP_EXE_NAME}，请先运行 package 或 stage-app: ${DEFAULT_STAGE_DIR}`)
  }
  log('装配目录缺失，自动执行 stage-app 构建 Windows Release...')
  const build = spawnSync('node', ['scripts/stage-app.mjs', '--profile', 'release'], {
    cwd: REPO_ROOT,
    stdio: 'inherit',
    windowsHide: true,
  })
  if (build.error || build.status !== 0) {
    throw new Error(`自动 stage-app 失败 (status=${build.status ?? 'null'})`)
  }
  if (!fssync.existsSync(path.join(DEFAULT_STAGE_DIR, APP_EXE_NAME))) {
    throw new Error(`stage-app 完成后仍缺少 ${APP_EXE_NAME}: ${DEFAULT_STAGE_DIR}`)
  }
  return DEFAULT_STAGE_DIR
}

async function verifyInvalidOverrides(sourceAppDir, workDir, activePids) {
  const appCopy = path.join(workDir, 'app-invalid')
  await copyAppDirClean(sourceAppDir, appCopy)
  const exePath = path.join(appCopy, APP_EXE_NAME)
  const sentinel = await createSentinelEnv(workDir, 'invalid')

  const cases = [
    { label: 'invalid-cli-data-dir', args: ['--data-dir', 'relative/path'], env: sentinel.env },
    { label: 'invalid-cli-instance', args: ['--instance', '../escape'], env: sentinel.env },
    {
      label: 'invalid-env-data-dir',
      args: [],
      env: { ...sentinel.env, PICACOMIC_DATA_DIR: 'relative/env-path' },
    },
  ]

  for (const tc of cases) {
    const proc = spawnTrackedApp(exePath, tc.args, { cwd: appCopy, env: tc.env, activePids })
    const code = await proc.waitExit(INVALID_EXIT_WAIT_MS)
    assert.notEqual(code, 0, `${tc.label} 必须快速失败退出非零码`)
    assert.match(proc.stderrText(), /启动配置非法/, `${tc.label} stderr 缺少非法配置诊断: ${proc.stderrText()}`)
    assert.equal(await pathExists(path.join(appCopy, 'user-data')), false, `${tc.label} 拒绝启动前不得创建默认 user-data/`)
  }

  // Malformed launch.local.json must also fail fast without creating user-data/.
  await fs.writeFile(path.join(appCopy, 'launch.local.json'), '{"unknownField": 1}\n', 'utf8')
  const badFileProc = spawnTrackedApp(exePath, [], { cwd: appCopy, env: sentinel.env, activePids })
  const badFileCode = await badFileProc.waitExit(INVALID_EXIT_WAIT_MS)
  assert.notEqual(badFileCode, 0, '非法 launch.local.json 必须快速失败退出非零码')
  assert.match(badFileProc.stderrText(), /启动配置非法/, `launch.local.json 诊断缺失: ${badFileProc.stderrText()}`)
  assert.equal(await pathExists(path.join(appCopy, 'user-data')), false, '非法 launch.local.json 不得创建默认 user-data/')
  await assertSentinelEmpty(sentinel.dirs, 'invalid-overrides')
  log('PASS invalid-overrides | CLI/Env/launch.local.json fast-fail & zero pollution')
}

async function verifyDualInstancesAndForwarding(sourceAppDir, workDir, activePids) {
  const appCopyA = path.join(workDir, 'app-alpha')
  const appCopyB = path.join(workDir, 'app-beta')
  await copyAppDirClean(sourceAppDir, appCopyA)
  await copyAppDirClean(sourceAppDir, appCopyB)

  const dirA = path.join(workDir, 'iso-alpha')
  const dirB = path.join(workDir, 'iso-beta')
  const poisonA = path.join(workDir, 'poison-wv2-a')
  const poisonB = path.join(workDir, 'poison-wv2-b')
  const sentinelA = await createSentinelEnv(workDir, 'alpha', { WEBVIEW2_USER_DATA_FOLDER: poisonA })
  const sentinelB = await createSentinelEnv(workDir, 'beta', { WEBVIEW2_USER_DATA_FOLDER: poisonB })

  const procA = spawnTrackedApp(
    path.join(appCopyA, APP_EXE_NAME),
    ['--fw-launched', '--fw-action', 'hide', '--fw-mode', 'default', '--instance', 'iso-alpha', '--data-dir', dirA],
    { cwd: appCopyA, env: sentinelA.env, activePids },
  )
  const procB = spawnTrackedApp(
    path.join(appCopyB, APP_EXE_NAME),
    ['--fw-launched', '--fw-action', 'hide', '--fw-mode', 'default', '--instance', 'iso-beta', '--data-dir', dirB],
    { cwd: appCopyB, env: sentinelB.env, activePids },
  )

  const [readyEvtA, readyEvtB] = await Promise.all([
    procA.waitForEvent(e => e?.type === 'fw-app-control-ready' && e.control?.url, 'alpha control-ready'),
    procB.waitForEvent(e => e?.type === 'fw-app-control-ready' && e.control?.url, 'beta control-ready'),
  ])
  const ctrlA = readyEvtA.control
  const ctrlB = readyEvtB.control

  assert.equal(ctrlA.appId, 'picacomic')
  assert.equal(ctrlA.serverId, 'fw-control')
  assert.equal(ctrlA.protocolVersion, 1)
  assert.equal(ctrlB.appId, 'picacomic')
  assert.notEqual(ctrlA.url, ctrlB.url, '双实例控制服务端口不可碰撞')
  assert.notEqual(ctrlA.token, ctrlB.token, '双实例控制令牌不可碰撞')

  // Auth & protocol checks (missing token, cross-instance token, unknown action, capabilities, shortcuts).
  assert.equal((await postControl(ctrlA.url, null, { action: 'describeCapabilities' })).status, 401)
  assert.equal((await postControl(ctrlA.url, ctrlB.token, { action: 'describeCapabilities' })).status, 401)
  assert.equal((await postControl(ctrlA.url, ctrlA.token, { action: 'unknownAction' })).status, 400)
  const capsA = await postControl(ctrlA.url, ctrlA.token, { action: 'describeCapabilities' })
  assert.equal(capsA.status, 200)
  assert.equal(capsA.body?.ok, true)
  const shortcutsB = await postControl(ctrlB.url, ctrlB.token, { action: 'describeHostShortcuts' })
  assert.equal(shortcutsB.status, 200)
  assert.equal(shortcutsB.body?.ok, true)

  // Isolation paths & poisoned WEBVIEW2_USER_DATA_FOLDER checks.
  for (const [label, isoDir, copyDir, poisonDir] of [
    ['alpha', dirA, appCopyA, poisonA],
    ['beta', dirB, appCopyB, poisonB],
  ]) {
    assert.ok((await fs.stat(path.join(isoDir, 'user-data'))).isDirectory(), `${label} 缺少 user-data/`)
    assert.ok((await fs.stat(path.join(isoDir, 'webview2'))).isDirectory(), `${label} 缺少 webview2/`)
    assert.ok((await fs.stat(path.join(isoDir, 'single-instance.json'))).isFile(), `${label} 缺少 single-instance.json`)
    assert.equal(await pathExists(poisonDir), false, `${label} 毒化 WEBVIEW2_USER_DATA_FOLDER 不得被创建`)
    assert.equal(await pathExists(path.join(copyDir, 'user-data')), false, `${label} 不得污染本体同级 user-data/`)
  }

  // Control show -> hide emits fw-app-window-bounds; toggle works on beta.
  assert.equal((await postControl(ctrlA.url, ctrlA.token, { action: 'show' })).status, 200)
  assert.equal((await postControl(ctrlA.url, ctrlA.token, { action: 'hide' })).status, 200)
  const boundsEvt = await procA.waitForEvent(
    e => e?.type === 'fw-app-window-bounds' && e.windowBounds?.width >= 320,
    'alpha fw-app-window-bounds',
    BOUNDS_EVENT_WAIT_MS,
  )
  assert.ok(boundsEvt.windowBounds.height >= 220)
  assert.equal((await postControl(ctrlB.url, ctrlB.token, { action: 'toggle' })).status, 200)
  assert.equal((await postControl(ctrlB.url, ctrlB.token, { action: 'toggle' })).status, 200)

  // Real single-instance forwarding: second process with alpha's instance/dataDir exits 0 and keeps alpha alive.
  const forwarder = spawnTrackedApp(
    path.join(appCopyA, APP_EXE_NAME),
    ['--fw-launched', '--fw-action', 'hide', '--fw-mode', 'default', '--instance', 'iso-alpha', '--data-dir', dirA],
    { cwd: appCopyA, env: sentinelA.env, activePids },
  )
  const fwdExit = await forwarder.waitExit(SHUTDOWN_EXIT_WAIT_MS)
  assert.equal(fwdExit, 0, `单实例二次转发进程应退出 0，实际=${fwdExit}`)
  assert.equal((await postControl(ctrlA.url, ctrlA.token, { action: 'describeCapabilities' })).status, 200)
  log(`PASS dual-concurrent-and-forwarding | alpha=${ctrlA.url} beta=${ctrlB.url}`)

  // Graceful close returns HTTP 200 BEFORE teardown, exits 0, and cleans single-instance.json.
  const [closeA, closeB] = await Promise.all([
    postControl(ctrlA.url, ctrlA.token, { action: 'close' }),
    postControl(ctrlB.url, ctrlB.token, { action: 'close' }),
  ])
  assert.equal(closeA.status, 200)
  assert.equal(closeA.body?.ok, true)
  assert.equal(closeB.status, 200)
  assert.equal(closeB.body?.ok, true)

  const [exitA, exitB] = await Promise.all([procA.waitExit(), procB.waitExit()])
  assert.equal(exitA, 0, `alpha 优雅退出码应为 0，实际=${exitA}`)
  assert.equal(exitB, 0, `beta 优雅退出码应为 0，实际=${exitB}`)
  assert.equal(await pathExists(path.join(dirA, 'single-instance.json')), false, 'alpha 退出后应删除 single-instance.json')
  assert.equal(await pathExists(path.join(dirB, 'single-instance.json')), false, 'beta 退出后应删除 single-instance.json')
  await assertSentinelEmpty(sentinelA.dirs, 'alpha')
  await assertSentinelEmpty(sentinelB.dirs, 'beta')
  log('PASS graceful-close-and-sentinel-clean')
}

async function verifyPrecedence(sourceAppDir, workDir, activePids) {
  const appCopy = path.join(workDir, 'app-prec')
  await copyAppDirClean(sourceAppDir, appCopy)
  const exePath = path.join(appCopy, APP_EXE_NAME)
  const fileDir = path.join(workDir, 'prec-from-file')
  const envDir = path.join(workDir, 'prec-from-env')
  const envUnusedDir = path.join(workDir, 'prec-env-unused')
  const cliDir = path.join(workDir, 'prec-from-cli')

  await fs.writeFile(
    path.join(appCopy, 'launch.local.json'),
    `${JSON.stringify({ instance: 'from-file', dataDir: fileDir }, null, 2)}\n`,
    'utf8',
  )

  const sentinel = await createSentinelEnv(workDir, 'prec')

  // Env > launch.local.json
  const procEnv = spawnTrackedApp(
    exePath,
    ['--fw-launched', '--fw-action', 'hide', '--fw-mode', 'default'],
    {
      cwd: appCopy,
      env: { ...sentinel.env, PICACOMIC_INSTANCE: 'from-env', PICACOMIC_DATA_DIR: envDir },
      activePids,
    },
  )
  const envReady = await procEnv.waitForEvent(e => e?.type === 'fw-app-control-ready', 'env-over-file ready')
  assert.ok(await pathExists(path.join(envDir, 'user-data')), 'Env dataDir 未生效')
  assert.equal(await pathExists(fileDir), false, '被 Env 覆盖的 launch.local.json 目录不得被创建')
  assert.equal((await postControl(envReady.control.url, envReady.control.token, { action: 'close' })).status, 200)
  assert.equal(await procEnv.waitExit(), 0)

  // CLI > Env > launch.local.json
  const procCli = spawnTrackedApp(
    exePath,
    ['--fw-launched', '--fw-action', 'hide', '--fw-mode', 'default', '--instance', 'from-cli', '--data-dir', cliDir],
    {
      cwd: appCopy,
      env: { ...sentinel.env, PICACOMIC_INSTANCE: 'from-env', PICACOMIC_DATA_DIR: envUnusedDir },
      activePids,
    },
  )
  const cliReady = await procCli.waitForEvent(e => e?.type === 'fw-app-control-ready', 'cli-over-env ready')
  assert.ok(await pathExists(path.join(cliDir, 'user-data')), 'CLI dataDir 未生效')
  assert.equal(await pathExists(envUnusedDir), false, '被 CLI 覆盖的 Env 目录不得被创建')
  assert.equal(await pathExists(fileDir), false, '被 CLI 覆盖的 launch.local.json 目录不得被创建')
  assert.equal((await postControl(cliReady.control.url, cliReady.control.token, { action: 'close' })).status, 200)
  assert.equal(await procCli.waitExit(), 0)

  await assertSentinelEmpty(sentinel.dirs, 'precedence')
  log('PASS precedence | CLI > Env > launch.local.json')
}

async function main(argv) {
  const options = parseArgs(argv)
  if (options.help) {
    process.stdout.write(HELP_TEXT)
    return 0
  }
  if (!IS_WINDOWS) {
    log('SKIP: 当前非 Windows 宿主，跳过 Windows 实机隔离自检')
    return 0
  }

  const sourceAppDir = await resolveAppDir(options)
  const workDir = await fs.mkdtemp(path.join(os.tmpdir(), 'pica-fw-iso-'))
  const activePids = new Set()
  try {
    await verifyInvalidOverrides(sourceAppDir, workDir, activePids)
    await verifyDualInstancesAndForwarding(sourceAppDir, workDir, activePids)
    await verifyPrecedence(sourceAppDir, workDir, activePids)
    log(`ALL PASS | sourceAppDir=${sourceAppDir}`)
    return 0
  } finally {
    for (const pid of activePids) {
      killProcessTree(pid)
    }
    await fs.rm(workDir, { recursive: true, force: true }).catch(() => {})
  }
}

const isDirectRun =
  process.argv[1] !== undefined &&
  pathToFileURL(path.resolve(process.argv[1])).href === import.meta.url

if (isDirectRun) {
  main(process.argv.slice(2))
    .then(code => {
      process.exitCode = code
    })
    .catch(error => {
      process.stderr.write(`[verify-app-isolation] FAIL: ${error.message}\n`)
      process.exitCode = 1
    })
}
