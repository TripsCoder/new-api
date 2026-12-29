// Offline release gate. Does not upload or activate plugins.
import {execFileSync} from 'node:child_process'
import fs from 'node:fs'
import path from 'node:path'
import {fileURLToPath} from 'node:url'

const root = fileURLToPath(new URL('.', import.meta.url))
const [checkout, key, ...extra] = process.argv.slice(2)
if (!checkout || extra.length) throw new Error('Usage: node release.mjs <new-api checkout> [key]')
const cwd = path.resolve(checkout)
const dist = path.join(root, 'dist')
const run = (...args) => execFileSync(process.execPath,args,{cwd:root,stdio:'inherit'})
run('build.mjs')
run('build.mjs','--check')
const read = f => JSON.parse(fs.readFileSync(f,'utf8'))
const {plugins} = read(path.join(dist,'candidates.json'))
const selected = plugins.filter(p => !key || p.key === key)
if (!selected.length) throw new Error('Unknown provider ' + key)
const lock = path.join(root,'releases.lock.json')
const versions = fs.existsSync(lock) ? read(lock) : {}
const outputs = []
for (const item of selected) {
  const id = item.key + '@' + item.version
  if (versions[id] && versions[id] !== item.sha256) throw new Error('Version already packaged, bump ' + id)
  versions[id] = item.sha256
  for (const name of ['plugin.js','manifest.json']) {
    const file = path.join(path.dirname(item.file),name)
    const data = fs.readFileSync(path.join(dist,file))
    const target = path.join(root,'releases',file)
    if (!fs.existsSync(target)) outputs.push({target,data})
    else if (!data.equals(fs.readFileSync(target))) throw new Error('Immutable release differs: ' + file)
  }
}
run('--test','--test-reporter=dot','acceptance.test.mjs')
execFileSync('go',['run','-mod=readonly',path.join(root,'verify/main.go'),dist],{cwd,stdio:'inherit'})
for (const {target,data} of outputs) {
  fs.mkdirSync(path.dirname(target),{recursive:true})
  fs.writeFileSync(target,data,{flag:'wx'})
}
fs.writeFileSync(lock, JSON.stringify(versions,Object.keys(versions).sort(),2)+'\n')
console.log('Packaged '+selected.map(p=>p.key+'@'+p.version).join(', '))
