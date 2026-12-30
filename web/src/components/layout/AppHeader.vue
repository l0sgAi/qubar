<template>
  <div class="app-header">
    <div class="header-left">
      <SmartLink class="logo" :to="homeTarget">
        <img src="/favicon.svg" alt="logo" class="logo-icon" />
        <span class="logo-text">{{ t('common.appName') }}</span>
      </SmartLink>
    </div>

    <div class="header-center">
      <SearchBox />
    </div>

    <div class="header-right">
      <!-- 语言切换器 -->
      <LanguageSwitcher />

      <!-- 匿名态：显示「登录」按钮（发现页等公开页落地用） -->
      <NButton v-if="!isLoggedIn" size="large" type="primary" class="login-btn" @click="goLogin">
        {{ t('login.tabs.login') }}
      </NButton>

      <!-- 登录态：发帖 + 消息 + 头像下拉 -->
      <template v-else>
      <!-- 消息中心铃铛 -->
      <div class="notification-wrapper">
        <!-- 发帖按钮 -->
      <NButton
      size="large"
      quaternary
      class="notification-btn"
      @click="handleCreatePost">
            <NIcon size="20">
            <AddIcon />
            </NIcon>
        <div style="margin-left: 5px;">{{ t('post.createPost') }}</div>
      </NButton>

        <NButton
          quaternary
          circle
          size="large"
          class="notification-btn"
          @click="handleNotification"
        >
          <NIcon size="20">
            <Bell />
            </NIcon>
        </NButton>
        <NBadge :value="notificationCount" :max="99" class="notification-badge" />
      </div>

      <!-- 用户信息下拉菜单（有未读私信时头像右上角显示红点，与消息中心铃铛分开） -->
      <AppDropdown :options="userMenuOptions" @select="handleMenuSelect">
        <div class="user-info-trigger">
          <NBadge dot :show="dmUnreadCount > 0" :offset="[-4, 4]" class="avatar-unread-badge">
            <NAvatar
              round
              :size="40"
              :src="userAvatarUrl"
              class="user-avatar">
              <div v-if="userAvatarUrl===undefined || userAvatarUrl==''" >{{ username.charAt(0) }}</div>
            </NAvatar>
          </NBadge>
        </div>
      </AppDropdown>
      </template>
    </div>
  </div>
</template>

<script setup>
import { ref, computed, h, onMounted } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { NButton, NIcon, NAvatar, NBadge, useMessage } from 'naive-ui'
import { useI18n } from 'vue-i18n'
import { auth } from '@/utils/auth'
import { AddCircleOutlineFilled as AddIcon } from '@vicons/material'
import { Bell, MessageCircle } from '@vicons/tabler'
import request from '@/utils/request'
import SearchBox from '@/components/search/SearchBox.vue'
import LanguageSwitcher from '@/components/common/LanguageSwitcher.vue'
import AppDropdown from '@/components/common/AppDropdown.vue'
import SmartLink from '@/components/common/SmartLink.vue'
import { useUnreadNotice } from '@/composables/useUnreadNotice'
import { useLogout } from '@/composables/useLogout'

const router = useRouter()
const route = useRoute()
const message = useMessage()
const { t } = useI18n()

// 用户信息
const username = ref('User')
const userAvatarUrl = ref('')

// 未读数：SSE 实时推送为主、30s 轮询降级。连接与本地校正事件（notice-read/notice-read-all）
// 由 useUnreadNotice 单例统一管理（挂载即 acquire、卸载即 release），移动端 TabBar 共用同一份
const { unreadCount: notificationCount, dmUnreadCount } = useUnreadNotice({
  onAuthExpired: () => {
    // 服务端检测到登出/过期/被踢下线（token 已在 composable 内清除）
    message.warning(t('common.logout'))
    if (route.name !== 'search') router.push('/')
  }
})

// 是否登录（匿名态如发现页落地时，顶栏改显「登录」按钮）
const isLoggedIn = computed(() => auth.isAuthenticated())

// 用户头像首字母
const userInitial = computed(() => {
  return username.value ? username.value.charAt(0).toUpperCase() : 'U'
})

// 获取用户信息
const fetchUserInfo = async () => {
    const response = await request.get('/user/get')
    if (response.data) {
      const userData = response.data
      username.value = userData.username || 'User'
      userAvatarUrl.value = userData.avatar_url || ''
    }
}

// 组装url
const getAvatarUrl = (name) => {
  return 'https://ui-avatars.com/api/?name='+name
}

onMounted(() => {
  if (auth.isAuthenticated()) {
    // 过期由请求拦截器清理，头像失败不打断搜索。
    fetchUserInfo().catch(() => {})
  }
})

const formatUnreadBadge = (count) => (count > 99 ? '99+' : String(count))

// 用户下拉菜单选项
const userMenuOptions = computed(() => {
  const unread = dmUnreadCount.value
  return [
    {
      label: t('user.profile'),
      key: 'profile',
      icon: () => h('svg', {
        viewBox: '0 0 24 24',
        fill: 'none',
        stroke: 'currentColor',
        'stroke-width': '2',
        style: { width: '16px', height: '16px' }
      }, [
        h('path', { d: 'M20 21v-2a4 4 0 0 0-4-4H8a4 4 0 0 0-4 4v2' }),
        h('circle', { cx: '12', cy: '7', r: '4' })
      ])
    },
    {
      label: () => h('span', { class: 'user-menu-option' }, [
        h('span', null, t('message.entry')),
        unread > 0 ? h('span', { class: 'user-menu-badge' }, formatUnreadBadge(unread)) : null
      ]),
      key: 'messages',
      icon: () => h(NIcon, { size: 16 }, { default: () => h(MessageCircle) })
    },
    {
      type: 'divider',
      key: 'd1'
    },
    {
      label: t('common.logout'),
      key: 'logout',
      icon: () => h('svg', {
        viewBox: '0 0 24 24',
        fill: 'none',
        stroke: 'currentColor',
        'stroke-width': '2',
        style: { width: '16px', height: '16px' }
      }, [
        h('path', { d: 'M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4' }),
        h('polyline', { points: '16 17 21 12 16 7' }),
        h('line', { x1: '21', y1: '12', x2: '9', y2: '12' })
      ])
    }
  ]
})

