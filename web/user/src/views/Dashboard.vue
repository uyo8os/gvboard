<script setup lang="ts">
import { computed, onMounted, ref, type Component } from 'vue'
import { useRouter, type RouteLocationRaw } from 'vue-router'
import { useI18n } from 'vue-i18n'
import {
  WalletIcon, CoinsIcon, MessageSquareIcon, UsersIcon, BookOpenIcon, DownloadIcon, RefreshCwIcon, LifeBuoyIcon,
  ChevronRightIcon, TriangleAlertIcon,
} from '@lucide/vue'
import { Card, CardContent } from '@gv/shared/ui/card'
import { Button } from '@gv/shared/ui/button'
import { Alert, AlertDescription } from '@gv/shared/ui/alert'
import { Skeleton } from '@gv/shared/ui/skeleton'
import { cfg, http } from '../api'
import { errText, toast } from '../ui'
import { biz, clientOnly, loadBiz, loadMe, loadStat, loadSubs, me, money, stat, subs } from '../store'
import { useNoticePopup } from '../noticePopup'
import type { Notice } from '../types'
import SubCard from '../components/SubCard.vue'
import ClientDownloads from '../components/ClientDownloads.vue'
import NoticeDialog from '../components/NoticeDialog.vue'
import NoticeCarousel from '../components/NoticeCarousel.vue'
import PluginWidgets from '../components/PluginWidgets.vue'
import PluginBanners from '../components/PluginBanners.vue'

const { t } = useI18n()
const router = useRouter()
const loading = ref(true)
const notices = ref<Notice[]>([])
const notice = ref<Notice | null>(null)
const noticeShow = ref(false)

const primary = computed(() => subs.value.find((s) => s.is_primary) || subs.value[0])
const cards = computed(() => [
  { label: t('dashboard.balance'), value: money(me.value?.balance), icon: WalletIcon, to: '/wallet' },
  { label: t('dashboard.commission'), value: money(me.value?.commission_balance), icon: CoinsIcon, to: '/invite' },
  { label: t('dashboard.openTickets'), value: stat.value?.open_tickets ?? 0, icon: MessageSquareIcon, to: '/tickets' },
  { label: t('dashboard.invitees'), value: stat.value?.invitees ?? 0, icon: UsersIcon, to: '/invite' },
])
const showDownloads = () => document.getElementById('client-downloads')?.scrollIntoView({ behavior: 'smooth', block: 'start' })
const shortcuts = computed<{ title: string; desc: string; icon: Component; to?: RouteLocationRaw; action?: () => void }[]>(() => [
  { title: t('dashboard.tutorial'), desc: t('dashboard.tutorialDesc', { site: cfg.value.site.name }), icon: BookOpenIcon, to: '/knowledge' },
  clientOnly.value
    ? { title: t('client.title'), desc: t('client.shortcutDesc'), icon: DownloadIcon, action: showDownloads }
    : {
        title: t('dashboard.oneClick'),
        desc: t('dashboard.oneClickDesc'),
        icon: DownloadIcon,
        to: primary.value ? `/subscriptions/${primary.value.id}` : '/plans',
      },
  {
    title: t('dashboard.renew'),
    desc: t('dashboard.renewDesc'),
    icon: RefreshCwIcon,
    to: primary.value?.plan ? { path: `/plans/${primary.value.plan.id}`, query: { sub: primary.value.id } } : '/plans',
  },
  { title: t('dashboard.problem'), desc: t('dashboard.problemDesc'), icon: LifeBuoyIcon, to: '/tickets' },
])

function openNotice(n: Notice) {
  notice.value = n
  noticeShow.value = true
}

useNoticePopup(notices, openNotice)

onMounted(async () => {
  try {
    loadBiz().catch(() => {})
    const [, , , n] = await Promise.all([
      loadMe(),
      loadStat(),
      loadSubs(),
      http.get<{ total: number; list: Notice[] }>('/user/notices', { current: 1, page_size: 5 }),
    ])
    notices.value = n.list || []
  } catch (e) {
    toast('error', errText(e))
  } finally {
    loading.value = false
  }
})
</script>

