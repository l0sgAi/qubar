import request from '@/utils/request'

export const searchUnified = (data, expectedSession) => request.post('/search/unified', data, { expectedSession })

// 公开能力探测不携带搜索词。只有用户主动选择时才调用改写。
export const smartStatus = () => request.get('/search/smart/status')
export const rewriteSearch = (data, expectedSession) =>
  request.post('/search/smart/rewrite', data, { expectedSession, timeout: 3000 })
