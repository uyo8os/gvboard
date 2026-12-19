<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { ArrowLeftIcon, PlusIcon, RefreshCwIcon, SearchIcon } from '@lucide/vue'
import { formatBytes, formatTime } from '@gv/shared'
import { Button } from '@gv/shared/ui/button'
import { Input } from '@gv/shared/ui/input'
import { Switch } from '@gv/shared/ui/switch'
import { Tabs, TabsList, TabsTrigger } from '@gv/shared/ui/tabs'
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@gv/shared/ui/dialog'
import PageHeader from '../components/common/PageHeader.vue'
import DataTable, { type Column } from '../components/common/DataTable.vue'
import Pager from '../components/common/Pager.vue'
import FormItem from '../components/common/FormItem.vue'
import MultiSelect from '../components/common/MultiSelect.vue'
import NumInput from '../components/common/NumInput.vue'
import { admin } from '../api'
import { confirm, message, run } from '../ui'
import { useList, usePaged } from '../paged'
import { planOptions, loadPlans } from '../refs'
import type { ServerRow } from '../types'

interface Rule {
  id: number
  name: string
  enabled: number
  nodes: string[]
  plan_ids: number[] | null
  daily: number
  period: number
  threshold: number
  speed: number
  duration: number
  kick: number
}
interface Detail { node: string; name: string; rate: number; u: number; d: number; used: number }
interface Entry {
  id: number
  email: string
  subscription_id: number
  subscription_name: string
  used: number
  speed: number
  triggered_at: number
  release_at: number
  reason: string
  details: Detail[]
}
const base = '/dynamic-speed'
const { rows, loading, load } = useList(() => admin.get<Rule[]>(base))
const servers = ref<ServerRow[]>([])
const nodeOptions = computed(() => servers.value.map(s => ({ value: s.type + ':' + s.id, label: s.name + ' · ' + s.type + ' #' + s.id })))
const cols: Column[] = [
  { key: 'enabled', title: '启用' }, { key: 'name', title: '规则名称' }, { key: 'scope', title: '适用范围' },
  { key: 'period', title: '统计周期' }, { key: 'threshold', title: '流量阈值' },
  { key: 'speed', title: '限速' }, { key: 'duration', title: '限速时长' }, { key: 'op', title: '操作', align: 'right' },
]
const mib = 1024 * 1024
function defaults() {
  return { id: 0, name: '', nodes: [] as (string | number)[], plans: [] as (string | number)[], scoped: false, daily: false, kick: false,
    threshold: 1024 as number | null, speed: 10 as number | null, period: 120 as number | null, duration: 60 as number | null }
}
const form = ref(defaults())
const editing = ref(false)
const saving = ref(false)
function edit(r?: Rule) {
  form.value = r ? { id: r.id, name: r.name, nodes: [...r.nodes], plans: [...(r.plan_ids || [])], scoped: !!r.plan_ids?.length,
    daily: !!r.daily, kick: !!r.kick, period: minutes(r.period), duration: minutes(r.duration), threshold: r.threshold / mib, speed: r.speed } : defaults()
  editing.value = true
}
async function save() {
  const f = form.value
  if (!f.name.trim() || !f.nodes.length) return message.error('请填写规则名称并选择节点')
  if (f.scoped && !f.plans.length) return message.error('请至少选择一个套餐')
  if (!f.speed || !f.threshold || f.threshold <= 0 || f.speed < 1 || !Number.isInteger(f.speed)) return message.error('请填写有效的流量阈值和限速值')
  if (!f.daily && (!f.period || !f.duration || f.period < 1 || f.duration < 1)) return message.error('统计周期和限速时长至少为 1 分钟')
  const data = { name: f.name.trim(), nodes: f.nodes, plan_ids: f.scoped ? f.plans : [], daily: Number(f.daily),
    period: Math.round((f.period ?? 0) * 60), duration: Math.round((f.duration ?? 0) * 60),
    threshold: Math.round(f.threshold * mib), speed: f.speed, kick: Number(f.kick) }
  saving.value = true
  const ok = await run(() => f.id ? admin.put(base + '/' + f.id, data) : admin.post(base, data), '已保存')
  saving.value = false
  if (ok) { editing.value = false; load() }
}
async function toggle(r: Rule, enabled: boolean) {
  const action = () => admin.post(base + '/' + r.id + '/toggle', { enabled: Number(enabled) })
  const ok = enabled ? await run(action) : await confirm('停用后将立即解除本规则的限速并清空未触发的计数，确定停用？', action)
  if (ok) load()
}
async function remove(r: Rule) {
  if (await confirm('确定删除「' + r.name + '」？这将解除该规则的限速，并删除其全部记录。', () => admin.del(base + '/' + r.id))) load()
}
// 接口以秒为单位，分钟保留三位小数可让旧规则保存时还原到原来的整秒。
function minutes(seconds: number) {
  return Number((seconds / 60).toFixed(3))
}
const selected = ref<Rule>()
const tab = ref('active')
const email = ref('')
const detail = ref<Entry>()
const history = computed(() => tab.value === 'history')
const records = usePaged<Entry>(async (current, page_size) => {
  const r = await admin.get<{ list: Entry[]; total: number }>(base + '/' + selected.value!.id + '/records',
    { current, page_size, history: history.value ? 1 : 0, email: email.value.trim() || undefined })
  return { rows: r.list, total: r.total }
})
const recordCols = computed<Column[]>(() => [
  { key: 'email', title: '用户邮箱' }, { key: 'subscription', title: '订阅' }, { key: 'used', title: '触发流量' },
  { key: 'speed', title: '限速' }, { key: 'triggered_at', title: '触发时间' },
  { key: 'release_at', title: history.value ? '解除时间' : '预计解除' },
  { key: 'op', title: history.value ? '解除方式' : '操作', align: 'right' },
])
const reasons: Record<string, string> = { auto: '自动解除', manual: '手动解除', rule: '规则变更', plan: '套餐变更' }
function manage(r: Rule, view: string) {
  selected.value = r
  tab.value = view
  email.value = ''
  records.reload()
}
async function release(r: Entry) {
  const path = base + '/' + selected.value!.id + '/release/' + r.id
  if (await confirm('解除此订阅在当前规则下的限速？后续流量将重新计数。', () => admin.post(path), '已解除', false)) records.load()
}
async function clearHistory() {
  const path = base + '/' + selected.value!.id + '/clear'
  if (await confirm('确定清空此规则的全部历史记录？正在限速和统计中的订阅不受影响。', () => admin.post(path))) records.reload()
}
onMounted(() => {
  load()
  run(async () => { servers.value = await admin.get<ServerRow[]>('/servers') })
  run(() => loadPlans(true))
})
</script>

