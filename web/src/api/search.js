import request from '@/utils/request'

export const searchUnified = (data, expectedSession) => request.post('/search/unified', data, { expectedSession })
