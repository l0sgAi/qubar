<template>
  <div class="search-page">
    <AppShell v-model:offset="offset" />
    <div class="main-content" :style="contentStyle">
      <main class="search-container">
        <SearchBox v-if="mobileShell" mobile />
        <template v-if="keyword">
          <h1>{{ t('nav.searchResults') }} <span>{{ keyword }}</span></h1>
          <div v-if="active || fallback" class="smart-status">
            <template v-if="active">
              <b>{{ t('search.smart') }}</b>
              <span>{{ t('search.modelHint') }}</span>
              <details v-if="terms.length">
                <summary>{{ t('search.extensions') }}</summary>
                {{ terms.join(' · ') }}
              </details>
              <button type="button" class="regular" @click="regular">{{ t('search.regular') }}</button>
            </template>
            <span v-else>{{ t('search.fallback') }}</span>
          </div>
          <nav class="search-tabs" :aria-label="t('nav.searchResults')">
            <button v-for="tab in tabs" :key="tab" :aria-current="tab === activeTab ? 'page' : undefined"
                    @click="selectTab(tab)">{{ t(labels[tab]) }}</button>
          </nav>
          <div v-if="!signedIn" class="status">
            <NButton round @click="prompt">{{ t('search.login') }}</NButton>
          </div>
          <template v-else>
            <template v-if="rows.length">
              <UnifiedResults v-if="activeTab === 'all' || (activeTab === 'post' && active)" :rows="rows" />
              <PostList v-else-if="activeTab === 'post'" :posts="transformPostData(rows)" />
              <CircleList v-else-if="activeTab === 'circle'" :circles="rows" />
              <UserList v-else :users="rows" />
            </template>
            <div v-if="error" role="alert" class="status">
              {{ t(error) }}
              <NButton round @click="retry">{{ t('common.retry') }}</NButton>
            </div>
            <div v-else-if="loading" class="status" role="status"><NSpin size="small" /> {{ t('post.searching') }}</div>
            <p v-else-if="!rows.length" class="status">{{ t('search.empty') }}</p>
            <div v-else-if="cursor" ref="sentinel" class="status">
              <NButton round @click="load">{{ t('search.more') }}</NButton>
            </div>
          </template>
        </template>
      </main>
    </div>
  </div>
</template>

<script setup>
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { NButton, NSpin } from 'naive-ui'
import { useI18n } from 'vue-i18n'
import AppShell from '@/components/layout/AppShell.vue'
import { useAppShell } from '@/composables/useAppShell'
import { useSmartSearch } from '@/composables/useSmartSearch'
import { searchUnified } from '@/api/search'
import UnifiedResults from '@/components/search/UnifiedResults.vue'
import SearchBox from '@/components/search/SearchBox.vue'
import CircleList from '@/components/circle/CircleList.vue'
import UserList from '@/components/user/UserList.vue'
import PostList from '@/components/post/PostList.vue'
import { searchCircles } from '@/api/circle'
import { searchPosts } from '@/api/post'
import { searchUsers } from '@/api/user'
import { auth } from '@/utils/auth'
import { requireLogin } from '@/utils/guest-action'
import { openSearch, searchRevision, searchTarget, takeSearchMode } from '@/utils/search'

const route = useRoute()
const router = useRouter()
const { t } = useI18n()
const { offset, mobileShell, contentStyle } = useAppShell()
const signedIn = computed(() => auth.isAuthenticated())
const keyword = computed(() => typeof route.query.q === 'string' ? route.query.q.trim() : '')
const circleId = computed(() => route.query.circle_id)
const labels = { all: 'search.all', post: 'post.post', circle: 'circle.interestCircle', user: 'user.user' }
const tabs = computed(() => circleId.value ? ['all', 'post'] : Object.keys(labels))
const activeTab = computed(() => tabs.value.includes(route.query.tab) ? route.query.tab : tabs.value[0])
const smart = useSmartSearch()
const { active, fallback, terms } = smart
const selectTab = tab => openSearch(router, searchTarget(keyword.value, tab, circleId.value), 'tab')
function regular() {
  smart.clear()
  restart()
}
const prompt = () => requireLogin('search', router.resolve(searchTarget(keyword.value, activeTab.value, circleId.value)).fullPath)

const rows = ref([])
const cursor = ref('')
const error = ref('')
const loading = ref(false)
const sentinel = ref(null)
let revision = 0

function reset() {
  revision++
  rows.value = []
  cursor.value = ''
  error.value = ''
  loading.value = false
}

async function restart() {
  reset()
  if (route.name !== 'search' || !keyword.value) return smart.clear()
  const seq = revision
  const mode = await takeSearchMode(router)
  if (seq !== revision) return
  smart.sync(mode, keyword.value, circleId.value)
  if (!auth.isAuthenticated()) return prompt()
  load()
}

function retry() {
  // 部分结果需要重新排序。临时故障只重试失败的一页，沿用已有计划和游标。
  if (error.value === 'search.partial') return restart()
  error.value = ''
  load()
}

const categories = {
  post: [searchPosts, 'posts'], circle: [searchCircles, 'circles'], user: [searchUsers, 'data']
}

