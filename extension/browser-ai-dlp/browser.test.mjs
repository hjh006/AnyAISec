import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {createHash} from 'node:crypto';
import {mkdtemp, readFile, rm, writeFile} from 'node:fs/promises';
import {createRequire} from 'node:module';
import {platform, release, tmpdir} from 'node:os';
import {join} from 'node:path';
import {after, test} from 'node:test';
import {fileURLToPath} from 'node:url';
import {managedChatFixture} from './fixture/server.mjs';

const {chromium} = createRequire(import.meta.url)('playwright-core');
const packageScript = fileURLToPath(new URL('pack.py', import.meta.url));
const ready = 'form[data-scarlet-ai-dlp-ready]';
const status = '[data-scarlet-ai-dlp-status]';

// Opt-in, local-only acceptance report. No page content, target URL,
// cookies, host name, or automatic upload is permitted.
const reportPath = process.env.SCARLET_DLP_TEST_REPORT;
const deviceRef = process.env.SCARLET_DLP_TEST_DEVICE_REF;
let blockPassed = false, observePassed = false, aidrPassed = false, version;
after(async () => {
  if (!reportPath && !deviceRef) return;
  assert.ok(reportPath && /^[a-f0-9]{64}$/.test(deviceRef ?? ''), 'provide a new report path and the registered device reference');
  assert.ok(blockPassed && observePassed && aidrPassed, 'both acceptance modes and AIDR messaging must have run successfully');
  const code = createHash('sha256');
  for (const filename of ['content.js', 'aidr.js', 'inspection.js', 'manifest.json', 'pack.py', 'browser.test.mjs', 'fixture/server.mjs', 'fixture/managed-chat.html', 'package-lock.json']) {
    code.update(filename + '\0').update((await readFile(new URL(filename, import.meta.url), 'utf8')).replaceAll('\r\n', '\n')).update('\0');
  }
  const osVersion = release().match(/^[0-9]+\.[0-9]+\.[0-9]+/)?.[0];
  assert.ok(osVersion && version);
  const report = {
    protocol: 'managed-form-v1', deviceRef, os: platform() === 'win32' ? 'windows' : platform(),
    osVersion, ...version, suiteDigest: code.digest('hex'), checkedAt: new Date().toISOString(),
    checks: ['sensitive_paste', 'sensitive_submit', 'sensitive_csv', 'unsupported_pdf',
      'normal_submit', 'changed_action', 'unmanaged_page', 'observe_delivery']
  };
  await writeFile(reportPath, JSON.stringify(report) + '\n', {flag: 'wx', mode: 0o600});
});

async function start(t, mode, aidr = false) {
  const root = await mkdtemp(join(tmpdir(), 'scarlet-browser-dlp-'));
  const fixture = managedChatFixture();
  let browser;
  t.after(async () => {
    if (browser) await browser.close();
    if (fixture.server.listening) await new Promise(resolve => fixture.server.close(resolve));
    await rm(root, {recursive: true, force: true});
  });
  await new Promise((resolve, reject) => fixture.server.listen(0, '127.0.0.1', resolve).once('error', reject));
  const origin = `http://127.0.0.1:${fixture.server.address().port}`;
  const archive = join(root, 'extension.zip');
  const extension = join(root, 'extension');
  const python = platform() === 'win32' ? 'python' : 'python3';
  execFileSync(python, [packageScript, '--origin', origin, '--page', '/managed-chat', '--mode', mode,
    ...(aidr ? ['--aidr'] : []), '--version', 'isolated-test', '--category', 'email', '--category', 'phone', '--output', archive]);
  execFileSync(python, ['-m', 'zipfile', '-e', archive, extension]);
  const executablePath = process.env.SCARLET_DLP_CHROME_EXECUTABLE;
  browser = await chromium.launchPersistentContext(join(root, 'profile'), executablePath ? {
    executablePath,
    args: ['--enable-unsafe-extension-debugging'],
    ignoreDefaultArgs: ['--disable-extensions']
  } : {
    channel: 'chromium',
    args: [`--disable-extensions-except=${extension}`, `--load-extension=${extension}`]
  });
  if (executablePath) {
    const browserSession = browser.browser();
    const session = browserSession ? await browserSession.newBrowserCDPSession() : await browser.newCDPSession(browser.pages()[0]);
    const loaded = await session.send('Extensions.loadUnpacked', {path: extension});
    assert.ok(loaded.id, 'temporary profile did not load the packaged extension');
  }
  const page = await browser.newPage();
  if (reportPath) {
    await page.goto(origin + '/managed-chat');
    const ua = await page.evaluate(() => navigator.userAgent);
    const build = browser.browser()?.version() ?? (await (await browser.newCDPSession(page)).send('Browser.getVersion')).product.split('/').at(-1);
    assert.match(build, /^[0-9]+(?:\.[0-9]+){3}$/);
    const brands = await page.evaluate(() => navigator.userAgentData?.brands?.map(b => b.brand) ?? []);
    const name = brands.includes('Microsoft Edge') || /Edg\//.test(ua) ? 'edge' : brands.includes('Google Chrome') ? 'chrome' : 'chromium';
    const current = {browser: name, build};
    if (version) assert.deepEqual(current, version);
    version = current;
  }
  const open = async () => {
    await page.goto(`${origin}/managed-chat`);
    await page.locator(`${ready}[data-scarlet-ai-dlp-ready="${mode}"]`).waitFor({timeout: 5000});
  };
  await open();
  return {origin, open, page, browser, submissions: fixture.submissions};
}

