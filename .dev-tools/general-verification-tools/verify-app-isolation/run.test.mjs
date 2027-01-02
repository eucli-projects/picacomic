import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import fs from 'node:fs/promises'
import http from 'node:http'
import net from 'node:net'
import os from 'node:os'
import path from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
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
  parseArgs,
  parseStdoutJsonLine,
  postControl,
  processTree,
  processesMentioning,
  spawnTrackedApp,
  verifyRealPersistedStateAfterRun,
  verifyRealStatePreservedAcrossRestart,
  visibleHostWindowsForPids,
} from './run.mjs'

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url))
const RUN_PATH = path.join(SCRIPT_DIR, 'run.mjs')

async function makeTempDir(t, prefix) {
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), prefix))
  t.after(() => fs.rm(dir, { recursive: true, force: true }))
  return dir
}

test('parseArgs parses valid flags and rejects missing or unknown arguments', () => {
  const defaults = parseArgs([])
  assert.equal(defaults.help, false)
  assert.equal(defaults.appDir, '')

  const custom = parseArgs(['--app-dir', 'dist-app/v5-windows', '--build-if-missing'])
  assert.equal(custom.appDir, 'dist-app/v5-windows')
  assert.equal(custom.buildIfMissing, true)

  assert.equal(parseArgs(['--help']).help, true)
  assert.equal(parseArgs(['-h']).help, true)
  assert.throws(() => parseArgs(['--app-dir']), /缺少取值/)
  assert.throws(() => parseArgs(['--unknown-flag']), /未知参数/)
})

test('parseStdoutJsonLine extracts structured control frames and ignores non-JSON logs', () => {
  assert.equal(parseStdoutJsonLine('plain flutter diagnostic line'), null)
  assert.equal(parseStdoutJsonLine('{broken-json'), null)
  const ready = parseStdoutJsonLine('{"type":"fw-app-control-ready","control":{"url":"http://127.0.0.1:9999"}}')
  assert.equal(ready.type, 'fw-app-control-ready')
  assert.equal(ready.control.url, 'http://127.0.0.1:9999')
  assert.equal(extractPortFromEndpoint('http://127.0.0.1:9999'), 9999)
  assert.equal(extractPortFromEndpoint('127.0.0.1:45123'), 45123)
  assert.equal(extractPortFromEndpoint(''), 0)
})

test('postControl cleanly rejects malformed non-JSON HTTP responses without uncaught throw', async t => {
  const server = http.createServer((_req, res) => {
    res.writeHead(502, { 'Content-Type': 'text/plain' })
    res.end('<html>bad gateway</html>')
  })
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve))
  t.after(() => new Promise(resolve => server.close(resolve)))
  const { port } = server.address()

  await assert.rejects(
    () => postControl(`http://127.0.0.1:${port}`, 'tok', { action: 'show' }),
    /非合法 JSON/,
  )
})

test('spawnTrackedApp flushes trailing stderr before waitExit resolves', async () => {
  const activePids = new Set()
  const proc = spawnTrackedApp(
    process.execPath,
    ['-e', 'process.stderr.write("启动配置非法: trailing-flush-check\\n"); process.exit(2);'],
    { cwd: SCRIPT_DIR, env: process.env, activePids },
  )
  const code = await proc.waitExit()
  assert.equal(code, 2)
  assert.match(proc.stderrText(), /trailing-flush-check/)
  assert.equal(activePids.size, 0)
})

