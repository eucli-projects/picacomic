import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import fs from 'node:fs'
import fsp from 'node:fs/promises'
import net from 'node:net'
import path from 'node:path'
import process from 'node:process'
import { setTimeout as delay } from 'node:timers/promises'

const IS_WINDOWS = process.platform === 'win32'
const POWERSHELL_PROBE_TIMEOUT_MS = 15_000
const POWERSHELL_RUN_TIMEOUT_MS = 30_000
const PORT_PROBE_TIMEOUT_MS = 1_000
const PORT_CLOSE_WAIT_MS = 12_000
const PORT_CLOSE_INTERVAL_MS = 150
const PROCESS_EXIT_POLL_TIMEOUT_MS = 12_000
const PROCESS_EXIT_POLL_INTERVAL_MS = 200
const MIN_VALID_WINDOW_WIDTH = 320
const MIN_VALID_WINDOW_HEIGHT = 220
const HIDDEN_COORD_THRESHOLD = -9000

const NON_UI_WINDOW_CLASSES = new Set([
  'Tao Thread Event Target',
  'UAC Input Indicator',
  'UAC_InputIndicatorOverlayWnd',
  'IME',
  'MSCTFIME UI',
])

export const DEFAULT_FORBIDDEN_REPO_ENTRIES = Object.freeze([
  'user-data',
  'webview2',
  'window-bounds.json',
  'single-instance.json',
])

let cachedPowerShell = null

function resolvePowerShell() {
  const explicit = process.env.FAST_WINDOW_POWERSHELL
  if (explicit && fs.existsSync(explicit)) return explicit
  for (const candidate of ['pwsh.exe', 'pwsh', 'powershell.exe', 'powershell']) {
    const probe = spawnSync(
      candidate,
      ['-NoProfile', '-NonInteractive', '-Command', '$PSVersionTable.PSVersion.Major'],
      {
        encoding: 'utf8',
        windowsHide: true,
        timeout: POWERSHELL_PROBE_TIMEOUT_MS,
        env: process.env,
      },
    )
    if (!probe.error && probe.status === 0) return candidate
  }
  return ''
}

function powerShellPath() {
  if (cachedPowerShell === null) cachedPowerShell = resolvePowerShell()
  return cachedPowerShell
}

/**
 * Run Windows PowerShell strictly under the verifier's clean process.env
 * (never under a redirected sentinel HOME/APPDATA/LOCALAPPDATA env).
 */
export function runCleanPowerShell(script, { timeoutMs = POWERSHELL_RUN_TIMEOUT_MS } = {}) {
  const executable = powerShellPath()
  if (!executable) {
    throw new Error('未找到可用的 PowerShell，无法执行 Windows 进程/窗口探针')
  }
  const preamble = [
    '$ErrorActionPreference = "Stop"',
    '[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)',
    '$OutputEncoding = [System.Text.UTF8Encoding]::new($false)',
  ].join('\n')
  const encoded = Buffer.from(`${preamble}\n${script}`, 'utf16le').toString('base64')
  const result = spawnSync(
    executable,
    ['-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass', '-EncodedCommand', encoded],
    {
      encoding: 'utf8',
      windowsHide: true,
      timeout: timeoutMs,
      maxBuffer: 32 * 1024 * 1024,
      env: process.env,
    },
  )
  if (result.error) throw new Error(`PowerShell 执行失败: ${result.error.message}`)
  if (result.status !== 0) {
    throw new Error(`PowerShell 退出码 ${result.status}: ${String(result.stderr || '').trim()}`)
  }
  return String(result.stdout || '').trim()
}

function parseJsonArray(text) {
  if (!text) return []
  const parsed = JSON.parse(text)
  return Array.isArray(parsed) ? parsed : [parsed]
}

export function normalizeRelSlash(raw) {
  return String(raw || '')
    .replaceAll('\\', '/')
    .replace(/^\/+|\/+$/g, '')
}

/**
 * Capture a recursive snapshot of all files and directories under rootDir.
 * Returns a Map<relPath, { kind: 'dir' | 'file', size: number, mtimeMs: number }>.
 */
