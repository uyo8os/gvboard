<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { CopyIcon, CheckIcon, CpuIcon, ClockIcon, RefreshCwIcon, ChevronRightIcon } from '@lucide/vue'
import { daysLeft, formatBytes, formatTime } from '@gv/shared'
import { Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from '@gv/shared/ui/card'
import { Progress } from '@gv/shared/ui/progress'
import { Button } from '@gv/shared/ui/button'
import { cn } from '@gv/shared/lib/utils'
import { clientOnly, subAvailable, subName } from '@base/store'
import { copy as copy2 } from '@base/ui'
import type { Subscription } from '@base/types'
import StatusBadge from './common/StatusBadge.vue'

const props = defineProps<{ sub: Subscription }>()
const { t } = useI18n()
const copied = ref(false)

const used = computed(() => props.sub.u + props.sub.d)
const remaining = computed(() => Math.max(0, props.sub.transfer_enable - used.value))
const pct = computed(() => (props.sub.transfer_enable ? Math.min(100, Math.round((used.value / props.sub.transfer_enable) * 100)) : 0))
const ok = computed(() => subAvailable(props.sub))
const expireText = computed(() => {
  const s = props.sub
  if (!s.plan) return '-'
  if (s.expired_at === null) return t('sub.forever')
  const d = daysLeft(s.expired_at)
  if (!d) return t('sub.expired')
  return `${formatTime(s.expired_at, false)} · ${t('sub.expireIn', { n: d })}`
})
const resetText = computed(() => props.sub.next_reset_at ? t('sub.resetLabel') + ' ' + formatTime(props.sub.next_reset_at) : '')
const barCls = computed(() =>
  pct.value >= 90
    ? '[&>[data-slot=progress-indicator]]:!bg-none [&>[data-slot=progress-indicator]]:bg-destructive'
    : pct.value >= 70
      ? '[&>[data-slot=progress-indicator]]:!bg-none [&>[data-slot=progress-indicator]]:bg-warning'
      : '',
)

async function copy() {
  await copy2(props.sub.subscribe_url)
  copied.value = true
  setTimeout(() => (copied.value = false), 1600)
}

function onMove(e: PointerEvent) {
  const el = e.currentTarget as HTMLElement
  const r = el.getBoundingClientRect()
  el.style.setProperty('--mx', `${e.clientX - r.left}px`)
  el.style.setProperty('--my', `${e.clientY - r.top}px`)
}
</script>

<template>
  <Card class="pro-card-interactive group gap-4 py-5" @pointermove="onMove">
    <div class="pro-card-spotlight pointer-events-none absolute inset-0 opacity-0 transition-opacity duration-300 group-hover:opacity-100" />
    <div
      class="pointer-events-none absolute inset-x-0 top-0 h-0.5 opacity-80"
      :style="{
        background: sub.banned
          ? 'var(--destructive)'
          : ok
            ? 'linear-gradient(90deg, var(--pro-accent), var(--pro-accent-2))'
            : 'var(--warning)',
      }"
    />

    <CardHeader class="relative gap-1.5 px-5">
      <CardTitle class="flex min-w-0 flex-wrap items-center gap-2 text-base">
        <span class="min-w-0 break-words font-semibold">{{ subName(sub) }}</span>
        <StatusBadge v-if="sub.is_primary" tone="primary">{{ t('sub.primary') }}</StatusBadge>
        <StatusBadge v-if="sub.banned" tone="danger" dot>{{ t('sub.banned') }}</StatusBadge>
        <StatusBadge v-else :tone="ok ? 'success' : 'warning'" dot>{{ ok ? t('sub.available') : t('sub.unavailable') }}</StatusBadge>
        <ChevronRightIcon class="ms-auto size-4 text-muted-foreground opacity-0 transition-all group-hover:translate-x-0.5 group-hover:opacity-100 rtl:rotate-180" />
      </CardTitle>
      <CardDescription class="break-words">{{ sub.plan?.name || t('sub.noPlan') }}</CardDescription>
    </CardHeader>

    <CardContent class="relative space-y-3.5 px-5 text-sm">
      <div class="rounded-xl border border-border/60 bg-muted/35 p-3.5">
        <div class="mb-2 flex items-baseline justify-between gap-2">
          <div class="text-xs text-muted-foreground">
            {{ t('sub.used', { used: formatBytes(used), total: formatBytes(sub.transfer_enable) }) }}
          </div>
          <div class="font-mono text-base font-bold text-primary tabular-nums">{{ pct }}%</div>
        </div>
        <Progress :model-value="pct" :class="cn('h-2', barCls)" />
        <div class="mt-2 flex items-center justify-between text-[11px] text-muted-foreground tabular-nums">
          <span>{{ t('sub.remaining', { n: formatBytes(remaining) }) }}</span>
          <span v-if="resetText" class="inline-flex items-center gap-1"><RefreshCwIcon class="size-3" />{{ resetText }}</span>
        </div>
      </div>

      <div class="flex flex-wrap items-center justify-between gap-x-4 gap-y-1.5 text-xs text-muted-foreground">
        <span class="inline-flex items-center gap-1.5"><ClockIcon class="size-3.5 text-primary/80" />{{ expireText }}</span>
        <span class="inline-flex items-center gap-1.5 font-mono tabular-nums">
          <CpuIcon class="size-3.5 text-primary/80" />{{ sub.alive_ip }} / {{ sub.device_limit ?? '∞' }}
        </span>
      </div>
    </CardContent>

    <CardFooter class="relative justify-end gap-2 px-5 pt-1">
      <Button v-if="!clientOnly" size="sm" variant="outline" class="border-primary/30 hover:border-primary/60 hover:bg-primary/10" @click.stop="copy">
        <CheckIcon v-if="copied" class="text-emerald-500" />
        <CopyIcon v-else />
        {{ copied ? t('common.copied') : t('sub.copyLink') }}
      </Button>
      <slot name="actions" />
    </CardFooter>
  </Card>
</template>
