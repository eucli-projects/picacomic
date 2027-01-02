import fs from 'node:fs/promises'
import path from 'node:path'
import { parseSemverStrict, readJson, rootDir } from './v5-app-package-manifest.mjs'

export const VERSION_FILES = Object.freeze({
  releaseJson: 'release.json',
  pubspecYaml: 'pubspec.yaml',
  defDart: 'lib/foundation/def.dart',
  templatesJson: 'eucli-templates.json',
})

const PUBSPEC_VERSION_RE = /^version:[ \t]*([0-9]+\.[0-9]+\.[0-9]+)(?:\+([0-9]+))?[ \t]*$/m
const DEF_DART_VERSION_RE = /const\s+appVersion\s*=\s*["']([0-9]+\.[0-9]+\.[0-9]+)["']\s*;/

function extractPubspecVersion(text) {
  const match = text.match(PUBSPEC_VERSION_RE)
  if (!match) throw new Error('pubspec.yaml 缺少合法 version: x.y.z[+build] 声明')
  return { semver: match[1], buildNumber: match[2] || '' }
}

function extractDefDartVersion(text) {
  const match = text.match(DEF_DART_VERSION_RE)
  if (!match) throw new Error('lib/foundation/def.dart 缺少合法 const appVersion = "x.y.z"; 声明')
  return match[1]
}

function preserveLineEndings(original, updated) {
  const eol = original.includes('\r\n') ? '\r\n' : '\n'
  return updated.replace(/\r\n?/g, '\n').replace(/\n/g, eol)
}

async function readOptionalTemplateSelfVersion(baseDir) {
  const templatesPath = path.join(baseDir, VERSION_FILES.templatesJson)
  let raw
  try {
    raw = await fs.readFile(templatesPath, 'utf8')
  } catch (error) {
    if (error?.code === 'ENOENT') return { hasSelf: false, version: '' }
    throw error
  }
  const data = JSON.parse(raw)
  if (data?.self === undefined || data?.self === null) {
    return { hasSelf: false, version: '' }
  }
  const selfVersion = parseSemverStrict(data.self.version)
  if (!selfVersion) {
    throw new Error('eucli-templates.json.self.version 必须是 x.y.z 格式')
  }
  return { hasSelf: true, version: selfVersion }
}

export async function readAllVersions(baseDir = rootDir) {
  const releaseData = await readJson(path.join(baseDir, VERSION_FILES.releaseJson))
  const releaseVersion = parseSemverStrict(releaseData.version)
  if (!releaseVersion) throw new Error('release.json.version 必须是 x.y.z 格式')

  const pubspecText = await fs.readFile(path.join(baseDir, VERSION_FILES.pubspecYaml), 'utf8')
  const pubspec = extractPubspecVersion(pubspecText)

  const defText = await fs.readFile(path.join(baseDir, VERSION_FILES.defDart), 'utf8')
  const defVersion = extractDefDartVersion(defText)

  const templateSelf = await readOptionalTemplateSelfVersion(baseDir)

  return {
    releaseJson: releaseVersion,
    releaseBuildNumber: typeof releaseData.build === 'number' ? releaseData.build : null,
    pubspecYaml: pubspec.semver,
    pubspecBuildNumber: pubspec.buildNumber,
    defDart: defVersion,
    hasTemplateSelf: templateSelf.hasSelf,
    templatesSelf: templateSelf.version,
  }
}

export async function assertVersionConsistency(baseDir = rootDir) {
  const versions = await readAllVersions(baseDir)
  const tracked = [versions.releaseJson, versions.pubspecYaml, versions.defDart]
  if (versions.hasTemplateSelf) {
    tracked.push(versions.templatesSelf)
  }
  const unique = new Set(tracked)
  if (unique.size !== 1) {
    const details = [
      `release.json=${versions.releaseJson}`,
      `pubspec.yaml=${versions.pubspecYaml}`,
      `lib/foundation/def.dart=${versions.defDart}`,
      ...(versions.hasTemplateSelf ? [`eucli-templates.json(self)=${versions.templatesSelf}`] : []),
    ].join(', ')
    throw new Error(`版本声明不一致: ${details}`)
  }
  if (
    versions.releaseBuildNumber !== null &&
    versions.pubspecBuildNumber &&
    versions.releaseBuildNumber !== Number(versions.pubspecBuildNumber)
  ) {
    throw new Error(
      `构建号声明不一致: release.json.build=${versions.releaseBuildNumber}, pubspec.yaml=+${versions.pubspecBuildNumber}`,
    )
  }
  return versions.releaseJson
}

export function bumpSemver(current, level) {
  const valid = parseSemverStrict(current)
  if (!valid) throw new Error(`当前版本号不是 x.y.z: ${current}`)
  const [major, minor, patch] = valid.split('.').map(Number)
  if (level === 'major') return `${major + 1}.0.0`
  if (level === 'minor') return `${major}.${minor + 1}.0`
  if (level === 'patch') return `${major}.${minor}.${patch + 1}`
  throw new Error(`不支持的升版级别: ${level}`)
}

export async function writeAllVersions(nextVersion, { baseDir = rootDir, dryRun = false, allowSame = false } = {}) {
  const valid = parseSemverStrict(nextVersion)
  if (!valid) throw new Error(`目标版本号不是 x.y.z: ${nextVersion}`)

  const current = await readAllVersions(baseDir)
  if (!allowSame && valid === current.releaseJson) {
    throw new Error(`目标版本号与当前版本相同，拒绝无变化升版: ${valid}`)
  }

  const nextBuild = current.pubspecBuildNumber ? String(Number(current.pubspecBuildNumber) + 1) : ''
  const pubspecValue = nextBuild ? `${valid}+${nextBuild}` : valid

  const releasePath = path.join(baseDir, VERSION_FILES.releaseJson)
  const pubspecPath = path.join(baseDir, VERSION_FILES.pubspecYaml)
  const defPath = path.join(baseDir, VERSION_FILES.defDart)
  const templatesPath = path.join(baseDir, VERSION_FILES.templatesJson)

  const releaseOriginal = await fs.readFile(releasePath, 'utf8')
  const pubspecOriginal = await fs.readFile(pubspecPath, 'utf8')
  const defOriginal = await fs.readFile(defPath, 'utf8')
  const templatesOriginal = current.hasTemplateSelf ? await fs.readFile(templatesPath, 'utf8') : null

  const releaseData = JSON.parse(releaseOriginal)
  if (!releaseData || typeof releaseData !== 'object' || Array.isArray(releaseData)) {
    throw new Error('release.json 顶层必须是 JSON 对象')
  }
  releaseData.version = valid
  if (typeof releaseData.build === 'number' && nextBuild) {
    releaseData.build = Number(nextBuild)
  }

  const planned = [
    {
      filePath: releasePath,
      relPath: VERSION_FILES.releaseJson,
      original: releaseOriginal,
      updated: preserveLineEndings(releaseOriginal, `${JSON.stringify(releaseData, null, 2)}\n`),
    },
    {
      filePath: pubspecPath,
      relPath: VERSION_FILES.pubspecYaml,
      original: pubspecOriginal,
      updated: preserveLineEndings(
        pubspecOriginal,
        pubspecOriginal.replace(PUBSPEC_VERSION_RE, `version: ${pubspecValue}`),
      ),
    },
    {
      filePath: defPath,
      relPath: VERSION_FILES.defDart,
      original: defOriginal,
      updated: preserveLineEndings(
        defOriginal,
        defOriginal.replace(DEF_DART_VERSION_RE, `const appVersion = "${valid}";`),
      ),
    },
  ]

  if (current.hasTemplateSelf && templatesOriginal !== null) {
    const templatesData = JSON.parse(templatesOriginal)
    templatesData.self.version = valid
    planned.push({
      filePath: templatesPath,
      relPath: VERSION_FILES.templatesJson,
      original: templatesOriginal,
      updated: preserveLineEndings(templatesOriginal, `${JSON.stringify(templatesData, null, 2)}\n`),
    })
  }

  if (!dryRun) {
    const written = []
    try {
      for (const entry of planned) {
        await fs.writeFile(entry.filePath, entry.updated, 'utf8')
        written.push(entry)
      }
      await assertVersionConsistency(baseDir)
    } catch (error) {
      const rollbackErrors = []
      for (const entry of written.reverse()) {
        await fs.writeFile(entry.filePath, entry.original, 'utf8').catch(err => {
          rollbackErrors.push(`${entry.relPath}: ${err.message}`)
        })
      }
      if (rollbackErrors.length > 0) {
        throw new Error(`${error.message}；回滚失败: ${rollbackErrors.join('; ')}`)
      }
      throw error
    }
  }

  return {
    previous: current.releaseJson,
    version: valid,
    pubspecVersion: pubspecValue,
    files: planned.map(item => item.relPath),
    dryRun,
  }
}
