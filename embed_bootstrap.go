package main

import _ "embed"

// 随程序嵌入的安装脚本。
// 优先用 exe 旁边 dist/bootstrap.sh（方便开发者改），
// 找不到才用这份嵌入副本，保证发行后单文件也能装。
//
//go:embed assets/dist/bootstrap.sh
var bootstrapScriptEmbedded []byte

// 界面里的 logo（侧栏用）。
//
//go:embed assets/logo.png
var logoPNG []byte

// 浅色主题下用深色版标记（同一个猫脸，换配色）。
//go:embed assets/logo-dark.png
var logoDarkPNG []byte

// 横向字标（图标 + 字）。深色界面用浅色版，浅色界面用深色版。
//go:embed assets/wordmark.png
var wordmarkPNG []byte

//go:embed assets/wordmark-dark.png
var wordmarkDarkPNG []byte