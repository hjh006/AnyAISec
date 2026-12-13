import { createApp } from 'vue'
import App from './App.vue'
import { initializeTheme } from './appearance'
import { attachClickRipple, attachGlobalSpotlight, attachSegmentedGlider, attachTableScrollAffordance } from './useVisualEffects'
import { attachAppleSelects } from './appleSelect'
import { attachCodeBlockCopy } from './codeBlockEnhancer'
import './app.css'
import './console-theme.css'
import './desktop-theme.css'
import './console-redesign.css'
import './apple-ai-console.css'

initializeTheme()
attachGlobalSpotlight()
attachSegmentedGlider()
attachClickRipple()
attachAppleSelects()
attachCodeBlockCopy()
attachTableScrollAffordance()
createApp(App).mount('#app')
