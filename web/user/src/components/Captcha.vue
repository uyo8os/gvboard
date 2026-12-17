<script lang="ts">
type Widget = {
  render(el: HTMLElement, options: Record<string, unknown>): string | number
  reset(id: string | number): void
  remove?(id: string | number): void
}
declare global {
  interface Window {
    grecaptcha?: Widget
    turnstile?: Widget
    __gvGoogleReady?: () => void
    __gvTurnstileReady?: () => void
  }
}

const scripts = new Map<string, Promise<Widget>>()
function loadWidget(provider: string, locale: string) {
  const pending = scripts.get(provider)
  if (pending) return pending
  const promise = new Promise<Widget>((resolve, reject) => {
    const script = document.createElement('script')
    script.onerror = () => {
      scripts.delete(provider)
      script.remove()
      reject(new Error('Widget failed to load'))
    }
    if (provider === 'turnstile') {
      window.__gvTurnstileReady = () => resolve(window.turnstile!)
      script.src = 'https://challenges.cloudflare.com/turnstile/v0/api.js?onload=__gvTurnstileReady&render=explicit'
    } else {
      window.__gvGoogleReady = () => resolve(window.grecaptcha!)
      script.src = 'https://www.recaptcha.net/recaptcha/api.js?onload=__gvGoogleReady&render=explicit&hl=' + encodeURIComponent(locale)
    }
    document.head.appendChild(script)
  })
  scripts.set(provider, promise)
  return promise
}
</script>

<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { Input } from '@gv/shared/ui/input'
import { useI18n } from 'vue-i18n'
import { http } from '../api'

const props = defineProps<{ provider: string; siteKey: string }>()
const { t, locale } = useI18n()
const token = defineModel<string>({ required: true })
const box = ref<HTMLElement | null>(null)
const challenge = ref<{ id: string; image: string }>()
const answer = ref('')
const failed = ref(false)
const loading = ref(false)
let widget: Widget | undefined
let id: number | string | undefined
let active = true

function enter(value: string | number) {
  answer.value = String(value)
  token.value = challenge.value && answer.value.trim().length === 5 ? challenge.value.id + ':' + answer.value.trim() : ''
}

async function reset() {
  if (loading.value) return
  failed.value = false
  token.value = ''
  loading.value = true
  try {
    if (props.provider === 'local') {
      answer.value = ''
      challenge.value = undefined
      challenge.value = await http.get<{ id: string; image: string }>('/auth/captcha')
    } else if (widget && id !== undefined) {
      widget.reset(id)
    } else {
      if (!props.siteKey) throw new Error('Missing site key')
      widget = await loadWidget(props.provider, locale.value)
      if (!active || !box.value) return
      id = widget.render(box.value, {
        sitekey: props.siteKey,
        callback: (v: string) => { if (active) { token.value = v; failed.value = false } },
        'expired-callback': () => { if (active) token.value = '' },
        'error-callback': () => { if (active) { token.value = ''; failed.value = true } },
      })
    }
  } catch {
    failed.value = true
  } finally {
    loading.value = false
  }
}

onMounted(reset)
onUnmounted(() => {
  active = false
  if (id !== undefined) widget?.remove?.(id)
})
defineExpose({ reset })
</script>

<template>
  <div>
    <div v-if="provider === 'local'" class="flex items-center gap-2">
      <Input class="min-w-0 flex-1" :model-value="answer" :disabled="!challenge" maxlength="5"
        :placeholder="t('auth.captchaRequired')" autocomplete="off" autocapitalize="characters" @update:model-value="enter" />
      <button type="button" class="shrink-0 overflow-hidden rounded-md" :disabled="loading" :title="t('common.refresh')" @click="reset">
        <img v-if="challenge" :src="challenge.image" :alt="t('common.refresh')" width="140" />
        <span v-else>{{ t(loading ? 'common.loading' : 'common.refresh') }}</span>
      </button>
    </div>
    <div v-else ref="box" />
    <button v-if="failed" type="button" class="text-sm text-destructive" @click="reset">
      {{ t('common.networkError') }} · {{ t('common.refresh') }}
    </button>
  </div>
</template>