export function captureDirSnapshot(rootDir) {
  const snapshot = new Map()
  if (!fs.existsSync(rootDir)) return snapshot
  const walk = (currentDir, prefix) => {
    const entries = fs
      .readdirSync(currentDir, { withFileTypes: true })
      .sort((a, b) => a.name.localeCompare(b.name))
    for (const entry of entries) {
      const rel = prefix ? `${prefix}/${entry.name}` : entry.name
      const full = path.join(currentDir, entry.name)
      if (entry.isDirectory()) {
        snapshot.set(rel, { kind: 'dir', size: 0, mtimeMs: 0 })
        walk(full, rel)
      } else {
        const st = fs.lstatSync(full)
        snapshot.set(rel, { kind: 'file', size: st.size, mtimeMs: Math.trunc(st.mtimeMs) })
      }
    }
  }
  walk(rootDir, '')
  return snapshot
}

/**
 * Diff two directory snapshots captured via captureDirSnapshot.
 * Narrowly-scoped `allowedEmptyDirs` ONLY exempts empty directories matching exact normalized paths;
 * any file or non-allowlisted directory is always reported as a leak/mutation.
 */
export function diffDirSnapshots(before, after, { allowedEmptyDirs = [] } = {}) {
  const allowedDirSet = new Set(allowedEmptyDirs.map(p => normalizeRelSlash(p).toLowerCase()))
  const changes = []

  for (const [rel, afterEntry] of after.entries()) {
    const beforeEntry = before.get(rel)
    if (!beforeEntry) {
      if (afterEntry.kind === 'dir' && allowedDirSet.has(rel.toLowerCase())) {
        continue
      }
      changes.push({ type: 'added', path: rel, kind: afterEntry.kind })
      continue
    }
    if (
      beforeEntry.kind !== afterEntry.kind ||
      beforeEntry.size !== afterEntry.size ||
      beforeEntry.mtimeMs !== afterEntry.mtimeMs
    ) {
      changes.push({ type: 'modified', path: rel, kind: afterEntry.kind })
    }
  }

  for (const [rel, beforeEntry] of before.entries()) {
    if (!after.has(rel)) {
      changes.push({ type: 'removed', path: rel, kind: beforeEntry.kind })
    }
  }
  return changes
}

/**
 * Recursively scan sentinel environment directories (including LOCALAPPDATA and APPDATA)
 * without blind-ignoring any root key.
 */
export function findSentinelLeaks(dirs, { allowedEmptyDirsByKey = {} } = {}) {
  const leaks = []
  for (const [key, dir] of Object.entries(dirs)) {
    const allowedSet = new Set(
      (allowedEmptyDirsByKey[key] || []).map(p => normalizeRelSlash(p).toLowerCase()),
    )
    const snap = captureDirSnapshot(dir)
    for (const [rel, entry] of snap.entries()) {
      if (entry.kind === 'dir' && allowedSet.has(rel.toLowerCase())) {
        continue
      }
      leaks.push(`${key}/${rel}${entry.kind === 'dir' ? '/' : ''}`)
    }
  }
  return leaks
}

export function assertSentinelClean(dirs, label, { allowedEmptyDirsByKey = {} } = {}) {
  const leaks = findSentinelLeaks(dirs, { allowedEmptyDirsByKey })
  if (leaks.length > 0) {
    const preview = leaks.slice(0, 20).join('\n  - ')
    const suffix = leaks.length > 20 ? `\n  ... 及另外 ${leaks.length - 20} 项` : ''
    throw new Error(`${label} 越界写入哨兵目录（共 ${leaks.length} 项）：\n  - ${preview}${suffix}`)
  }
}

function safeDesktopIdSegment(desktopIdentifier) {
  return String(desktopIdentifier || '').replace(/[^A-Za-z0-9._-]/g, '_')
}

/**
 * Narrowly-scoped allowlist for Windows default portable mode (no --data-dir override),
 * where LaunchConfig.singleInstanceStatePath() creates and deletes single-instance.json under
 * %LOCALAPPDATA%\FastWindow\RegisteredApps\<safeDesktopId>\.
 * Only those three empty directories may remain after clean shutdown; zero files are permitted.
 */
