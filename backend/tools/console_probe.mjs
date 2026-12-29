// Only run from release_drill.py with disposable tenant owners and reviewers.
// No user browser profile, external destinations, screenshots, or saved exports.
import { createRequire } from 'node:module'
import { createHash } from 'node:crypto'
import { readFileSync } from 'node:fs'
import { strict as assert } from 'node:assert'

const { chromium } = createRequire(new URL('../../extension/browser-ai-dlp/package.json', import.meta.url))('playwright-core')
const { port, users, reviewers, events, sourceIds, contextReport, sprites } = JSON.parse(readFileSync(0, 'utf8'))
assert.ok(Number.isInteger(port) && port > 1023 && port <= 65535)
const origin = 'http://127.0.0.1:' + port
const chrome = await chromium.launch({ executablePath: process.argv[2], headless: true })
const results = []
try {
  for (const [width, owner] of [[1440, 'drill-a'], [390, 'drill-b']]) {
    const problems = []
    const other = owner === 'drill-a' ? 'drill-b' : 'drill-a'
    const evidence = 'synthetic-local-evidence-' + owner
    const digest = createHash('sha256').update(evidence).digest('hex')
    async function session(credentials) {
      const ctx = await chrome.newContext({ viewport: { width, height: width === 390 ? 844 : 960 }, serviceWorkers: 'block' })
      await ctx.route('**/*', route => {
        const req = route.request()
        const url = new URL(req.url())
        if (url.origin !== origin || url.pathname.startsWith('/api/v1/workspaces/' + other + '/')
            || req.url().includes(evidence) || req.postDataBuffer()?.includes(evidence)) {
          problems.push('unexpected request')
          return route.abort()
        }
        return route.continue()
      })
      const login = await ctx.request.post(origin + '/api/v1/session', {
        headers: { Origin: origin }, data: credentials, maxRedirects: 0,
      })
      assert.equal(login.status(), 204)
      const page = await ctx.newPage()
      page.setDefaultTimeout(8000)
      page.on('pageerror', () => problems.push('script'))
      page.on('console', msg => { if (msg.type() === 'error') problems.push('console') })
      page.on('response', res => { if (res.status() >= 400) problems.push('request') })
      return { page, ctx }
    }
    const { ctx, page } = await session({ username: owner, password: users[owner] })
    const main = page.locator('main')
    const button = name => main.getByRole('button', { name, exact: true })
    const expand = async text => main.locator('summary').filter({ hasText: text }).first().click()
    let views = 0
    async function visit(route) {
      await page.goto(origin + '/#/' + owner + '/' + route)
      views++
    }
    async function check(text) {
      await main.getByText(text, { exact: false }).first().waitFor()
      await page.evaluate(() => document.fonts.ready)
      assert.equal(await main.locator('.message-error:visible').count(), 0, text)
      assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth), text)
      assert.deepEqual(problems, [], text)
    }
    async function exportDigest(name) {
      const download = page.waitForEvent('download')
      await button(name).click()
      const item = await download
      const hash = createHash('sha256')
      const stream = await item.createReadStream()
      for await (const chunk of stream) hash.update(chunk)
      await item.delete()
      return hash.digest('hex')
    }
    // Each module must resolve its own deep link and load scoped data
    // without first visiting the other module or configuring a collector.
    const modules = [
      ['osiris?tab=checks', 'Osiris', '当前防护核验', 'spear-of-judgment?tab=checks'],
      ['spear', 'Spear of Judgment', '十项隔离条件', 'spear'],
      ['aidr', 'AIDR', '已核对网关步骤', 'ai-security/aidr'],
    ]
    for (const [route, title, loaded, bookmark] of (width === 390 ? modules.reverse() : modules)) {
      // Older investigation bookmarks must resolve to Osiris, including on mobile.
      await visit(width === 390 ? bookmark : route)
      await check(loaded)
      assert.equal(new URL(page.url()).hash.split('?')[0], '#/' + owner + '/' + route.split('?')[0])
      const selected = page.locator('.workspace-nav-group.is-current-group')
      assert.equal(await selected.locator('.domain-copy strong').textContent(), title)
      assert.equal(await selected.locator('a[aria-current=page]').count(), 1)
      assert.equal((await main.locator(':is(.tw-desk, .spear-desk) h1').innerText()).trim(), title)
      assert.equal(await main.locator(':is(.tw-desk, .spear-desk) [role=alert]:visible').count(), 0)
    }
    await visit('ai-security/continuous-verification')
    await expand('补充用例')
    await check('刷新可用版本')
    await expand('验证时的风险图谱')
    const compare = main.getByLabel('比较图谱')
    await compare.selectOption('0')
    const graph = await exportDigest('下载原始快照 JSON')
    const markdown = await exportDigest('下载 Markdown 报告')
    await expand('导出记录与文件校验')
    await check('文件 SHA-256 ' + graph)
    await check('文件 SHA-256 ' + markdown)
    await visit('ai-security/agent-behavior')
    await expand('规则有效性与样例回放')
    const rows = main.getByRole('region', { name: '固定样例明细' }).locator('tbody tr')
    await rows.first().waitFor()
    const samples = await rows.count()
    assert.ok(samples >= 15)
    await check('已截断')
    if (contextReport) {
      await expand('用本地样本核对上下文规则')
      const upload = main.getByLabel('选择统计结果')
      const requests = []
      const marker = 'discard-this-local-marker'
      const secrets = [marker, contextReport.summary.sampleDigest]
      const record = req => {
        // Routing disables the browser's asset cache. Showing an error icon can
        // reload an existing immutable sprite. No query, payload or other origin.
        const sprite = req.method() === 'GET' && req.resourceType() === 'image'
          && sprites.some(path => req.url() === origin + path) && !req.postDataBuffer()
          && secrets.every(token => !JSON.stringify(req.headers()).includes(token))
        if (!sprite) requests.push([req.method(), req.resourceType()])
      }
      page.on('request', record)
      const file = obj => upload.setInputFiles({
        name: 'synthetic-projection.json', mimeType: 'application/json', buffer: Buffer.from(JSON.stringify(obj))
      })
      // A mistaken sample upload must be rejected before it is displayed.
      await file({ samples: [{ text: marker }] })
      await main.getByRole('alert').filter({ hasText: '请选择客户侧生成的上下文评测结果' }).waitFor()
      assert.ok(!(await main.innerText()).includes('discard-this-local-marker'))
      await file(contextReport)
      await check('共 3 条 · 计分 2 条')
      await button('清除本地结果').click()
      await button('清除本地结果').waitFor({ state: 'detached' })
      assert.equal(await main.getByText('共 3 条 · 计分 2 条').count(), 0)
      page.off('request', record)
      assert.deepEqual(requests, [], 'unexpected traffic from local sample evaluation')
      const saved = await page.evaluate(() => JSON.stringify([localStorage, sessionStorage]))
      assert.ok(secrets.every(token => !saved.includes(token)), 'local evaluation persisted in browser storage')
    }
    await visit('ai-defense?tab=work')
    await check('当前筛选范围暂无事项')
    await visit('operations?tab=events')
    await check('事件 #' + events[owner])
    await button('转入值班待办').click()
    const referred = main.getByRole('link', { name: /待办 #\d+ · 待认领 · 查看处理记录/ })
    await referred.click()
    await check('取消范围')
    const priority = main.getByLabel('事项优先级')
    await priority.selectOption('1')
    await check('当前筛选范围暂无事项')
    await priority.selectOption('2')
    await button('我来处理').click()
    await check('处理中 · 我')
    await main.getByLabel('核查结论').selectOption('false_positive')
    await main.getByLabel('或从本地文件计算摘要').setInputFiles({
      name: 'local-evidence.txt', mimeType: 'text/plain', buffer: Buffer.from(evidence),
    })
    const pending = page.waitForRequest(req => req.method() === 'POST' && req.url().endsWith('/actions'))
    await button('提交独立复核').click()
    const submitted = (await pending).postDataJSON()
    assert.deepEqual(submitted, { action: 'submit', revision: 2, evidenceDigest: digest, resolution: 'false_positive' })
    await check('等待未参与处理的所有者或复核人核对证据')
    assert.equal(await button('复核通过').count(), 0)
    const peer = await session(reviewers[owner])
    await peer.page.goto(origin + '/#/' + owner + '/ai-defense?tab=work')
    const panel = peer.page.locator('.work-detail')
    await panel.getByText(digest, { exact: true }).first().waitFor()
    await panel.getByRole('button', { name: '复核通过', exact: true }).click()
    await panel.getByText('请确认已核验原始证据和摘要', {exact:false}).waitFor()
    await panel.getByRole('button', { name: '确认关闭', exact: true }).click()
    await panel.getByText('我 已独立复核', { exact:true }).waitFor()
    assert.ok(await peer.page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth))
    await peer.ctx.close()
    await page.reload()
    await check('关闭时间')
    await check('已独立复核')
    await visit('classification/tools?tab=models')
    await expand('登记客户节点的模型结果')
    await check('客户侧模型版本')
    await visit('capabilities?tab=data-security')
    await expand('跨通道传输核对与来源登记')
    await expand('已登记的来源范围')
    await button('查看设备与通道策略').click()
    await check('已接入设备与通道策略')
    await visit('api-security/runtime')
    await main.getByText('网关契约', { exact: true }).first().click()
    await check('暂无网关来源')
    await visit('ai-security/inventory?section=models')
    await expand('组件清单、风险与版本变化')
    await check('当前发布目录没有对应的制品声明')
    await visit('ai-security/risk-graph')
    await check('未配置目录')
    await visit('ai-gateway')
    await check('历史加密缓存')
    await visit('classification')
    const sourceAsset = '安全信号 · 来源 #' + sourceIds[owner]
    await check(sourceAsset)
    const assets = main.getByRole('region', { name: '分类台账结果' })
    assert.equal(await assets.locator('tbody tr').count(), 1)
    assert.equal(await assets.getByRole('button', { name: sourceAsset, exact: true }).count(), 1)
    results.push({ width, views, samples, exportsVerified: 2, peerReviewChecked: true, localContextChecked: !!contextReport })
    await ctx.close()
  }
  process.stdout.write(JSON.stringify({ version: chrome.version(), results }))
} finally {
  await chrome.close()
}
