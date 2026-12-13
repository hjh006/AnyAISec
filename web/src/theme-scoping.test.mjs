import assert from 'node:assert/strict'
import fs from 'node:fs'
import path from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'

const srcDir = path.dirname(fileURLToPath(import.meta.url))
const distAssetsDir = path.resolve(srcDir, '../dist/assets')

test('Vue scoped styles never use :global(:root[data-theme=...]) with trailing selectors or bare :root[data-theme=...]', () => {
  const vueFiles = fs.readdirSync(srcDir).filter(name => name.endsWith('.vue')).sort()
  const violations = []

  for (const name of vueFiles) {
    const text = fs.readFileSync(path.join(srcDir, name), 'utf8')
    for (const match of text.matchAll(/<style\b[^>]*\bscoped\b[^>]*>([\s\S]*?)<\/style>/gi)) {
      const css = match[1] || ''
      if (/:global\([^)]*\)\s+[^\s{,]+/.test(css)) {
        violations.push(`${name}: :global(...) followed by descendant selector inside <style scoped> collapses onto the global target`)
      }
      if (/(?:^|[}\s]):root\[data-theme=/m.test(css)) {
        violations.push(`${name}: bare :root[data-theme=...] inside <style scoped> should live in an unscoped <style> block`)
      }
    }
  }

  assert.deepEqual(violations, [])
})

