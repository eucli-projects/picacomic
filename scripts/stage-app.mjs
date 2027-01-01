import process from 'node:process'
import { loadAppConfig, stageV5AppPackage } from './lib/v5-app-packaging.mjs'

function parseArgs(argv) {
  const out = { profile: 'release', noBuild: false, stageDir: '' }
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i]
    if (arg === '--no-build') {
      out.noBuild = true
    } else if (arg === '--profile' && i + 1 < argv.length) {
      out.profile = String(argv[++i] || '').trim()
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
  const config = await loadAppConfig()
  const result = await stageV5AppPackage(config, opts)
  console.log(JSON.stringify(result, null, 2))
}

main().catch(error => {
  console.error(`[stage-app] ${error.message}`)
  process.exit(1)
})
