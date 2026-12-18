import { watch, type Ref } from 'vue'
import { store } from './api'
import { me } from './store'
import type { Notice } from './types'

// 先选定最新两条中的第一条，再检查间隔。冷却中不顺延到下一条。
export function useNoticePopup(notices: Ref<Notice[]>, open: (notice: Notice) => void) {
  watch(notices, (list) => {
    const notice = list.slice(0, 2).find((item) => item.auto_popup)
    const user = me.value?.id
    if (!user || !notice) return
    const hours = notice.popup_interval
    if (!Number.isInteger(hours) || hours < 1 || hours > 8760) return
    const key = `notice-popup:${user}:${notice.id}:${notice.updated_at}`
    const now = Date.now()
    const last = Number(store.get(key))
    if (last > 0 && last <= now && now - last < hours * 3600000) return
    open(notice)
    store.set(key, String(now))
  })
}
