import request from '@/utils/request'

const url = '/admin/smart-search'

export const readSettings = expectedSession => request({ url, method: 'get', expectedSession })
export const saveSettings = (data, expectedSession) => request({ url, method: 'put', data, expectedSession })
export const testSettings = (data, expectedSession) => request({
  url: url + '/test', method: 'post', data, expectedSession
})
