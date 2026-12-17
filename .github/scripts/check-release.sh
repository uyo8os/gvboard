#!/usr/bin/env bash
set -euo pipefail

fail() {
  echo "::error::$1" >&2
  exit 1
}

[[ "$VERSION" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || fail "稳定版标签必须符合 vX.Y.Z 格式"
if [[ "$GITHUB_EVENT_NAME" == workflow_dispatch ]]; then
  [[ "$GITHUB_REF_TYPE" == branch ]] || fail "手动发布时请选择分支"
else
  [[ "$GITHUB_REF" == "refs/tags/$VERSION" ]] || fail "推送标签与版本不一致"
fi

current=$(awk '/^## / {print $2; exit}' CHANGELOG.md)
[[ "$current" == "$VERSION" ]] || fail "更新日志首个版本为 $current，与 $VERSION 不一致"
commit=$(git rev-parse HEAD)
[[ "$commit" == "$(git rev-parse "$GITHUB_SHA^{commit}")" ]] || fail "检出的提交与触发工作流的提交不一致"

# 枚举所有页面，同时检查草稿和预发布版本。查询失败时直接停止。
releases=$(gh api --paginate "repos/$GITHUB_REPOSITORY/releases?per_page=100" --jq '.[].tag_name')
if grep -Fxq "$VERSION" <<< "$releases"; then
  fail "Release $VERSION 已存在"
fi

ref="refs/tags/$VERSION"
remote_tag() {
  # 附注标签使用解引用后的提交，轻量标签直接使用 ref。
  git ls-remote origin "$ref" "$ref^{}" |
    awk -v ref="$ref" '$2 == ref {tag=$1} $2 == ref "^{}" {peeled=$1} END {print peeled ? peeled : tag}'
}

target=$(remote_tag)
if [[ -z "$target" ]]; then
  [[ "$GITHUB_EVENT_NAME" == workflow_dispatch ]] || fail "远端标签 $VERSION 已不存在"
  [[ "${1:-}" == publish ]] || exit 0
  # 只创建新引用。并发创建时由 GitHub 拒绝重复操作。
  gh api --method POST "repos/$GITHUB_REPOSITORY/git/refs" -f ref="$ref" -f sha="$commit" --silent
  target=$(remote_tag)
fi
[[ "$target" == "$commit" ]] || fail "标签 $VERSION 指向 $target，预期为 $commit，已停止发布"
