package main

import (
	"github.com/egoist/mygo"
	_ "github.com/egoist/mygo/locales/zh-Hans"
	"github.com/weilence/mailvell/internal/app"
	"github.com/weilence/mailvell/internal/mail/html"
)

func main() {
	mygo.App.SetLanguages("zh-Hans")
	app.Run()
	mailhtml.ExitAfterRun()
}
