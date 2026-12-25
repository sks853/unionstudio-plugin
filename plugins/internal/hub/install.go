package hub

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// 插件包的大小上限。模型社区插件是几十 MB 量级的可执行文件，
// 给到 512 MB 已经很宽；没有上限的 zip 解压等于把磁盘交给陌生包处置。
const (
	maxPackFiles     = 2000
	maxPackBytes     = 512 << 20
	maxManifestBytes = 1 << 20
)

// InstallZip 把插件包解压到 root/<id>，返回清单与安装目录。
//
// 先解到同一盘上的临时目录，全部成功再换名覆盖旧版本：装到一半失败
// 不会留下一个残缺插件，升级失败也不会把能用的旧版本弄丢。
func InstallZip(zipPath, root string) (Manifest, string, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return Manifest{}, "", fmt.Errorf("不是合法的 zip 包：%v", err)
	}
	defer zr.Close()
	if len(zr.File) == 0 {
		return Manifest{}, "", fmt.Errorf("空包")
	}
	if len(zr.File) > maxPackFiles {
		return Manifest{}, "", fmt.Errorf("包内文件太多（上限 %d 个）", maxPackFiles)
	}

	manEntry := findManifest(zr.File)
	if manEntry == nil {
		return Manifest{}, "", fmt.Errorf("包里没有 %s", ManifestName)
	}
	m, err := readZipManifest(manEntry)
	if err != nil {
		return Manifest{}, "", err
	}
	prefix := path.Dir(manEntry.Name)
	if prefix == "." {
		prefix = ""
	} else {
		prefix += "/"
	}

	if err := os.MkdirAll(root, 0o755); err != nil {
		return m, "", fmt.Errorf("无法创建插件目录：%v", err)
	}
	tmp, err := os.MkdirTemp(root, ".install-")
	if err != nil {
		return m, "", fmt.Errorf("无法创建临时目录：%v", err)
	}
	defer os.RemoveAll(tmp)

	var total int64
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		name := f.Name
		if prefix != "" {
			// 只解清单所在目录里的内容：包外面夹带的说明书、密钥不该被铺进来。
			if !strings.HasPrefix(name, prefix) {
				continue
			}
			name = strings.TrimPrefix(name, prefix)
		}
		name = path.Clean(name)
		if name == "." || path.IsAbs(name) || name == ".." || strings.HasPrefix(name, "../") || strings.Contains(name, "/../") {
			continue
		}
		total += int64(f.UncompressedSize64)
		if total > maxPackBytes {
			return m, "", fmt.Errorf("解压后超过 %d MB，拒绝安装", maxPackBytes>>20)
		}
		dest := filepath.Join(tmp, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return m, "", err
		}
		if err := extractOne(f, dest); err != nil {
			return m, "", fmt.Errorf("解压 %s 失败：%v", name, err)
		}
	}

	// 容器没有可执行文件：entry 留空的包不检查这一项，只校验清单。
	if m.Entry != "" {
		entry := filepath.Join(tmp, filepath.FromSlash(m.Entry))
		if st, err := os.Stat(entry); err != nil || st.IsDir() {
			return m, "", fmt.Errorf("包里没有 entry 指向的文件：%s", m.Entry)
		}
	}

	dest := filepath.Join(root, m.ID)
	if _, err := os.Stat(dest); err == nil {
		old := fmt.Sprintf("%s.old-%d", dest, time.Now().UnixNano())
		if err := os.Rename(dest, old); err != nil {
			return m, "", fmt.Errorf("旧版本占着目录换不掉（插件进程还在跑？）：%v", err)
		}
		defer os.RemoveAll(old)
	}
	if err := os.Rename(tmp, dest); err != nil {
		return m, "", fmt.Errorf("安装到 %s 失败：%v", dest, err)
	}
	return m, dest, nil
}

// findManifest 找层级最浅的 plugin.json：
// 既能装「plugin.json 在根目录」的包，也能装「解压后自带一层目录」的包。
func findManifest(files []*zip.File) *zip.File {
	var best *zip.File
	bestDepth := 1 << 30
	for _, f := range files {
		if f.FileInfo().IsDir() || path.Base(f.Name) != ManifestName {
			continue
		}
		d := strings.Count(strings.Trim(f.Name, "/"), "/")
		if d < bestDepth {
			best, bestDepth = f, d
		}
	}
	return best
}

func readZipManifest(f *zip.File) (Manifest, error) {
	var m Manifest
	rc, err := f.Open()
	if err != nil {
		return m, fmt.Errorf("读取 %s 失败：%v", ManifestName, err)
	}
	defer rc.Close()
	b, err := io.ReadAll(io.LimitReader(rc, maxManifestBytes))
	if err != nil {
		return m, fmt.Errorf("读取 %s 失败：%v", ManifestName, err)
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return m, fmt.Errorf("%s 不是合法 JSON：%v", ManifestName, err)
	}
	m.normalize()
	if err := m.Validate(); err != nil {
		return m, fmt.Errorf("%s 有问题：%v", ManifestName, err)
	}
	return m, nil
}

func extractOne(f *zip.File, dest string) error {
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, rc); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