export function defaultPortableLocalAppDataAllowedEmptyDirs(desktopIdentifier) {
  const safeId = safeDesktopIdSegment(desktopIdentifier)
  if (!safeId) return []
  return [
    'FastWindow',
    'FastWindow/RegisteredApps',
    `FastWindow/RegisteredApps/${safeId}`,
  ]
}

/**
 * Returns the exact single-instance.json path created under LOCALAPPDATA in Windows
 * non-override default portable mode, matching LaunchConfig.singleInstanceStatePath().
 */
export function defaultPortableSingleInstancePath(localAppDataDir, desktopIdentifier) {
  const safeId = safeDesktopIdSegment(desktopIdentifier)
  if (!safeId) throw new Error('desktopIdentifier 不能为空')
  return path.join(localAppDataDir, 'FastWindow', 'RegisteredApps', safeId, 'single-instance.json')
}

/**
 * Assert that a decoy directory injected via WEBVIEW2_USER_DATA_FOLDER received
 * ZERO files and ZERO subdirectories.
 */
export function assertPoisonedWebView2Clean(decoyDir, label = 'isolated-app') {
  if (!fs.existsSync(decoyDir)) return
  const snap = captureDirSnapshot(decoyDir)
  if (snap.size > 0) {
    const entries = [...snap.entries()]
      .slice(0, 20)
      .map(([rel, e]) => `${rel}${e.kind === 'dir' ? '/' : ''}`)
    throw new Error(
      `${label} 越界写入毒化 WEBVIEW2_USER_DATA_FOLDER (${decoyDir})，共 ${snap.size} 项: ${entries.join(', ')}`,
    )
  }
}

export function listProcesses() {
  if (!IS_WINDOWS) return []
  const script = [
    '$items = Get-CimInstance Win32_Process | Select-Object ProcessId, ParentProcessId, Name, ExecutablePath, CommandLine',
    'ConvertTo-Json -InputObject @($items) -Compress -Depth 3',
  ].join('\n')
  return parseJsonArray(runCleanPowerShell(script)).map(item => ({
    pid: Number(item.ProcessId),
    parentPid: Number(item.ParentProcessId),
    name: String(item.Name || ''),
    executablePath: String(item.ExecutablePath || ''),
    commandLine: String(item.CommandLine || ''),
  }))
}

export function processTree(rootPid, { processes = listProcesses() } = {}) {
  const byParent = new Map()
  for (const entry of processes) {
    if (!byParent.has(entry.parentPid)) byParent.set(entry.parentPid, [])
    byParent.get(entry.parentPid).push(entry)
  }
  const seen = new Set()
  const tree = []
  const queue = [Number(rootPid)]
  while (queue.length > 0) {
    const pid = queue.shift()
    if (seen.has(pid)) continue
    seen.add(pid)
    const entry = processes.find(item => item.pid === pid)
    if (!entry) continue
    tree.push(entry)
    for (const child of byParent.get(pid) || []) queue.push(child.pid)
  }
  return tree
}

export function processesMentioning(fragment, { processes = listProcesses() } = {}) {
  const needle = String(fragment || '').toLowerCase()
  if (!needle) return []
  return processes.filter(
    entry =>
      entry.executablePath.toLowerCase().includes(needle) ||
      entry.commandLine.toLowerCase().includes(needle),
  )
}

