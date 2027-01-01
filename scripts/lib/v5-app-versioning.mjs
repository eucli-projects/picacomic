import fs from 'node:fs/promises'
import path from 'node:path'
import { parseSemverStrict, readJson, rootDir } from './v5-app-package-manifest.mjs'

export const VERSION_FILES = Object.freeze({
  releaseJson: 'release.json',
  pubspecYaml: 'pubspec.yaml',
  defDart: 'lib/foundation/def.dart',
})

function extractPubspecVersion(text) {
  const match = text.match(/^version:\s*([0-9]+\.[0-9]+\.[0-9]+)(?:\+([0-9]+))?\s*$/m)
  if (!match) throw new Error('pubspec.yaml 缺少合法 version: x.y.z[+build] 声明')
  return { semver: match[1], buildNumber: match[2] || '' }
}

function extractDefDartVersion(text) {
  const match = text.match(/const\s+appVersion\s*=\s*["']([0-9]+\.[0-9]+\.[0-9]+)["']\s*;/)
  if (!match) throw new Error('lib/foundation/def.dart 缺少合法 const appVersion = "x.y.z"; 声明')
  return match[1]
}

export async function readAllVersions(baseDir = rootDir) {
  const releaseData = await readJson(path.join(baseDir, VERSION_FILES.releaseJson))
  const releaseVersion = parseSemverStrict(releaseData.version)
  if (!releaseVersion) throw new Error('release.json.version 必须是 x.y.z 格式')

  const pubspecText = await fs.readFile(path.join(baseDir, VERSION_FILES.pubspecYaml), 'utf8')
  const pubspec = extractPubspecVersion(pubspecText)

  const defText = await fs.readFile(path.join(baseDir, VERSION_FILES.defDart), 'utf8')
  const defVersion = extractDefDartVersion(defText)

  return {
    releaseJson: releaseVersion,
    pubspecYaml: pubspec.semver,
    pubspecBuildNumber: pubspec.buildNumber,
    defDart: defVersion,
  }
}

export async function assertVersionConsistency(baseDir = rootDir) {
  const versions = await readAllVersions(baseDir)
  const unique = new Set([versions.releaseJson, versions.pubspecYaml, versions.defDart])
  if (unique.size !== 1) {
    throw new Error(
      `三处版本声明不一致: release.json=${versions.releaseJson}, pubspec.yaml=${versions.pubspecYaml}, lib/foundation/def.dart=${versions.defDart}`,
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

export async function writeAllVersions(nextVersion, { baseDir = rootDir, dryRun = false } = {}) {
  const valid = parseSemverStrict(nextVersion)
  if (!valid) throw new Error(`目标版本号不是 x.y.z: ${nextVersion}`)

  const current = await readAllVersions(baseDir)
  const nextBuild = current.pubspecBuildNumber ? String(Number(current.pubspecBuildNumber) + 1) : ''
  const pubspecValue = nextBuild ? `${valid}+${nextBuild}` : valid

  if (!dryRun) {
    await fs.writeFile(
      path.join(baseDir, VERSION_FILES.releaseJson),
      `${JSON.stringify({ version: valid }, null, 2)}\n`,
      'utf8',
    )

    const pubspecPath = path.join(baseDir, VERSION_FILES.pubspecYaml)
    const pubspecText = await fs.readFile(pubspecPath, 'utf8')
    const updatedPubspec = pubspecText.replace(
      /^version:\s*[0-9]+\.[0-9]+\.[0-9]+(?:\+[0-9]+)?\s*$/m,
      `version: ${pubspecValue}`,
    )
    await fs.writeFile(pubspecPath, updatedPubspec, 'utf8')

    const defPath = path.join(baseDir, VERSION_FILES.defDart)
    const defText = await fs.readFile(defPath, 'utf8')
    const updatedDef = defText.replace(
      /const\s+appVersion\s*=\s*["'][0-9]+\.[0-9]+\.[0-9]+["']\s*;/,
      `const appVersion = "${valid}";`,
    )
    await fs.writeFile(defPath, updatedDef, 'utf8')
  }

  return { previous: current.releaseJson, version: valid, pubspecVersion: pubspecValue, dryRun }
}
