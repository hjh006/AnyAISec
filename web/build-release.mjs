// Pair the shipped SPA with the exact migration files embedded by Go.
// A separate operator-held pin authenticates the bundle at promotion.
import { createHash } from 'node:crypto'
import { createReadStream } from 'node:fs'
import { readdir, writeFile } from 'node:fs/promises'
import { join, sep } from 'node:path'
import { fileURLToPath } from 'node:url'

const web = fileURLToPath(new URL('dist/', import.meta.url))
const schema = fileURLToPath(new URL('../backend/internal/store/migrations/', import.meta.url))

async function checksum(root, names) {
  const sum = createHash('sha256')
  for (const name of names.sort((a,b) => Buffer.compare(Buffer.from(a),Buffer.from(b)))) {
    const file = createHash('sha256')
    for await (const chunk of createReadStream(join(root, name))) file.update(chunk)
    sum.update(name).update('\0').update(file.digest())
  }
  return sum.digest('hex')
}

const pages = ['index.html']
for (const entry of await readdir(join(web,'assets'), { recursive:true, withFileTypes:true })) {
  if (entry.isDirectory()) continue
  if (!entry.isFile()) throw new Error('Unexpected non-file in built web assets')
  pages.push(join(entry.parentPath,entry.name).slice(web.length).split(sep).join('/'))
}
const migrations = (await readdir(schema)).filter(name => name.endsWith('.sql'))
if (migrations.length === 0 || pages.length < 2) throw new Error('Missing application assets or migrations')
const version = { format:1, schema:await checksum(schema,migrations), bundle:await checksum(web,pages) }
await writeFile(join(web,'release.json'), JSON.stringify(version) + '\n')
