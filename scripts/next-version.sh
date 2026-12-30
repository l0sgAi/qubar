#!/usr/bin/env bash
# 无人工指定时按提交推导版本。正式发布与隔离预演统一由 release/version.py 选择来源。#143 #434
#
#   scripts/next-version.sh [REV]      # REV 默认 HEAD
#
# 输出（stdout，key=value，可直接追加到 $GITHUB_OUTPUT）：
#   prev=<上一个版本 tag，没有时为空>
#   next=<下一个版本 tag；REV 已有版本 tag 或没有新提交时为空，表示跳过>
#
# 规则：沿 REV 首父链取最近产品 tag。除 #400 一次性定版外，按其后的非合并提交升级：
#   - 标题带 `!`（feat!: / fix(x)!:）或正文有 `BREAKING CHANGE:`：0.x 阶段升 minor，1.0 起升 major；
#   - 有 feat：升 minor；
#   - 其余（fix / perf / refactor / docs / chore ...）：升 patch。
# 预发布 / 构建后缀被忽略：v0.1.0-alpha 之后有 feat → v0.2.0。
set -euo pipefail

REV="${1:-HEAD}"
log() { echo "$*" >&2; }

if [ -n "$(git tag --points-at "$REV" --list 'v[0-9]*')" ]; then
  log "$REV 已有版本 tag：$(git tag --points-at "$REV" --list 'v[0-9]*' | tr '\n' ' ')，跳过"
  echo "prev="
  echo "next="
  exit 0
fi

prev=$(git describe --first-parent --tags --abbrev=0 --match 'v[0-9]*' "$REV" 2>/dev/null || true)
if [ -n "$prev" ]; then
  base="${prev#v}"
  base="${base%%[-+]*}"
else
  base="0.0.0"
fi

if ! [[ "$base" =~ ^([0-9]+)\.([0-9]+)\.([0-9]+)$ ]]; then
  log "无法解析上一个版本号：$prev"
  exit 1
fi
major="${BASH_REMATCH[1]}"
minor="${BASH_REMATCH[2]}"
patch="${BASH_REMATCH[3]}"

subjects=$("$(dirname "$0")/product-log.sh" "$prev" "$REV" '%s')
bodies=$("$(dirname "$0")/product-log.sh" "$prev" "$REV" '%b')
if [ -z "$subjects" ]; then
  log "${prev:-（无 tag）} 之后没有新提交，跳过"
  echo "prev=$prev"
  echo "next="
  exit 0
fi

# #400 仅在产品首父链上定版。develop 无产品 tag，历史树无标记，1.x 起恢复正常推导。
# 标记必须来自合并的第二父提交，重试和指定历史 REV 都不读取当前工作树。
pin=scripts/release/policy/v1.0.0
marker=$(git ls-tree --full-tree "$REV" -- "$pin")
previous=9d16bf582d2eaf23e2a9eea854061e9ee44a26e0
read -r first second extra <<<"$(git log -1 --format=%P "$REV")"
if [[ "$major" == 0 && -n "$marker" && ( -n "$prev" || "$first" == "$previous" ) ]]; then
  if [[ "$prev" != v0.10.2 || "$first" != "$previous" || -z "$second" || -n "$extra" ||
        "$(git rev-parse "refs/tags/$prev^{commit}")" != "$previous" ]]; then
    log "v1.0.0 仅允许从已核实的 v0.10.2 合并发布，请核对上一版和首父提交"
    exit 1
  fi
  expected=$(printf 'v0.10.2 %s\n' "$previous" | git hash-object --stdin)
  if [[ "$marker" != "100644 blob $expected"$'\t'"$pin" ]]; then
    log "v1.0.0 定版标记内容或文件模式错误"
    exit 1
  fi
  if [[ "$marker" != "$(git ls-tree --full-tree "$second" -- "$pin")" ]]; then
    log "v1.0.0 定版标记与受审提交不符"
    exit 1
  fi
  if git show-ref --verify --quiet refs/tags/v1.0.0; then
    log "v1.0.0 已指向其他提交，停止发布"
    exit 1
  fi
  log "$prev → v1.0.0（#400 定版）"
  echo "prev=$prev"
  echo "next=v1.0.0"
  exit 0
fi

if grep -qE '^[a-z]+(\([^)]*\))?!:' <<<"$subjects" || grep -qE '^BREAKING[ -]CHANGE:' <<<"$bodies"; then
  bump="breaking"
elif grep -qE '^feat(\([^)]*\))?:' <<<"$subjects"; then
  bump="feat"
else
  bump="patch"
fi

case "$bump" in
  breaking)
    if [ "$major" = 0 ]; then
      minor=$((minor + 1)); patch=0
    else
      major=$((major + 1)); minor=0; patch=0
    fi ;;
  feat) minor=$((minor + 1)); patch=0 ;;
  patch) patch=$((patch + 1)) ;;
esac

next="v$major.$minor.$patch"
log "${prev:-（无 tag）} → ${next}（${bump}，$(wc -l <<<"$subjects" | tr -d ' ') 个提交）"
echo "prev=$prev"
echo "next=$next"