test('snapshot diff and sentinel guard catch LOCALAPPDATA and APPDATA leaks without blind-ignoring', async t => {
  const root = await makeTempDir(t, 'iso-sentinel-test-')
  const dirs = {
    APPDATA: path.join(root, 'appdata'),
    LOCALAPPDATA: path.join(root, 'localappdata'),
    HOME: path.join(root, 'home'),
  }
  for (const dir of Object.values(dirs)) await fs.mkdir(dir, { recursive: true })

  const beforeLocal = captureDirSnapshot(dirs.LOCALAPPDATA)
  assert.deepEqual(findSentinelLeaks(dirs), [])
  assertSentinelClean(dirs, 'clean')

  const desktopId = 'com.fastwindow.picacomic.default-qa'
  const allowedDirs = defaultPortableLocalAppDataAllowedEmptyDirs(desktopId)
  const regDir = path.join(dirs.LOCALAPPDATA, 'FastWindow', 'RegisteredApps', desktopId)
  await fs.mkdir(regDir, { recursive: true })
  assertSentinelClean(dirs, 'default-portable-empty-dir', {
    allowedEmptyDirsByKey: { LOCALAPPDATA: allowedDirs },
  })
  const afterAllowedOnly = captureDirSnapshot(dirs.LOCALAPPDATA)
  assert.deepEqual(diffDirSnapshots(beforeLocal, afterAllowedOnly, { allowedEmptyDirs: allowedDirs }), [])

  const staleFile = defaultPortableSingleInstancePath(dirs.LOCALAPPDATA, desktopId)
  assert.equal(staleFile, path.join(regDir, 'single-instance.json'))
  await fs.writeFile(staleFile, '{"pid":1,"addr":"127.0.0.1:45123"}', 'utf8')
  assert.equal(extractPortFromEndpoint(JSON.parse(await fs.readFile(staleFile, 'utf8')).addr), 45123)
  assert.throws(
    () =>
      assertSentinelClean(dirs, 'stale-single-instance', {
        allowedEmptyDirsByKey: { LOCALAPPDATA: allowedDirs },
      }),
    /LOCALAPPDATA\/FastWindow\/RegisteredApps\/.*single-instance\.json/,
  )
  await fs.rm(staleFile)

  const webviewLeak = path.join(dirs.LOCALAPPDATA, 'EBWebView', 'Cache', 'data.bin')
  await fs.mkdir(path.dirname(webviewLeak), { recursive: true })
  await fs.writeFile(webviewLeak, 'leak', 'utf8')
  const afterLeak = captureDirSnapshot(dirs.LOCALAPPDATA)
  const diffs = diffDirSnapshots(beforeLocal, afterLeak, { allowedEmptyDirs: allowedDirs })
  assert.ok(diffs.some(d => d.path === 'EBWebView/Cache/data.bin'), `expected LOCALAPPDATA diff, got: ${JSON.stringify(diffs)}`)
  assert.throws(
    () =>
      assertSentinelClean(dirs, 'webview2-leak', {
        allowedEmptyDirsByKey: { LOCALAPPDATA: allowedDirs },
      }),
    /EBWebView/,
  )

  await fs.writeFile(path.join(dirs.APPDATA, 'leaked.json'), '{}', 'utf8')
  const leaks = findSentinelLeaks(dirs)
  assert.ok(leaks.includes('APPDATA/leaked.json'))
})

test('assertPoisonedWebView2Clean passes when empty and catches files or subdirs inside decoy folder', async t => {
  const root = await makeTempDir(t, 'iso-poison-wv2-')
  const nonExistent = path.join(root, 'never-created')
  assertPoisonedWebView2Clean(nonExistent, 'never-created')

  const decoy = path.join(root, 'decoy-wv2')
  await fs.mkdir(decoy, { recursive: true })
  assertPoisonedWebView2Clean(decoy, 'empty-decoy')

  await fs.mkdir(path.join(decoy, 'EBWebView'), { recursive: true })
  assert.throws(
    () => assertPoisonedWebView2Clean(decoy, 'subdir-leak'),
    /WEBVIEW2_USER_DATA_FOLDER.*EBWebView/,
  )

  await fs.rm(path.join(decoy, 'EBWebView'), { recursive: true, force: true })
  await fs.writeFile(path.join(decoy, 'Local State'), '{}', 'utf8')
  assert.throws(
    () => assertPoisonedWebView2Clean(decoy, 'file-leak'),
    /WEBVIEW2_USER_DATA_FOLDER.*Local State/,
  )
})

test('visibleHostWindowsForPids and assertZeroVisibleWindows filter IME classes and catch visible app windows', () => {
  const mockWindows = [
    { handle: 1, pid: 1001, title: '', className: 'IME' },
    { handle: 2, pid: 1001, title: '', className: 'MSCTFIME UI' },
    { handle: 3, pid: 1001, title: '', className: 'UAC Input Indicator' },
    { handle: 4, pid: 9999, title: 'Unrelated Window', className: 'Chrome_WidgetWin_1' },
  ]
  assert.deepEqual(visibleHostWindowsForPids([1001], { windows: mockWindows }), [])
  assertZeroVisibleWindows([1001], 'hidden-ok', { listWindowsFn: () => mockWindows })

  const leakedWindows = [
    ...mockWindows,
    { handle: 5, pid: 1001, title: 'Pica Comic', className: 'FLUTTER_RUNNER_WIN32_WINDOW' },
  ]
  const visible = visibleHostWindowsForPids([1001], { windows: leakedWindows })
  assert.equal(visible.length, 1)
  assert.equal(visible[0].className, 'FLUTTER_RUNNER_WIN32_WINDOW')
  assert.throws(
    () => assertZeroVisibleWindows([1001], 'hidden-leak', { listWindowsFn: () => leakedWindows }),
    /预期 0，实际 1.*FLUTTER_RUNNER_WIN32_WINDOW/,
  )
})

