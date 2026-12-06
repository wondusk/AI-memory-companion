// Package version 保存版本号；发布构建用 -ldflags -X 覆盖。
package version

// Version 是应用版本，默认值与 wails.json 的 info.productVersion 保持一致。
var Version = "0.3.0"
