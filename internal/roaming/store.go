// Package roaming holds only Mailvell's discoverable password credentials.
// Local encryption keys, tokens and independent senders never enter this store.
package roaming

import "errors"

var ErrUnavailable = errors.New("当前系统或应用签名不支持凭证发现，请手动添加或导入加密配置")
var ErrMissing = errors.New("未找到已保存的凭证")
