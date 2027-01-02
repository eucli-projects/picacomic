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
import {
  assertGitWorkspaceClean,
  assertNoLeftoverProcesses,
  assertPoisonedWebView2Clean,
  assertPortsClosed,
  assertSentinelClean,
  assertZeroVisibleWindows,
  captureDirSnapshot,
  captureWorkspaceSnapshot,
  defaultPortableLocalAppDataAllowedEmptyDirs,
  defaultPortableSingleInstancePath,
  diffDirSnapshots,
  extractPortFromEndpoint,
  findSentinelLeaks,
  isPortListening,
  listProcesses,
  listVisibleTopLevelWindows,
  processTree,
  processesMentioning,
  validatePersistedBounds,
  verifyRealPersistedStateAfterRun,
  verifyRealStatePreservedAcrossRestart,
  visibleHostWindowsForPids,
  waitForPortClosed,
} from './guards.mjs'

export {
  assertGitWorkspaceClean,
  assertNoLeftoverProcesses,
  assertPoisonedWebView2Clean,
  assertPortsClosed,
  assertSentinelClean,
  assertZeroVisibleWindows,
  captureDirSnapshot,
  captureWorkspaceSnapshot,
  defaultPortableLocalAppDataAllowedEmptyDirs,
  defaultPortableSingleInstancePath,
  diffDirSnapshots,
  extractPortFromEndpoint,
  findSentinelLeaks,
  isPortListening,
  listProcesses,
  listVisibleTopLevelWindows,
  processTree,
  processesMentioning,
  validatePersistedBounds,
  verifyRealPersistedStateAfterRun,
  verifyRealStatePreservedAcrossRestart,
  visibleHostWindowsForPids,
  waitForPortClosed,
}

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url))
const REPO_ROOT = path.resolve(SCRIPT_DIR, '..', '..', '..')
const IS_WINDOWS = process.platform === 'win32'
const APP_ID = 'picacomic'
const BASE_DESKTOP_ID = 'com.fastwindow.picacomic'
const APP_EXE_NAME = 'pica_comic.exe'
const ENV_INSTANCE = 'PICACOMIC_INSTANCE'
const ENV_DATA_DIR = 'PICACOMIC_DATA_DIR'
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
  const poisonedWebView2Dir = path.join(sentinelRoot, 'poison-webview2')
  for (const dir of [...Object.values(dirs), poisonedWebView2Dir]) {
    await fs.mkdir(dir, { recursive: true })
  }
  const env = {
    ...process.env,
    ...dirs,
    WEBVIEW2_USER_DATA_FOLDER: poisonedWebView2Dir,
    ...extraEnv,
  }
  return { sentinelRoot, dirs, poisonedWebView2Dir, env }
}

function collectLivePids(rootPids) {
  const all = new Set()
  const snapshot = IS_WINDOWS ? listProcesses() : []
  for (const rootPid of rootPids) {
    if (!Number.isInteger(rootPid) || rootPid <= 0) continue
    all.add(rootPid)
    for (const proc of processTree(rootPid, { processes: snapshot })) {
      all.add(proc.pid)
    }
  }
  return [...all]
}

async function readSingleInstancePort(statePath) {
  if (!(await pathExists(statePath))) return 0
  const state = JSON.parse(await fs.readFile(statePath, 'utf8'))
  return extractPortFromEndpoint(state?.addr)
}

