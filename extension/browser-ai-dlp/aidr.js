// Enabled only in an administrator-built --aidr package. Keep browser
// reports independent of enforcement and forward only a closed event code.
importScripts('policy.js')

chrome.runtime.onMessage.addListener((message, sender, sendResponse) => {
  const policy = globalThis.ScarletAIDLPPolicy
  if (sender.id !== chrome.runtime.id || sender.frameId !== 0 ||
      sender.url !== policy.origin + policy.page || !message ||
      Object.keys(message).length !== 1 || !['ai_usage', 'policy_block'].includes(message.kind) ||
      (message.kind === 'policy_block' && policy.mode !== 'block')) return false
  chrome.runtime.sendNativeMessage('com.anyaisec.aidr', {kind: message.kind}, result => {
    sendResponse({confirmed: !chrome.runtime.lastError && result?.confirmed === true})
  })
  return true
})
