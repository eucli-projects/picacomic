import assert from 'node:assert/strict'
import crypto from 'node:crypto'
import fs from 'node:fs/promises'
import os from 'node:os'
import path from 'node:path'
import test from 'node:test'
import { inflateRawSync } from 'node:zlib'
import { assertArtifactCovered, needsPubGet } from '../build-windows.mjs'
import {
  buildRuntimeManifest,
  buildV5AppPackage,
  loadAppConfig,
  rootDir,
  stageV5AppPackage,
} from '../lib/v5-app-packaging.mjs'
import { normalizeV5AppBuildConfig, normalizeV5AppManifest } from '../lib/v5-app-package-manifest.mjs'
import {
  assertVersionConsistency,
  bumpSemver,
  readAllVersions,
  writeAllVersions,
} from '../lib/v5-app-versioning.mjs'

function extractZipEntries(zipBuffer) {
  const entries = new Map()
  let offset = 0
  while (offset + 4 <= zipBuffer.length) {
    const sig = zipBuffer.readUInt32LE(offset)
    if (sig !== 0x04034b50) break
    const method = zipBuffer.readUInt16LE(offset + 8)
    const compressedSize = zipBuffer.readUInt32LE(offset + 18)
    const uncompressedSize = zipBuffer.readUInt32LE(offset + 22)
    const nameLen = zipBuffer.readUInt16LE(offset + 26)
    const extraLen = zipBuffer.readUInt16LE(offset + 28)
    const nameStart = offset + 30
    const name = zipBuffer.subarray(nameStart, nameStart + nameLen).toString('utf8')
    const dataStart = nameStart + nameLen + extraLen
    const compressed = zipBuffer.subarray(dataStart, dataStart + compressedSize)
    const data = method === 8 ? inflateRawSync(compressed) : compressed
    assert.equal(data.length, uncompressedSize, `ZIP 条目解压长度不匹配: ${name}`)
    entries.set(name, data)
    offset = dataStart + compressedSize
  }
  return entries
}

async function createSampleFixture(tmp) {
  const appDir = path.join(tmp, 'repo')
  const buildOut = path.join(appDir, 'build', 'out')
  await fs.mkdir(path.join(buildOut, 'data'), { recursive: true })
  await fs.mkdir(path.join(appDir, 'images'), { recursive: true })
  await fs.writeFile(path.join(appDir, 'release.json'), JSON.stringify({ version: '4.2.11' }))
  await fs.writeFile(path.join(buildOut, 'pica_comic.exe'), 'MZ-new-binary')
  await fs.writeFile(path.join(buildOut, 'data', 'icudtl.dat'), 'icu-new')
  await fs.writeFile(path.join(appDir, 'images', 'app_icon.png'), 'png-new')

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
  return { appDir, config: { ...manifest, ...build } }
}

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

test('bumpSemver and writeAllVersions enforce 3-way version SSOT and reject mismatches', async () => {
  assert.equal(bumpSemver('4.2.11', 'patch'), '4.2.12')
  assert.equal(bumpSemver('4.2.11', 'minor'), '4.3.0')
  assert.equal(bumpSemver('4.2.11', 'major'), '5.0.0')

  const tmp = await fs.mkdtemp(path.join(os.tmpdir(), 'pica-ver-'))
  try {
    await fs.mkdir(path.join(tmp, 'lib', 'foundation'), { recursive: true })
    await fs.writeFile(path.join(tmp, 'release.json'), JSON.stringify({ version: '4.2.11' }))
    await fs.writeFile(path.join(tmp, 'pubspec.yaml'), 'name: pica_comic\nversion: 4.2.11+4211\n')
    await fs.writeFile(path.join(tmp, 'lib', 'foundation', 'def.dart'), 'const appVersion = "4.2.11";\n')

    assert.equal(await assertVersionConsistency(tmp), '4.2.11')

    const dry = await writeAllVersions('4.2.12', { baseDir: tmp, dryRun: true })
    assert.equal(dry.version, '4.2.12')
    assert.equal(dry.pubspecVersion, '4.2.12+4212')
    assert.equal(await assertVersionConsistency(tmp), '4.2.11')

    const applied = await writeAllVersions('4.2.12', { baseDir: tmp, dryRun: false })
    assert.equal(applied.pubspecVersion, '4.2.12+4212')
    assert.equal(await assertVersionConsistency(tmp), '4.2.12')

    await fs.writeFile(path.join(tmp, 'lib', 'foundation', 'def.dart'), 'const appVersion = "9.9.9";\n')
    await assert.rejects(() => assertVersionConsistency(tmp), /三处版本声明不一致/)
  } finally {
    await fs.rm(tmp, { recursive: true, force: true })
  }
})

