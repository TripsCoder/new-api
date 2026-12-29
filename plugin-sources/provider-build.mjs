import { createHash } from 'node:crypto'
import fs from 'node:fs'

// Build-time dependencies only. The gateway still receives standalone JS.
export const digest = (value) => createHash('sha256').update(value).digest('hex')
export const json = (value) => JSON.stringify(value, null, 2) + '\n'

export function providerBuild(moduleURL) {
  const root = new URL('./', moduleURL)
  const read = (name) => fs.readFileSync(new URL(name, root), 'utf8').replace(/\r\n/g, '\n')
  function inputs(...evidence) {
    const files = ['build.mjs', 'plugin.js', '../provider-build.mjs', ...evidence]
    return Object.fromEntries(files.map((name) => [name, digest(read(name))]))
  }
  function emit(artifacts) {
    for (const [name, content] of Object.entries(artifacts)) {
      if (process.argv.includes('--check')) {
        if (read(name) !== content) throw new Error('Stale artifact ' + name)
        continue
      }
      const file = new URL(name, root)
      if (fs.existsSync(file) && read(name) === content) continue
      fs.mkdirSync(new URL('.', file), { recursive: true })
      fs.writeFileSync(file, content)
    }
  }
  return { read, inputs, emit }
}
