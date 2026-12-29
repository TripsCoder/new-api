// Only current sources produce a candidate. Installed snapshots and upstream
// baselines are evidence, never alternative builds for the same plugin key.
import fs from 'node:fs'
import { execFileSync } from 'node:child_process'
import { fileURLToPath } from 'node:url'
import { digest, json, providerBuild } from './provider-build.mjs'

const root = new URL('./', import.meta.url)
const { read, emit } = providerBuild(import.meta.url)
const check = process.argv.includes('--check')
const args = check ? ['--check'] : []
if (process.argv.length !== 2 + args.length) throw new Error('Usage: node plugin-sources/build.mjs [--check]')

// A single builder may emit several manifests. Never execute build scripts
// discovered in unreviewed downloads, fixtures or installed snapshots.
const builders = [
  'aotian-video', 'apipath-video', 'fenglang-video', 'jianwei-video',
  'kuaizi-video', 'media-providers', 'minimax-meta/base-url-compat',
  'monkeyapi-image', 'newtoken-video', 'xiaoxiao-video',
]
for (const dir of builders) {
  const build = new URL(dir + '/build.mjs', root)
  try {
    execFileSync(process.execPath, [fileURLToPath(build), ...args], {stdio:['ignore','ignore','inherit']})
  } catch {
    throw new Error('Provider build failed: ' + dir)
  }
}

const candidates = new Map()
for (const dir of [...builders, 'cangyuan-media', 'newapi-video-generations']) {
  const path = dir + '/dist/manifest.json'
  const manifest = JSON.parse(read(path))
  for (const {key, version, file, sha256} of manifest.plugins ?? [manifest]) {
    if (!key || !version || file !== key + '.plugin.js') throw new Error('Invalid plugin entry in ' + path)
    if (candidates.has(key)) throw new Error('Duplicate plugin key ' + key + ' in ' + path)
    const source = dir + '/dist/' + file
    if (digest(fs.readFileSync(new URL(source, root))) !== sha256) throw new Error('Source mismatch: ' + source)
    candidates.set(key, {key, version, file:source, sha256})
  }
}
if (!candidates.size) throw new Error('No candidates found')
const plugins = [...candidates.values()].sort((a,b) => a.key < b.key ? -1 : 1)
emit({'candidates.json': json({plugins})})
console.log((check ? 'Verified ' : 'Built ') + plugins.length + ' unique task plugins')
