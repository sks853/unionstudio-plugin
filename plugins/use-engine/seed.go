package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"unionstudio-plugin/plugins/use-engine/internal/config"
)

// seedBundledHub 把随插件包发布的 hub 容器与默认来源释放到可写数据目录。
//
// usbuild 的产物目录（插件 exe 所在目录）是只读的出厂包，而 hub 宿主按
// <US_DATA_DIR>/plugins/<id>/ 读页面、视图并拉起来源进程，因此首启需要把
// 包内 seed/plugins 复制到数据目录。只补缺失文件，不覆盖用户已安装或改过的
// 容器/来源（与旧 USE「首次解压、之后不覆盖」的语义一致）。
func seedBundledHub(exeDir, dataDir string) {
	copyMissingTree(filepath.Join(exeDir, "seed", "plugins"),
		filepath.Join(dataDir, "plugins"))
}

// registerHubSeeds 在配置里登记默认容器与默认来源；返回是否有配置变化需要落盘。
// 是否重复登记由 config 的 HubCoreSeeded / HubSeeded 一次性标志决定。
func registerHubSeeds(cfg *config.Config, cfgDir string) bool {
	changed := false
	if config.SeedContainer(cfg, cfgDir) {
		changed = true
	}
	if config.SeedDefaultPlugin(cfg, cfgDir, "unionstudio-hub-modelscope.exe") {
		changed = true
	}
	return changed
}

func copyMissingTree(src, dst string) {
	entries, err := os.ReadDir(src)
	if err != nil {
		return // 没有随包 seed（精简组装）时不影响主服务启动。
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "创建插件数据目录失败:", err)
		return
	}
	for _, e := range entries {
		s := filepath.Join(src, e.Name())
		d := filepath.Join(dst, e.Name())
		if e.IsDir() {
			copyMissingTree(s, d)
			continue
		}
		if _, err := os.Stat(d); err == nil {
			continue // 同名文件已存在：用户已安装或升级过，不覆盖。
		}
		if err := copyOneFile(s, d); err != nil {
			fmt.Fprintf(os.Stderr, "释放随包插件文件失败 %s: %v\n", e.Name(), err)
		}
	}
}

func copyOneFile(src, dst string) error {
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
