// Upgrade an already provisioned local sample. Never replace a catalog key.
import { chmodSync, lstatSync, readFileSync, renameSync, rmSync, writeFileSync } from 'node:fs';
import { randomBytes } from 'node:crypto';
import { resolve } from 'node:path';
import { parseEnv } from 'node:util';

const file = resolve(import.meta.dirname, '../../.env.scarlet-integrations');
function prepare() {
  if (!lstatSync(file).isFile()) throw new Error();
  const original = readFileSync(file, 'utf8');
  const values = parseEnv(original);
  const added = [];
  const [action, source, minutes] = process.argv.slice(2);
  if (action === '--inventory') {
    if (process.argv.length !== 5 || !/^pg-inventory-[1-9][0-9]{0,18}$/.test(source) ||
        !/^[1-9][0-9]{0,3}$/.test(minutes) || Number(minutes) > 1440) throw new Error();
    const prefix = 'SCARLET_SAMPLE_INVENTORY_';
    const config = {
      SOURCE: source, INTERVAL: minutes + 'm',
      TOKEN: 'spl_' + randomBytes(32).toString('base64url'),
      CATALOG_KEY_HEX: randomBytes(32).toString('hex')
    };
    const present = Object.keys(config).filter(k => prefix + k in values);
    if (present.length === 0) {
      for (const [k, v] of Object.entries(config)) added.push(prefix + k + '=' + v);
    } else if (present.length !== 4 || values[prefix + 'SOURCE'] !== source ||
        values[prefix + 'INTERVAL'] !== config.INTERVAL ||
        !/^spl_[A-Za-z0-9_-]{43}$/.test(values[prefix + 'TOKEN']) ||
        !/^[a-f0-9]{64}$/i.test(values[prefix + 'CATALOG_KEY_HEX'])) throw new Error();
  } else if (action !== undefined) throw new Error();
  for (const provider of action ? [] : ['MYSQL', 'MARIADB', 'MONGODB']) {
    const name = 'SCARLET_DISCOVERY_' + provider;
    if (!values[name + '_DSN'] || !values[name + '_TOKEN']) throw new Error();
    const key = name + '_CATALOG_KEY_HEX';
    if (key in values) {
      if (!/^[0-9a-f]{64}$/i.test(values[key])) throw new Error();
    } else {
      added.push(key + '=' + randomBytes(32).toString('hex'));
    }
  }
  if (added.length) {
    const tmp = file + '.' + randomBytes(12).toString('hex') + '.tmp';
    try {
      writeFileSync(tmp, original + '\n' + added.join('\n') + '\n', { flag: 'wx', mode: 0o600, flush: true });
      if (readFileSync(file, 'utf8') !== original) throw new Error();
      renameSync(tmp, file);
    } finally { rmSync(tmp, { force: true }); }
  } else chmodSync(file, 0o600);
  console.log(JSON.stringify({ added: added.length, existing: (action ? 4 : 3) - added.length, secretsPrinted: false }));
}
try { prepare(); } catch {
  console.error('Check the local sample configuration, or pass --inventory with the preview source and interval in minutes.');
  process.exitCode = 1;
}