async function fetchPage(params, tab, session) {
  if (tab === 'all' || params.rewrite_id) {
    if (cursor.value) params.cursor = cursor.value
    const { data } = await searchUnified(params, session)
    return { items: data.items, cursor: data.has_more && data.cursor, partial: !!data.failed_types?.length }
  }
  const [search, key] = categories[tab]
  if (cursor.value) params.search_after = cursor.value
  const { data } = await search(params)
  return { items: data[key], cursor: data.search_after }
}

async function load() {
  if (loading.value || error.value || !keyword.value) return
  if (!auth.isAuthenticated()) return restart()
  const seq = revision
  const session = auth.getToken()
  const params = { keyword: keyword.value, size: 20 }
  if (circleId.value) params.circle_id = circleId.value
  loading.value = true
  try {
    const tab = activeTab.value
    if (active.value && (tab === 'all' || tab === 'post')) {
      const id = await smart.resolve()
      if (seq !== revision || session !== auth.getToken()) return
      if (!auth.isAuthenticated()) return restart()
      if (id) Object.assign(params, { mode: 'smart', rewrite_id: id, tab })
    }
    const page = await fetchPage(params, tab, session)
    if (seq !== revision || session !== auth.getToken()) return
    if (!auth.isAuthenticated()) return restart()
    rows.value.push(...(page.items || []))
    if (page.partial) error.value = 'search.partial'
    cursor.value = page.cursor || ''
  } catch (e) {
    if (seq !== revision || session !== auth.getToken()) return
    if (e.status === 401 || e.code === 401) {
      auth.clearToken()
      return prompt()
    }
    const status = e.status || e.code
    if (status === 403 && circleId.value) {
      reset()
      // 原圈重新核权只用普通检索。再次改写须由用户明确选择。
      smart.clear()
      error.value = 'search.scopeDenied'
    } else {
      const expired = status === 400 && (cursor.value || active.value)
      if (expired) {
        reset()
        smart.clear()
      }
      error.value = expired ? 'search.expired' : 'search.failedRetry'
    }
  } finally {
    if (seq === revision) loading.value = false
  }
}

// App 在切换账号时重新挂载业务页。立即擦除旧列表，不在原挂载上为新账号启动第二次查询。
watch(() => auth.getToken(), token => {
  smart.clear()
  reset()
  if (!token && route.name === 'search' && keyword.value) prompt()
}, { flush: 'sync' })
watch([() => route.fullPath, searchRevision], restart, { immediate: true })
watch(sentinel, (el, _, onCleanup) => {
  if (!el || !window.IntersectionObserver) return
  const observer = new IntersectionObserver(entries => {
    if (entries[0]?.isIntersecting && sentinel.value === el) load()
  }, { rootMargin: '200px' })
  observer.observe(el)
  onCleanup(() => observer.disconnect())
}, { flush: 'post' })
onBeforeUnmount(() => {
  revision++
  smart.clear()
})

const transformPostData = (apiPosts) => {
  return apiPosts.map(post => ({
    postId: post.id,
    circleId: post.circle_id || null,
    circleName: post.circle_name || t('search.unknownCircle'),
    circleAvatar: post.circle_avatar || '',
    circleColor: '#ec4899',
    userId: post.user_id || null,
    userName: post.author_name || t('user.anonymous'),
    userAvatar: post.author_avatar || '',
    userColor: '#a855f7',
    title: post.title || t('search.untitled'),
    content: post.summary || post.content || '',
    coverImage: post.first_image || '',
    images: post.images || [],
    postTime: post.create_time || '',
    viewCount: post.view_count || 0,
    likeCount: post.like_count || 0,
    commentCount: post.comment_count || 0,
    collectCount: post.collect_count || 0,
    // /post/list 只返回 share_count，不返回 is_shared（按未分享显示）
    shareCount: post.share_count ?? null
  }))
}

</script>

<style scoped>
.main-content {
  margin-top: var(--header-height);
  padding: 24px;
  min-height: calc(100vh - var(--header-height));
  transition: margin-left 0.3s ease, width 0.3s ease;
}
.search-container { max-width: 900px; margin: 0 auto; }
h1 { font-size: 1.35rem; margin: 16px 0; }
h1 span { font-weight: 400; color: #a9b2c6; margin-left: 8px; overflow-wrap: anywhere; }
.smart-status {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px 14px;
  margin-bottom: 10px;
  font-size: .88rem;
  color: #b9c1d2;
}
.smart-status b { color: #77eac2; }
.smart-status details { max-width: 100%; overflow-wrap: anywhere; }
.smart-status summary, .regular { cursor: pointer; color: #9ec7ff; }
.regular { border: 0; background: none; font: inherit; padding: 4px 0; }
.search-tabs { display: flex; border-bottom: 1px solid #ffffff18; margin-bottom: 16px; }
.search-tabs button {
  border: none;
  color: #b5bece;
  background: none;
  cursor: pointer;
  border-bottom: 2px solid transparent;
  padding: 12px 16px;
  font: inherit;
}
.search-tabs button[aria-current], .search-tabs button:hover { color: #73e9ba; border-color: currentColor; }
.status { display: flex; flex-wrap: wrap; justify-content: center; align-items: center; gap: 14px; padding: 32px 0; color: #bcc5d8; }
@media (max-width: 768px) {
  .main-content { padding: 16px; }
  h1 { font-size: 1.05rem; }
  .search-tabs button { flex: 1; padding: 12px 4px; }
}
</style>