export function listVisibleTopLevelWindows() {
  if (!IS_WINDOWS) return []
  const script = String.raw`
Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
using System.Text;

public static class FwFlutterIsoWindowProbe
{
    public delegate bool EnumWindowsProc(IntPtr hWnd, IntPtr lParam);
    [DllImport("user32.dll")] public static extern bool EnumWindows(EnumWindowsProc lpEnumFunc, IntPtr lParam);
    [DllImport("user32.dll")] public static extern bool IsWindowVisible(IntPtr hWnd);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern int GetWindowText(IntPtr hWnd, StringBuilder lpString, int nMaxCount);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] public static extern int GetClassName(IntPtr hWnd, StringBuilder lpClassName, int nMaxCount);
    [DllImport("user32.dll")] public static extern uint GetWindowThreadProcessId(IntPtr hWnd, out uint lpdwProcessId);
}
'@
$items = New-Object System.Collections.ArrayList
$callback = [FwFlutterIsoWindowProbe+EnumWindowsProc]{
    param([IntPtr]$hWnd, [IntPtr]$lParam)
    if ([FwFlutterIsoWindowProbe]::IsWindowVisible($hWnd)) {
        $buffer = New-Object System.Text.StringBuilder 512
        [void][FwFlutterIsoWindowProbe]::GetWindowText($hWnd, $buffer, 512)
        $className = New-Object System.Text.StringBuilder 512
        [void][FwFlutterIsoWindowProbe]::GetClassName($hWnd, $className, 512)
        [uint32]$processId = 0
        [void][FwFlutterIsoWindowProbe]::GetWindowThreadProcessId($hWnd, [ref]$processId)
        [void]$items.Add([pscustomobject]@{
            handle = $hWnd.ToInt64()
            pid = $processId
            title = $buffer.ToString()
            className = $className.ToString()
        })
    }
    return $true
}
[void][FwFlutterIsoWindowProbe]::EnumWindows($callback, [IntPtr]::Zero)
ConvertTo-Json -InputObject @($items) -Compress -Depth 3
`
  return parseJsonArray(runCleanPowerShell(script)).map(item => ({
    handle: Number(item.handle),
    pid: Number(item.pid),
    title: String(item.title || ''),
    className: String(item.className || ''),
  }))
}

export function visibleHostWindowsForPids(pids, { windows = listVisibleTopLevelWindows() } = {}) {
  const wanted = new Set([...pids].map(Number).filter(n => Number.isInteger(n) && n > 0))
  return windows.filter(
    win => wanted.has(Number(win.pid)) && !NON_UI_WINDOW_CLASSES.has(String(win.className || '')),
  )
}

export function assertZeroVisibleWindows(pids, label = 'hidden-start', { listWindowsFn = listVisibleTopLevelWindows } = {}) {
  const visible = visibleHostWindowsForPids(pids, { windows: listWindowsFn() })
  if (visible.length > 0) {
    throw new Error(`${label} 静默隐藏启动期间检测到可见顶层窗口（预期 0，实际 ${visible.length}）: ${JSON.stringify(visible)}`)
  }
}

export function extractPortFromEndpoint(endpoint) {
  const raw = String(endpoint || '').trim()
  if (!raw) return 0
  if (/^https?:\/\//i.test(raw)) {
    const port = Number(new URL(raw).port)
    return Number.isInteger(port) && port > 0 ? port : 0
  }
  const idx = raw.lastIndexOf(':')
  if (idx < 0) return 0
  const port = Number(raw.slice(idx + 1))
  return Number.isInteger(port) && port > 0 ? port : 0
}

export function isPortListening(port, { host = '127.0.0.1', timeoutMs = PORT_PROBE_TIMEOUT_MS } = {}) {
  return new Promise(resolve => {
    const socket = net.createConnection({ host, port })
    let settled = false
    const settle = listening => {
      if (settled) return
      settled = true
      socket.destroy()
      resolve(listening)
    }
    socket.setTimeout(timeoutMs)
    socket.once('connect', () => settle(true))
    socket.once('timeout', () => settle(false))
    socket.once('error', () => settle(false))
  })
}

export async function waitForPortClosed(
  port,
  { host = '127.0.0.1', timeoutMs = PORT_CLOSE_WAIT_MS, intervalMs = PORT_CLOSE_INTERVAL_MS } = {},
) {
  const deadline = Date.now() + timeoutMs
  while (Date.now() < deadline) {
    if (!(await isPortListening(port, { host }))) return true
    await delay(intervalMs)
  }
  return !(await isPortListening(port, { host }))
}

export async function assertPortsClosed(
  ports,
  { label = 'shutdown', host = '127.0.0.1', timeoutMs = PORT_CLOSE_WAIT_MS, intervalMs = PORT_CLOSE_INTERVAL_MS } = {},
) {
  const uniquePorts = [...new Set([...ports].map(Number).filter(p => Number.isInteger(p) && p > 0))]
  const stillOpen = []
  for (const port of uniquePorts) {
    const closed = await waitForPortClosed(port, { host, timeoutMs, intervalMs })
    if (!closed) stillOpen.push(port)
  }
  if (stillOpen.length > 0) {
    throw new Error(`${label} 退出后控制端口仍处于监听状态: ${stillOpen.join(', ')}`)
  }
}

