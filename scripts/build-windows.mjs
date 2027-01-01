import fs from 'node:fs/promises'
import path from 'node:path'
import process from 'node:process'
import { fileURLToPath } from 'node:url'
import { rootDir, run } from './lib/v5-app-packaging.mjs'

const BUILD_FLAG_BY_PROFILE = { release: '--release', dev: '--debug' }
const OUTPUT_DIR_BY_PROFILE = { release: 'Release', dev: 'Debug' }
const DEV_IGNORED_SYMBOL_EXTS = new Set(['.pdb', '.ilk', '.exp', '.lib'])

function parseArgs(argv) {
  const out = { profile: 'release' }
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i]
    if (arg === '--profile' && i + 1 < argv.length) {
      const profile = String(argv[++i] || '').trim()
      if (!(profile in BUILD_FLAG_BY_PROFILE)) throw new Error(`未知 profile: ${profile}`)
      out.profile = profile
      continue
    }
    throw new Error(`未知参数: ${arg}`)
  }
  return out
}

export function collectCoveredEntryNames(files, prefix) {
  const covered = new Set()
  for (const file of files) {
    const from = String(file?.from || '').replaceAll('\\', '/')
    if (!from.startsWith(prefix)) continue
    covered.add(from.slice(prefix.length).split('/')[0])
  }
  return covered
}

export async function assertArtifactCovered(
  outDir,
  profile,
  { configPath = path.join(rootDir, 'fw-app.build.json'), baseDir = rootDir } = {},
) {
  const buildConfig = JSON.parse(await fs.readFile(configPath, 'utf8'))
  const profileConfig = buildConfig.profiles?.[profile]
  if (!profileConfig) throw new Error(`fw-app.build.json 缺少 profile: ${profile}`)
  const prefix = `${path.relative(baseDir, outDir).replaceAll('\\', '/')}/`
  const covered = collectCoveredEntryNames(profileConfig.files || [], prefix)
  const actualEntries = (await fs.readdir(outDir, { withFileTypes: true }))
    .map(entry => entry.name)
    .filter(name => !(profile === 'dev' && DEV_IGNORED_SYMBOL_EXTS.has(path.extname(name).toLowerCase())))

  const missingInConfig = actualEntries.filter(name => !covered.has(name)).sort()
  if (missingInConfig.length > 0) {
    throw new Error(
      `构建产物存在未登记到 fw-app.build.json (${profile}) 的顶层条目: ${missingInConfig.join(', ')}`,
    )
  }

  for (const name of covered) {
    const full = path.join(outDir, name)
    const exists = await fs.access(full).then(() => true).catch(() => false)
    if (!exists) {
      throw new Error(`fw-app.build.json (${profile}) 声明了不存在的构建产物: ${prefix}${name}`)
    }
  }
}

async function main() {
  const { profile } = parseArgs(process.argv.slice(2))
  await run('flutter', ['pub', 'get', '--enforce-lockfile'], rootDir)
  await run('flutter', ['build', 'windows', BUILD_FLAG_BY_PROFILE[profile]], rootDir)

  const outDir = path.join(rootDir, 'build', 'windows', 'x64', 'runner', OUTPUT_DIR_BY_PROFILE[profile])
  await assertArtifactCovered(outDir, profile)
  console.log(JSON.stringify({ ok: true, profile, outDir }))
}

if (process.argv[1] && path.resolve(process.argv[1]) === path.resolve(fileURLToPath(import.meta.url))) {
  main().catch(error => {
    console.error(`[build-windows] ${error.message}`)
    process.exit(1)
  })
}
