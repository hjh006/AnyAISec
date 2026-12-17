import { computed, onBeforeUnmount, ref, shallowRef, watch, type Ref } from 'vue'
import { ApiError, describeError, request, workspacePath } from './api'

interface DefensePage<T> { items:T[]; nextBefore?:number }

// Keep the user's position while fresh evidence arrives. A filter change
// starts a new cursor walk. Only the first page follows the live clock.
export function useDefensePage<T>(
  slug:string, path:'observations'|'actions'|'proofs', asOf:()=>string, expired:()=>void,
  source?:Ref<number>, active:()=>boolean = () => true,
) {
  const rows = shallowRef<T[]>([])
  const loading = ref(false)
  const error = ref('')
  const facet = ref('all')
  const cursor = ref<number[]>([])
  const next = ref(0)
  const page = computed(() => cursor.value.length + 1)
  const scroll = ref<HTMLElement>()
  let inflight:AbortController | undefined
  async function load(reset = false) {
    inflight?.abort()
    if (reset) {
      rows.value = []
      next.value = 0
      if (scroll.value) scroll.value.scrollTop = 0
    }
    loading.value = false
    error.value = ''
    if (!active()) return
    const ctrl = new AbortController()
    inflight = ctrl
    loading.value = true
    const query = new URLSearchParams({ limit:path === 'proofs' ? '5' : '20', facet:facet.value })
    const before = cursor.value.at(-1)
    if (before) query.set('before',String(before))
    if (source?.value) query.set('sourceId',String(source.value))
    try {
      const result = await request<DefensePage<T>>(workspacePath(slug) + '/ai-defense/' + path + '?' + query, {signal:ctrl.signal})
      if (ctrl.signal.aborted) return
      rows.value = result.items
      next.value = result.nextBefore || 0
    } catch (cause) {
      if (ctrl.signal.aborted) return
      if (cause instanceof ApiError && cause.status===401) expired()
      else error.value = describeError(cause)
    } finally {
      if (inflight===ctrl) loading.value = false
    }
  }
  function move(direction:'previous'|'next'|'first') {
    if (loading.value) return
    if (direction==='next' && next.value) cursor.value.push(next.value)
    else if (direction==='previous') cursor.value.pop()
    else if (direction==='first') cursor.value = []
    void load(true)
  }
  watch([facet,() => source?.value,active], () => {cursor.value=[]; void load(true)}, {immediate:true})
  watch(asOf, () => { if (active() && !loading.value && page.value===1) void load() })
  onBeforeUnmount(() => inflight?.abort())
  return { rows, page, next, loading, error, facet, move, load, scroll }
}
