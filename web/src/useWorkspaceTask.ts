import { onBeforeUnmount, ref } from 'vue'
import { ApiError, describeError, request, workspacePath, type Workspace } from './api'

// One in-flight operation per panel. Never retry or apply a preview on navigation.
export function useWorkspaceTask(workspace: Workspace, expired: () => void) {
  const abort = new AbortController()
  const busy = ref(false)
  const error = ref('')
  const notice = ref('')
  const conflict = ref(false)
  const base = workspacePath(workspace.slug)
  onBeforeUnmount(() => abort.abort())
  function read<T>(path: string) {
    return request<T>(base + path, { signal: abort.signal })
  }
  function send<T>(path: string, data: unknown, method: 'POST' | 'PUT' = 'POST') {
    return request<T>(base + path, { method, body: JSON.stringify(data), signal: abort.signal })
  }
  async function run(action: () => Promise<void>, success = '') {
    if (busy.value || abort.signal.aborted) return
    busy.value = true
    error.value = ''
    notice.value = ''
    conflict.value = false
    try {
      await action()
      if (!abort.signal.aborted && success) notice.value = success
    } catch (cause) {
      if (abort.signal.aborted) return
      if (cause instanceof ApiError && cause.status === 401) expired()
      else {
        conflict.value = cause instanceof ApiError && cause.status === 409
        error.value = describeError(cause)
      }
    } finally {
      busy.value = false
    }
  }
  return { busy, error, notice, conflict, read, send, run }
}
