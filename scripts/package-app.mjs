import process from 'node:process'
import { buildV5AppPackage, loadAppConfig } from './lib/v5-app-packaging.mjs'
import { assertVersionConsistency } from './lib/v5-app-versioning.mjs'

function parseArgs(argv) {
  const out = { noBuild: false, outDir: '', stageDir: '' }
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i]
    if (arg === '--no-build') {
      out.noBuild = true
    } else if (arg === '--out-dir' && i + 1 < argv.length) {
      out.outDir = String(argv[++i] || '').trim()
    } else if (arg === '--stage-dir' && i + 1 < argv.length) {
      out.stageDir = String(argv[++i] || '').trim()
    } else {
      throw new Error(`未知参数: ${arg}`)
    }
  }
  return out
}

async function main() {
  const opts = parseArgs(process.argv.slice(2))
  await assertVersionConsistency()
  const config = await loadAppConfig()
  const result = await buildV5AppPackage(config, opts)
  console.log(JSON.stringify(result, null, 2))
}

main().catch(error => {
  console.error(`[package-app] ${error.message}`)
  process.exit(1)
})
