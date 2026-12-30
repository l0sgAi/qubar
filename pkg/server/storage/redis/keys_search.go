package redis

import "github.com/google/uuid"

// SearchWindowPrefix 综合搜索排序窗口，String，TTL 10 分钟，版本变更隔离旧游标。
const SearchWindowPrefix = "search:window:v1:"

func GetSearchWindowKey(id uuid.UUID) string { return SearchWindowPrefix + id.String() }
