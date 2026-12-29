package redis

// InitCollectLuaScripts 收藏与点赞共用设值脚本。
func InitCollectLuaScripts() error {
	PostCollect.initTTL()
	return mergeInteractions.Load(ctx, Client).Err()
}
