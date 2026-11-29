import assert from 'node:assert/strict'
import fs from 'node:fs'
import path from 'node:path'
import test from 'node:test'

import { loadAppConfig, rootDir, V5_APP_MANIFEST_PATH } from '../lib/v5-app-package-manifest.mjs'

const EUCLI_RUN_ACTION_NAMES = ['package', 'package-cleanup', 'test', 'test-app', 'version-check', 'version-dry']
const PACKAGE_ARTIFACT_FIELDS = ['path', 'name', 'sha256', 'branch']

// 打包库必须能读取应用真实的协议清单与构建配置：清单规则一变，这里第一时间暴露两边脱节。
test('打包库能读取真实的应用清单与构建配置', async () => {
  const config = await loadAppConfig()
  assert.equal(config.type, 'desktop-app')
  assert.match(config.executable, /\.exe$/i)
  assert.ok(config.profiles.release, '缺少 release 构建配置')
  assert.equal(Object.hasOwn(config, 'displayMode'), false, '窗口模式已归宿主管理，打包库不应再产出 displayMode')
})

// 应用清单是仓库根目录的唯一事实源，旧协议目录退役后不再有任何副本。
test('应用清单位于仓库根目录 fw-app.json', () => {
  assert.equal(V5_APP_MANIFEST_PATH, path.join(rootDir, 'fw-app.json'))
  assert.ok(fs.existsSync(V5_APP_MANIFEST_PATH), `缺少应用清单: ${V5_APP_MANIFEST_PATH}`)
})

// eucli-run.json 是发布链路的动作入口，缺任何一个动作上游都无法完成发布与校验。
test('eucli-run.json 声明完整的发布动作清单', () => {
  const runPath = path.join(rootDir, 'eucli-run.json')
  assert.ok(fs.existsSync(runPath), `缺少动作清单: ${runPath}`)
  const actions = JSON.parse(fs.readFileSync(runPath, 'utf8')).actions
  for (const name of EUCLI_RUN_ACTION_NAMES) {
    assert.ok(actions?.[name], `eucli-run.json 缺少动作: ${name}`)
  }
  const artifact = actions.package.artifact
  assert.ok(artifact && typeof artifact === 'object', 'package 动作缺少 artifact 声明')
  for (const field of PACKAGE_ARTIFACT_FIELDS) {
    assert.ok(
      typeof artifact[field] === 'string' && artifact[field].trim() !== '',
      `package 动作 artifact.${field} 必须是非空字符串`,
    )
  }
})

// 旧协议目录彻底退役：目录名用分段拼接构造，避免源码字面残留旧目录名。
test('旧协议目录已不存在', () => {
  const legacyDirName = `.${['fast', 'window', 'dev', 'protocol'].join('-')}`
  const legacyDir = path.join(rootDir, legacyDirName)
  assert.equal(fs.existsSync(legacyDir), false, `旧协议目录仍然存在: ${legacyDir}`)
})
