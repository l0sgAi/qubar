export default {
  'zh-CN': {
    title: '智能搜索',
    intro: '用户主动选择后，模型只会收到本次搜索词。普通搜索不调用模型。',
    enabled: '启用智能搜索', protocol: '协议', model: '模型名', address: 'Base URL（含版本路径）',
    stored: '已配置，留空保留', need: '请输入新密钥', clear: '清除已保存的密钥', undo: '取消清除',
    removing: '保存后将清除旧密钥并关闭智能搜索。',
    test: '测试模型', save: '保存', saved: '配置已保存。', retry: '重新加载',
    note: '测试仅发送固定示例“适合新手的索尼微单”，会占用一次调用额度。',
    error: '无法完成操作，请检查地址、模型名、密钥和管理权限后重试。',
    ok: '测试通过，已收到结构化改写。', auth: '模型认证失败，请检查密钥。',
    protocolError: '协议或输出不兼容，请检查模型名和接口协议。',
    quota: '今日调用额度不足或暂时不可用。', connection: '无法连接模型或请求超时，请稍后重试。'
  },
  'en-US': {
    title: 'Smart search',
    intro: 'Only the current query goes to the model when someone selects Smart search. Standard search never calls the model.',
    enabled: 'Enable smart search', protocol: 'Protocol', model: 'Model name', address: 'Base URL with API version',
    stored: 'Configured. Leave blank to keep it', need: 'Enter a new key', clear: 'Clear saved key', undo: 'Keep saved key',
    removing: 'Saving will remove the old key and turn off smart search.',
    test: 'Test model', save: 'Save', saved: 'Settings saved.', retry: 'Reload',
    note: 'Testing sends a fixed sample about beginner Sony cameras and uses one call.',
    error: 'Check the URL, model name, API key and your administrator access, then try again.',
    ok: 'The model returned a valid rewrite.', auth: 'Authentication failed. Check the API key.',
    protocolError: 'Incompatible protocol or output. Check the model name and protocol.',
    quota: 'The daily budget is exhausted or temporarily unavailable.', connection: 'The model is unreachable or timed out. Try again later.'
  }
}