export function postControl(url, token, body) {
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
          if (!text) {
            resolve({ status: res.statusCode, body: null })
            return
          }
          try {
            resolve({ status: res.statusCode, body: JSON.parse(text) })
          } catch (error) {
            reject(new Error(`控制响应非合法 JSON (status=${res.statusCode}): ${error.message}; body=${text}`))
          }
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

export function spawnTrackedApp(exePath, args, { cwd, env, activePids }) {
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
  let closed = false
  let closeCode = null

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
  child.once('close', code => {
    if (stdoutBuf.trim()) {
      const parsed = parseStdoutJsonLine(stdoutBuf)
      if (parsed) {
        events.push(parsed)
        for (const fn of [...listeners]) fn(parsed)
      }
      stdoutBuf = ''
    }
    closed = true
    closeCode = code
  })

  return {
    child,
    events,
    stderrText: () => stderrChunks.join(''),
    waitForEvent(predicate, label, timeoutMs = STARTUP_READY_WAIT_MS) {
      const existing = events.find(predicate)
      if (existing) return Promise.resolve(existing)
      if (closed) {
        return Promise.reject(new Error(`等待 ${label} 前进程已退出 (code=${closeCode})；stderr=${stderrChunks.join('')}`))
      }
      return new Promise((resolve, reject) => {
        const timer = setTimeout(() => {
          cleanup()
          reject(new Error(`等待 ${label} 超时；stderr=${stderrChunks.join('')}`))
        }, timeoutMs)
        const onClose = code => {
          cleanup()
          const matchedAfterClose = events.find(predicate)
          if (matchedAfterClose) {
            resolve(matchedAfterClose)
            return
          }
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
          child.off('close', onClose)
          listeners.delete(onEvent)
        }
        listeners.add(onEvent)
        child.once('close', onClose)
      })
    },
    waitExit(timeoutMs = SHUTDOWN_EXIT_WAIT_MS) {
      if (closed) return Promise.resolve(closeCode)
      return new Promise((resolve, reject) => {
        const timer = setTimeout(() => {
          killProcessTree(child.pid)
          reject(new Error(`等待进程退出超时 (${timeoutMs}ms)`))
        }, timeoutMs)
        child.once('close', code => {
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
    { label: 'invalid-env-data-dir', args: [], env: { ...sentinel.env, [ENV_DATA_DIR]: 'relative/env-path' } },
    { label: 'invalid-env-instance', args: [], env: { ...sentinel.env, [ENV_INSTANCE]: '../bad-env' } },
  ]

  for (const tc of cases) {
    const proc = spawnTrackedApp(exePath, tc.args, { cwd: appCopy, env: tc.env, activePids })
    const code = await proc.waitExit(INVALID_EXIT_WAIT_MS)
    assert.notEqual(code, 0, `${tc.label} 必须快速失败退出非零码`)
    assert.match(proc.stderrText(), /启动配置非法/, `${tc.label} stderr 缺少非法配置诊断: ${proc.stderrText()}`)
    assert.equal(await pathExists(path.join(appCopy, 'user-data')), false, `${tc.label} 拒绝启动前不得创建默认 user-data/`)
    assert.equal(await pathExists(path.join(appCopy, 'webview2')), false, `${tc.label} 拒绝启动前不得创建默认 webview2/`)
  }

  for (const [label, payload] of [
    ['unknown-key launch.local.json', '{"unknownField": 1}\n'],
    ['corrupt launch.local.json', '{broken-json\n'],
  ]) {
    await fs.writeFile(path.join(appCopy, 'launch.local.json'), payload, 'utf8')
    const badFileProc = spawnTrackedApp(exePath, [], { cwd: appCopy, env: sentinel.env, activePids })
    const badFileCode = await badFileProc.waitExit(INVALID_EXIT_WAIT_MS)
    assert.notEqual(badFileCode, 0, `${label} 必须快速失败退出非零码`)
    assert.match(badFileProc.stderrText(), /启动配置非法/, `${label} 诊断缺失: ${badFileProc.stderrText()}`)
    assert.equal(await pathExists(path.join(appCopy, 'user-data')), false, `${label} 不得创建默认 user-data/`)
    assert.equal(await pathExists(path.join(appCopy, 'webview2')), false, `${label} 不得创建默认 webview2/`)
  }

  assertSentinelClean(sentinel.dirs, 'invalid-overrides')
  assertPoisonedWebView2Clean(sentinel.poisonedWebView2Dir, 'invalid-overrides')
  log('PASS invalid-overrides | CLI/Env/launch.local.json fast-fail & zero pollution')
}

async function verifyDualInstancesAndForwarding(sourceAppDir, workDir, activePids, trackedPorts) {
  const appCopyA = path.join(workDir, 'app-alpha')
  const appCopyB = path.join(workDir, 'app-beta')
  await copyAppDirClean(sourceAppDir, appCopyA)
  await copyAppDirClean(sourceAppDir, appCopyB)

  // Clean data directories: do NOT pre-write fake keys; assert the running app writes its own state!
  const dirA = path.join(workDir, 'iso-alpha')
  const dirB = path.join(workDir, 'iso-beta')
  const sentinelA = await createSentinelEnv(workDir, 'alpha')
  const sentinelB = await createSentinelEnv(workDir, 'beta')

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

  const [readyEvtA, readyEvtB, cmdsEvtA, cmdsEvtB] = await Promise.all([
    procA.waitForEvent(e => e?.type === 'fw-app-control-ready' && e.control?.url, 'alpha control-ready'),
    procB.waitForEvent(e => e?.type === 'fw-app-control-ready' && e.control?.url, 'beta control-ready'),
    procA.waitForEvent(e => e?.type === 'fw-app-commands' && Array.isArray(e.commands), 'alpha fw-app-commands'),
    procB.waitForEvent(e => e?.type === 'fw-app-commands' && Array.isArray(e.commands), 'beta fw-app-commands'),
  ])
  const ctrlA = readyEvtA.control
  const ctrlB = readyEvtB.control

  // Silent hidden start check: 0 visible top-level windows belonging to either hidden app instance!
  const hiddenPids = collectLivePids([procA.child.pid, procB.child.pid])
  assertZeroVisibleWindows(hiddenPids, 'dual-hidden-start')

  const ctrlPortA = extractPortFromEndpoint(ctrlA.url)
  const ctrlPortB = extractPortFromEndpoint(ctrlB.url)
  const siPortA = await readSingleInstancePort(path.join(dirA, 'single-instance.json'))
  const siPortB = await readSingleInstancePort(path.join(dirB, 'single-instance.json'))
  for (const port of [ctrlPortA, ctrlPortB, siPortA, siPortB]) {
    if (port > 0) trackedPorts.add(port)
  }

  assert.ok(
    procA.events.indexOf(readyEvtA) < procA.events.indexOf(cmdsEvtA),
    'fw-app-control-ready 必须严格先于 fw-app-commands',
  )
  assert.ok(
    procB.events.indexOf(readyEvtB) < procB.events.indexOf(cmdsEvtB),
    'beta fw-app-control-ready 必须严格先于 fw-app-commands',
  )
  assert.equal(ctrlA.appId, APP_ID)
  assert.equal(ctrlA.serverId, 'fw-control')
  assert.equal(ctrlA.protocolVersion, 1)
  assert.equal(ctrlB.appId, APP_ID)
  assert.notEqual(ctrlA.url, ctrlB.url, '双实例控制服务端口不可碰撞')
  assert.notEqual(ctrlA.token, ctrlB.token, '双实例控制令牌不可碰撞')

  // Auth & protocol checks.
  assert.equal((await postControl(ctrlA.url, null, { action: 'describeCapabilities' })).status, 401)
  assert.equal((await postControl(ctrlA.url, ctrlB.token, { action: 'describeCapabilities' })).status, 401)
  assert.equal((await postControl(ctrlA.url, ctrlA.token, { action: 'unknownAction' })).status, 400)

  const capsA = await postControl(ctrlA.url, ctrlA.token, { action: 'describeCapabilities' })
  assert.equal(capsA.status, 200)
  assert.equal(capsA.body?.ok, true)

  const shortcutsB = await postControl(ctrlB.url, ctrlB.token, { action: 'describeHostShortcuts' })
  assert.equal(shortcutsB.status, 200)
  assert.equal(shortcutsB.body?.ok, true)
  assert.ok(Array.isArray(shortcutsB.body?.hostShortcuts), 'describeHostShortcuts 须返回数组')

  for (const [label, isoDir, copyDir] of [
    ['alpha', dirA, appCopyA],
    ['beta', dirB, appCopyB],
  ]) {
    assert.ok((await fs.stat(path.join(isoDir, 'user-data'))).isDirectory(), `${label} 缺少 user-data/`)
    assert.ok((await fs.stat(path.join(isoDir, 'single-instance.json'))).isFile(), `${label} 缺少 single-instance.json`)
    assert.equal(await pathExists(path.join(isoDir, 'webview2')), false, `${label} WebView2 须统一收口于 user-data/webview2，不得残留旧同级 webview2/`)
    assert.equal(await pathExists(path.join(copyDir, 'user-data')), false, `${label} 不得污染本体同级 user-data/`)
    assert.equal(await pathExists(path.join(copyDir, 'webview2')), false, `${label} 不得污染本体同级 webview2/`)
  }

  // Control show -> hide persists real onscreen window bounds and emits fw-app-window-bounds.
  assert.equal((await postControl(ctrlA.url, ctrlA.token, { action: 'show' })).status, 200)
  assert.equal((await postControl(ctrlA.url, ctrlA.token, { action: 'hide' })).status, 200)
  const boundsEvt = await procA.waitForEvent(
    e => e?.type === 'fw-app-window-bounds' && e.windowBounds?.width >= 320,
    'alpha fw-app-window-bounds',
    BOUNDS_EVENT_WAIT_MS,
  )
  validatePersistedBounds(boundsEvt.windowBounds, 'alpha fw-app-window-bounds')
  assert.equal((await postControl(ctrlB.url, ctrlB.token, { action: 'toggle' })).status, 200)
  assert.equal((await postControl(ctrlB.url, ctrlB.token, { action: 'toggle' })).status, 200)

  // Real single-instance forwarding (forwarder emits zero ready events and exits 0).
  const forwarder = spawnTrackedApp(
    path.join(appCopyA, APP_EXE_NAME),
    ['--fw-launched', '--fw-action', 'hide', '--fw-mode', 'default', '--instance', 'iso-alpha', '--data-dir', dirA],
    { cwd: appCopyA, env: sentinelA.env, activePids },
  )
  const fwdExit = await forwarder.waitExit(SHUTDOWN_EXIT_WAIT_MS)
  assert.equal(fwdExit, 0, `单实例二次转发进程应退出 0，实际=${fwdExit}`)
  assert.equal(forwarder.events.length, 0, '二次转发进程不应自行启动控制服务')
  assert.equal((await postControl(ctrlA.url, ctrlA.token, { action: 'describeCapabilities' })).status, 200)
  log(`PASS dual-concurrent-and-forwarding | alpha=${ctrlA.url} beta=${ctrlB.url} visibleHidden=0`)

  // Graceful close returns HTTP 200 BEFORE teardown, exits 0, cleans single-instance.json, closes ports, leaves 0 processes.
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

  await assertPortsClosed([ctrlPortA, ctrlPortB, siPortA, siPortB], { label: 'dual-close' })
  await assertNoLeftoverProcesses({ pids: [procA.child.pid, procB.child.pid] }, { label: 'dual-close' })

  // Real persistence test: verify app ITSELF created user-data/ & valid window-bounds.json, and cleanly reloads across restart!
  const run1State = await verifyRealPersistedStateAfterRun(dirA, { label: 'alpha-run1' })
  await verifyRealPersistedStateAfterRun(dirB, { label: 'beta-run1' })

  const procARestart = spawnTrackedApp(
    path.join(appCopyA, APP_EXE_NAME),
    ['--fw-launched', '--fw-action', 'hide', '--fw-mode', 'default', '--instance', 'iso-alpha', '--data-dir', dirA],
    { cwd: appCopyA, env: sentinelA.env, activePids },
  )
  const restartReady = await procARestart.waitForEvent(e => e?.type === 'fw-app-control-ready', 'alpha restart ready')
  assertZeroVisibleWindows(collectLivePids([procARestart.child.pid]), 'alpha-restart-hidden')

  const restartCtrlPort = extractPortFromEndpoint(restartReady.control.url)
  const restartSiPort = await readSingleInstancePort(path.join(dirA, 'single-instance.json'))
  for (const port of [restartCtrlPort, restartSiPort]) {
    if (port > 0) trackedPorts.add(port)
  }

  assert.equal((await postControl(restartReady.control.url, restartReady.control.token, { action: 'show' })).status, 200)
  assert.equal((await postControl(restartReady.control.url, restartReady.control.token, { action: 'hide' })).status, 200)
  const restartBoundsEvt = await procARestart.waitForEvent(
    e => e?.type === 'fw-app-window-bounds' && e.windowBounds?.width >= 320,
    'alpha restart fw-app-window-bounds',
    BOUNDS_EVENT_WAIT_MS,
  )
  assert.equal((await postControl(restartReady.control.url, restartReady.control.token, { action: 'close' })).status, 200)
  assert.equal(await procARestart.waitExit(), 0)
  await assertPortsClosed([restartCtrlPort, restartSiPort], { label: 'alpha-restart-close' })
  await assertNoLeftoverProcesses({ pids: [procARestart.child.pid] }, { label: 'alpha-restart-close' })

  await verifyRealStatePreservedAcrossRestart(dirA, run1State, restartBoundsEvt.windowBounds, { label: 'alpha-restart' })

  assertSentinelClean(sentinelA.dirs, 'alpha')
  assertSentinelClean(sentinelB.dirs, 'beta')
  assertPoisonedWebView2Clean(sentinelA.poisonedWebView2Dir, 'alpha')
  assertPoisonedWebView2Clean(sentinelB.poisonedWebView2Dir, 'beta')
  log('PASS graceful-close-real-persistence-ports-closed-and-sentinel-clean')
}

async function verifyStandaloneAndDefaultPortable(sourceAppDir, workDir, activePids, trackedPorts) {
  // 1. Standalone mode exercises real Win32 installTray / removeTray, hidden start, and clean close.
  const standaloneCopy = path.join(workDir, 'app-standalone')
  await copyAppDirClean(sourceAppDir, standaloneCopy)
  const standaloneDir = path.join(workDir, 'iso-standalone')
  const sentinelSolo = await createSentinelEnv(workDir, 'standalone')

  const soloProc = spawnTrackedApp(
    path.join(standaloneCopy, APP_EXE_NAME),
    ['--fw-action', 'hide', '--instance', 'solo', '--data-dir', standaloneDir],
    { cwd: standaloneCopy, env: sentinelSolo.env, activePids },
  )
  const soloReady = await soloProc.waitForEvent(e => e?.type === 'fw-app-control-ready', 'standalone ready')
  assertZeroVisibleWindows(collectLivePids([soloProc.child.pid]), 'standalone-hidden')
  const soloPort = extractPortFromEndpoint(soloReady.control.url)
  const soloSiPort = await readSingleInstancePort(path.join(standaloneDir, 'single-instance.json'))
  if (soloPort > 0) trackedPorts.add(soloPort)
  if (soloSiPort > 0) trackedPorts.add(soloSiPort)

  assert.equal((await postControl(soloReady.control.url, soloReady.control.token, { action: 'close' })).status, 200)
  assert.equal(await soloProc.waitExit(), 0)
  await assertPortsClosed([soloPort, soloSiPort], { label: 'standalone-close' })
  await assertNoLeftoverProcesses({ pids: [soloProc.child.pid] }, { label: 'standalone-close' })
  assertSentinelClean(sentinelSolo.dirs, 'standalone')
  assertPoisonedWebView2Clean(sentinelSolo.poisonedWebView2Dir, 'standalone')

  // 2. Cold-start `--fw-action close` exits 0 without polluting dataDir.
  const closeOnlyDir = path.join(workDir, 'iso-close-only')
  const closeProc = spawnTrackedApp(
    path.join(standaloneCopy, APP_EXE_NAME),
    ['--fw-launched', '--fw-action', 'close', '--instance', 'close-only', '--data-dir', closeOnlyDir],
    { cwd: standaloneCopy, env: sentinelSolo.env, activePids },
  )
  assert.equal(await closeProc.waitExit(), 0)
  assert.equal(await pathExists(closeOnlyDir), false, '冷启动 close 不应创建隔离目录')

  // 3. Default flat portable layout (no --data-dir): user-data/ anchored to exeDir.
  // Do NOT blind-ignore LOCALAPPDATA; only allow the exact empty parent folders left by
  // LaunchConfig.singleInstanceStatePath() after single-instance.json cleanup.
  const defaultCopy = path.join(workDir, 'app-default-portable')
  await copyAppDirClean(sourceAppDir, defaultCopy)
  const sentinelDefault = await createSentinelEnv(workDir, 'default-portable')
  const defaultInstance = 'default-qa'
  const defaultDesktopId = `${BASE_DESKTOP_ID}.${defaultInstance}`
  const defProc = spawnTrackedApp(
    path.join(defaultCopy, APP_EXE_NAME),
    ['--fw-launched', '--fw-action', 'hide', '--fw-mode', 'default', '--instance', defaultInstance],
    { cwd: defaultCopy, env: sentinelDefault.env, activePids },
  )
  const defReady = await defProc.waitForEvent(e => e?.type === 'fw-app-control-ready', 'default-portable ready')
  assertZeroVisibleWindows(collectLivePids([defProc.child.pid]), 'default-portable-hidden')
  const defPort = extractPortFromEndpoint(defReady.control.url)
  const defaultSiPath = defaultPortableSingleInstancePath(sentinelDefault.dirs.LOCALAPPDATA, defaultDesktopId)
  const defSiPort = await readSingleInstancePort(defaultSiPath)
  if (defPort > 0) trackedPorts.add(defPort)
  if (defSiPort > 0) trackedPorts.add(defSiPort)
  assert.ok((await fs.stat(path.join(defaultCopy, 'user-data'))).isDirectory(), '默认模式须在本体同级创建 user-data/')

  assert.equal((await postControl(defReady.control.url, defReady.control.token, { action: 'close' })).status, 200)
  assert.equal(await defProc.waitExit(), 0)
  await assertPortsClosed([defPort, defSiPort], { label: 'default-portable-close' })
  await assertNoLeftoverProcesses({ pids: [defProc.child.pid] }, { label: 'default-portable-close' })

  assertSentinelClean(sentinelDefault.dirs, 'default-portable', {
    allowedEmptyDirsByKey: {
      LOCALAPPDATA: defaultPortableLocalAppDataAllowedEmptyDirs(defaultDesktopId),
    },
  })
  assertPoisonedWebView2Clean(sentinelDefault.poisonedWebView2Dir, 'default-portable')
  log('PASS standalone-tray-and-default-portable')
}

async function verifyPrecedence(sourceAppDir, workDir, activePids, trackedPorts) {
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

  // 1. Env > launch.local.json
  const procEnv = spawnTrackedApp(
    exePath,
    ['--fw-launched', '--fw-action', 'hide', '--fw-mode', 'default'],
    {
      cwd: appCopy,
      env: { ...sentinel.env, [ENV_INSTANCE]: 'from-env', [ENV_DATA_DIR]: envDir },
      activePids,
    },
  )
  const envReady = await procEnv.waitForEvent(e => e?.type === 'fw-app-control-ready', 'env-over-file ready')
  assertZeroVisibleWindows(collectLivePids([procEnv.child.pid]), 'prec-env-hidden')
  const envPort = extractPortFromEndpoint(envReady.control.url)
  const envSiPort = await readSingleInstancePort(path.join(envDir, 'single-instance.json'))
  if (envPort > 0) trackedPorts.add(envPort)
  if (envSiPort > 0) trackedPorts.add(envSiPort)
  assert.ok(await pathExists(path.join(envDir, 'user-data')), 'Env dataDir 未生效')
  assert.equal(await pathExists(fileDir), false, '被 Env 覆盖的 launch.local.json 目录不得被创建')
  const envState = JSON.parse(await fs.readFile(path.join(envDir, 'single-instance.json'), 'utf8'))
  assert.ok(envState.desktopIdentifier.endsWith('.from-env'), `Env instance 未生效: ${envState.desktopIdentifier}`)
  assert.equal((await postControl(envReady.control.url, envReady.control.token, { action: 'close' })).status, 200)
  assert.equal(await procEnv.waitExit(), 0)
  await assertPortsClosed([envPort, envSiPort], { label: 'prec-env-close' })

  // 2. CLI > Env > launch.local.json
  const procCli = spawnTrackedApp(
    exePath,
    ['--fw-launched', '--fw-action', 'hide', '--fw-mode', 'default', '--instance', 'from-cli', '--data-dir', cliDir],
    {
      cwd: appCopy,
      env: { ...sentinel.env, [ENV_INSTANCE]: 'from-env', [ENV_DATA_DIR]: envUnusedDir },
      activePids,
    },
  )
  const cliReady = await procCli.waitForEvent(e => e?.type === 'fw-app-control-ready', 'cli-over-env ready')
  assertZeroVisibleWindows(collectLivePids([procCli.child.pid]), 'prec-cli-hidden')
  const cliPort = extractPortFromEndpoint(cliReady.control.url)
  const cliSiPort = await readSingleInstancePort(path.join(cliDir, 'single-instance.json'))
  if (cliPort > 0) trackedPorts.add(cliPort)
  if (cliSiPort > 0) trackedPorts.add(cliSiPort)
  assert.ok(await pathExists(path.join(cliDir, 'user-data')), 'CLI dataDir 未生效')
  assert.equal(await pathExists(envUnusedDir), false, '被 CLI 覆盖的 Env 目录不得被创建')
  assert.equal(await pathExists(fileDir), false, '被 CLI 覆盖的 launch.local.json 目录不得被创建')
  const cliState = JSON.parse(await fs.readFile(path.join(cliDir, 'single-instance.json'), 'utf8'))
  assert.ok(cliState.desktopIdentifier.endsWith('.from-cli'), `CLI instance 未生效: ${cliState.desktopIdentifier}`)
  assert.equal((await postControl(cliReady.control.url, cliReady.control.token, { action: 'close' })).status, 200)
  assert.equal(await procCli.waitExit(), 0)
  await assertPortsClosed([cliPort, cliSiPort], { label: 'prec-cli-close' })

  // 3. launch.local.json-only tier (no CLI or Env overrides)
  const procFile = spawnTrackedApp(
    exePath,
    ['--fw-launched', '--fw-action', 'hide', '--fw-mode', 'default'],
    { cwd: appCopy, env: sentinel.env, activePids },
  )
  const fileReady = await procFile.waitForEvent(e => e?.type === 'fw-app-control-ready', 'launch-file-only ready')
  assertZeroVisibleWindows(collectLivePids([procFile.child.pid]), 'prec-file-hidden')
  const filePort = extractPortFromEndpoint(fileReady.control.url)
  const fileSiPort = await readSingleInstancePort(path.join(fileDir, 'single-instance.json'))
  if (filePort > 0) trackedPorts.add(filePort)
  if (fileSiPort > 0) trackedPorts.add(fileSiPort)
  assert.ok(await pathExists(path.join(fileDir, 'user-data')), 'launch.local.json dataDir 未生效')
  const fileState = JSON.parse(await fs.readFile(path.join(fileDir, 'single-instance.json'), 'utf8'))
  assert.ok(fileState.desktopIdentifier.endsWith('.from-file'), `launch.local.json instance 未生效: ${fileState.desktopIdentifier}`)
  assert.equal((await postControl(fileReady.control.url, fileReady.control.token, { action: 'close' })).status, 200)
  assert.equal(await procFile.waitExit(), 0)
  await assertPortsClosed([filePort, fileSiPort], { label: 'prec-file-close' })

  assertSentinelClean(sentinel.dirs, 'precedence')
  assertPoisonedWebView2Clean(sentinel.poisonedWebView2Dir, 'precedence')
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

  const workspaceBefore = captureWorkspaceSnapshot(REPO_ROOT)
  const sourceAppDir = await resolveAppDir(options)
  const workDir = await fs.mkdtemp(path.join(os.tmpdir(), 'pica-fw-iso-'))
  const activePids = new Set()
  const trackedPorts = new Set()
  try {
    await verifyInvalidOverrides(sourceAppDir, workDir, activePids)
    await verifyDualInstancesAndForwarding(sourceAppDir, workDir, activePids, trackedPorts)
    await verifyStandaloneAndDefaultPortable(sourceAppDir, workDir, activePids, trackedPorts)
    await verifyPrecedence(sourceAppDir, workDir, activePids, trackedPorts)

    await assertPortsClosed(trackedPorts, { label: 'verify-app-isolation-final' })
    await assertNoLeftoverProcesses({ workDirFragment: workDir }, { label: 'verify-app-isolation-final' })
    assertGitWorkspaceClean(workspaceBefore, REPO_ROOT, 'verify-app-isolation')

    log(`ALL PASS | sourceAppDir=${sourceAppDir} portsClosed=${trackedPorts.size} leftoverProcs=0 gitClean=true`)
    return 0
  } finally {
    for (const pid of activePids) {
      killProcessTree(pid)
    }
    try {
      await fs.rm(workDir, { recursive: true, force: true })
    } catch (error) {
      process.stderr.write(`[verify-app-isolation] WARN: 清理临时目录失败 (${workDir}): ${error.message}\n`)
    }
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
