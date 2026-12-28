package main

import (
	"github.com/weilence/mailvell/internal/app"
	"github.com/weilence/mailvell/internal/mailhtml"
)

func main() {
	app.Run()
	mailhtml.ExitAfterRun()
}
