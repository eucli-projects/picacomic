import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import crypto from 'node:crypto'
import fs from 'node:fs/promises'
import os from 'node:os'
import path from 'node:path'
import test from 'node:test'
import { inflateRawSync } from 'node:zlib'
import {
  assertArtifactCovered,
  buildFlutterPubGetArgs,
  buildFlutterWindowsArgs,
  needsPubGet,
} from '../build-windows.mjs'
import {
  buildRuntimeManifest,
  buildV5AppPackage,
  cmdQuote,
  loadAppConfig,
  resolveSpawnSpec,
  rootDir,
  run,
  stageV5AppPackage,
} from '../lib/v5-app-packaging.mjs'
import { normalizeV5AppBuildConfig, normalizeV5AppManifest } from '../lib/v5-app-package-manifest.mjs'
import {
  assertVersionConsistency,
  bumpSemver,
  readAllVersions,
  writeAllVersions,
} from '../lib/v5-app-versioning.mjs'
import { packZipDirectory } from '../lib/v5-app-zip.mjs'

function extractZipEntries(zipBuffer) {
  const entries = new Map()
  let offset = 0
  while (offset + 4 <= zipBuffer.length) {
    const sig = zipBuffer.readUInt32LE(offset)
    if (sig !== 0x04034b50) break
    const flags = zipBuffer.readUInt16LE(offset + 6)
    const method = zipBuffer.readUInt16LE(offset + 8)
    const dosTime = zipBuffer.readUInt16LE(offset + 10)
    const dosDate = zipBuffer.readUInt16LE(offset + 12)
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
    entries.set(name, { data, flags, dosTime, dosDate })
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
  await fs.writeFile(path.join(appDir, 'LICENSE'), 'MIT License\n')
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
            { from: 'LICENSE', to: 'LICENSE' },
          ],
        },
        dev: {
          build: { command: 'node', args: ['-e', '0'] },
          stageDir: 'dist-app/v5-windows-dev',
          files: [
            { from: 'build/out/pica_comic.exe', to: 'pica_comic.exe' },
            { from: 'build/out/data', to: 'data' },
            { from: 'images/app_icon.png', to: 'images/app_icon.png' },
            { from: 'LICENSE', to: 'LICENSE' },
          ],
        },
      },
    },
    { buildPath: path.join(appDir, 'fw-app.build.json'), reservedNameExemptions: manifest.reservedNameExemptions },
  )
  return { appDir, config: { ...manifest, ...build } }
}

test('loads real PicaComic manifest with data exemption, consistent 3-way versions, and bundled LICENSE', async () => {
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

  const licenseStat = await fs.stat(path.join(rootDir, 'LICENSE'))
  assert.equal(licenseStat.isFile(), true)
  assert.ok(licenseStat.size > 0, '仓库根 LICENSE 文件不能为空')
  for (const profileId of ['release', 'dev']) {
    const profileFiles = config.profiles[profileId].files
    assert.ok(
      profileFiles.some(entry => entry.from === 'LICENSE' && entry.to === 'LICENSE'),
      `fw-app.build.json profiles.${profileId}.files 必须包含 LICENSE 映射`,
    )
  }

  const runtimeManifest = buildRuntimeManifest(config, version)
  assert.deepEqual(runtimeManifest.reservedNameExemptions, config.reservedNameExemptions)
})

