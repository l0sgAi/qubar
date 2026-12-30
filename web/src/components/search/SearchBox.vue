<template>
  <form ref="box" class="search-wrapper" role="search" @submit.prevent="choose(selected || 'all')">
    <div class="search-box">
      <div v-if="scope" class="circle-tag">
        <img v-if="scope.avatarUrl" :src="scope.avatarUrl" class="circle-tag-avatar" alt="" />
        <span class="circle-tag-name">{{ scope.name || t('search.inCircle') }}</span>
        <button class="circle-tag-close" type="button" :aria-label="t('search.site')" @click="clearScope">×</button>
      </div>
      <button type="button" class="search-icon" :aria-label="t('common.search')" @click="choose('all')">
        <Search width="18" height="18" />
      </button>
      <input
        ref="input" v-model="draft" type="search" enterkeyhint="search" class="search-input"
        :placeholder="t('common.searchPlaceholder')" :aria-label="t('common.search')"
        autocomplete="off" @input="show" @focus="show" @keydown.esc="close"
        @keydown.down.prevent="move(1)" @keydown.up.prevent="move(-1)"
        @keydown.enter="guardComposition"
      />
    </div>
    <div v-if="open && draft.trim()" class="search-suggestions">
      <button
        v-if="available" class="suggestion-item smart-option" type="button"
        :class="{ selected: selected === 'smart' }" @mousedown.prevent @click="choose('smart')"
      >
        <Stars class="suggestion-icon" />
        <span>{{ t('search.smart') }}</span>
        <small>{{ t('search.modelHint') }}</small>
      </button>
      <a
        v-for="tab in options" :key="tab" class="suggestion-item"
        :class="{ selected: selected === tab }" :href="router.resolve(target(tab)).href"
        @mousedown.prevent @click="follow($event, tab)"
      >
        <component :is="icons[tab]" class="suggestion-icon" />
        <span class="suggestion-text">{{ t(labels[tab]) }} · {{ draft.trim() }}</span>
      </a>
    </div>
  </form>
</template>