test('windows/CMakeLists.txt configures content-preserving MSBuild MAX_PATH and MSVC 14.52 plugin guards', async () => {
  const cmake = await fs.readFile(path.join(rootDir, 'windows', 'CMakeLists.txt'), 'utf8')
  assert.match(cmake, /Directory\.Build\.targets/)
  assert.match(cmake, /TLogLocation/)
  assert.match(cmake, /NOT _FW_EXISTING_DIR_BUILD_TARGETS STREQUAL _FW_DIR_BUILD_TARGETS/)
  assert.match(
    cmake,
    /add_compile_definitions\(_SILENCE_EXPERIMENTAL_COROUTINE_DEPRECATION_WARNINGS\)[\s\S]*include\(flutter\/generated_plugins\.cmake\)/,
  )
})

test('needsPubGet validates lock freshness, metadata files, and resolved plugin symlinks', async () => {
  const tmp = await fs.mkdtemp(path.join(os.tmpdir(), 'pica-pubget-'))
  try {
    await fs.writeFile(path.join(tmp, 'pubspec.yaml'), 'name: pica_comic\n')
    await fs.writeFile(path.join(tmp, 'pubspec.lock'), 'packages: {}\n')
    await fs.mkdir(path.join(tmp, 'windows', 'flutter'), { recursive: true })
    await fs.writeFile(
      path.join(tmp, 'windows', 'flutter', 'generated_plugins.cmake'),
      'list(APPEND FLUTTER_PLUGIN_LIST\n  sample_plugin\n)\nlist(APPEND FLUTTER_FFI_PLUGIN_LIST\n  sample_ffi\n)\n',
    )
    assert.equal(await needsPubGet(tmp), true)

    await fs.mkdir(path.join(tmp, '.dart_tool'), { recursive: true })
    await fs.writeFile(path.join(tmp, '.dart_tool', 'package_config.json'), '{}')
    await fs.writeFile(path.join(tmp, '.dart_tool', 'version'), '3.47.6')
    await fs.writeFile(path.join(tmp, '.flutter-plugins-dependencies'), '{}')
    await fs.mkdir(path.join(tmp, 'windows', 'flutter', 'ephemeral', '.plugin_symlinks'), { recursive: true })

    // Equal timestamps (same NTFS tick) must conservatively trigger pub get.
    const now = new Date()
    for (const rel of [
      'pubspec.yaml',
      'pubspec.lock',
      '.dart_tool/package_config.json',
      '.dart_tool/version',
      '.flutter-plugins-dependencies',
    ]) {
      await fs.utimes(path.join(tmp, rel), now, now)
    }
    assert.equal(await needsPubGet(tmp), true)

    // Strictly newer metadata, but missing plugin symlink targets still requires pub get.
    const older = new Date(now.getTime() - 5_000)
    await fs.utimes(path.join(tmp, 'pubspec.yaml'), older, older)
    await fs.utimes(path.join(tmp, 'pubspec.lock'), older, older)
    assert.equal(await needsPubGet(tmp), true)

    // Populate both listed plugins' windows/CMakeLists.txt -> now fresh!
    for (const pluginName of ['sample_plugin', 'sample_ffi']) {
      const pDir = path.join(tmp, 'windows', 'flutter', 'ephemeral', '.plugin_symlinks', pluginName, 'windows')
      await fs.mkdir(pDir, { recursive: true })
      await fs.writeFile(path.join(pDir, 'CMakeLists.txt'), '# ok\n')
    }
    assert.equal(await needsPubGet(tmp), false)

    // Removing .flutter-plugins-dependencies invalidates freshness.
    await fs.rm(path.join(tmp, '.flutter-plugins-dependencies'))
    assert.equal(await needsPubGet(tmp), true)

    // Restore dependencies file, then bump pubspec.lock -> invalidates freshness.
    await fs.writeFile(path.join(tmp, '.flutter-plugins-dependencies'), '{}')
    assert.equal(await needsPubGet(tmp), false)
    const newer = new Date(now.getTime() + 5_000)
    await fs.utimes(path.join(tmp, 'pubspec.lock'), newer, newer)
    assert.equal(await needsPubGet(tmp), true)
  } finally {
    await fs.rm(tmp, { recursive: true, force: true })
  }
})

