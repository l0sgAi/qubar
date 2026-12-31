<template>
  <section class="model-settings" :aria-label="title" :aria-busy="busy">
    <NSpin v-if="busy && !settings" />
    <div v-else-if="!settings">
      <p>{{ t('error') }}</p>
      <NButton @click="load">{{ t('retry') }}</NButton>
    </div>
    <NForm v-else :disabled="busy" @submit.prevent="submit(false)">
      <header>
        <div>
          <h2>{{ title }}</h2>
          <p>{{ t(classification ? 'classificationIntro' : 'intro') }}</p>
        </div>
        <label>
          {{ t('enabled') }}
          <NSwitch v-model:value="draft.enabled" :disabled="busy || !ready" :aria-label="t('enabled') + ' ' + title" />
        </label>
      </header>
      <div class="columns">
        <div class="connection">
          <h3>{{ t('settings') }}</h3>
          <NFormItem :label="t('protocol')">
            <NSelect v-model:value="draft.protocol" :options="protocols" />
          </NFormItem>
          <NFormItem :label="t('address')">
            <NInput v-model:value="draft.base_url" :input-props="{ 'aria-label': t('address') }"
                    placeholder="https://api.example.com/v1" />
          </NFormItem>
          <NFormItem :label="t('model')">
            <NInput v-model:value="draft.model" :input-props="{ 'aria-label': t('model') }"
                    :placeholder="t('modelHint')" />
          </NFormItem>
          <NFormItem label="API Key" :show-feedback="false">
            <NInput v-model:value="secret" type="password" :disabled="busy || clearKey"
                    :input-props="{ 'aria-label': 'API Key', autocomplete: 'new-password' }"
                    :placeholder="t(canKeep ? 'stored' : 'need')" />
          </NFormItem>
          <NButton v-if="settings.has_api_key && !moved" class="clear" text :disabled="busy" @click="toggleClear">
            {{ t(clearKey ? 'undo' : 'clear') }}
          </NButton>
          <p v-if="settings.has_api_key && !ready" class="alert">{{ t('removing') }}</p>
        </div>
        <div class="probe">
          <h3>{{ t('testTitle') }}</h3>
          <p>{{ t(classification ? 'classificationData' : 'searchData') }}</p>
          <blockquote>
            <strong>{{ t('sample') }}</strong>
            <p>{{ sample }}</p>
          </blockquote>
          <p>{{ t('note') }}</p>
          <NButton :disabled="!ready || busy" @click="submit(true)">{{ t('test') }}</NButton>
          <div v-if="status !== 'saved'" role="status" aria-live="polite">
            <p v-if="status">{{ t(status) }}</p>
            <dl v-if="preview">
              <template v-for="field in ['primary', 'secondary', 'tags']" :key="field">
                <dt>{{ t(field) }}</dt>
                <dd>
                  <span v-for="item in [preview[field]].flat().filter(Boolean)" :key="item">{{ item }}</span>
                  <template v-if="!preview[field]?.length">{{ t('none') }}</template>
                </dd>
              </template>
            </dl>
          </div>
        </div>
      </div>
      <footer>
        <p :role="status === 'saved' ? 'status' : undefined">{{ status === 'saved' ? t('saved') : '' }}</p>
        <NButton type="primary" attr-type="submit" :disabled="busy">{{ t('save') }}</NButton>
      </footer>
    </NForm>
  </section>
</template>
<script setup>
import { computed, onMounted, ref, watch } from 'vue'
import { NButton, NInput, NForm, NFormItem, NSelect, NSpin, NSwitch } from 'naive-ui'
import { useI18n } from 'vue-i18n'
import messages from '@/locales/admin-smart-search'
import { modelSettingsAPI } from '@/api/admin-smart-search'
import { auth } from '@/utils/auth'

const props = defineProps({ classification: Boolean })
const { readSettings, saveSettings, testSettings } = modelSettingsAPI(props.classification)
const { t } = useI18n({ useScope: 'local', messages })
const session = auth.getToken()
const protocols = [{ label: 'OpenAI', value: 'openai' }, { label: 'Anthropic', value: 'anthropic' }]
const settings = ref(null)
const draft = ref({})
const secret = ref('')
const clearKey = ref(false)
const busy = ref(false)
const status = ref('')
const preview = ref(null)
const title = computed(() => t(props.classification ? 'classificationTitle' : 'title'))
const sample = props.classification
  ? 'AI 绘画交流 · 晒作品，互相改构图，也聊 Stable Diffusion 工作流'
  : '适合新手的索尼微单'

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
  preview.value = null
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
  preview.value = null
  const submitted = revision
  const current = () => submitted === revision && session === auth.getToken()
  const data = { ...draft.value, enabled: draft.value.enabled && ready.value }
  if (!canKeep.value || secret.value.trim()) data.api_key = secret.value.trim()
  try {
    if (test) {
      const { data: response } = await testSettings(data, session)
      if (!current()) return
      const { result } = response
      if (props.classification && result === 'ok') {
        preview.value = response
        status.value = 'classified'
      } else {
        status.value = result === 'protocol' ? 'protocolError' : result
      }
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
.model-settings {
  container-type: inline-size;
  color: var(--text-secondary);
  overflow-wrap: anywhere;
  line-height: 1.6;
}

h2, h3, p, dl, dd { margin: 0; }
h2, h3 { color: var(--text-primary); }
h2 { font-size: 20px; }
h3 { font-size: 16px; margin-bottom: 16px; }
header, label, footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}
header { margin: 10px 0 20px; }
header p { margin-top: 4px; }
label { flex: none; color: var(--text-primary); }
.columns {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 20px;
}
.connection, .probe {
  min-width: 0;
  padding: 22px;
  border: 1px solid var(--glass-border);
  border-radius: 16px;
  background: var(--glass-bg);
}
.clear, .alert, [role="status"] p { margin-top: 12px; }
blockquote {
  margin: 18px 0;
  padding: 14px 16px;
  border-left: 3px solid var(--theme-color);
  border-radius: 0 10px 10px 0;
  background: var(--bg-secondary);
  color: var(--text-primary);
}
strong { display: block; font-size: 13px; margin-bottom: 6px; }
.probe > button { margin-top: 14px; }
.alert, strong, [role="status"] p, footer p { color: var(--theme-color); }
dl {
  display: grid;
  grid-template-columns: fit-content(40%) minmax(0, 1fr);
  align-items: baseline;
  gap: 10px 12px;
  margin-top: 12px;
}
dd { display: flex; flex-wrap: wrap; gap: 6px; }
dd span {
  max-width: 100%;
  border-radius: 8px;
  padding: 2px 9px;
  background: var(--bg-secondary);
  color: var(--text-primary);
}
footer { margin-top: 20px; }
footer button { min-width: 112px; }
@container (max-width: 690px) {
  .columns { grid-template-columns: minmax(0, 1fr); gap: 14px; }
  .connection, .probe { padding: 16px; }
  header { flex-wrap: wrap; }
  label { width: 100%; }
}
</style>
