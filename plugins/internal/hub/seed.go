package hub

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// CopyMissingTree 把随插件包发布的 seed 树复制到可写数据目录。
//
// usbuild 的产物目录（插件 exe 所在目录）是只读出厂包，而 hub 宿主按
// <数据目录>/plugins/<id>/ 读页面、视图并拉起来源进程，因此首启需要把
// seed/plugins 复制到数据目录。只补缺失文件，不覆盖用户已安装或改过的
// 容器/来源（与旧 USE「首次释放、之后不覆盖」语义一致）。src 不存在
// （精简组装未带 seed）时静默返回，不影响主服务启动。
func CopyMissingTree(src, dst string) {
	entries, err := os.ReadDir(src)
	if err != nil {
		return
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "创建插件数据目录失败:", err)
		return
	}
	for _, e := range entries {
		s := filepath.Join(src, e.Name())
		d := filepath.Join(dst, e.Name())
		if e.IsDir() {
			CopyMissingTree(s, d)
			continue
		}
		if _, err := os.Stat(d); err == nil {
			continue // 同名文件已存在：用户已安装或升级过，不覆盖。
		}
		if err := copySeedFile(s, d); err != nil {
			fmt.Fprintf(os.Stderr, "释放随包插件文件失败 %s: %v\n", e.Name(), err)
		}
	}
}

func copySeedFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	mode := os.FileMode(0o644)
	if strings.HasSuffix(strings.ToLower(dst), ".exe") {
		mode = 0o755
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}
