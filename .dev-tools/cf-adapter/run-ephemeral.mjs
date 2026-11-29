import fs from 'node:fs'
import path from 'node:path'
import process from 'node:process'
import { spawn } from 'node:child_process'
import { fileURLToPath } from 'node:url'

const repoRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..', '..')
const PACKAGE_BRANCH_PREFIX = '000-ephemeral/pkg-'
const TEST_BRANCH_PREFIX = '000-ephemeral/test-'
const WAIT_TIMEOUT_SECONDS = 300
const MAX_WAIT_ROUNDS = 6

function cmdQuote(value) {
  const raw = String(value)
  if (!raw) return '""'
  if (!/[\s"^&|<>%]/.test(raw)) return raw
  return `"${raw.replaceAll('%', '%%').replace(/["^]/g, m => `^${m}`)}"`
}

function buildSpawnSpec(args) {
  if (process.platform === 'win32') {
    const line = ['eucli-cf.cmd', ...args].map(cmdQuote).join(' ')
    return { command: process.env.ComSpec || 'cmd.exe', args: ['/d', '/s', '/c', line] }
  }
  return { command: 'eucli-cf', args }
}

// stdout 捕获缓冲时交给调用方解析；否则实时透传。stderr 始终实时转发。
function runCf(args, { cwd, captureStdout = false }) {
  return new Promise((resolve, reject) => {
    const spec = buildSpawnSpec(args)
    const child = spawn(spec.command, spec.args, {
      cwd,
      stdio: ['ignore', captureStdout ? 'pipe' : 'inherit', 'inherit'],
      shell: false,
    })
    let stdout = ''
    if (captureStdout) {
      child.stdout.setEncoding('utf8')
      child.stdout.on('data', chunk => {
        stdout += chunk
      })
    }
    child.on('error', reject)
    child.on('exit', code => resolve({ code: code ?? 1, stdout }))
  })
}

async function cfJson(args, cwd) {
  const { code, stdout } = await runCf(args, { cwd, captureStdout: true })
  let payload = null
  try {
    payload = JSON.parse(stdout)
  } catch {}
  if (code !== 0) {
    throw new Error(payload?.reason || stdout.trim() || `eucli-cf ${args.join(' ')} 退出码 ${code}`)
  }
  if (!payload) throw new Error(`eucli-cf ${args.join(' ')} 输出不是合法 JSON: ${stdout.trim().slice(0, 400)}`)
  return payload
}

async function waitJob(jobId, cwd) {
  let last = null
  for (let round = 0; round < MAX_WAIT_ROUNDS; round += 1) {
    last = await cfJson(['wait', jobId, '--timeout', String(WAIT_TIMEOUT_SECONDS)], cwd)
    if (last.state !== 'running') break
  }
  if (last?.state !== 'succeeded') {
    throw new Error(`作业 ${jobId} 未成功结束（state=${last?.state ?? 'unknown'}）`)
  }
  return last
}

function requireJobId(job) {
  const jobId = String(job?.id || '').trim()
  if (!jobId) throw new Error('eucli-cf 未返回作业号')
  return jobId
}

async function retireBranch(branch, cwd) {
  const job = await cfJson(['branch', 'retire', branch], cwd)
  await waitJob(requireJobId(job), cwd)
  process.stderr.write(`[cf-ephemeral] retired ${branch}\n`)
}

async function requestBranch(branch, cwd) {
  const job = await cfJson(['branch', 'new', branch], cwd)
  return requireJobId(job)
}

async function awaitBranchReady(jobId, branch, cwd) {
  const finished = await waitJob(jobId, cwd)
  const result = finished.result || {}
  const worktree = String(result.worktree || '').trim()
  if (!worktree) throw new Error(`临时分支 ${branch} 未返回工作树路径`)
  return { worktree, depsStatus: String(result.depsStatus || '') }
}

function makeBranchName(prefix) {
  return `${prefix}${Date.now().toString(36)}-${process.pid}`
}

async function cmdPackage() {
  const branch = makeBranchName(PACKAGE_BRANCH_PREFIX)
  let branchRequested = false
  try {
    const jobId = await requestBranch(branch, repoRoot)
    branchRequested = true
    const opened = await awaitBranchReady(jobId, branch, repoRoot)
    if (opened.depsStatus === 'failed') throw new Error(`临时分支 ${branch} 依赖准备失败`)

    const { code, stdout } = await runCf(
      ['exec', '--branch', branch, '--', 'node', '.dev-tools/cf-adapter/index.mjs', 'package'],
      { cwd: opened.worktree, captureStdout: true },
    )
    if (code !== 0) throw new Error(`临时分支 ${branch} 内正式打包失败（退出码 ${code}）`)
    let parsed = null
    try {
      parsed = JSON.parse(stdout)
    } catch {}
    if (!parsed) throw new Error(`打包输出不是合法 JSON: ${stdout.trim().slice(0, 400)}`)
    if (!String(parsed.zipPath || '').trim()) throw new Error('打包输出缺少 zipPath')

    process.stdout.write(`${JSON.stringify({ ...parsed, branch })}\n`)
  } catch (error) {
    if (branchRequested) {
      try {
        await retireBranch(branch, repoRoot)
      } catch (retireError) {
        process.stderr.write(`[cf-ephemeral] 退役临时分支 ${branch} 失败: ${retireError.message}\n`)
      }
    }
    process.stderr.write(`[cf-ephemeral] ${error.message}\n`)
    process.exitCode = 1
  }
}

async function cmdPackageCleanup() {
  const targetBranch = String(process.argv[3] || '').trim()
  const retired = []
  if (targetBranch) {
    if (!targetBranch.startsWith(PACKAGE_BRANCH_PREFIX)) {
      throw new Error(`拒绝退役非打包临时分支: ${targetBranch}`)
    }
    await retireBranch(targetBranch, repoRoot)
    retired.push(targetBranch)
  } else {
    const status = await cfJson(['status'], repoRoot)
    const branches = Array.isArray(status?.branches) ? status.branches : []
    for (const entry of branches) {
      const name = String(entry?.name || '').trim()
      if (!name.startsWith(PACKAGE_BRANCH_PREFIX)) continue
      await retireBranch(name, repoRoot)
      retired.push(name)
    }
  }
  process.stdout.write(`${JSON.stringify({ status: 'ok', retired })}\n`)
}

async function runOnEphemeralBranch(prefix, buildArgs) {
  const branch = makeBranchName(prefix)
  let branchRequested = false
  let exitCode = 1
  try {
    const jobId = await requestBranch(branch, repoRoot)
    branchRequested = true
    const { worktree, depsStatus } = await awaitBranchReady(jobId, branch, repoRoot)
    if (depsStatus === 'failed') throw new Error(`临时分支 ${branch} 依赖准备失败`)
    const result = await runCf(['exec', '--branch', branch, '--', ...buildArgs(worktree)], { cwd: worktree })
    exitCode = result.code
  } finally {
    if (branchRequested) await retireBranch(branch, repoRoot)
  }
  process.exitCode = exitCode
}

async function cmdTest() {
  await runOnEphemeralBranch(TEST_BRANCH_PREFIX, worktree => {
    const testsDir = path.join(worktree, 'scripts', 'tests')
    const testFiles = fs
      .readdirSync(testsDir)
      .filter(name => name.endsWith('.test.mjs'))
      .sort()
      .map(name => ['scripts', 'tests', name].join('/'))
    if (testFiles.length === 0) throw new Error('scripts/tests 下没有 .test.mjs 测试文件')
    return ['node', '--test', ...testFiles]
  })
}

async function cmdTestApp() {
  await runOnEphemeralBranch(TEST_BRANCH_PREFIX, () => ['node', '.dev-tools/cf-adapter/index.mjs', 'test-app'])
}

async function main() {
  const sub = process.argv[2]
  switch (sub) {
    case 'package':
      await cmdPackage()
      break
    case 'package-cleanup':
      await cmdPackageCleanup()
      break
    case 'test':
      await cmdTest()
      break
    case 'test-app':
      await cmdTestApp()
      break
    default:
      throw new Error(`未知子命令: ${sub || '(空)'}`)
  }
}

main().catch(error => {
  process.stderr.write(`[cf-ephemeral] ${error?.message || error}\n`)
  process.exitCode = 1
})