test('build-windows.mjs passes --no-pub to flutter build windows to preserve lockfile enforcement', async () => {
  const src = await fs.readFile(path.join(rootDir, 'scripts', 'build-windows.mjs'), 'utf8')
  assert.match(src, /'build',\s*'windows',\s*BUILD_FLAG_BY_PROFILE\[profile\],\s*'--no-pub'/)
})

test('flat portable upgrade preserves user-data/webview2/window-bounds, produces reproducible verified ZIP, and rolls back on collision', async () => {
  const tmp = await fs.mkdtemp(path.join(os.tmpdir(), 'pica-flat-stage-'))
  try {
    const { appDir, config } = await createSampleFixture(tmp)
    const stageDir = path.join(appDir, 'dist-app', 'v5-windows')

    // Pre-seed old binaries + live user assets to verify in-place flat upgrade semantics.
    await fs.mkdir(path.join(stageDir, 'data'), { recursive: true })
    await fs.mkdir(path.join(stageDir, 'user-data'), { recursive: true })
    await fs.mkdir(path.join(stageDir, 'webview2'), { recursive: true })
    await fs.writeFile(path.join(stageDir, 'pica_comic.exe'), 'MZ-old-binary')
    await fs.writeFile(path.join(stageDir, 'data', 'icudtl.dat'), 'icu-old')
    await fs.writeFile(path.join(stageDir, 'window-bounds.json'), '{"x":10,"y":20}')
    await fs.writeFile(path.join(stageDir, 'user-data', 'keep.txt'), 'user-asset')
    await fs.writeFile(path.join(stageDir, 'webview2', 'keep.txt'), 'webview-asset')

    const staged = await stageV5AppPackage(config, { noBuild: true, profile: 'release' })
    assert.equal(staged.executablePath, path.join(stageDir, 'pica_comic.exe'))
    assert.equal(await fs.readFile(path.join(stageDir, 'pica_comic.exe'), 'utf8'), 'MZ-new-binary')
    assert.equal(await fs.readFile(path.join(stageDir, 'data', 'icudtl.dat'), 'utf8'), 'icu-new')
    assert.equal(await fs.readFile(path.join(stageDir, 'window-bounds.json'), 'utf8'), '{"x":10,"y":20}')
    assert.equal(await fs.readFile(path.join(stageDir, 'user-data', 'keep.txt'), 'utf8'), 'user-asset')
    assert.equal(await fs.readFile(path.join(stageDir, 'webview2', 'keep.txt'), 'utf8'), 'webview-asset')

    const stagedManifest = JSON.parse(await fs.readFile(path.join(stageDir, 'fw-app.json'), 'utf8'))
    assert.deepEqual(stagedManifest.reservedNameExemptions, [{ name: 'data', reason: 'Flutter runtime assets' }])

    // Package twice and assert valid ZIP entries, real SHA-256, zero user-data/webview2 leakage, and byte reproducibility.
    const outDir1 = path.join(tmp, 'out1')
    const outDir2 = path.join(tmp, 'out2')
    const pkg1 = await buildV5AppPackage(config, { noBuild: true, outDir: outDir1 })
    const pkg2 = await buildV5AppPackage(config, { noBuild: true, outDir: outDir2 })
    assert.equal(pkg1.zipName, 'picacomic-4.2.11-windows.zip')
    assert.equal(pkg1.sha256, pkg2.sha256, '固定时间戳 ZIP 应逐字节可复现')

    const zipBytes = await fs.readFile(pkg1.zipPath)
    const actualSha = crypto.createHash('sha256').update(zipBytes).digest('hex')
    assert.equal(pkg1.sha256, actualSha)

    const entries = extractZipEntries(zipBytes)
    assert.deepEqual(
      [...entries.keys()].sort(),
      ['data/icudtl.dat', 'fw-app.json', 'images/app_icon.png', 'pica_comic.exe'],
    )
    assert.equal(entries.get('pica_comic.exe').toString('utf8'), 'MZ-new-binary')
    assert.equal(entries.get('data/icudtl.dat').toString('utf8'), 'icu-new')
    assert.equal(entries.has('user-data/keep.txt'), false)
    assert.equal(entries.has('webview2/keep.txt'), false)

    // buildV5AppPackage must reject dev profile.
    await assert.rejects(() => buildV5AppPackage(config, { noBuild: true, profile: 'dev' }), /只允许 release/)

    // Atomic rollback on file-vs-directory collision preserves existing files untouched.
    const rollbackStage = path.join(tmp, 'rollback-stage')
    await fs.mkdir(rollbackStage, { recursive: true })
    await fs.writeFile(path.join(rollbackStage, 'pica_comic.exe'), 'MZ-before-rollback')
    await fs.writeFile(path.join(rollbackStage, 'data'), 'conflicting-file-where-dir-expected')

    await assert.rejects(
      () => stageV5AppPackage(config, { noBuild: true, profile: 'release', stageDir: rollbackStage }),
      /拒绝覆盖目录/,
    )
    assert.equal(await fs.readFile(path.join(rollbackStage, 'pica_comic.exe'), 'utf8'), 'MZ-before-rollback')
    assert.equal(await fs.readFile(path.join(rollbackStage, 'data'), 'utf8'), 'conflicting-file-where-dir-expected')
  } finally {
    await fs.rm(tmp, { recursive: true, force: true })
  }
})