export async function assertNoLeftoverProcesses(
  { pids = [], workDirFragment = '' } = {},
  {
    label = 'shutdown',
    listProcessesFn = listProcesses,
    timeoutMs = PROCESS_EXIT_POLL_TIMEOUT_MS,
    intervalMs = PROCESS_EXIT_POLL_INTERVAL_MS,
  } = {},
) {
  const targetPids = new Set([...pids].map(Number).filter(n => Number.isInteger(n) && n > 0))
  const deadline = Date.now() + timeoutMs
  let remaining = []

  for (;;) {
    const snapshot = listProcessesFn()
    const matched = []
    const seen = new Set()

    for (const rootPid of targetPids) {
      for (const proc of processTree(rootPid, { processes: snapshot })) {
        if (!seen.has(proc.pid)) {
          seen.add(proc.pid)
          matched.push(proc)
        }
      }
    }
    if (workDirFragment) {
      for (const proc of processesMentioning(workDirFragment, { processes: snapshot })) {
        if (!seen.has(proc.pid)) {
          seen.add(proc.pid)
          matched.push(proc)
        }
      }
    }

    remaining = matched
    if (remaining.length === 0 || Date.now() >= deadline) break
    await delay(intervalMs)
  }

  if (remaining.length > 0) {
    throw new Error(
      `${label} 停机后仍存在 ${remaining.length} 个残留进程: ${JSON.stringify(
        remaining.map(p => ({ pid: p.pid, parentPid: p.parentPid, name: p.name })),
      )}`,
    )
  }
}

export function captureGitStatus(repoRoot) {
  const result = spawnSync('git', ['status', '--porcelain=v1'], {
    cwd: repoRoot,
    encoding: 'utf8',
    windowsHide: true,
  })
  if (result.error) throw new Error(`执行 git status 失败: ${result.error.message}`)
  if (result.status !== 0) {
    throw new Error(`git status 退出码 ${result.status}: ${String(result.stderr || '').trim()}`)
  }
  return String(result.stdout || '')
}

export function captureWorkspaceSnapshot(repoRoot, { forbiddenEntries = DEFAULT_FORBIDDEN_REPO_ENTRIES } = {}) {
  const absRoot = path.resolve(repoRoot)
  const entrySnapshots = {}
  for (const rel of forbiddenEntries) {
    const full = path.join(absRoot, rel)
    if (!fs.existsSync(full)) {
      entrySnapshots[rel] = null
      continue
    }
    const st = fs.lstatSync(full)
    if (st.isDirectory()) {
      entrySnapshots[rel] = [...captureDirSnapshot(full).entries()]
        .map(([k, v]) => `${k}:${v.kind}:${v.size}:${v.mtimeMs}`)
        .join('\n')
    } else {
      entrySnapshots[rel] = `file:${st.size}:${Math.trunc(st.mtimeMs)}`
    }
  }
  return {
    repoRoot: absRoot,
    gitStatus: captureGitStatus(absRoot),
    forbiddenEntries: [...forbiddenEntries],
    entrySnapshots,
  }
}

export function assertGitWorkspaceClean(before, repoRoot = before.repoRoot, label = 'verify-app-isolation') {
  const absRoot = path.resolve(repoRoot)
  const afterGit = captureGitStatus(absRoot)
  if (before.gitStatus !== afterGit) {
    throw new Error(
      `${label} 后源码工作区被污染（git status 变化）：\n--- 运行前 ---\n${before.gitStatus || '(clean)'}\n--- 运行后 ---\n${afterGit || '(clean)'}`,
    )
  }
  for (const rel of before.forbiddenEntries || []) {
    const full = path.join(absRoot, rel)
    let afterSnap = null
    if (fs.existsSync(full)) {
      const st = fs.lstatSync(full)
      afterSnap = st.isDirectory()
        ? [...captureDirSnapshot(full).entries()]
            .map(([k, v]) => `${k}:${v.kind}:${v.size}:${v.mtimeMs}`)
            .join('\n')
        : `file:${st.size}:${Math.trunc(st.mtimeMs)}`
    }
    if (before.entrySnapshots[rel] !== afterSnap) {
      throw new Error(`${label} 后源码仓库运行期条目发生变化: ${rel}`)
    }
  }
}