test('versioning enforces 3-way SSOT (release.json, pubspec.yaml, lib/foundation/def.dart), preserves CRLF, and rejects no-op bumps', async () => {
  assert.equal(bumpSemver('4.2.11', 'patch'), '4.2.12')
  assert.equal(bumpSemver('4.2.11', 'minor'), '4.3.0')
  assert.equal(bumpSemver('4.2.11', 'major'), '5.0.0')
  assert.throws(() => bumpSemver('4.2.11', 'bogus'), /不支持的升版级别/)

  const tmp = await fs.mkdtemp(path.join(os.tmpdir(), 'pica-ver-'))
  try {
    await fs.mkdir(path.join(tmp, 'lib', 'foundation'), { recursive: true })
    await fs.writeFile(path.join(tmp, 'release.json'), JSON.stringify({ version: '4.2.11' }))
    await fs.writeFile(path.join(tmp, 'pubspec.yaml'), 'name: pica_comic\r\nversion: 4.2.11+4211\r\n')
    await fs.writeFile(path.join(tmp, 'lib', 'foundation', 'def.dart'), 'const appVersion = "4.2.11";\n')

    assert.equal(await assertVersionConsistency(tmp), '4.2.11')
    await assert.rejects(() => writeAllVersions('4.2.11', { baseDir: tmp }), /拒绝无变化升版/)

    const dry = await writeAllVersions('4.2.12', { baseDir: tmp, dryRun: true })
    assert.equal(dry.version, '4.2.12')
    assert.equal(dry.pubspecVersion, '4.2.12+4212')
    assert.deepEqual(dry.files, ['release.json', 'pubspec.yaml', 'lib/foundation/def.dart'])
    assert.equal(await assertVersionConsistency(tmp), '4.2.11')

    const applied = await writeAllVersions('4.2.12', { baseDir: tmp, dryRun: false })
    assert.equal(applied.pubspecVersion, '4.2.12+4212')
    assert.equal(await assertVersionConsistency(tmp), '4.2.12')
    const updatedPubspec = await fs.readFile(path.join(tmp, 'pubspec.yaml'), 'utf8')
    assert.ok(updatedPubspec.includes('version: 4.2.12+4212\r\n'), '应保留原 CRLF 行尾而非产生混杂换行')

    await fs.writeFile(path.join(tmp, 'lib', 'foundation', 'def.dart'), 'const appVersion = "9.9.9";\n')
    await assert.rejects(() => assertVersionConsistency(tmp), /版本声明不一致/)
  } finally {
    await fs.rm(tmp, { recursive: true, force: true })
  }
})

test('versioning preserves extra custom metadata fields in release.json and syncs optional numeric build field', async () => {
  const tmp = await fs.mkdtemp(path.join(os.tmpdir(), 'pica-ver-extra-'))
  try {
    await fs.mkdir(path.join(tmp, 'lib', 'foundation'), { recursive: true })
    await fs.writeFile(
      path.join(tmp, 'release.json'),
      `${JSON.stringify(
        {
          version: '4.2.11',
          build: 4211,
          channel: 'stable',
          notes: 'keep me untouched',
          metadata: { owner: 'fast-window', tags: ['desktop', 'portable'] },
        },
        null,
        2,
      )}\n`,
      'utf8',
    )
    await fs.writeFile(path.join(tmp, 'pubspec.yaml'), 'name: pica_comic\nversion: 4.2.11+4211\n', 'utf8')
    await fs.writeFile(path.join(tmp, 'lib', 'foundation', 'def.dart'), 'const appVersion = "4.2.11";\n', 'utf8')

    assert.equal(await assertVersionConsistency(tmp), '4.2.11')

    await writeAllVersions('4.3.0', { baseDir: tmp, dryRun: false })
    const updatedRelease = JSON.parse(await fs.readFile(path.join(tmp, 'release.json'), 'utf8'))
    assert.deepEqual(updatedRelease, {
      version: '4.3.0',
      build: 4212,
      channel: 'stable',
      notes: 'keep me untouched',
      metadata: { owner: 'fast-window', tags: ['desktop', 'portable'] },
    })
    assert.equal(await assertVersionConsistency(tmp), '4.3.0')

    updatedRelease.build = 9999
    await fs.writeFile(path.join(tmp, 'release.json'), `${JSON.stringify(updatedRelease, null, 2)}\n`, 'utf8')
    await assert.rejects(() => assertVersionConsistency(tmp), /构建号声明不一致/)
  } finally {
    await fs.rm(tmp, { recursive: true, force: true })
  }
})