test('assertPortsClosed and assertNoLeftoverProcesses verify real TCP port close and process cleanup', async t => {
  const server = net.createServer()
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve))
  const { port } = server.address()
  t.after(() => new Promise(resolve => server.close(() => resolve())))

  assert.equal(await isPortListening(port), true)
  await assert.rejects(
    () => assertPortsClosed([port], { label: 'still-open', timeoutMs: 300, intervalMs: 50 }),
    new RegExp(String(port)),
  )

  await new Promise(resolve => server.close(resolve))
  assert.equal(await isPortListening(port), false)
  await assertPortsClosed([port], { label: 'now-closed', timeoutMs: 1_000, intervalMs: 50 })

  const mockProcesses = [
    { pid: 500, parentPid: 1, name: 'pica_comic.exe', executablePath: 'C:\\tmp\\iso-run\\pica_comic.exe', commandLine: '' },
    { pid: 501, parentPid: 500, name: 'child.exe', executablePath: 'C:\\tmp\\iso-run\\child.exe', commandLine: '' },
  ]
  assert.equal(processTree(500, { processes: mockProcesses }).length, 2)
  assert.equal(processesMentioning('iso-run', { processes: mockProcesses }).length, 2)

  await assert.rejects(
    () =>
      assertNoLeftoverProcesses(
        { pids: [500], workDirFragment: 'iso-run' },
        { label: 'leftover', listProcessesFn: () => mockProcesses, timeoutMs: 150, intervalMs: 40 },
      ),
    /残留进程/,
  )

  await assertNoLeftoverProcesses(
    { pids: [500], workDirFragment: 'iso-run' },
    { label: 'clean', listProcessesFn: () => [], timeoutMs: 150, intervalMs: 40 },
  )
})

test('assertGitWorkspaceClean passes on clean repo and catches untracked or modified files', async t => {
  const repo = await makeTempDir(t, 'iso-git-clean-')
  const git = args => {
    const res = spawnSync('git', args, { cwd: repo, encoding: 'utf8', windowsHide: true })
    assert.equal(res.status, 0, `git ${args.join(' ')} failed: ${res.stderr}`)
  }
  git(['init'])
  git(['config', 'user.email', 'test@example.com'])
  git(['config', 'user.name', 'Test User'])
  await fs.writeFile(path.join(repo, 'tracked.txt'), 'initial\n', 'utf8')
  git(['add', 'tracked.txt'])
  git(['commit', '-m', 'init'])

  const before = captureWorkspaceSnapshot(repo)
  assertGitWorkspaceClean(before, repo, 'clean-run')

  const stray = path.join(repo, 'stray-artifact.log')
  await fs.writeFile(stray, 'oops\n', 'utf8')
  assert.throws(() => assertGitWorkspaceClean(before, repo, 'untracked-leak'), /git status 变化/)
  await fs.rm(stray)

  await fs.writeFile(path.join(repo, 'tracked.txt'), 'mutated\n', 'utf8')
  assert.throws(() => assertGitWorkspaceClean(before, repo, 'modified-leak'), /git status 变化/)
})

test('real state persistence helpers verify app-written state and catch missing, offscreen, stale, or drifted state', async t => {
  const dataDir = await makeTempDir(t, 'iso-real-persist-')
  await fs.mkdir(path.join(dataDir, 'user-data'), { recursive: true })

  await assert.rejects(
    () => verifyRealPersistedStateAfterRun(dataDir, { label: 'missing-bounds' }),
    /window-bounds\.json/,
  )

  const boundsPath = path.join(dataDir, 'window-bounds.json')
  await fs.writeFile(
    boundsPath,
    JSON.stringify({ x: -10000, y: -10000, width: 960, height: 640, maximized: false }),
    'utf8',
  )
  await assert.rejects(
    () => verifyRealPersistedStateAfterRun(dataDir, { label: 'offscreen-bounds' }),
    /屏外坐标/,
  )

  const validBounds = { x: 180, y: 120, width: 960, height: 640, maximized: false }
  await fs.writeFile(boundsPath, `${JSON.stringify(validBounds, null, 2)}\n`, 'utf8')
  const staleSI = path.join(dataDir, 'single-instance.json')
  await fs.writeFile(staleSI, '{"pid":1}', 'utf8')
  await assert.rejects(
    () => verifyRealPersistedStateAfterRun(dataDir, { label: 'stale-si' }),
    /single-instance\.json/,
  )
  await fs.rm(staleSI)

  const run1State = await verifyRealPersistedStateAfterRun(dataDir, { label: 'run1-ok' })
  assert.deepEqual(run1State.bounds, validBounds)

  await verifyRealStatePreservedAcrossRestart(dataDir, run1State, validBounds, { label: 'restart-ok' })

  await fs.writeFile(
    boundsPath,
    `${JSON.stringify({ x: 400, y: 300, width: 800, height: 500, maximized: false }, null, 2)}\n`,
    'utf8',
  )
  await assert.rejects(
    () => verifyRealStatePreservedAcrossRestart(dataDir, run1State, null, { label: 'restart-drift' }),
    /发生漂移/,
  )
})

test('--help exits cleanly with usage text', () => {
  const res = spawnSync(process.execPath, [RUN_PATH, '--help'], { encoding: 'utf8' })
  assert.equal(res.status, 0)
  assert.match(res.stdout, /verify-app-isolation/)
  assert.match(res.stdout, /--app-dir/)
})
