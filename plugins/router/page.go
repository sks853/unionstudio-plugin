package main

import _ "embed"

// pageHTML 是插件自带控制台：单页、无外部依赖，既能被内核 /plugin/router/
// 反代，也能单独用浏览器打开（数据接口是同源相对路径）。
//
//go:embed page.html
var pageHTML []byte
