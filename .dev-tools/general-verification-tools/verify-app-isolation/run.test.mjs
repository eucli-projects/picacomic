import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import path from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import { parseArgs, parseStdoutJsonLine } from './run.mjs'

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url))
const RUN_PATH = path.join(SCRIPT_DIR, 'run.mjs')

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
})

test('--help exits cleanly with usage text', () => {
  const res = spawnSync(process.execPath, [RUN_PATH, '--help'], { encoding: 'utf8' })
  assert.equal(res.status, 0)
  assert.match(res.stdout, /verify-app-isolation/)
  assert.match(res.stdout, /--app-dir/)
})
