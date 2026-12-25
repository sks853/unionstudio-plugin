// 命令 unionstudio-hub-modelscope 把魔塔社区接进 USE。
//
// 它是随引擎发布的第一个社区插件，和第三方插件走完全相同的协议：平台发一行
// JSON 请求，它把请求翻译成对 modelscope.cn 公开接口的访问，回一行 JSON。
// 这么拆的好处是「默认社区」不再享有特权——接口变了、想换实现、想临时关掉，
// 都只是换或删一个插件，不用重新发引擎。
package main

import (
	"fmt"
	"os"

	"unionstudio-plugin/plugins/use-engine/internal/hub"
)

func main() {
	src := hub.New(os.Getenv("HUB_TOKEN"))
	if err := hub.ServePlugin(src, os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}