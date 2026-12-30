<template>
  <section class="smart-settings" :aria-label="t('title')" :aria-busy="busy">
    <p>{{ t('intro') }}</p>
    <NSpin v-if="busy && !settings" />
    <NButton v-else-if="!settings" @click="load">{{ t('retry') }}</NButton>
    <NForm v-else :disabled="busy" @submit.prevent="submit(false)">
      <NFormItem :label="t('enabled')">
        <NSwitch v-model:value="draft.enabled" :disabled="busy || !ready" :aria-label="t('enabled')" />
      </NFormItem>
      <NFormItem :label="t('protocol')">
        <NSelect v-model:value="draft.protocol" :options="protocols" />
      </NFormItem>
      <NFormItem :label="t('address')">
        <NInput v-model:value="draft.base_url" :input-props="{ 'aria-label': t('address') }"
                placeholder="https://api.example.com/v1" />
      </NFormItem>
      <NFormItem :label="t('model')">
        <NInput v-model:value="draft.model" :input-props="{ 'aria-label': t('model') }" />
      </NFormItem>
      <NFormItem label="API Key">
        <NInput v-model:value="secret" type="password" :disabled="busy || clearKey"
                :input-props="{ 'aria-label': 'API Key', autocomplete: 'new-password' }"
                :placeholder="t(canKeep ? 'stored' : 'need')" />
      </NFormItem>
      <NButton v-if="settings.has_api_key && !moved" text :disabled="busy" @click="toggleClear">
        {{ t(clearKey ? 'undo' : 'clear') }}
      </NButton>
      <p v-if="settings.has_api_key && !ready" class="alert">{{ t('removing') }}</p>
      <p>{{ t('note') }}</p>
      <div class="actions">
        <NButton :disabled="!ready || busy" @click="submit(true)">{{ t('test') }}</NButton>
        <NButton type="primary" attr-type="submit" :disabled="busy">{{ t('save') }}</NButton>
      </div>
    </NForm>
    <p role="status" aria-live="polite">{{ status && t(status) }}</p>
  </section>
</template>

<script setup>
import { computed, onMounted, ref, watch } from 'vue'
import { NButton, NInput, NForm, NFormItem, NSelect, NSpin, NSwitch } from 'naive-ui'
import { useI18n } from 'vue-i18n'
import messages from '@/locales/admin-smart-search'
import { readSettings, saveSettings, testSettings } from '@/api/admin-smart-search'
import { auth } from '@/utils/auth'

const { t } = useI18n({ useScope: 'local', messages })
const session = auth.getToken()
const protocols = [{ label: 'OpenAI', value: 'openai' }, { label: 'Anthropic', value: 'anthropic' }]
const settings = ref(null)
const draft = ref({})
const secret = ref('')
const clearKey = ref(false)
const busy = ref(false)
const status = ref('')

const moved = computed(() => settings.value && (
  draft.value.base_url !== settings.value.base_url || draft.value.protocol !== settings.value.protocol
))
const canKeep = computed(() => settings.value?.has_api_key && !moved.value && !clearKey.value)
const ready = computed(() => Boolean(canKeep.value || secret.value.trim()))

// 结论只对提交时的表单和账号有效，包括请求在途时已排队的输入事件。
let revision = 0
watch([draft, secret, clearKey, () => auth.getToken()], () => {
  revision++
  status.value = ''
}, { deep: true, flush: 'sync' })

// 输入过的密钥也不能悄悄带到另一个地址。
watch(() => [draft.value.base_url, draft.value.protocol], () => {
  secret.value = ''
  clearKey.value = false
}, { flush: 'sync' })

function toggleClear() {
  clearKey.value = !clearKey.value
  secret.value = ''
}

function apply(data) {
  const { enabled, protocol, base_url, model, has_api_key } = data
  settings.value = { protocol, base_url, has_api_key }
  draft.value = { enabled, protocol, base_url, model }
}

async function load() {
  busy.value = true
  status.value = ''
  try {
    const { data } = await readSettings(session)
    if (auth.getToken() === session) apply(data)
  } catch {
    status.value = 'error'
  } finally {
    busy.value = false
  }
}

async function submit(test) {
  if (busy.value || session !== auth.getToken() || (test && !ready.value)) return
  busy.value = true
  status.value = ''
  const submitted = revision
  const current = () => submitted === revision && session === auth.getToken()
  const data = { ...draft.value, enabled: draft.value.enabled && ready.value }
  if (!canKeep.value || secret.value.trim()) data.api_key = secret.value.trim()
  try {
    if (test) {
      const { data: { result } } = await testSettings(data, session)
      if (!current()) return
      status.value = result === 'protocol' ? 'protocolError' : result
    } else {
      const response = await saveSettings(data, session)
      if (!current()) return
      apply(response.data)
      status.value = 'saved'
    }
  } catch {
    if (current()) status.value = 'error'
  } finally {
    busy.value = false
  }
}

onMounted(load)
</script>

<style scoped>
.smart-settings {
  max-width: 560px;
  padding: 18px;
  color: var(--text-secondary);
  border: 1px solid var(--glass-border);
  background: var(--glass-bg);
  border-radius: 16px;
}

.smart-settings p {
  margin-block: 8px 16px;
  line-height: 1.6;
}

.actions {
  display: flex;
  gap: 12px;
  justify-content: flex-end;
}

.alert, [role="status"] {
  color: var(--theme-color);
}
</style>
