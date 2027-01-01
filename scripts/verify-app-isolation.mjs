import assert from 'node:assert/strict'
import { spawn } from 'node:child_process'
import fs from 'node:fs/promises'
import http from 'node:http'
import os from 'node:os'
import path from 'node:path'
import process from 'node:process'
import { defaultV5AppStageDir, loadAppConfig } from './lib/v5-app-packaging.mjs'

const STARTUP_READY_WAIT_MS = 20_000
const SHUTDOWN_EXIT_WAIT_MS = 10_000
const HTTP_CONTROL_WAIT_MS = 5_000

function postControl(url, token, body) {
  return new Promise((resolve, reject) => {
    const parsed = new URL('/control', url)
    const payload = Buffer.from(JSON.stringify(body), 'utf8')
    const req = http.request(
      {
        hostname: parsed.hostname,
        port: Number(parsed.port),
        path: parsed.pathname,
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
          'Content-Length': payload.length,
          'X-FW-Control-Token': token,
          Connection: 'close',
        },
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

function waitForReadyControlLine(child, stderrChunks) {
  return new Promise((resolve, reject) => {
    let buffer = ''
    const timer = setTimeout(() => {
      reject(new Error(`等待 fw-app-control-ready 超时；stderr=${stderrChunks.join('')}`))
    }, STARTUP_READY_WAIT_MS)

    const onExit = code => {
      clearTimeout(timer)
      reject(new Error(`进程在就绪前退出 (code=${code})；stderr=${stderrChunks.join('')}`))
    }

    child.once('exit', onExit)
    child.stdout.on('data', chunk => {
      buffer += chunk.toString('utf8')
      let idx = buffer.indexOf('\n')
      while (idx >= 0) {
        const line = buffer.slice(0, idx).trim()
        buffer = buffer.slice(idx + 1)
        if (line.startsWith('{')) {
          try {
            const parsed = JSON.parse(line)
            if (parsed?.type === 'fw-app-control-ready' && parsed.control?.url && parsed.control?.token) {
              clearTimeout(timer)
              child.off('exit', onExit)
              resolve(parsed.control)
              return
            }
          } catch {
            // Ignore non-JSON diagnostic lines.
          }
        }
        idx = buffer.indexOf('\n')
      }
    })
  })
}

function waitForExit(child) {
  if (child.exitCode !== null) return Promise.resolve(child.exitCode)
  return new Promise((resolve, reject) => {
    const timer = setTimeout(() => reject(new Error('等待进程优雅退出超时')), SHUTDOWN_EXIT_WAIT_MS)
    child.once('exit', code => {
      clearTimeout(timer)
      resolve(code)
    })
  })
}

async function runInvalidOverrideCheck(exePath) {
  const child = spawn(exePath, ['--data-dir', 'relative/path'], {
    stdio: ['ignore', 'pipe', 'pipe'],
    windowsHide: true,
  })
  const exitCode = await waitForExit(child)
  assert.notEqual(exitCode, 0, '非法 --data-dir 必须快速失败退出非零码')
}

async function main() {
  const config = await loadAppConfig()
  const stageDir = defaultV5AppStageDir(config, 'release')
  const exePath = path.join(stageDir, config.executable)
  await fs.access(exePath).catch(() => {
    throw new Error(`找不到已装配的可执行文件，请先执行 package 动作: ${exePath}`)
  })

  await runInvalidOverrideCheck(exePath)

  const defaultUserData = path.join(stageDir, 'user-data')
  const defaultExistedBefore = await fs.access(defaultUserData).then(() => true).catch(() => false)

  const isoRoot = await fs.mkdtemp(path.join(os.tmpdir(), 'pica-fw-iso-'))
  const stderrChunks = []
  const child = spawn(
    exePath,
    ['--fw-launched', '--fw-action', 'hide', '--fw-mode', 'default', '--instance', 'verify-iso', '--data-dir', isoRoot],
    {
      cwd: isoRoot,
      stdio: ['ignore', 'pipe', 'pipe'],
      windowsHide: true,
    },
  )
  child.stderr.on('data', chunk => stderrChunks.push(chunk.toString('utf8')))

  try {
    const control = await waitForReadyControlLine(child, stderrChunks)
    assert.equal(control.appId, 'picacomic')
    assert.equal(control.serverId, 'fw-control')
    assert.equal(control.protocolVersion, 1)

    const unauth = await postControl(control.url, 'invalid-token', { action: 'describeCapabilities' })
    assert.equal(unauth.status, 401, '错误控制令牌必须返回 401')

    const caps = await postControl(control.url, control.token, { action: 'describeCapabilities' })
    assert.equal(caps.status, 200)
    assert.equal(caps.body?.ok, true)

    const shortcuts = await postControl(control.url, control.token, { action: 'describeHostShortcuts' })
    assert.equal(shortcuts.status, 200)
    assert.equal(shortcuts.body?.ok, true)

    const userDataStat = await fs.stat(path.join(isoRoot, 'user-data'))
    assert.ok(userDataStat.isDirectory(), '隔离态必须创建 <isoRoot>/user-data 目录')
    const singleStat = await fs.stat(path.join(isoRoot, 'single-instance.json'))
    assert.ok(singleStat.isFile(), '隔离态 single-instance.json 必须收口在 <isoRoot> 内')

    const closed = await postControl(control.url, control.token, { action: 'close' })
    assert.equal(closed.status, 200)
    const exitCode = await waitForExit(child)
    assert.equal(exitCode, 0, `宿主 close 指令应优雅退出 0，实际=${exitCode}`)

    const singleRemoved = await fs.access(path.join(isoRoot, 'single-instance.json')).then(() => false).catch(() => true)
    assert.ok(singleRemoved, '优雅退出后应清理 single-instance.json')

    if (!defaultExistedBefore) {
      const pollutedDefault = await fs.access(defaultUserData).then(() => true).catch(() => false)
      assert.equal(pollutedDefault, false, '隔离运行严禁污染默认本体同级 user-data/')
    }

    console.log(JSON.stringify({ ok: true, exePath, isoRoot, controlUrl: control.url }))
  } finally {
    if (child.exitCode === null) {
      child.kill('SIGKILL')
    }
    await fs.rm(isoRoot, { recursive: true, force: true }).catch(() => {})
  }
}

main().catch(error => {
  console.error(`[verify-app-isolation] ${error.message}`)
  process.exit(1)
})