test('Built CSS never applies opacity, filter, or box paint directly to :root[data-theme=light]', () => {
  if (!fs.existsSync(distAssetsDir)) return
  const cssFiles = fs.readdirSync(distAssetsDir).filter(name => name.endsWith('.css')).sort()
  const forbiddenProp = /\b(opacity|filter|backdrop-filter|background|background-color|background-image|box-shadow|border-color|fill|stroke)\s*:/i
  const violations = []

  for (const name of cssFiles) {
    const css = fs.readFileSync(path.join(distAssetsDir, name), 'utf8')
    for (const match of css.matchAll(/(?:^|[}])\s*:root\[data-theme=["']?light["']?\]\s*\{([^}]*)\}/g)) {
      const body = match[1] || ''
      const bad = body.match(forbiddenProp)
      if (bad) {
        violations.push(`${name}: standalone :root[data-theme=light] declares ${bad[0]} (${body.slice(0, 120)})`)
      }
    }
  }

  assert.deepEqual(violations, [])
})

function parseHex(hex) {
  const clean = hex.trim().replace(/^#/, '')
  return [0, 2, 4].map(i => Number.parseInt(clean.slice(i, i + 2), 16))
}

function blendOver(fg, bg, alpha) {
  return fg.map((v, i) => v * alpha + bg[i] * (1 - alpha))
}

function contrastRatio(rgbA, rgbB) {
  const channel = v => {
    const s = v / 255
    return s <= 0.04045 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4
  }
  const lum = ([r, g, b]) => 0.2126 * channel(r) + 0.7152 * channel(g) + 0.0722 * channel(b)
  const l1 = lum(rgbA)
  const l2 = lum(rgbB)
  return (Math.max(l1, l2) + 0.05) / (Math.min(l1, l2) + 0.05)
}

function readVar(css, selectorPattern, varName) {
  const re = new RegExp(`${selectorPattern}\\s*\\{([^}]*)\\}`, 'm')
  const block = css.match(re)?.[1] || ''
  return block.match(new RegExp(`${varName}\\s*:\\s*(#[0-9a-fA-F]{6})`))?.[1]
}

test('WorkspaceSidebar role pill and tone inks meet WCAG AA (>= 4.5:1) in light and dark themes', () => {
  const sidebar = fs.readFileSync(path.join(srcDir, 'WorkspaceSidebar.vue'), 'utf8')
  const consoleCss = fs.readFileSync(path.join(srcDir, 'apple-ai-console.css'), 'utf8')

  assert.match(sidebar, /\.identity-role-pill\s*\{[^}]*color:\s*var\(--sidebar-aura-ink\)/)
  assert.match(sidebar, /\.nav-match-domain\s*\{[^}]*color:\s*var\(--item-accent-ink\)/)
  assert.match(sidebar, /\.nav-drawer\.has-active\s*>\s*\.nav-drawer-trigger\s*\{[^}]*color:\s*var\(--item-accent-ink\)/)
  assert.match(sidebar, /\.nav-drawer\.has-active\s+\.nav-drawer-count\s*\{[^}]*color:\s*var\(--item-accent-ink\)/)
  assert.match(consoleCss, /:root\[data-theme="light"\]\s+\.desktop-design\s+\.sidebar-nav\s+a:is\(\[aria-current="page"\],\s*\[aria-current="location"\]\)\s*\{[^}]*color:\s*var\(--item-accent-ink/)

  const tones = [
    { name: 'blue', auraSel: '\\.workspace-sidebar', lightSel: ':root\\[data-theme="light"\\]\\s+\\.workspace-sidebar' },
    { name: 'cyan', auraSel: '\\.workspace-sidebar\\[data-tone="cyan"\\]', lightSel: ':root\\[data-theme="light"\\]\\s+\\.workspace-sidebar\\[data-tone="cyan"\\]' },
    { name: 'violet', auraSel: '\\.workspace-sidebar\\[data-tone="violet"\\]', lightSel: ':root\\[data-theme="light"\\]\\s+\\.workspace-sidebar\\[data-tone="violet"\\]' },
    { name: 'emerald', auraSel: '\\.workspace-sidebar\\[data-tone="emerald"\\]', lightSel: ':root\\[data-theme="light"\\]\\s+\\.workspace-sidebar\\[data-tone="emerald"\\]' },
  ]

  const lightWhite = parseHex('#ffffff')
  const lightNav = blendOver(parseHex('#f7fafe'), parseHex('#ecf0f7'), 0.95)
  const darkNav = blendOver(parseHex('#080c17'), parseHex('#050811'), 0.86)
  const darkSubtle = blendOver(parseHex('#162136'), darkNav, 0.68)
  const darkDock = blendOver(darkSubtle, parseHex('#0e1525'), 0.72)

  for (const tone of tones) {
    const aura = readVar(sidebar, tone.auraSel, '--sidebar-aura')
    const darkInk = readVar(sidebar, tone.auraSel, '--sidebar-aura-ink')
    const lightInk = readVar(sidebar, tone.lightSel, '--sidebar-aura-ink')
    assert.ok(aura && darkInk && lightInk, `missing tone tokens for ${tone.name}`)

    const auraRgb = parseHex(aura)
    const lightPillBg = blendOver(auraRgb, lightWhite, 0.11)
    const lightGlideBg = blendOver(auraRgb, lightWhite, 0.14)
    const lightMatchBg = blendOver(auraRgb, lightNav, 0.12)
    const darkPillBg = blendOver(auraRgb, darkDock, 0.14)
    const darkGlideBg = blendOver(auraRgb, darkNav, 0.26)

    assert.ok(contrastRatio(parseHex(lightInk), lightPillBg) >= 4.5, `light role pill contrast failed for ${tone.name}`)
    assert.ok(contrastRatio(parseHex(lightInk), lightGlideBg) >= 4.5, `light active nav contrast failed for ${tone.name}`)
    assert.ok(contrastRatio(parseHex(lightInk), lightMatchBg) >= 4.5, `light search tag contrast failed for ${tone.name}`)
    assert.ok(contrastRatio(parseHex(darkInk), darkPillBg) >= 4.5, `dark role pill contrast failed for ${tone.name}`)
    assert.ok(contrastRatio(parseHex(darkInk), darkGlideBg) >= 4.5, `dark active nav contrast failed for ${tone.name}`)
  }
})

test('AutomationSetup .ac-steps current badge and active states meet WCAG AA (>= 4.5:1) in dark and light themes', () => {
  const css = fs.readFileSync(path.join(srcDir, 'automation-center.css'), 'utf8')
  const consoleCss = fs.readFileSync(path.join(srcDir, 'apple-ai-console.css'), 'utf8')

  const darkBadgeBg = readVar(css, '\\.ac-steps', '--ac-step-badge-bg')
  const darkBadgeInk = readVar(css, '\\.ac-steps', '--ac-step-badge-ink')
  const darkActiveInk = readVar(css, '\\.ac-steps', '--ac-step-active-ink')
  const lightBadgeBg = readVar(css, ':root\\[data-theme="light"\\]\\s+\\.ac-steps', '--ac-step-badge-bg')
  const lightBadgeInk = readVar(css, ':root\\[data-theme="light"\\]\\s+\\.ac-steps', '--ac-step-badge-ink')
  const lightStateInfo = readVar(consoleCss, ':root\\[data-theme="light"\\]', '--state-info')

  assert.ok(darkBadgeBg && darkBadgeInk && darkActiveInk && lightBadgeBg && lightBadgeInk && lightStateInfo)
  assert.match(css, /\.ac-steps\s+a\[aria-current\]\s+span\s*\{[^}]*color:\s*var\(--ac-step-badge-ink\)[^}]*background:\s*var\(--ac-step-badge-bg\)/)

  assert.ok(contrastRatio(parseHex(darkBadgeInk), parseHex(darkBadgeBg)) >= 4.5, 'dark current step badge contrast < 4.5')
  assert.ok(contrastRatio(parseHex(lightBadgeInk), parseHex(lightBadgeBg)) >= 4.5, 'light current step badge contrast < 4.5')

  const darkActiveBg = blendOver(parseHex('#64b5ff'), parseHex('#0e1525'), 0.14)
  const darkHoverBadgeBg = blendOver(parseHex('#64b5ff'), parseHex('#0e1525'), 0.22)
  const lightActiveBg = blendOver(parseHex('#0071e3'), parseHex('#ffffff'), 0.09)
  const lightHoverBadgeBg = blendOver(parseHex('#0071e3'), parseHex('#ffffff'), 0.14)

  assert.ok(contrastRatio(parseHex(darkActiveInk), darkActiveBg) >= 4.5, 'dark active step link contrast < 4.5')
  assert.ok(contrastRatio(parseHex(darkActiveInk), darkHoverBadgeBg) >= 4.5, 'dark hover step badge contrast < 4.5')
  assert.ok(contrastRatio(parseHex(lightStateInfo), lightActiveBg) >= 4.5, 'light active step link contrast < 4.5')
  assert.ok(contrastRatio(parseHex(lightStateInfo), lightHoverBadgeBg) >= 4.5, 'light hover step badge contrast < 4.5')
})

function mixSrgbPremultiplied(rgbA, alphaA, weightA, rgbB, alphaB, weightB, backdrop) {
  const alpha = alphaA * weightA + alphaB * weightB
  const rgb = rgbA.map((v, i) => (v * alphaA * weightA + rgbB[i] * alphaB * weightB) / alpha)
  return blendOver(rgb, backdrop, alpha)
}

test('QuickGuideModal badges, step numbers, term tags, start pills and search marks meet WCAG AA (>= 4.5:1) in light and dark themes', () => {
  const guide = fs.readFileSync(path.join(srcDir, 'QuickGuideModal.vue'), 'utf8')
  const consoleCss = fs.readFileSync(path.join(srcDir, 'apple-ai-console.css'), 'utf8')

  assert.match(guide, /\.guide-badge\s*\{[^}]*color:\s*var\(--guide-accent-ink\)/)
  assert.match(guide, /\.guide-step-num\s*\{[^}]*color:\s*var\(--guide-accent-ink\)/)
  assert.match(guide, /\.guide-term-tag\s*\{[^}]*color:\s*var\(--guide-accent-ink\)/)
  assert.match(guide, /\.guide-start-num\s*\{[^}]*color:\s*var\(--card-accent-ink\)/)
  assert.match(guide, /:root\[data-theme="light"\]\s+\.guide-dialog\s*\{[^}]*--guide-accent-ink:\s*var\(--accent-hover\)/)
  assert.match(guide, /:root\[data-theme="light"\]\s+\.guide-dialog\s+\.guide-match\s*\{[^}]*color:\s*var\(--accent-hover\)/)

  const lightAccent = readVar(consoleCss, ':root\\[data-theme="light"\\]', '--accent')
  const lightAccentHover = readVar(consoleCss, ':root\\[data-theme="light"\\]', '--accent-hover')
  const lightPrimary = readVar(consoleCss, ':root\\[data-theme="light"\\]', '--primary')
  const lightTeal = readVar(consoleCss, ':root\\[data-theme="light"\\]', '--teal')
  const lightViolet = readVar(consoleCss, ':root\\[data-theme="light"\\]', '--violet')

  const darkAccent = readVar(consoleCss, ':root', '--accent')
  const darkAccentHover = readVar(consoleCss, ':root', '--accent-hover')
  const darkPrimary = readVar(consoleCss, ':root', '--primary')
  const darkTeal = readVar(consoleCss, ':root', '--teal')
  const darkViolet = readVar(consoleCss, ':root', '--violet')

  const lightStartBlueInk = readVar(guide, ':root\\[data-theme="light"\\]\\s+\\.guide-dialog\\s+\\.guide-start-card', '--card-accent-ink')
  const lightStartTealInk = readVar(guide, ':root\\[data-theme="light"\\]\\s+\\.guide-dialog\\s+\\.guide-start-card\\[data-tone="teal"\\]', '--card-accent-ink')
  const lightStartVioletInk = readVar(guide, ':root\\[data-theme="light"\\]\\s+\\.guide-dialog\\s+\\.guide-start-card\\[data-tone="violet"\\]', '--card-accent-ink')

  const darkStartBlueInk = readVar(guide, '\\.guide-start-card', '--card-accent-ink')
  const darkStartTealInk = readVar(guide, '\\.guide-start-card\\[data-tone="teal"\\]', '--card-accent-ink')
  const darkStartVioletInk = readVar(guide, '\\.guide-start-card\\[data-tone="violet"\\]', '--card-accent-ink')

  assert.ok(
    lightAccent && lightAccentHover && lightPrimary && lightTeal && lightViolet &&
    darkAccent && darkAccentHover && darkPrimary && darkTeal && darkViolet &&
    lightStartBlueInk && lightStartTealInk && lightStartVioletInk &&
    darkStartBlueInk && darkStartTealInk && darkStartVioletInk,
    'missing QuickGuideModal or theme contrast tokens',
  )

  // Light surfaces (worst-case translucent dialog over dimmed modal backdrop)
  const white = parseHex('#ffffff')
  const lightBackdrop = blendOver([0, 0, 0], parseHex('#ecf0f7'), 0.5)
  const lightDialog = blendOver(white, lightBackdrop, 0.97)
  const lightStepLi = mixSrgbPremultiplied([235, 241, 250], 0.88, 0.42, white, 1, 0.58, lightDialog)
  const lightCard = mixSrgbPremultiplied([235, 241, 250], 0.88, 0.45, white, 1, 0.55, lightDialog)
  const lightPrimaryRgb = parseHex(lightPrimary)
  const lightAccentInkRgb = parseHex(lightAccentHover)

  assert.ok(contrastRatio(lightAccentInkRgb, blendOver(lightPrimaryRgb, lightDialog, 0.11)) >= 4.5, 'light .guide-badge contrast < 4.5')
  assert.ok(contrastRatio(lightAccentInkRgb, blendOver(lightPrimaryRgb, lightStepLi, 0.11)) >= 4.5, 'light .guide-step-num contrast < 4.5')
  assert.ok(contrastRatio(lightAccentInkRgb, blendOver(lightPrimaryRgb, lightCard, 0.11)) >= 4.5, 'light .guide-term-tag contrast < 4.5')
  assert.ok(contrastRatio(lightAccentInkRgb, blendOver(lightPrimaryRgb, lightCard, 0.16)) >= 4.5, 'light .guide-match contrast < 4.5')

  const lightStartCases = [
    ['blue', lightStartBlueInk, lightAccent],
    ['teal', lightStartTealInk, lightTeal],
    ['violet', lightStartVioletInk, lightViolet],
  ]
  for (const [tone, inkHex, accentHex] of lightStartCases) {
    const accentRgb = parseHex(accentHex)
    const bg = blendOver(accentRgb, blendOver(accentRgb, lightCard, 0.13), 0.16)
    assert.ok(contrastRatio(parseHex(inkHex), bg) >= 4.5, `light .guide-start-num (${tone}) contrast < 4.5`)
  }

  // Dark surfaces
  const darkPaper = parseHex('#050811')
  const darkSurface = parseHex('#0e1525')
  const darkDialog = blendOver(darkSurface, darkPaper, 0.88)
  const darkStepLi = mixSrgbPremultiplied([22, 33, 54], 0.68, 0.42, darkSurface, 1, 0.58, darkDialog)
  const darkCard = mixSrgbPremultiplied([22, 33, 54], 0.68, 0.45, darkSurface, 1, 0.55, darkDialog)
  const darkSoftRgb = [56, 139, 253]

  assert.ok(contrastRatio(parseHex(darkAccent), blendOver(darkSoftRgb, darkStepLi, 0.16)) >= 4.5, 'dark .guide-step-num contrast < 4.5')
  assert.ok(contrastRatio(parseHex(darkAccent), blendOver(darkSoftRgb, darkCard, 0.16)) >= 4.5, 'dark .guide-term-tag contrast < 4.5')
  assert.ok(contrastRatio(parseHex(darkAccentHover), blendOver(parseHex(darkPrimary), darkCard, 0.26)) >= 4.5, 'dark .guide-match contrast < 4.5')

  const darkStartCases = [
    ['blue', darkStartBlueInk, darkAccent],
    ['teal', darkStartTealInk, darkTeal],
    ['violet', darkStartVioletInk, darkViolet],
  ]
  for (const [tone, inkHex, accentHex] of darkStartCases) {
    const accentRgb = parseHex(accentHex)
    const bg = blendOver(accentRgb, blendOver(accentRgb, darkCard, 0.13), 0.16)
    assert.ok(contrastRatio(parseHex(inkHex), bg) >= 4.5, `dark .guide-start-num (${tone}) contrast < 4.5`)
  }
})

test('Light theme --accent on --accent-soft and .apple-select-match meet WCAG AA (>= 4.5:1)', () => {
  const consoleCss = fs.readFileSync(path.join(srcDir, 'apple-ai-console.css'), 'utf8')
  const lightAccent = readVar(consoleCss, ':root\\[data-theme="light"\\]', '--accent')
  const lightAccentHover = readVar(consoleCss, ':root\\[data-theme="light"\\]', '--accent-hover')
  const lightPrimary = readVar(consoleCss, ':root\\[data-theme="light"\\]', '--primary')

  assert.ok(lightAccent && lightAccentHover && lightPrimary)
  assert.match(consoleCss, /:root\[data-theme="light"\]\s+\.apple-select-match\s*\{[^}]*color:\s*var\(--accent-hover\)/)

  const white = parseHex('#ffffff')
  const primaryRgb = parseHex(lightPrimary)
  const subtleBg = blendOver([235, 241, 250], white, 0.88)

  assert.ok(contrastRatio(parseHex(lightAccent), blendOver(primaryRgb, subtleBg, 0.11)) >= 4.5, 'light --accent on --accent-soft/subtle < 4.5')
  assert.ok(contrastRatio(parseHex(lightAccentHover), blendOver(primaryRgb, white, 0.16)) >= 4.5, 'light .apple-select-match contrast < 4.5')
  const highlightedBg = blendOver(primaryRgb, white, 0.12)
  assert.ok(contrastRatio(parseHex(lightAccentHover), blendOver(primaryRgb, highlightedBg, 0.16)) >= 4.5, 'light .apple-select-match on highlighted option < 4.5')
})

test('AppleSelect clear button meets WCAG 2.2 AA target-size (>= 24x24) without overlapping search input', () => {
  const consoleCss = fs.readFileSync(path.join(srcDir, 'apple-ai-console.css'), 'utf8')
  const clearBlock = consoleCss.match(/\.apple-select-clear\s*\{([^}]*)\}/)?.[1] ?? ''
  const width = Number(clearBlock.match(/\bwidth:\s*(\d+)px/)?.[1] ?? 0)
  const height = Number(clearBlock.match(/\bheight:\s*(\d+)px/)?.[1] ?? 0)
  assert.ok(width >= 24, `.apple-select-clear width (${width}px) must be >= 24px`)
  assert.ok(height >= 24, `.apple-select-clear height (${height}px) must be >= 24px`)
  assert.doesNotMatch(clearBlock, /position:\s*absolute/, '.apple-select-clear should sit in flex layout without overlapping input')
})

test('QuickGuideModal scrollable .guide-body is keyboard-focusable and wired as tabpanel', () => {
  const guide = fs.readFileSync(path.join(srcDir, 'QuickGuideModal.vue'), 'utf8')
  assert.match(guide, /class="dialog-body guide-body"[\s\S]*?role="tabpanel"[\s\S]*?:aria-labelledby="`guide-tab-\$\{activeTab\}`"[\s\S]*?tabindex="0"/)
  for (const tab of ['context', 'start', 'glossary', 'shortcuts']) {
    assert.match(guide, new RegExp(`id="guide-tab-${tab}"[^>]*role="tab"[^>]*aria-controls="guide-tabpanel"`))
  }
  assert.match(guide, /\.guide-body:focus-visible\s*\{/)
})
