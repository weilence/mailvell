package ui

import (
	"fmt"

	"github.com/weilence/mailvell/internal/mailcache"
)

func (v *View) listStats() string {
	sv := v.state.Search.Get()
	if sv == nil {
		b := v.state.Box.Get()
		n := 0
		for _, item := range b.Items {
			if item.Cached {
				n++
			}
		}
		return fmt.Sprintf("已加载 %d 封    ·    可离线阅读 %d 封", len(b.Items), n)
	}
	if sv.Loading {
		return "正在搜索当前文件夹的已缓存邮件…"
	}
	if sv.Fallback {
		if sv.Total == 0 {
			return fmt.Sprintf("本地缓存不可用，仅搜索已加载的 %d 封摘要，没有匹配项", sv.Loaded)
		}
		return fmt.Sprintf("找到 %d 封（本地缓存不可用，仅搜索已加载的 %d 封摘要）", sv.Total, sv.Loaded)
	}
	if sv.Cached == 0 {
		return "当前文件夹没有已缓存邮件 · 仅可搜索已缓存内容"
	}
	if sv.Truncated {
		return fmt.Sprintf("找到 %d 封，显示最新 %d 封（已截断，最多显示 %d 封） · 当前文件夹已缓存 %d 封", sv.Total, len(sv.Items), mailcache.SearchLimit, sv.Cached)
	}
	if sv.Total == 0 {
		return fmt.Sprintf("没有找到匹配项 · 已搜索当前文件夹已缓存的 %d 封邮件", sv.Cached)
	}
	return fmt.Sprintf("找到 %d 封 · 搜索范围：当前文件夹已缓存的 %d 封邮件", sv.Total, sv.Cached)
}

func (v *View) listEmptyText() string {
	b := v.state.Box.Get()
	if b.Account.ID == "" {
		return "尚未添加邮箱"
	}
	if sv := v.state.Search.Get(); sv != nil {
		switch {
		case sv.Loading:
			return "正在搜索已缓存邮件…"
		case sv.Fallback && sv.Total == 0:
			if sv.Loaded == 0 {
				return "本地缓存不可用，没有已加载的摘要可搜索"
			}
			return "本地缓存不可用，已加载的摘要中没有匹配项"
		case sv.Total > 0:
			return ""
		case sv.Cached == 0:
			return "当前文件夹没有已缓存邮件"
		default:
			return "没有匹配的邮件"
		}
	}
	switch v.state.StatusKind.Get() {
	case StatusSyncing:
		return "正在同步…"
	case StatusSyncFailed:
		return "未能加载邮件"
	}
	return "当前文件夹为空"
}

func (v *View) listEmptyHint() string {
	sv := v.state.Search.Get()
	if sv == nil || sv.Loading || sv.Total > 0 {
		return ""
	}
	if sv.Fallback {
		return "本地缓存不可用，仅匹配当前已加载摘要的主题、发件人、收件人和抄送"
	}
	if sv.Cached == 0 {
		return "只能搜索已经同步并缓存的邮件"
	}
	return fmt.Sprintf("范围：当前文件夹已缓存的 %d 封邮件", sv.Cached)
}
