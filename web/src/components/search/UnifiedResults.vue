<template>
  <ol class="results">
    <li v-for="row in rows" :key="row.type + ':' + row.id">
      <SmartLink class="result" :to="'/' + row.type + '/' + row.id">
        <div class="symbol" :class="row.type">
          <img v-if="row.avatar_url" :src="row.avatar_url" alt="" loading="lazy" />
          <component v-else :is="icons[row.type]" width="22" height="22" />
        </div>
        <div class="description">
          <span class="kind" :class="row.type">{{ t(labels[row.type]) }}</span>
          <strong>{{ row.title || t('search.untitled') }}</strong>
          <p v-if="row.summary">{{ row.summary }}</p>
        </div>
        <ChevronRight class="arrow" width="18" height="18" />
      </SmartLink>
    </li>
  </ol>
</template>

<script setup>
import { useI18n } from 'vue-i18n'
import { ChevronRight, FileText, Users, User } from '@vicons/tabler'
import SmartLink from '@/components/common/SmartLink.vue'

defineProps({ rows: { type: Array, required: true } })
const { t } = useI18n()
const labels = { post: 'post.post', circle: 'circle.interestCircle', user: 'user.user' }
const icons = { post: FileText, circle: Users, user: User }
</script>

<style scoped>
.results { list-style: none; padding: 0; margin: 0; }
.result {
  display: flex;
  align-items: center;
  gap: 16px;
  padding: 18px 16px;
  margin: 10px 0;
  border: 1px solid #ffffff14;
  border-radius: 16px;
  background: #ffffff06;
  transition: background .15s, border-color .15s;
}
.result:hover, .result:focus-visible { background: #ffffff0c; border-color: #73e9ba70; }
.symbol {
  width: 44px;
  height: 44px;
  border-radius: 50%;
  flex-shrink: 0;
  display: grid;
  place-items: center;
  background: #ffffff0a;
}
.symbol img { width: 100%; height: 100%; border-radius: inherit; object-fit: cover; }
.symbol.post { border-radius: 12px; }
.description { flex: 1; overflow-wrap: anywhere; min-width: 0; }
.kind { font-size: .78rem; margin-right: 10px; }
.post { color: #77eac2; }
.circle { color: #c4adff; }
.user { color: #8ebffb; }
strong { color: #f1f4fa; font-size: 1.04rem; }
p { color: #a5aec0; margin: 6px 0 0; line-height: 1.55; display: -webkit-box; -webkit-line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden; }
.arrow { flex: none; width: 18px; height: 18px; color: #9ba8b5; }
@media (max-width: 600px) {
  .result { gap: 10px; padding: 14px 12px; }
  .symbol { width: 34px; height: 34px; }
}
</style>