export function validatePersistedBounds(bounds, label = 'window-bounds.json') {
  assert.ok(bounds && typeof bounds === 'object', `${label} 必须是 JSON 对象`)
  for (const field of ['x', 'y', 'width', 'height']) {
    assert.equal(typeof bounds[field], 'number', `${label}.${field} 必须是数字`)
    assert.ok(Number.isInteger(bounds[field]), `${label}.${field} 必须是整数`)
  }
  assert.ok(
    bounds.x > HIDDEN_COORD_THRESHOLD && bounds.y > HIDDEN_COORD_THRESHOLD,
    `${label} 不得保存屏外坐标: x=${bounds.x}, y=${bounds.y}`,
  )
  assert.ok(
    bounds.width >= MIN_VALID_WINDOW_WIDTH && bounds.height >= MIN_VALID_WINDOW_HEIGHT,
    `${label} 尺寸低于合法下限: ${bounds.width}x${bounds.height}`,
  )
  if (bounds.maximized !== undefined) {
    assert.equal(typeof bounds.maximized, 'boolean', `${label}.maximized 必须是布尔值`)
  }
  return bounds
}

/**
 * Verify that the running Flutter app ITSELF created valid runtime state inside dataDir
 * (no pre-seeded dummy keys!) and cleanly tore down single-instance.json on exit.
 */
export async function verifyRealPersistedStateAfterRun(dataDir, { label = 'run1' } = {}) {
  const userDataDir = path.join(dataDir, 'user-data')
  const boundsPath = path.join(dataDir, 'window-bounds.json')
  const singleInstancePath = path.join(dataDir, 'single-instance.json')
  const prefsPath = path.join(userDataDir, 'shared_preferences.json')

  const userDataStat = await fsp.stat(userDataDir).catch(() => null)
  assert.ok(userDataStat?.isDirectory(), `${label} 应用自身未创建 user-data/ 目录: ${userDataDir}`)

  const singleExists = fs.existsSync(singleInstancePath)
  assert.equal(singleExists, false, `${label} 优雅退出后未清理 single-instance.json`)

  const rawBounds = await fsp.readFile(boundsPath, 'utf8').catch(() => null)
  assert.ok(rawBounds !== null, `${label} 应用自身未落盘真实窗口状态 window-bounds.json: ${boundsPath}`)
  const bounds = validatePersistedBounds(JSON.parse(rawBounds), `${label} window-bounds.json`)

  let prefs = null
  if (fs.existsSync(prefsPath)) {
    const rawPrefs = await fsp.readFile(prefsPath, 'utf8')
    const parsed = JSON.parse(rawPrefs)
    assert.ok(parsed && typeof parsed === 'object' && !Array.isArray(parsed), `${label} shared_preferences.json 非法`)
    prefs = parsed
  }

  return { bounds, prefs }
}

/**
 * Verify that restarting the app against the same dataDir cleanly reloads and preserves
 * the real app-written window bounds without corruption or off-screen drift.
 */
export async function verifyRealStatePreservedAcrossRestart(
  dataDir,
  run1State,
  run2BoundsEvent,
  { label = 'restart' } = {},
) {
  const run2State = await verifyRealPersistedStateAfterRun(dataDir, { label })
  if (run2BoundsEvent) {
    validatePersistedBounds(run2BoundsEvent, `${label} fw-app-window-bounds`)
  }
  assert.deepEqual(
    {
      x: run2State.bounds.x,
      y: run2State.bounds.y,
      width: run2State.bounds.width,
      height: run2State.bounds.height,
    },
    {
      x: run1State.bounds.x,
      y: run1State.bounds.y,
      width: run1State.bounds.width,
      height: run1State.bounds.height,
    },
    `${label} 重启后应用真实持久化窗口几何发生漂移: before=${JSON.stringify(run1State.bounds)} after=${JSON.stringify(run2State.bounds)}`,
  )
  return run2State
}
