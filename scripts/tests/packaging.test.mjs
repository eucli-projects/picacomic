import assert from 'node:assert/strict'
import fs from 'node:fs/promises'
import os from 'node:os'
import path from 'node:path'
import test from 'node:test'
import {
  buildRuntimeManifest,
  buildV5AppPackage,
  loadAppConfig,
  stageV5AppPackage,
} from '../lib/v5-app-packaging.mjs'
import { normalizeV5AppBuildConfig, normalizeV5AppManifest } from '../lib/v5-app-package-manifest.mjs'
import { assertVersionConsistency, bumpSemver, readAllVersions } from '../lib/v5-app-versioning.mjs'

test('loads real PicaComic manifest with data exemption and consistent versions', async () => {
  const version = await assertVersionConsistency()
  const versions = await readAllVersions()
  assert.equal(versions.releaseJson, version)
  assert.equal(versions.pubspecYaml, version)
  assert.equal(versions.defDart, version)

  const config = await loadAppConfig()
  assert.equal(config.type, 'desktop-app')
  assert.equal(config.id, 'picacomic')
  assert.equal(config.executable, 'pica_comic.exe')
  assert.deepEqual(
    config.reservedNameExemptions.map(item => item.name),
    ['data'],
  )

  const runtimeManifest = buildRuntimeManifest(config, version)
  assert.deepEqual(runtimeManifest.reservedNameExemptions, config.reservedNameExemptions)
})

test('bumpSemver increments major, minor, and patch accurately', () => {
  assert.equal(bumpSemver('4.2.11', 'patch'), '4.2.12')
  assert.equal(bumpSemver('4.2.11', 'minor'), '4.3.0')
  assert.equal(bumpSemver('4.2.11', 'major'), '5.0.0')
})

test('flat portable staging preserves user-data/ and webview2/ while writing reservedNameExemptions', async () => {
  const tmp = await fs.mkdtemp(path.join(os.tmpdir(), 'pica-flat-stage-'))
  try {
    const appDir = path.join(tmp, 'repo')
    const buildOut = path.join(appDir, 'build', 'out')
    await fs.mkdir(path.join(buildOut, 'data'), { recursive: true })
    await fs.mkdir(path.join(appDir, 'images'), { recursive: true })
    await fs.writeFile(path.join(appDir, 'release.json'), JSON.stringify({ version: '4.2.11' }))
    await fs.writeFile(path.join(buildOut, 'pica_comic.exe'), 'MZ-fake')
    await fs.writeFile(path.join(buildOut, 'data', 'icudtl.dat'), 'icu')
    await fs.writeFile(path.join(appDir, 'images', 'app_icon.png'), 'png')

    const manifest = normalizeV5AppManifest(
      {
        type: 'desktop-app',
        id: 'picacomic',
        name: 'PicaComic',
        description: 'test',
        versionSource: 'release.json',
        package: { windowsExecutable: 'pica_comic.exe', icon: 'images/app_icon.png' },
        commands: [],
        reservedNameExemptions: [{ name: 'data', reason: 'Flutter runtime assets' }],
      },
      { appDir, expectedId: 'picacomic', manifestPath: path.join(appDir, 'fw-app.json') },
    )
    const build = normalizeV5AppBuildConfig(
      {
        profiles: {
          release: {
            build: { command: 'node', args: ['-e', '0'] },
            stageDir: 'dist-app/v5-windows',
            files: [
              { from: 'build/out/pica_comic.exe', to: 'pica_comic.exe' },
              { from: 'build/out/data', to: 'data' },
              { from: 'images/app_icon.png', to: 'images/app_icon.png' },
            ],
          },
          dev: {
            build: { command: 'node', args: ['-e', '0'] },
            stageDir: 'dist-app/v5-windows-dev',
            files: [
              { from: 'build/out/pica_comic.exe', to: 'pica_comic.exe' },
              { from: 'build/out/data', to: 'data' },
              { from: 'images/app_icon.png', to: 'images/app_icon.png' },
            ],
          },
        },
      },
      { buildPath: path.join(appDir, 'fw-app.build.json'), reservedNameExemptions: manifest.reservedNameExemptions },
    )
    const config = { ...manifest, ...build }

    // Pre-seed user-data/ and webview2/ inside stageDir to verify overlay preservation.
    const stageDir = path.join(appDir, 'dist-app', 'v5-windows')
    await fs.mkdir(path.join(stageDir, 'user-data'), { recursive: true })
    await fs.mkdir(path.join(stageDir, 'webview2'), { recursive: true })
    await fs.writeFile(path.join(stageDir, 'user-data', 'keep.txt'), 'user-asset')
    await fs.writeFile(path.join(stageDir, 'webview2', 'keep.txt'), 'webview-asset')

    const staged = await stageV5AppPackage(config, { noBuild: true, profile: 'release' })
    assert.equal(staged.executablePath, path.join(stageDir, 'pica_comic.exe'))
    assert.equal(await fs.readFile(path.join(stageDir, 'user-data', 'keep.txt'), 'utf8'), 'user-asset')
    assert.equal(await fs.readFile(path.join(stageDir, 'webview2', 'keep.txt'), 'utf8'), 'webview-asset')

    const stagedManifest = JSON.parse(await fs.readFile(path.join(stageDir, 'fw-app.json'), 'utf8'))
    assert.deepEqual(stagedManifest.reservedNameExemptions, [{ name: 'data', reason: 'Flutter runtime assets' }])

    const packaged = await buildV5AppPackage(config, {
      noBuild: true,
      outDir: path.join(tmp, 'out'),
    })
    assert.equal(packaged.zipName, 'picacomic-4.2.11-windows.zip')
    assert.ok(packaged.sizeBytes > 0)
  } finally {
    await fs.rm(tmp, { recursive: true, force: true })
  }
})
