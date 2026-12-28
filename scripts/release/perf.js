// 仅供无外网的隔离网络。固定负载不接受 URL、凭据或外部脚本。
import http from 'k6/http'
import { sleep } from 'k6'
import { Trend, Rate } from 'k6/metrics'
const latency = new Trend('probe_latency', true)
const errors = new Rate('probe_errors')
export const options = {
  scenarios: { reads: { executor: 'constant-arrival-rate', rate: +__ENV.RATE,
    timeUnit: '1s', duration: __ENV.SECONDS + 's', preAllocatedVUs: 32, maxVUs: 32 } },
  summaryTrendStats: ['p(50)', 'p(95)', 'p(99)', 'count']
}
export default function () {
  const start = Date.now()
  const r = http.get('http://127.0.0.1:8888/category/get', { redirects: 0, timeout: '3s' })
  if (__ENV.INJECT === '1') sleep(0.06)
  latency.add(Date.now() - start)
  errors.add(r.status !== 200 || r.json('code') !== 200 || !Array.isArray(r.json('data')))
}
export function handleSummary(data) {
  const d = data.metrics.probe_latency.values
  return {stdout: JSON.stringify({samples:d.count,p50_ms:d['p(50)'],p95_ms:d['p(95)'],p99_ms:d['p(99)'],
    error_rate:data.metrics.probe_errors.values.rate,rps:data.metrics.http_reqs.values.rate,
    dropped:data.metrics.dropped_iterations?.values?.count || 0})}
}