<template>
  <div>
    <template v-if="!selected">
      <PageHeader title="动态限速" description="按订阅累计所选节点的计费流量，达到阈值后限速。多条规则与套餐限速同时生效时取最低值。">
        <Button variant="ghost" size="icon" aria-label="刷新" @click="load"><RefreshCwIcon /></Button>
        <Button @click="edit()"><PlusIcon />添加规则</Button>
      </PageHeader>
      <DataTable :columns="cols" :rows="rows" :loading="loading">
        <template #cell-enabled="{ row }"><Switch :model-value="!!row.enabled" @update:model-value="(v: boolean) => toggle(row, v)" /></template>
        <template #cell-name="{ row }"><div class="max-w-52 truncate font-medium" :title="row.name">{{ row.name }}</div><span v-if="row.kick" class="text-xs text-muted-foreground">打断已有连接</span></template>
        <template #cell-scope="{ row }">{{ row.nodes.length }} 个节点 · {{ row.plan_ids?.length ? row.plan_ids.length + ' 个套餐' : '全部套餐' }}</template>
        <template #cell-period="{ row }">{{ row.daily ? '按每日' : minutes(row.period) + ' 分钟' }}</template>
        <template #cell-threshold="{ row }">{{ formatBytes(row.threshold) }}</template>
        <template #cell-speed="{ row }">{{ row.speed }} Mbps</template>
        <template #cell-duration="{ row }">{{ row.daily ? '至次日零点' : minutes(row.duration) + ' 分钟' }}</template>
        <template #cell-op="{ row }">
          <div class="flex justify-end">
            <Button variant="ghost" size="sm" @click="manage(row, 'active')">管理</Button>
            <Button variant="ghost" size="sm" @click="manage(row, 'history')">历史记录</Button>
            <Button variant="ghost" size="sm" @click="edit(row)">编辑</Button>
            <Button variant="ghost" size="sm" class="text-destructive" @click="remove(row)">删除</Button>
          </div>
        </template>
      </DataTable>
    </template>
    <template v-else>
      <PageHeader :title="selected.name" description="点击触发流量可查看各节点的流量明细。解除后，节点下次拉取用户列表时更新限速。">
        <Button variant="outline" @click="selected = undefined; load()"><ArrowLeftIcon />返回规则</Button>
      </PageHeader>
      <Tabs :model-value="tab" @update:model-value="v => manage(selected!, String(v))">
        <TabsList><TabsTrigger value="active">限速中</TabsTrigger><TabsTrigger value="history">历史记录</TabsTrigger></TabsList>
      </Tabs>
      <div class="my-4 flex flex-wrap items-center gap-2">
        <Input v-model="email" class="w-64" placeholder="搜索用户邮箱" @keyup.enter="records.reload" />
        <Button @click="records.reload"><SearchIcon />查询</Button>
        <template v-if="history">
          <span class="text-xs text-muted-foreground">历史记录保留 7 天</span>
          <Button variant="outline" class="ml-auto text-destructive" @click="clearHistory">清空历史记录</Button>
        </template>
      </div>
      <DataTable :columns="recordCols" :rows="records.rows.value" :loading="records.loading.value">
        <template #cell-email="{ row }">{{ row.email || '—' }}</template>
        <template #cell-subscription="{ row }">{{ row.subscription_name }} #{{ row.subscription_id }}</template>
        <template #cell-used="{ row }"><button class="text-primary hover:underline" @click="detail = row">{{ formatBytes(row.used) }}</button></template>
        <template #cell-speed="{ row }">{{ row.speed }} Mbps</template>
        <template #cell-triggered_at="{ row }">{{ formatTime(row.triggered_at) }}</template>
        <template #cell-release_at="{ row }">{{ formatTime(row.release_at) }}</template>
        <template #cell-op="{ row }"><span v-if="history">{{ reasons[row.reason] }}</span><Button v-else variant="outline" size="sm" @click="release(row)">解除限速</Button></template>
      </DataTable>
      <Pager :pager="records.pager" @page="records.setPage" @size="records.setPageSize" />
    </template>

    <Dialog v-model:open="editing">
      <DialogContent class="max-h-[90dvh] overflow-y-auto sm:max-w-xl">
        <DialogHeader><DialogTitle>{{ form.id ? '编辑规则' : '添加规则' }}</DialogTitle></DialogHeader>
        <form class="grid gap-4" @submit.prevent="save">
          <FormItem label="规则名称" required><Input v-model="form.name" maxlength="100" placeholder="例如：高峰期流量限制" /></FormItem>
          <FormItem label="适用节点" required help="所选节点的流量合并计算，仅在这些节点限速。">
            <MultiSelect v-model="form.nodes" :options="nodeOptions" placeholder="选择节点" />
          </FormItem>
          <div class="flex items-center justify-between text-sm"><span>仅限指定套餐</span><Switch v-model="form.scoped" /></div>
          <MultiSelect v-if="form.scoped" v-model="form.plans" :options="planOptions" placeholder="选择套餐" />
          <div class="flex items-center justify-between text-sm"><span>按每日统计</span><Switch v-model="form.daily" /></div>
          <p v-if="form.daily" class="-mt-2 text-xs text-muted-foreground">按面板时区从零点累计，达到阈值后限速至次日零点。</p>
          <div v-else class="grid grid-cols-2 items-start gap-3">
            <FormItem label="统计周期" help="从首笔流量起算，最少 1 分钟">
              <NumInput v-model="form.period" :min="1" :step="Number.isInteger(form.period) ? 1 : 0.001" suffix="分钟" />
            </FormItem>
            <FormItem label="限速时长" help="从触发时起算，最少 1 分钟">
              <NumInput v-model="form.duration" :min="1" :step="Number.isInteger(form.duration) ? 1 : 0.001" suffix="分钟" />
            </FormItem>
          </div>
          <div class="grid grid-cols-2 items-start gap-3">
            <FormItem label="流量阈值" help="上传与下载按节点倍率折算"><NumInput v-model="form.threshold" :min="0.000001" :step="0.000001" suffix="MiB" /></FormItem>
            <FormItem label="限速值"><NumInput v-model="form.speed" :min="1" suffix="Mbps" /></FormItem>
          </div>
          <div class="flex items-center justify-between gap-4">
            <FormItem label="打断已有连接" help="触发后向支持 kick 的节点发送一次断连指令。" /><Switch v-model="form.kick" />
          </div>
          <p v-if="form.id" class="text-xs text-muted-foreground">修改限速条件将结束此规则的现有限速并重新统计。</p>
          <DialogFooter><Button type="button" variant="outline" @click="editing = false">取消</Button><Button type="submit" :disabled="saving">保存</Button></DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
    <Dialog :open="!!detail" @update:open="v => { if (!v) detail = undefined }">
      <DialogContent class="max-h-[85dvh] overflow-y-auto sm:max-w-2xl">
        <DialogHeader><DialogTitle>节点流量明细</DialogTitle></DialogHeader>
        <div v-if="detail" class="overflow-x-auto">
          <table class="w-full whitespace-nowrap text-right text-sm">
            <thead class="text-muted-foreground"><tr><th class="text-left">节点</th><th>上传</th><th>下载</th><th>倍率</th><th>计费合计</th></tr></thead>
            <tbody><tr v-for="d in detail.details" :key="d.node + ':' + d.rate" class="border-t"><td class="py-3 text-left">{{ d.name }} · {{ d.node }}</td><td>{{ formatBytes(d.u) }}</td><td>{{ formatBytes(d.d) }}</td><td>{{ d.rate }}×</td><td>{{ formatBytes(d.used) }}</td></tr></tbody>
          </table>
        </div>
      </DialogContent>
    </Dialog>
  </div>
</template>
