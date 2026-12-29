package ui

import (
	"fmt"

	"github.com/weilence/mailvell/internal/storage"
)

func (v *View) listStats() string {
	sv := v.state.Search.Get()
	if sv == nil {
		return ""
	}
	if sv.Remote {
		if sv.Loading {
			return "正在搜索 Gmail…"
		}
		if sv.Problem != "" {
			return "在线搜索失败 · " + sv.Problem
		}
		if sv.Truncated {
			return fmt.Sprintf("Gmail 搜索 · 显示前 %d 封", len(sv.Items))
		}
		return fmt.Sprintf("Gmail 搜索 · 找到 %d 封", len(sv.Items))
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
		return fmt.Sprintf("找到 %d 封，显示最新 %d 封（已截断，最多显示 %d 封） · 当前文件夹已缓存 %d 封", sv.Total, len(sv.Items), storage.SearchLimit, sv.Cached)
	}
	if sv.Total == 0 {
		return fmt.Sprintf("没有找到匹配项 · 已搜索当前文件夹已缓存的 %d 封邮件", sv.Cached)
	}
	return fmt.Sprintf("找到 %d 封 · 搜索范围：当前文件夹已缓存的 %d 封邮件", sv.Total, sv.Cached)
}

func (v *View) listEmptyText() string {
	if v.state.Restoring.Get() {
		return "正在加载本地邮件…"
	}
	b := v.state.Box.Get()
	if b.Account.ID == "" {
		return "尚未添加邮箱"
	}
	if sv := v.state.Search.Get(); sv != nil {
		switch {
		case sv.Remote && sv.Loading:
			return "正在搜索 Gmail…"
		case sv.Remote && sv.Problem != "":
			return "请稍后重试"
		case sv.Remote && sv.Total == 0:
			return "没有匹配的邮件"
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
	if v.state.LocalFolderLoading.Get() {
		return ""
	}
	if v.state.StatusKind.Get() == StatusSyncFailed {
		return "未能加载邮件"
	}
	return "当前文件夹为空"
}

func (v *View) listEmptyHint() string {
	sv := v.state.Search.Get()
	if sv == nil || sv.Remote || sv.Loading || sv.Total > 0 {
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