<template>
  <div class="space-y-6">
    <Alert v-if="stat && stat.pending_orders > 0" class="border-warning/50 bg-warning/10">
      <TriangleAlertIcon class="text-warning" />
      <AlertDescription class="flex flex-wrap items-center justify-between gap-2 text-foreground">
        <span>{{ t('dashboard.pendingOrderTip', { n: stat.pending_orders }) }}</span>
        <Button size="sm" @click="router.push('/orders')">{{ t('dashboard.goPay') }}</Button>
      </AlertDescription>
    </Alert>

    <Skeleton v-if="loading" class="h-44 w-full rounded-xl sm:h-52" />
    <NoticeCarousel v-else :notices="notices.slice(0, 5)" @open="openNotice" />

    <PluginBanners />

    <div class="grid grid-cols-2 gap-4 lg:grid-cols-4">
      <Card v-for="c in cards" :key="c.label" class="cursor-pointer gap-2 py-4 transition-colors hover:bg-accent/40" @click="router.push(c.to)">
        <CardContent class="flex items-center justify-between gap-3 px-4">
          <div class="min-w-0">
            <div class="text-sm text-muted-foreground">{{ c.label }}</div>
            <Skeleton v-if="loading" class="mt-2 h-7 w-20" />
            <div v-else class="mt-1 truncate text-2xl font-semibold tabular-nums">{{ c.value }}</div>
          </div>
          <div class="flex size-10 shrink-0 items-center justify-center rounded-full bg-primary/10 text-primary">
            <component :is="c.icon" class="size-5" />
          </div>
        </CardContent>
      </Card>
    </div>

    <div class="space-y-6">
        <PluginWidgets />

        <section>
          <div class="mb-3 flex items-center justify-between">
            <h2 class="text-base font-semibold">{{ t('dashboard.mySubscriptions') }}</h2>
            <Button variant="link" size="sm" class="px-0" @click="router.push('/subscriptions')">
              {{ t('dashboard.manage') }}<ChevronRightIcon />
            </Button>
          </div>
          <div v-if="loading" class="space-y-3"><Skeleton class="h-40 w-full rounded-xl" /></div>
          <div v-else :class="['grid gap-4', subs.length > 1 && 'lg:grid-cols-2']">
            <SubCard v-for="s in subs" :key="s.id" :sub="s" class="cursor-pointer" @click="router.push(`/subscriptions/${s.id}`)" />
          </div>
          <Card v-if="!loading && !subs.some((s) => s.plan)" class="mt-4">
            <CardContent class="flex flex-col items-center gap-3 py-6 text-center">
              <span class="text-muted-foreground">{{ t('dashboard.noSubscription') }}</span>
              <Button @click="router.push('/plans')">{{ t('dashboard.buyNow') }}</Button>
            </CardContent>
          </Card>
        </section>

        <section v-if="biz && clientOnly" id="client-downloads">
          <h2 class="mb-3 text-base font-semibold">{{ t('client.title') }}</h2>
          <Card>
            <CardContent class="space-y-4">
              <p class="text-sm text-muted-foreground">{{ t('client.tip') }}</p>
              <ClientDownloads :clients="biz.clients || []" />
            </CardContent>
          </Card>
        </section>

        <section>
          <h2 class="mb-3 text-base font-semibold">{{ t('dashboard.shortcuts') }}</h2>
          <div class="grid gap-3 sm:grid-cols-2">
            <button
              v-for="s in shortcuts"
              :key="s.title"
              type="button"
              class="flex w-full items-center gap-4 rounded-xl border bg-card px-4 py-3.5 text-start shadow-sm transition-colors hover:bg-accent/40"
              @click="s.action ? s.action() : s.to && router.push(s.to)"
            >
              <div class="flex size-9 shrink-0 items-center justify-center rounded-lg bg-primary/10 text-primary">
                <component :is="s.icon" class="size-4.5" />
              </div>
              <div class="min-w-0 flex-1">
                <div class="font-medium">{{ s.title }}</div>
                <div class="truncate text-sm text-muted-foreground">{{ s.desc }}</div>
              </div>
              <ChevronRightIcon class="size-4 text-muted-foreground rtl:rotate-180" />
            </button>
          </div>
        </section>
    </div>

    <NoticeDialog v-model:open="noticeShow" :notice="notice" />
  </div>
</template>
