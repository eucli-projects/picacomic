import process from 'node:process'
import { assertVersionConsistency, bumpSemver, writeAllVersions } from './lib/v5-app-versioning.mjs'

function parseArgs(argv) {
  const out = { check: false, dryRun: false, bump: '', version: '' }
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i]
    if (arg === '--check') out.check = true
    else if (arg === '--dry-run') out.dryRun = true
    else if (arg === '--bump' && i + 1 < argv.length) out.bump = String(argv[++i] || '').trim()
    else if (arg === '--version' && i + 1 < argv.length) out.version = String(argv[++i] || '').trim()
    else throw new Error(`未知参数: ${arg}`)
  }
  return out
}

async function main() {
  const opts = parseArgs(process.argv.slice(2))
  const current = await assertVersionConsistency()
  if (opts.check) {
    console.log(JSON.stringify({ ok: true, version: current }))
    return
  }
  const target = opts.version || bumpSemver(current, opts.bump || 'patch')
  const result = await writeAllVersions(target, { dryRun: opts.dryRun })
  console.log(JSON.stringify(result, null, 2))
}

main().catch(error => {
  console.error(`[bump-app-version] ${error.message}`)
  process.exit(1)
})
