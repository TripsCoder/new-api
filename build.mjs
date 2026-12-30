import fs from 'node:fs'
import path from 'node:path'
import {createHash} from 'node:crypto'
import {fileURLToPath} from 'node:url'
import vm from 'node:vm'

const root = fileURLToPath(new URL('.', import.meta.url))
const read = name => fs.readFileSync(path.join(root,name),'utf8').replace(/\r\n/g,'\n')
const args = process.argv.slice(2)
const check = args.includes('--check')
const selected = args.find(arg => !arg.startsWith('--'))
if (args.length !== Number(check) + Number(!!selected)) throw new Error('Usage: node build.mjs [key] [--check]')
const keys = fs.readdirSync(path.join(root,'providers'),{withFileTypes:true})
  .filter(e => e.isDirectory()).map(e => e.name).sort()
if (selected && !keys.includes(selected)) throw new Error('Unknown provider ' + selected)
const json = value => JSON.stringify(value,null,2) + '\n'
const sha = source => createHash('sha256').update(source).digest('hex')
function emit(file, data) {
  const target = path.join(root, 'dist', file)
  if (check) {
    if (!fs.readFileSync(target).equals(Buffer.from(data))) throw new Error('Stale release ' + file)
  } else {
    fs.mkdirSync(path.dirname(target),{recursive:true})
    fs.writeFileSync(target,data)
  }
}
const plugins = []
for (const key of selected ? [selected] : keys) {
  const dir = 'providers/' + key + '/'
  const has = name => fs.existsSync(path.join(root,dir+name))
  const parts = []
  if (has('meta.json')) {
    parts.push('export const meta = ' + read(dir+'meta.json').trim() + ';')
    for (const [file, name] of Object.entries({interfaces:'interfaces',contract:'contract',profile:'PROVIDER',ark:'PAISIO_ARK'})) {
      if (has(file+'.json')) parts.push('const ' + name + ' = ' + read(dir+file+'.json').trim() + ';')
    }
    parts.push(read('shared/parameters.js'))
    if (JSON.parse(read(dir+'meta.json')).channelConfig?.properties?.taskProtocolModel) {
      parts.push(read('shared/channel-protocol.js'))
    }
    if (has('profile.json')) parts.push(read('shared/media.js'))
  }
  if (has('driver.js')) parts.push(read(dir+'driver.js'))
  const source = parts.join('\n').trim() + '\n'
  // Trusted sources from this repository only. The release gate also runs
  // the official Go compiler and registry against the resulting files.
  const meta = vm.runInNewContext(source.replace(/^export /gm,'') + '\n;meta',{}, {timeout:3000})
  if (meta.key !== key || meta.apiVersion !== 1 || !meta.models?.length ||
      !/^\d+\.\d+\.\d+$/.test(meta.version) || new Set(meta.models).size !== meta.models.length) {
    throw new Error('Invalid metadata: '+key)
  }
  const file = key + '/' + meta.version + '/plugin.js'
  const record = {key,version:meta.version,file,sha256:sha(source),models:meta.models}
  emit(file,source)
  emit(path.dirname(file)+'/manifest.json',json(record))
  plugins.push(record)
}
if (!selected) emit('candidates.json',json({plugins}))
console.log((check?'Verified ':'Built ')+plugins.length+' plugins')
