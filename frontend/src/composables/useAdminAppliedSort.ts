import { computed, ref, type Ref } from 'vue'

type ServerSort = { sort_by: string; sort_order: 'asc' | 'desc' }

/** Keep the sort indicator tied to the results still on screen after a failed request. */
export function useAdminAppliedSort(requested: ServerSort, loading: Ref<boolean>) {
  const applied = ref({ ...requested })
  const failed = ref(false)
  const displayed = computed(() => {
    const state = loading.value ? requested : applied.value
    return { key: state.sort_by, order: state.sort_order }
  })
  function begin() {
    failed.value = false
    return { ...requested }
  }
  function accept(snapshot: ServerSort) {
    applied.value = snapshot
    failed.value = false
  }
  function reject(snapshot: ServerSort, hasRows: boolean) {
    failed.value = hasRows && (snapshot.sort_by !== applied.value.sort_by || snapshot.sort_order !== applied.value.sort_order)
  }
  return { displayed, failed, begin, accept, reject }
}