// 处理菜单选择
const handleMenuSelect = (key) => {
  switch (key) {
    case 'profile':
      handleProfile()
      break
    case 'messages':
      handleMessages()
      break
    case 'logout':
      handleLogout()
      break
  }
}

// 个人中心
const handleProfile = () => {
  router.push('/profile')
}

// 退出登录（确认 + 断开未读推送 + 清 token，逻辑见 useLogout，与移动端「我的」页共用）
const { confirmLogout: handleLogout } = useLogout()

// 发帖
const handleCreatePost = () => {
  router.push('/create-post')
}

// 消息中心
const handleNotification = () => {
  router.push('/notifications')
}

// 私信会话列表
const handleMessages = () => {
  router.push('/messages')
}

// 返回主页（匿名态回到发现页，避免被 /home 的登录守卫弹走）。
// AppHeader 随视图挂载，登录跳转后重新求值，普通常量即可拿到最新登录态
const homeTarget = auth.isAuthenticated() ? '/home' : '/discover'

// 匿名态点击「登录」
const goLogin = () => {
  router.push('/')
}

</script>

<style scoped>
.app-header {
  position: fixed;
  top: 0;
  left: 0;
  right: 0;
  height: var(--header-height);
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 0 24px;
  background: rgba(16, 16, 28, 0.8);
  backdrop-filter: blur(20px);
  -webkit-backdrop-filter: blur(20px);
  border-bottom: 1px solid rgba(255, 255, 255, 0.1);
  z-index: 1000;
  box-shadow: 0 2px 8px rgba(0, 0, 0, 0.15);
}

.header-left {
  display: flex;
  align-items: center;
}

.logo {
  display: flex;
  align-items: center;
  gap: 8px;
  cursor: pointer;
  user-select: none;
  text-decoration: none;
}

.logo-icon {
  width: 32px;
  height: 32px;
  flex-shrink: 0;
}

.logo-text {
  font-size: 1.5rem;
  font-weight: 700;
  background: rgba(96, 248, 187, 0.867);
  -webkit-background-clip: text;
  -webkit-text-fill-color: transparent;
  background-clip: text;
}

.header-center {
  flex: 1;
  display: flex;
  justify-content: center;
}

.header-right {
  display: flex;
  align-items: center;
  gap: 16px;
}

/* 匿名态「登录」按钮：覆盖下方全局透明按钮样式，给主题色 */
.login-btn {
  --n-color: rgba(102, 234, 194, 0.16) !important;
  --n-color-hover: rgba(102, 234, 194, 0.26) !important;
  --n-color-pressed: rgba(102, 234, 194, 0.34) !important;
  --n-border: 1px solid rgba(102, 234, 194, 0.5) !important;
  --n-border-hover: 1px solid rgba(102, 234, 194, 0.7) !important;
  --n-text-color: #66eac2 !important;
  --n-text-color-hover: #8af0d0 !important;
  border-radius: 20px !important;
  padding: 0 18px !important;
}

/* 消息中心 */
.notification-wrapper {
  position: relative;
  display: flex;
  align-items: center;
}

.notification-btn {
  color: rgba(255, 255, 255, 0.85);
  transition: all 0.3s ease;
}

.notification-btn:hover {
  color: #66ea92dd;
  background: rgba(102, 126, 234, 0.1) !important;
  border-radius: 32px;
}

.notification-badge {
  position: absolute;
  top: 4px;
  right: 4px;
  pointer-events: none;
}

.bell-icon {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 20px;
  height: 20px;
}

/* 用户信息 */
.user-info-trigger {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 6px 6px 6px 6px;
  border-radius: 24px;
  cursor: pointer;
  transition: all 0.3s ease;
  /* background: rgba(255, 255, 255, 0.05); */
}

.user-info-trigger:hover {
  background: rgba(255, 255, 255, 0.1);
}

.user-avatar {
  /* background: linear-gradient(135deg, #ec4899 0%, #a855f7 50%, #3b82f6 100%); */
  color: white;
  font-weight: 600;
  /* box-shadow: 0 2px 8px rgba(236, 72, 153, 0.3); */
}

.username {
  color: rgba(255, 255, 255, 0.9);
  font-size: 0.95rem;
  font-weight: 500;
  max-width: 120px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.dropdown-icon {
  display: flex;
  align-items: center;
  color: rgba(255, 255, 255, 0.6);
  width: 16px;
  height: 16px;
  transition: transform 0.3s ease;
}

.user-info-trigger:hover .dropdown-icon {
  transform: rotate(180deg);
}

/* NaiveUI 组件样式覆盖 */
:deep(.n-button) {
  --n-color: transparent !important;
  --n-color-hover: rgba(102, 126, 234, 0.1) !important;
  --n-color-pressed: rgba(102, 126, 234, 0.15) !important;
  --n-border: none !important;
}

/* 下拉菜单的暗色玻璃主题样式已移至全局 main.css：
 * NDropdown 默认 render-to-body=true，菜单被传送到 <body> 下，
 * 此处的 scoped :deep() 无法命中，写在全局才能生效。 */

:deep(.n-badge) {
  --n-color: #f56c6c !important;
}
</style>