test('writeAllVersions rolls back release.json and pubspec.yaml cleanly if writing def.dart fails', async () => {
  const tmp = await fs.mkdtemp(path.join(os.tmpdir(), 'pica-ver-rollback-'))
  const releasePath = path.join(tmp, 'release.json')
  const pubspecPath = path.join(tmp, 'pubspec.yaml')
  const defPath = path.join(tmp, 'lib', 'foundation', 'def.dart')
  try {
    await fs.mkdir(path.dirname(defPath), { recursive: true })
    const originalRelease = `${JSON.stringify({ version: '4.2.11', build: 4211, channel: 'stable' }, null, 2)}\n`
    const originalPubspec = 'name: pica_comic\nversion: 4.2.11+4211\n'
    const originalDef = 'const appVersion = "4.2.11";\n'
    await fs.writeFile(releasePath, originalRelease, 'utf8')
    await fs.writeFile(pubspecPath, originalPubspec, 'utf8')
    await fs.writeFile(defPath, originalDef, 'utf8')

    await fs.chmod(defPath, 0o444)
    await assert.rejects(() => writeAllVersions('4.3.0', { baseDir: tmp, dryRun: false }))

    assert.equal(await fs.readFile(releasePath, 'utf8'), originalRelease, '写入失败后必须回滚 release.json')
    assert.equal(await fs.readFile(pubspecPath, 'utf8'), originalPubspec, '写入失败后必须回滚 pubspec.yaml')
    assert.equal(await fs.readFile(defPath, 'utf8'), originalDef)
    assert.equal(await assertVersionConsistency(tmp), '4.2.11')
  } finally {
    await fs.chmod(defPath, 0o666).catch(() => {})
    await fs.rm(tmp, { recursive: true, force: true })
  }
})

test('bump-app-version.mjs CLI supports --help, --check, --dry-run and rejects conflicting flags', () => {
  const help = spawnSync(process.execPath, ['scripts/bump-app-version.mjs', '--help'], { cwd: rootDir, encoding: 'utf8' })
  assert.equal(help.status, 0)
  assert.match(help.stdout, /--patch/)

  const check = spawnSync(process.execPath, ['scripts/bump-app-version.mjs', '--check'], { cwd: rootDir, encoding: 'utf8' })
  assert.equal(check.status, 0)
  assert.equal(JSON.parse(check.stdout).ok, true)

  const conflict = spawnSync(process.execPath, ['scripts/bump-app-version.mjs', '--check', '--dry-run'], { cwd: rootDir, encoding: 'utf8' })
  assert.notEqual(conflict.status, 0)
})

