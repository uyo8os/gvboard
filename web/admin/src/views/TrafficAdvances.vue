<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { RefreshCwIcon, SearchIcon, Trash2Icon } from '@lucide/vue'
import { formatTime } from '@gv/shared'
import { Button } from '@gv/shared/ui/button'
import { Input } from '@gv/shared/ui/input'
import { Card, CardContent } from '@gv/shared/ui/card'
import PageHeader from '../components/common/PageHeader.vue'
import DataTable, { type Column } from '../components/common/DataTable.vue'
import Pager from '../components/common/Pager.vue'
import { admin } from '../api'
import { usePaged } from '../paged'
import { confirm, message } from '../ui'

interface Advance {
  id: number
  created_at: number
  email: string
  subscription_id: number
  subscription_name: string
  deduct_seconds: number
  old_expired_at: number
  new_expired_at: number
}

const input = ref('')
const email = ref('')
const columns: Column[] = [
  { key: 'created_at', title: '时间' },
  { key: 'email', title: '邮箱' },
  { key: 'subscription_name', title: '订阅' },
  { key: 'deduct_seconds', title: '扣除天数', align: 'right' },
  { key: 'old_expired_at', title: '原到期时间' },
  { key: 'new_expired_at', title: '新到期时间' },
]
const { rows, loading, pager, load, reload, setPage, setPageSize } = usePaged<Advance>(async (current, page_size) => {
  const result = await admin.get<{ data: Advance[]; total: number }>('/traffic-advances', { current, page_size, email: email.value || undefined })
  return { rows: result.data || [], total: result.total }
}, 20)

function search(value: string) {
  if (loading.value) return
  input.value = email.value = value.trim()
  rows.value = []
  pager.total = 0
  reload()
}

async function clearHistory() {
  const filter = email.value
  const scope = filter || '所有邮箱'
  let deleted = 0
  const ok = await confirm(`确定清理「${scope}」最早的最多 1000 条记录？删除后无法恢复，订阅、流量和重置排期不受影响。`, async () => {
    const result = await admin.post<{ deleted: number }>('/traffic-advances/clear', filter ? { email: filter } : { all: true })
    deleted = result.deleted
  }, '')
  if (ok) {
    message.success(`已清理 ${deleted} 条记录`)
    search(filter)
  }
}
onMounted(load)
</script>

<template>
  <div>
    <PageHeader title="提前开启记录" description="仅记录成功提前开启流量周期的操作">
      <Button variant="outline" :disabled="loading" aria-label="刷新" @click="load"><RefreshCwIcon /></Button>
      <Button variant="destructive" :disabled="loading || !rows.length || input.trim() !== email" @click="clearHistory">
        <Trash2Icon />清理历史
      </Button>
    </PageHeader>
    <Card class="mb-3 py-3">
      <CardContent class="flex flex-wrap gap-2 px-3">
        <Input v-model="input" class="sm:max-w-xs" placeholder="完整邮箱" @keydown.enter="search(input)" />
        <Button :disabled="loading" @click="search(input)"><SearchIcon />查询</Button>
        <Button variant="outline" :disabled="loading" @click="search('')">重置</Button>
      </CardContent>
    </Card>
    <DataTable :columns="columns" :rows="rows" :loading="loading" empty="暂无提前开启记录">
      <template #cell-created_at="{ row }">{{ formatTime(row.created_at) }}</template>
      <template #cell-subscription_name="{ row }">{{ row.subscription_name }} #{{ row.subscription_id }}</template>
      <template #cell-deduct_seconds="{ row }"><span class="tabular-nums" :title="row.deduct_seconds + ' 秒'">{{ Number((row.deduct_seconds / 86400).toFixed(6)) }}</span></template>
      <template #cell-old_expired_at="{ row }">{{ formatTime(row.old_expired_at) }}</template>
      <template #cell-new_expired_at="{ row }">{{ formatTime(row.new_expired_at) }}</template>
    </DataTable>
    <Pager :pager="pager" @page="setPage" @size="setPageSize" />
  </div>
</template>
