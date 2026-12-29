package oauth

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/oauth2"
)

// Authorize binds an ephemeral IPv4 loopback port before launching the
// system browser. Neither the callback nor provider errors are logged.
func (m *Manager) Authorize(ctx context.Context, p Provider, protocol Protocol, email string, open func(string) error) (*oauth2.Token, error) {
	c, err := m.config(p, protocol)
	if err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, errors.New("无法开启本地授权回调")
	}
	defer ln.Close()
	host := ln.Addr().String()
	if p != Google {
		host = "localhost:" + strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	}
	c.RedirectURL = "http://" + host + "/"
	state, verifier := oauth2.GenerateVerifier(), oauth2.GenerateVerifier()
	result := make(chan string, 1)
	server := &http.Server{ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, ErrorLog: log.New(io.Discard, "", 0)}
	server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		q := r.URL.Query()
		if r.Method != "GET" || r.Host != host || r.URL.Path != "/" || q.Get("state") != state {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		code := q.Get("code")
		if q.Get("error") != "" {
			code = ""
		}
		io.WriteString(w, "请返回 Mailvell 查看授权结果。可以关闭此页面。")
		select {
		case result <- code:
		default:
		}
	})
	done := make(chan struct{})
	go func() { defer close(done); _ = server.Serve(ln) }()
	defer server.Close()
	opts := []oauth2.AuthCodeOption{oauth2.S256ChallengeOption(verifier), oauth2.SetAuthURLParam("login_hint", email)}
	if protocol == Graph {
		opts = append(opts, oauth2.SetAuthURLParam("prompt", "select_account"))
	}
	if p == Google {
		opts = append(opts, oauth2.AccessTypeOffline, oauth2.SetAuthURLParam("prompt", "consent"))
	}
	if err = open(c.AuthCodeURL(state, opts...)); err != nil {
		return nil, errors.New("无法打开系统浏览器")
	}
	var code string
	select {
	case code = <-result:
	case <-ctx.Done():
		return nil, errors.New("授权已取消或超时")
	case <-done:
		return nil, errors.New("本地授权回调中断")
	}
	shutdown, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = server.Shutdown(shutdown)
	if code == "" {
		return nil, errors.New("未获得邮件授权，请重试")
	}
	t, err := c.Exchange(tokenContext(ctx), code, oauth2.VerifierOption(verifier))
	if err != nil || t.RefreshToken == "" {
		return nil, errors.New("无法取得长期邮件授权，请检查应用配置和授权范围")
	}
	if scope, _ := t.Extra("scope").(string); p == Google && scope != "" && !slices.Contains(strings.Fields(scope), c.Scopes[0]) {
		return nil, errors.New("未获得所选连接方式需要的 Google 邮件权限，请重新授权")
	}
	if protocol == Graph {
		scope, _ := t.Extra("scope").(string)
		granted := map[string]bool{}
		for _, s := range strings.Fields(scope) {
			granted[strings.TrimPrefix(strings.ToLower(s), "https://graph.microsoft.com/")] = true
		}
		if !granted["mail.readwrite"] || !granted["mail.send"] || !granted["user.read"] {
			return nil, errors.New("请允许 Microsoft Graph 读取个人资料、读写邮件和发送邮件")
		}
	}
	return t, nil
}
