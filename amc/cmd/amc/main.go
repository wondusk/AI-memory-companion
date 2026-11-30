// Command amc 是 AI 记忆增强伙伴的命令行入口。
package main

import (
	"os"

	"amc/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:]))
}