test('windows/CMakeLists.txt and windows/runner/* uphold v5-reference-app-flutter@0.2.0 native hardening contracts', async () => {
  const cmake = await fs.readFile(path.join(rootDir, 'windows', 'CMakeLists.txt'), 'utf8')
  assert.match(cmake, /set\(CMAKE_DISABLE_FIND_PACKAGE_JNI TRUE\)[\s\S]*include\(flutter\/generated_plugins\.cmake\)/)
  assert.match(cmake, /PATTERN "native_assets\.json" EXCLUDE/)
  assert.match(cmake, /Directory\.Build\.targets/)
  assert.match(cmake, /NOT _FW_EXISTING_DIR_BUILD_TARGETS STREQUAL _FW_DIR_BUILD_TARGETS/)
  const targetsBlock = cmake.match(/set\(_FW_DIR_BUILD_TARGETS \[=\[([\s\S]*?)\]=\]\)/)
  assert.ok(targetsBlock, '应包含 _FW_DIR_BUILD_TARGETS 模板块')
  assert.match(targetsBlock[1], /<TLogLocation>\$\(IntDir\)tlog\\<\/TLogLocation>/)
  assert.match(targetsBlock[1], /<LastBuildState>/)
  assert.match(targetsBlock[1], /<AdditionalOptions>%\(AdditionalOptions\) \/FS<\/AdditionalOptions>/)
  assert.match(targetsBlock[1], /_SILENCE_EXPERIMENTAL_COROUTINE_DEPRECATION_WARNINGS/)

  const fwShellCpp = await fs.readFile(path.join(rootDir, 'windows', 'runner', 'fw_shell.cpp'), 'utf8')
  assert.doesNotMatch(
    fwShellCpp,
    /SetWindowLong(?:Ptr)?[AW]?\([^;]*WS_EX_TOOLWINDOW/,
    '禁止通过 SetWindowLong* 设置 WS_EX_TOOLWINDOW 隐藏任务栏 hack',
  )
  assert.doesNotMatch(
    fwShellCpp,
    /\|\s*WS_EX_TOOLWINDOW/,
    '禁止按位或设置 WS_EX_TOOLWINDOW 隐藏任务栏 hack',
  )
  assert.match(fwShellCpp, /CLSID_TaskbarList/)
  assert.match(fwShellCpp, /setWebView2UserDataFolder/)
  assert.match(fwShellCpp, /MB_ERR_INVALID_CHARS/)
  assert.match(fwShellCpp, /GA_ROOTOWNER/)
  assert.match(fwShellCpp, /GW_OWNER/)

  const enumMonitorMatch = fwShellCpp.match(/BOOL CALLBACK EnumMonitorProc\([\s\S]*?\n\}/)
  assert.ok(enumMonitorMatch, '应包含 EnumMonitorProc 回调')
  assert.match(enumMonitorMatch[0], /info\.rcWork/, 'EnumMonitorProc 应使用工作区 info.rcWork')
  assert.doesNotMatch(enumMonitorMatch[0], /info\.rcMonitor/, 'EnumMonitorProc 不得使用含任务栏的 info.rcMonitor')

  const workspaceHelperMatch = fwShellCpp.match(/RECT ScreenRectToWorkspaceRect\([\s\S]*?\n\}/)
  assert.ok(workspaceHelperMatch, '应包含 ScreenRectToWorkspaceRect 坐标转换辅助函数')
  assert.match(workspaceHelperMatch[0], /GetWindowLongPtrW\(hwnd, GWL_EXSTYLE\) & WS_EX_TOOLWINDOW/)
  assert.match(workspaceHelperMatch[0], /MonitorFromRect\(&screen_rect, MONITOR_DEFAULTTONEAREST\)/)
  assert.match(workspaceHelperMatch[0], /info\.rcWork\.left - info\.rcMonitor\.left/)
  assert.match(workspaceHelperMatch[0], /info\.rcWork\.top - info\.rcMonitor\.top/)
  assert.match(workspaceHelperMatch[0], /OffsetRect\(&workspace,/)
  assert.match(
    fwShellCpp,
    /wp\.rcNormalPosition = ScreenRectToWorkspaceRect\(hwnd_, screen_rect\);[\s\S]*?SetWindowPlacement\(hwnd_, &wp\)/,
    'setPhysicalBounds 在最大化/最小化态写入 SetWindowPlacement 前必须转换为工作区坐标',
  )

  const flutterWindowCpp = await fs.readFile(path.join(rootDir, 'windows', 'runner', 'flutter_window.cpp'), 'utf8')
  assert.match(flutterWindowCpp, /ReadColorArg/)
  assert.match(flutterWindowCpp, /std::get_if<int64_t>/)
  assert.match(flutterWindowCpp, /std::get_if<int32_t>/)

  const mainCpp = await fs.readFile(path.join(rootDir, 'windows', 'runner', 'main.cpp'), 'utf8')
  assert.match(mainCpp, /ScopedComInitializer/)
  assert.match(mainCpp, /SetEnvironmentVariableW\(L"WEBVIEW2_USER_DATA_FOLDER", nullptr\)/)

  const utilsCpp = await fs.readFile(path.join(rootDir, 'windows', 'runner', 'utils.cpp'), 'utf8')
  assert.match(utilsCpp, /wcsnlen\(utf16_string, UNICODE_STRING_MAX_CHARS\)/)
  assert.match(utilsCpp, /target_length <= 0 \|\| static_cast<size_t>\(target_length\)/)
})

test('needsPubGet validates lock freshness, metadata presence, and resolved plugin symlinks without false-stale loops', async () => {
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
    for (const pluginName of ['sample_plugin', 'sample_ffi']) {
      const pDir = path.join(tmp, 'windows', 'flutter', 'ephemeral', '.plugin_symlinks', pluginName, 'windows')
      await fs.mkdir(pDir, { recursive: true })
      await fs.writeFile(path.join(pDir, 'CMakeLists.txt'), '# ok\n')
    }

    const now = new Date()
    const older = new Date(now.getTime() - 10_000)
    await fs.utimes(path.join(tmp, 'pubspec.yaml'), older, older)
    await fs.utimes(path.join(tmp, 'pubspec.lock'), older, older)
    // Simulate Flutter 3.47+ leaving .flutter-plugins-dependencies untouched when plugin set is unchanged
    await fs.utimes(path.join(tmp, '.flutter-plugins-dependencies'), new Date(now.getTime() - 20_000), new Date(now.getTime() - 20_000))
    await fs.utimes(path.join(tmp, '.dart_tool', 'package_config.json'), now, now)
    await fs.utimes(path.join(tmp, '.dart_tool', 'version'), now, now)
    assert.equal(await needsPubGet(tmp), false)

    await fs.rm(path.join(tmp, '.flutter-plugins-dependencies'))
    assert.equal(await needsPubGet(tmp), true)

    await fs.writeFile(path.join(tmp, '.flutter-plugins-dependencies'), '{}')
    assert.equal(await needsPubGet(tmp), false)
    const newer = new Date(now.getTime() + 5_000)
    await fs.utimes(path.join(tmp, 'pubspec.lock'), newer, newer)
    assert.equal(await needsPubGet(tmp), true)
  } finally {
    await fs.rm(tmp, { recursive: true, force: true })
  }
})

test('build-windows.mjs builds supported Flutter 3.47+ flags including --no-pub, --build-name, and --no-example on pub get', () => {
  assert.deepEqual(buildFlutterPubGetArgs(), ['pub', 'get', '--no-example', '--enforce-lockfile'])
  assert.deepEqual(buildFlutterWindowsArgs('release', { buildName: '4.2.11' }), [
    'build',
    'windows',
    '--release',
    '--no-pub',
    '--build-name=4.2.11',
  ])
  assert.deepEqual(buildFlutterWindowsArgs('dev', { buildName: '4.2.11', buildNumber: 4211 }), [
    'build',
    'windows',
    '--debug',
    '--no-pub',
    '--build-name=4.2.11',
    '--build-number=4211',
  ])
  assert.throws(() => buildFlutterWindowsArgs('staging', { buildName: '4.2.11' }), /未知 profile/)
  assert.throws(() => buildFlutterWindowsArgs('release', { buildName: 'bad-ver' }), /x\.y\.z/)
  assert.throws(() => buildFlutterWindowsArgs('release', { buildName: '4.2.11', buildNumber: 0 }), /正整数/)
})

test('flat portable upgrade preserves user-data/window-bounds, produces deterministic UTF-8 ZIP with LICENSE, and rolls back on collision', async () => {
  const tmp = await fs.mkdtemp(path.join(os.tmpdir(), 'pica-flat-stage-'))
  try {
    const { appDir, config } = await createSampleFixture(tmp)
    const stageDir = path.join(appDir, 'dist-app', 'v5-windows')

    await fs.mkdir(path.join(stageDir, 'data'), { recursive: true })
    await fs.mkdir(path.join(stageDir, 'user-data', 'webview2'), { recursive: true })
    await fs.writeFile(path.join(stageDir, 'pica_comic.exe'), 'MZ-old-binary')
    await fs.writeFile(path.join(stageDir, 'data', 'icudtl.dat'), 'icu-old')
    await fs.writeFile(path.join(stageDir, 'window-bounds.json'), '{"x":10,"y":20}')
    await fs.writeFile(path.join(stageDir, 'user-data', 'keep.txt'), 'user-asset')
    await fs.writeFile(path.join(stageDir, 'user-data', 'webview2', 'keep.txt'), 'webview-asset')

    const staged = await stageV5AppPackage(config, { noBuild: true, profile: 'release' })
    assert.equal(staged.executablePath, path.join(stageDir, 'pica_comic.exe'))
    assert.equal(await fs.readFile(path.join(stageDir, 'pica_comic.exe'), 'utf8'), 'MZ-new-binary')
    assert.equal(await fs.readFile(path.join(stageDir, 'data', 'icudtl.dat'), 'utf8'), 'icu-new')
    assert.equal(await fs.readFile(path.join(stageDir, 'LICENSE'), 'utf8'), 'MIT License\n')
    assert.equal(await fs.readFile(path.join(stageDir, 'window-bounds.json'), 'utf8'), '{"x":10,"y":20}')
    assert.equal(await fs.readFile(path.join(stageDir, 'user-data', 'keep.txt'), 'utf8'), 'user-asset')
    assert.equal(await fs.readFile(path.join(stageDir, 'user-data', 'webview2', 'keep.txt'), 'utf8'), 'webview-asset')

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
      [...entries.keys()],
      ['LICENSE', 'data/icudtl.dat', 'fw-app.json', 'images/app_icon.png', 'pica_comic.exe'],
    )
    assert.equal(entries.get('pica_comic.exe').data.toString('utf8'), 'MZ-new-binary')
    assert.equal(entries.get('LICENSE').data.toString('utf8'), 'MIT License\n')
    assert.equal(entries.has('user-data/keep.txt'), false)
    assert.equal(entries.has('user-data/webview2/keep.txt'), false)

    // UTF-8 filename flag + deterministic code-point sort (including nested paths) + fixed DOS timestamps
    const utf8Src = path.join(tmp, 'utf8-zip-src')
    await fs.mkdir(path.join(utf8Src, 'a'), { recursive: true })
    await fs.writeFile(path.join(utf8Src, '说明.txt'), '中文内容')
    await fs.writeFile(path.join(utf8Src, 'B.txt'), 'upper')
    await fs.writeFile(path.join(utf8Src, 'a.txt'), 'lower')
    await fs.writeFile(path.join(utf8Src, 'a-file.txt'), 'hyphen')
    await fs.writeFile(path.join(utf8Src, 'a', 'z.txt'), 'nested')
    const utf8Zip = path.join(tmp, 'utf8.zip')
    packZipDirectory(utf8Src, utf8Zip)
    const utf8Entries = extractZipEntries(await fs.readFile(utf8Zip))
    assert.deepEqual([...utf8Entries.keys()], ['B.txt', 'a-file.txt', 'a.txt', 'a/z.txt', '说明.txt'])
    assert.equal(utf8Entries.get('说明.txt').flags & 0x0800, 0x0800)
    for (const [entryName, meta] of utf8Entries.entries()) {
      assert.equal(meta.dosTime, 0x0000, `${entryName} 必须使用固定 DOS 时间`)
      assert.equal(meta.dosDate, 0x0021, `${entryName} 必须使用固定 DOS 日期`)
    }

    await assert.rejects(() => buildV5AppPackage(config, { noBuild: true, profile: 'dev' }), /只允许 release/)

    // Rollback on collision preserves previous files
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

test('manifest validation rejects unexempted reserved dirs, traversal, and duplicates; assertArtifactCovered aggregates drift', async () => {
  const tmp = await fs.mkdtemp(path.join(os.tmpdir(), 'pica-manifest-neg-'))
  try {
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
      () => normalizeV5AppBuildConfig(baseBuild([{ from: 'a', to: 'fw-app.json' }]), { buildPath: 'fw-app.build.json' }),
      /不能覆盖 fw-app\.json/,
    )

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

    // Negative proof: BOTH missing required files AND unexpected extra files are aggregated in one error
    await fs.writeFile(
      cfgPath,
      JSON.stringify({
        profiles: {
          release: {
            files: [
              { from: 'build/out/pica_comic.exe', to: 'pica_comic.exe' },
              { from: 'build/out/missing_a.dll', to: 'missing_a.dll' },
              { from: 'build/out/missing_b.dll', to: 'missing_b.dll' },
            ],
          },
          dev: {
            files: [{ from: 'build/out/pica_comic.exe', to: 'pica_comic.exe' }],
          },
        },
      }),
    )
    await fs.writeFile(path.join(outDir, 'pica_comic.exe'), 'exe')
    await fs.writeFile(path.join(outDir, 'extra_x.dll'), 'x')
    await fs.writeFile(path.join(outDir, 'extra_y.dll'), 'y')
    await assert.rejects(
      () => assertArtifactCovered(outDir, 'release', { configPath: cfgPath, baseDir: tmp }),
      error => {
        const msg = String(error?.message || '')
        assert.match(msg, /extra_x\.dll/)
        assert.match(msg, /extra_y\.dll/)
        assert.match(msg, /missing_a\.dll/)
        assert.match(msg, /missing_b\.dll/)
        assert.match(msg, /未登记到 fw-app\.build\.json/)
        assert.match(msg, /声明了不存在的构建产物/)
        return true
      },
    )
  } finally {
    await fs.rm(tmp, { recursive: true, force: true })
  }
})

test('cmdQuote safely escapes spaces, quotes, %VAR%, !VAR!, shell metacharacters, and trailing backslashes for both 1-pass and 2-pass .bat/.cmd invocations', async () => {
  assert.equal(cmdQuote('plain-arg'), 'plain-arg')
  assert.equal(cmdQuote(''), '^"^"')
  assert.equal(cmdQuote('', { forBatch: true }), '^^^"^^^"')
  assert.throws(() => cmdQuote('line1\nline2'), /换行符/)
  assert.throws(() => cmdQuote('nul\0byte'), /空字节/)

  assert.match(cmdQuote('hello world'), /\^\s/)
  assert.match(cmdQuote('say "hi"'), /\\\^"/)
  assert.match(cmdQuote('%OS%'), /\^%OS\^%/)
  assert.match(cmdQuote('!OS!'), /\^!OS\^!/)
  assert.match(cmdQuote('say "a&echo PWNED"', { forBatch: true }), /\^\^\^&/)
  assert.match(cmdQuote('%PATH%', { forBatch: true }), /\^%PATH\^%/)
  for (const ch of ['&', '|', '<', '>', '^']) {
    assert.ok(cmdQuote(`a${ch}b`).includes(`^${ch}`), `必须转义元字符 ${ch}`)
    assert.ok(cmdQuote(`a${ch}b`, { forBatch: true }).includes(`^^^${ch}`), `批处理双轮解析必须转义元字符 ${ch}`)
  }
  assert.ok(cmdQuote('C:\\dir\\').includes('\\\\^"'), '尾部反斜杠在闭合引号前必须翻倍')
  assert.ok(cmdQuote('C:\\dir\\', { forBatch: true }).includes('\\\\^^^"'), '批处理尾部反斜杠在闭合引号前必须翻倍')

  if (process.platform === 'win32') {
    const directNode = resolveSpawnSpec('node', ['--version'])
    assert.equal(directNode.windowsVerbatimArguments, false, '直接 PE 可执行文件应绕过 cmd.exe 直接拉起')
    assert.match(directNode.command, /node(?:\.exe)?$/i)

    const binTmp = await fs.mkdtemp(path.join(os.tmpdir(), 'pica-pathext-dot-'))
    try {
      const dottedExe = path.join(binTmp, 'python3.12.exe')
      const dottedCmd = path.join(binTmp, 'my.tool.cmd')
      await fs.writeFile(dottedExe, 'stub-exe', 'utf8')
      await fs.writeFile(dottedCmd, '@echo off\r\n', 'utf8')
      const customEnv = { ...process.env, PATH: binTmp, PATHEXT: '.COM;.EXE;.BAT;.CMD' }

      const resolvedDottedExe = resolveSpawnSpec('python3.12', ['--version'], { platform: 'win32', env: customEnv })
      assert.equal(resolvedDottedExe.command, dottedExe)
      assert.equal(resolvedDottedExe.windowsVerbatimArguments, false)

      const resolvedDottedCmd = resolveSpawnSpec('my.tool', ['a&b'], { platform: 'win32', env: customEnv })
      assert.equal(resolvedDottedCmd.windowsVerbatimArguments, true)
      assert.deepEqual(resolvedDottedCmd.args.slice(0, 4), ['/d', '/v:off', '/s', '/c'])
    } finally {
      await fs.rm(binTmp, { recursive: true, force: true })
    }

    const canaryTmp = await fs.mkdtemp(path.join(os.tmpdir(), 'pica-cmd-quote '))
    try {
      const canaryFile = path.join(canaryTmp, 'pwned.txt')
      const fullVectors = [
        '',
        'plain',
        'hello world',
        '--build-name=4.2.11',
        'say "hi"',
        'say "a&echo PWNED"',
        'x" & echo PWNED & "y',
        `x" & echo PWNED > "${canaryFile}" & "y`,
        'a\\"b',
        'a\\\\"b',
        '!OS!',
        '%OS%',
        '%PATH%',
        '100%',
        'a%OS%b',
        'a&echo PWNED',
        'a|b<c>d^e',
        'C:\\path with space\\',
        'C:\\trailing\\\\',
        'a(b)c!d;e,f=g',
        'combo "q" %OS% & | < > ^ \\',
      ]

      const cmdLine = [
        `"${process.execPath}"`,
        '-e',
        cmdQuote('process.stdout.write(JSON.stringify(process.argv.slice(1)))'),
        '--',
        ...fullVectors.map(v => cmdQuote(v)),
      ].join(' ')
      const exeRes = spawnSync(process.env.ComSpec || 'cmd.exe', ['/d', '/v:off', '/s', '/c', `"${cmdLine}"`], {
        encoding: 'utf8',
        windowsVerbatimArguments: true,
        windowsHide: true,
      })
      assert.equal(exeRes.status, 0, exeRes.stderr)
      assert.deepEqual(JSON.parse(exeRes.stdout), fullVectors)
      await assert.rejects(() => fs.access(canaryFile), '1-pass cmd.exe 不得执行任何注入重定向')

      const batPath = path.join(canaryTmp, 'flutter style.cmd')
      await fs.writeFile(
        batPath,
        `@echo off\r\nSETLOCAL\r\n"${process.execPath}" -e "process.stdout.write(JSON.stringify(process.argv.slice(1)))" -- %* & rem trailing\r\n`,
        'utf8',
      )
      const batSpec = resolveSpawnSpec(batPath, fullVectors)
      assert.equal(batSpec.windowsVerbatimArguments, true)
      assert.deepEqual(batSpec.args.slice(0, 4), ['/d', '/v:off', '/s', '/c'])
      const batRes = spawnSync(batSpec.command, batSpec.args, {
        encoding: 'utf8',
        windowsVerbatimArguments: batSpec.windowsVerbatimArguments,
        windowsHide: true,
      })
      assert.equal(batRes.status, 0, batRes.stderr)
      assert.deepEqual(JSON.parse(batRes.stdout), fullVectors)
      await assert.rejects(() => fs.access(canaryFile), '2-pass .cmd 包装器不得执行任何注入命令或写入金丝雀文件')
    } finally {
      await fs.rm(canaryTmp, { recursive: true, force: true })
    }
  }

  await run(process.execPath, ['-e', 'process.exit(0)', 'a&exit 99'], rootDir, {
    shell: true,
    windowsVerbatimArguments: true,
    windowsHide: true,
  })
})