<script setup>
import { computed, inject, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { smartStatus } from '@/api/search'
import { Stars, Search, FileText, Users, User } from '@vicons/tabler'
import { openSearch, searchTarget } from '@/utils/search'

const props = defineProps({ mobile: Boolean })
const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const circle = inject('circleSearchState', ref({}))
const clearCircle = inject('clearCircleSearch', () => {})
const box = ref(null)
const input = ref(null)
const open = ref(false)
const selected = ref('')
const available = ref(false)
let checking = false
const draft = ref('')
const scope = computed(() => {
  const id = route.name === 'search' ? route.query.circle_id : circle.value.id
  if (!id) return null
  return circle.value.id === id ? circle.value : { id }
})
const options = computed(() => scope.value ? ['post'] : ['post', 'circle', 'user'])
const labels = { post: 'common.searchPosts', circle: 'common.searchCircles', user: 'common.searchUsers' }
const icons = { post: FileText, circle: Users, user: User }
const target = tab => searchTarget(draft.value, tab, scope.value?.id)

function show() {
  if (!open.value && !checking) {
    checking = true
    smartStatus().then(({ data }) => {
      available.value = data?.available === true
    }).catch(() => {
      available.value = false
    }).finally(() => { checking = false })
  }
  open.value = true
  selected.value = ''
}
function close() {
  open.value = false
  selected.value = ''
}
function move(step) {
  if (!draft.value.trim()) return
  open.value = true
  const tabs = available.value ? ['smart', ...options.value] : options.value
  const i = tabs.indexOf(selected.value)
  selected.value = tabs[i < 0 ? (step > 0 ? 0 : tabs.length - 1) : (i + step + tabs.length) % tabs.length]
}
function guardComposition(event) {
  if (event.isComposing) event.preventDefault()
}
function follow(event, tab) {
  if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
  event.preventDefault()
  choose(tab)
}
function choose(tab) {
  if (!draft.value.trim()) return
  close()
  input.value.blur()
  if (tab === 'smart' && available.value) openSearch(router, target('all'), 'smart')
  else openSearch(router, target(tab))
}
function clearScope() {
  clearCircle()
  close()
  if (route.name === 'search') {
    if (draft.value.trim()) openSearch(router, searchTarget(draft.value, 'all'))
    else router.replace('/search')
  }
}
function outside(event) {
  if (!box.value?.contains(event.target)) close()
}
watch(() => route.fullPath, () => {
  if (route.name === 'search') draft.value = typeof route.query.q === 'string' ? route.query.q : ''
  close()
}, { immediate: true })
onMounted(() => {
  document.addEventListener('pointerdown', outside)
  document.addEventListener('focusin', outside)
  if (props.mobile && !draft.value) input.value.focus()
})
onBeforeUnmount(() => {
  document.removeEventListener('pointerdown', outside)
  document.removeEventListener('focusin', outside)
})
</script>

<style scoped>
/* 搜索包装器 */
.search-wrapper {
  position: relative;
  width: min(40dvw, 700px);
}

/* 搜索栏 */
.search-box {
  width: 100%;
  display: flex;
  align-items: center;
  background: rgba(255, 255, 255, 0.05);
  border: 1px solid rgba(255, 255, 255, 0.1);
  border-radius: 24px;
  padding: 6px 16px;
  min-height: 44px;
  transition: all 0.3s ease;
  gap: 8px;
}

.search-box:hover {
  background: rgba(255, 255, 255, 0.08);
  border-color: rgba(83, 249, 166, 0.345);
}

.search-box:focus-within {
  background: rgba(255, 255, 255, 0.1);
  border-color: rgba(83, 249, 166, 0.616);
  box-shadow: 0 0 0 3px rgba(59, 223, 125, 0.152);
}

/* 圈子标签 */
.circle-tag {
  display: flex;
  align-items: center;
  gap: 6px;
  background: rgba(131, 248, 149, 0.264);
  border: 1px solid rgba(90, 246, 160, 0.379);
  border-radius: 16px;
  padding: 4px 8px 4px 4px;
  flex-shrink: 0;
}

.circle-tag-avatar {
  width: 20px;
  height: 20px;
  border-radius: 50%;
  object-fit: cover;
  flex-shrink: 0;
}

.circle-tag-name {
  color: rgba(255, 255, 255, 0.9);
  font-size: 0.85rem;
  font-weight: 500;
  max-width: 120px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.circle-tag-close {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 22px;
  height: 22px;
  background: rgba(255, 255, 255, 0.1);
  border: none;
  border-radius: 50%;
  cursor: pointer;
  color: rgba(255, 255, 255, 0.6);
  transition: all 0.2s ease;
  padding: 0;
  flex-shrink: 0;
}

.circle-tag-close:hover {
  background: rgba(255, 255, 255, 0.2);
  color: rgba(255, 255, 255, 0.9);
}

.search-icon {
  border: 0;
  padding: 0;
  cursor: pointer;
  background: none;
  display: flex;
  align-items: center;
  justify-content: center;
  width: 18px;
  height: 18px;
  color: rgba(255, 255, 255, 0.5);
  flex-shrink: 0;
}

.search-input {
  flex: 1;
  background: transparent;
  border: none;
  outline: none;
  color: rgba(255, 255, 255, 0.9);
  font-size: 0.95rem;
  padding: 0;
  min-width: 0;
}

.search-input::placeholder {
  color: rgba(255, 255, 255, 0.4);
}

/* 搜索建议下拉菜单 */
.search-suggestions {
  position: absolute;
  top: calc(100% + 6px);
  left: 0;
  right: 0;
  background: rgba(30, 30, 46, 0.96);
  backdrop-filter: blur(20px);
  border: 1px solid rgba(255, 255, 255, 0.1);
  border-radius: 12px;
  padding: 6px;
  z-index: 1001;
  box-shadow: 0 8px 32px rgba(0, 0, 0, 0.3);
}

.suggestion-item {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 10px 14px;
  border-radius: 8px;
  cursor: pointer;
  text-decoration: none;
  transition: background 0.15s ease;
}

.suggestion-item.selected, .suggestion-item:hover {
  background: rgba(59, 223, 125, 0.1);
}

.smart-option {
  width: 100%;
  text-align: left;
  font: inherit;
  color: #81e8c3;
  background: none;
  border: none;
}
.smart-option small { color: #b1bccd; margin-left: auto; }
.suggestion-icon {
  width: 16px;
  height: 16px;
  color: rgba(59, 223, 125, 0.7);
  flex-shrink: 0;
}

.suggestion-text {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  color: rgba(255, 255, 255, 0.85);
  font-size: 0.9rem;
}

@media (max-width: 768px) {
  .search-wrapper { width: 100%; }
  .search-input { font-size: 16px; }
  .circle-tag-name { max-width: 20vw; }
  .suggestion-item { min-height: 44px; }
}
</style>
