<template>
  <section class="reply-tools" :aria-label="label('section')">
    <p>{{ label('intro') }}</p>
    <div aria-live="polite" class="tool-notices">
      <p v-if="readonly">{{ label(access === 'forbidden' && circle ? 'ownerOnly' : access) }}</p>
      <p v-if="capabilities && !capabilities.enabled">{{ label('platformOff') }}</p>
    </div>

    <div v-for="key in TOOL_KEYS" :key="key" class="tool-row">
      <div>
        <strong>{{ label(key) }}</strong>
        <span v-if="unavailable(key)" class="tool-status">{{ label('savedOff') }}</span>
        <span v-if="capabilities?.tools[key] === 'not_configured'" class="tool-status">{{ label('noService') }}</span>
        <span v-else-if="capabilities?.enabled && capabilities.tools[key] === 'disabled'" class="tool-status">
          {{ label('disabled') }}
        </span>
        <span v-else-if="capabilities?.tools[key] === 'no_quota'" class="tool-status">{{ label('noQuota') }}</span>
        <span v-else-if="key === 'web_search' && draft.web_search && draft.web_daily_quota === 0 &&
          capabilities?.enabled && capabilities.web_daily_quota > 0" class="tool-status">{{ label('agentZero') }}</span>
        <p>{{ label(key + 'Hint') }}</p>
      </div>
      <NSwitch v-model:value="draft[key]" :aria-label="label(key)" :disabled="readonly" />
    </div>

    <div class="scope" role="group" :aria-label="label('scope')">
      <strong>{{ label('scope') }}</strong>
      <span v-if="circle">{{ label('current_circle') }}</span>
      <template v-else>
        <label v-for="scope in ['current_circle', 'all_public']" :key="scope">
          <input v-model="draft.scope" type="radio" name="reply-tool-scope" :value="scope" :disabled="readonly">
          {{ label(scope) }}
        </label>
      </template>
    </div>

    <div class="tool-limits">
      <div v-for="key in LIMIT_KEYS" :key="key">
        <strong>{{ label(key) }}</strong>
        <NInputNumber
          v-model:value="draft[key]"
          :input-props="{ 'aria-label': label(key), inputmode: 'numeric' }"
          :disabled="readonly"
          :status="errorField === key ? 'error' : undefined"
        />
        <span v-if="capabilities">{{ t('agent.replyTools.limit', { max: capabilities[key] }) }}</span>
      </div>
    </div>
    <p>{{ label('limitsHint') }}</p>
    <p v-if="errorMessage" role="alert"><NText type="error">{{ errorMessage }}</NText></p>
  </section>
</template>

<script setup>
import { computed } from 'vue'
import { NInputNumber, NSwitch, NText } from 'naive-ui'
import { useI18n } from 'vue-i18n'
import { TOOL_KEYS, LIMIT_KEYS } from '@/utils/agentReplyTools'

const draft = defineModel({ type: Object, required: true })
const props = defineProps({
  circle: Boolean,
  agent: Object,
  capabilities: Object,
  access: { type: String, required: true },
  errorField: String,
  errorMessage: String
})
const { t } = useI18n()
const label = key => t('agent.replyTools.' + key)
const readonly = computed(() => props.access !== 'editable')

// 实际可用性仅作提示，绝不拿它覆盖保存的开关。
const unavailable = key => draft.value[key] && props.agent?.auto_config?.reply_tools?.[key] &&
  ((props.agent.effective_reply_tools?.[key] === false && (key !== 'web_search' ||
    draft.value.web_daily_quota === props.agent.auto_config.reply_tools.web_daily_quota)) ||
    (props.capabilities && (!props.capabilities.enabled || props.capabilities.tools[key] !== 'available')))
</script>

<style scoped>
.reply-tools {
  font-size: 13px;
  color: var(--text-secondary);
  padding-bottom: 12px;
}

.reply-tools strong {
  color: var(--text-primary);
  font-weight: 500;
  font-size: 14px;
}

.tool-notices, .tool-status {
  color: var(--theme-color);
}

.tool-status {
  display: inline-block;
  margin-inline-start: 8px;
}

.tool-row, .scope {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 12px 0;
  border-bottom: 1px solid var(--glass-border);
}

.scope {
  flex-wrap: wrap;
  justify-content: flex-start;
}

.scope input {
  accent-color: var(--theme-color);
  vertical-align: middle;
}

.tool-limits {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(145px, 100%), 1fr));
  gap: 12px;
  margin: 12px 0;
}

.tool-limits > div {
  display: grid;
  grid-template-rows: 1fr auto auto;
  gap: 4px;
  min-width: 0;
}
</style>