test('manifest validation rejects unexempted reserved dirs and path traversal; assertArtifactCovered catches drift', async () => {
  const tmp = await fs.mkdtemp(path.join(os.tmpdir(), 'pica-manifest-neg-'))
  try {
    const baseManifest = {
      type: 'desktop-app',
      id: 'picacomic',
      name: 'PicaComic',
      description: 'test',
      versionSource: 'release.json',
      package: { windowsExecutable: 'pica_comic.exe', icon: 'images/app_icon.png' },
      commands: [],
    }
    const baseBuild = files => ({
      profiles: {
        release: { build: { command: 'node', args: ['-e', '0'] }, stageDir: 'dist-app/r', files },
        dev: { build: { command: 'node', args: ['-e', '0'] }, stageDir: 'dist-app/d', files },
      },
    })

    for (const reserved of ['data/icudtl.dat', 'webview2/cache', 'package/bin.dll']) {
      assert.throws(
        () => normalizeV5AppBuildConfig(baseBuild([{ from: 'a', to: reserved }]), { buildPath: 'fw-app.build.json' }),
        /不允许写入保留目录/,
      )
    }
    assert.throws(
      () => normalizeV5AppBuildConfig(baseBuild([{ from: '../secret', to: 'a.dll' }]), { buildPath: 'fw-app.build.json' }),
      /不安全/,
    )
    assert.throws(
      () =>
        normalizeV5AppManifest(
          { ...baseManifest, package: { windowsExecutable: 'data/pica.exe', icon: 'images/app_icon.png' } },
          { appDir: tmp, expectedId: 'picacomic', manifestPath: 'fw-app.json' },
        ),
      /不允许写入保留目录/,
    )

    // assertArtifactCovered catches both unregistered DLL and missing declared entry, while allowing dev .pdb.
    const outDir = path.join(tmp, 'build', 'out')
    await fs.mkdir(outDir, { recursive: true })
    await fs.writeFile(path.join(outDir, 'pica_comic.exe'), 'exe')
    await fs.writeFile(path.join(outDir, 'extra_plugin.dll'), 'dll')
    const cfgPath = path.join(tmp, 'fw-app.build.json')
    await fs.writeFile(
      cfgPath,
      JSON.stringify({
        profiles: {
          release: { files: [{ from: 'build/out/pica_comic.exe', to: 'pica_comic.exe' }] },
          dev: { files: [{ from: 'build/out/pica_comic.exe', to: 'pica_comic.exe' }] },
        },
      }),
    )
    await assert.rejects(
      () => assertArtifactCovered(outDir, 'release', { configPath: cfgPath, baseDir: tmp }),
      /未登记到 fw-app\.build\.json/,
    )

    await fs.rm(path.join(outDir, 'extra_plugin.dll'))
    await fs.writeFile(path.join(outDir, 'pica_comic.pdb'), 'pdb')
    await assertArtifactCovered(outDir, 'dev', { configPath: cfgPath, baseDir: tmp })
    await assert.rejects(
      () => assertArtifactCovered(outDir, 'release', { configPath: cfgPath, baseDir: tmp }),
      /未登记到 fw-app\.build\.json/,
    )

    await fs.rm(path.join(outDir, 'pica_comic.pdb'))
    await fs.rm(path.join(outDir, 'pica_comic.exe'))
    await assert.rejects(
      () => assertArtifactCovered(outDir, 'release', { configPath: cfgPath, baseDir: tmp }),
      /声明了不存在的构建产物/,
    )
  } finally {
    await fs.rm(tmp, { recursive: true, force: true })
  }
})