async function paste(page, text) {
  return page.locator('textarea').evaluate((input, value) => {
    const data = new DataTransfer();
    data.setData('text/plain', value);
    const event = new ClipboardEvent('paste', {clipboardData: data, bubbles: true, cancelable: true});
    return input.dispatchEvent(event);
  }, text);
}

test('MV3 block pilot inspects the DOM and controls real form delivery', async t => {
  const {page, open, origin, submissions} = await start(t, 'block');
  const prompt = page.locator('textarea');
  const attach = page.locator('input[type=file]');
  const submit = page.getByRole('button', {name: '提交示例'});
  const posts = [];
  page.on('request', request => { if (request.method() === 'POST') posts.push(new URL(request.url()).pathname); });

  await prompt.fill('fixture@');
  await prompt.evaluate(node => node.setSelectionRange(node.value.length, node.value.length));
  assert.equal(await paste(page, 'example.test'), false);
  assert.match(await page.locator(status).textContent(), /电子邮箱/);
  assert.doesNotMatch(await page.locator(status).textContent(), /fixture@|example\.test/);
  assert.equal(await paste(page, 'sample'), true);

  await prompt.fill('direct typed contact fixture@example.test');
  await submit.click();
  await page.locator(`${status}[data-channel="submit"][data-outcome="matched"]`).waitFor();
  assert.equal(submissions(), 0);

  await prompt.fill('approved sample');
  await attach.setInputFiles({name: 'synthetic-private.csv', mimeType: 'text/csv', buffer: Buffer.from('contact\nfixture@example.test\n')});
  await page.locator(`${status}[data-channel="attachment"][data-outcome="matched"]`).waitFor();
  await submit.click();
  await page.locator(`${status}[data-channel="submit"][data-outcome="matched"]`).waitFor();
  assert.equal(submissions(), 0);
  assert.doesNotMatch(await page.locator(status).textContent(), /synthetic-private/);

  await attach.setInputFiles({name: 'unsupported.pdf', mimeType: 'application/pdf', buffer: Buffer.from('%PDF-1.7')});
  await submit.click();
  await page.locator(`${status}[data-channel="submit"][data-outcome="unsupported"]`).waitFor();
  assert.equal(submissions(), 0);

  await attach.setInputFiles({name: 'clear.txt', mimeType: 'text/plain', buffer: Buffer.from('approved test sample')});
  await submit.click();
  await page.getByText('示例已提交').waitFor();
  assert.equal(submissions(), 1);
  assert.deepEqual(posts, ['/managed-chat']);

  await open();
  await page.locator('form').evaluate(form => form.setAttribute('action', '/different-endpoint'));
  await submit.click();
  await page.locator(`${status}[data-outcome="unsupported"]`).waitFor();
  assert.deepEqual(posts, ['/managed-chat']);

  await page.goto(`${origin}/managed-chat-other`);
  assert.equal(await page.locator(ready).count(), 0);
  assert.equal(await paste(page, 'fixture@example.test'), true);
  assert.equal(await page.locator(status).count(), 0);
  blockPassed = true;
});

test('observe mode reports matches and permits the supported form submission', async t => {
  const {page, submissions} = await start(t, 'observe');
  assert.equal(await paste(page, 'fixture@example.test'), true);
  assert.match(await page.locator(status).textContent(), /已观察/);
  await page.locator('textarea').fill('fixture@example.test');
  await page.locator('input[type=file]').setInputFiles({name: 'example.csv', mimeType: 'text/csv', buffer: Buffer.from('phone\n13900000000\n')});
  await page.locator(`${status}[data-channel="attachment"][data-outcome="matched"]`).waitFor();
  await page.getByRole('button', {name: '提交示例'}).click();
  await page.getByText('示例已提交').waitFor();
  assert.equal(submissions(), 1);
  observePassed = true;
});

test('AIDR sends only observation codes through the packaged service worker', async t => {
  const {page, browser, submissions} = await start(t, 'block', true);
  const worker = browser.serviceWorkers()[0] || await browser.waitForEvent('serviceworker', {timeout: 5000});
  assert.equal(new URL(worker.url()).pathname, '/aidr.js');
  // A synthetic native boundary. Never access an installed native host.
  await worker.evaluate(() => {
    globalThis.sent = [];
    chrome.runtime.sendNativeMessage = (host, message, reply) => {
      globalThis.sent.push({host, message});
      reply({confirmed: false});
    };
  });
  const lost = page.waitForEvent('console', {predicate: message => message.text().includes('未收到采集回执'), timeout: 5000});
  await page.locator('textarea').fill('fixture@example.test');
  await page.getByRole('button', {name: '提交示例'}).click();
  await lost;
  assert.equal(submissions(), 0);
  assert.deepEqual(await worker.evaluate(() => globalThis.sent), [
    {host: 'com.anyaisec.aidr', message: {kind: 'policy_block'}}
  ]);
  await page.locator('textarea').fill('approved sample');
  // The preliminary text scan of a form with an attachment must not
  // double-count an AI interaction before the final file decision.
  await page.locator('input[type=file]').setInputFiles({name: 'clear.txt', mimeType: 'text/plain', buffer: Buffer.from('approved')});
  await page.getByRole('button', {name: '提交示例'}).click();
  await page.getByText('示例已提交').waitFor();
  assert.equal(submissions(), 1);
  assert.deepEqual(await worker.evaluate(() => globalThis.sent), [
    {host: 'com.anyaisec.aidr', message: {kind: 'policy_block'}},
    {host: 'com.anyaisec.aidr', message: {kind: 'ai_usage'}}
  ]);
  aidrPassed = true;
});
