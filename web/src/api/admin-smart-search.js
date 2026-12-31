import request from '@/utils/request'

export function modelSettingsAPI(classification) {
  const url = classification ? '/admin/circle-classification' : '/admin/smart-search'
  return {
    readSettings: expectedSession => request({ url, method: 'get', expectedSession }),
    saveSettings: (data, expectedSession) => request({ url, method: 'put', data, expectedSession }),
    testSettings: (data, expectedSession) => request({
      url: url + '/test', method: 'post', data, expectedSession,
      // 分类服务端总时限为 10 秒，留出返回诊断码的时间。
      ...(classification && { timeout: 12000 })
    })
  }
}
