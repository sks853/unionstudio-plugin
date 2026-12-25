package engine

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"unionstudio-plugin/plugins/use-engine/internal/pathutil"
)

// Runtime 是一个可用的推理运行时（当前只支持 llama.cpp 的 llama-server）。
type Runtime struct {
	Path    string `json:"path"`
	Name    string `json:"name"`
	Backend string `json:"backend"`
	Version string `json:"version"`
	OK      bool   `json:"ok"`
	Err     string `json:"err,omitempty"`
	Score   int    `json:"-"`
}

var versionRe = regexp.MustCompile(`(\d+\.\d+\.\d+)`)
var dirVerRe = regexp.MustCompile(`(?:^|-)(\d+\.\d+\.\d+)$`)

// dirVersion 从引擎目录名（llama.cpp-win-x86_64-nvidia-cuda13-avx2-2.86.1）
// 里取发行版本。
func dirVersion(name string) string {
	if m := dirVerRe.FindStringSubmatch(name); m != nil {
		return m[1]
	}
	return ""
}

// Authorized 判断一个 llama-server 路径是否来自用户明确授权的来源：
// 只有用户自己添加的运行时搜索目录（含其子目录）算数。
// 不去认系统 PATH、也不认「碰巧挨着 USE 的 exe」——那些都是程序自己猜的，
// 用户什么都没添加时不该冒出运行时来。
func Authorized(p string, runtimeDirs []string) bool {
	p = strings.TrimSpace(p)
	if p == "" {
		return false
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		abs = filepath.Clean(p)
	}
	for _, d := range runtimeDirs {
		if underDir(abs, d) {
			return true
		}
	}
	return false
}

func sameDir(p, dir string) bool {
	return pathutil.Equal(filepath.Dir(filepath.Clean(p)), dir)
}

// LooksLikeServer 只按文件名判断是不是 llama-server 的可执行文件。
// 接口会把传进来的路径真的当程序执行（--version），先卡一道文件名，
// 避免它变成“给个任意 exe 就运行”的通道。
func LooksLikeServer(p string) bool {
	base := strings.ToLower(filepath.Base(strings.TrimSpace(p)))
	base = strings.TrimSuffix(base, ".exe")
	return base == "llama-server"
}

func underDir(p, dir string) bool {
	return pathutil.IsUnder(p, dir)
}

// Detect 只收集用户添加的运行时搜索目录里的 llama-server，
// 外加配置里显式指定、且落在这些目录内的那一份。
// 早先还会顺手扫 USE 自身目录和系统 PATH，但那两种来源用户并没有授权过，
// 会出现「一个目录都没加，界面里却已经有一份运行时」的情况，所以删掉了。
func Detect(configured string, runtimeDirs []string) []Runtime {
	cands := make([]string, 0, 8)
	seen := map[string]bool{}
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		// 归一化后再去重：配置里手写的转义写法（双反斜杠）和扫描出来的
		// 单反斜杠写法指向同一个文件，不归一就会在列表里出现两条一样的。
		p = filepath.Clean(p)
		key := pathutil.Key(p)
		if seen[key] {
			return
		}
		seen[key] = true
		cands = append(cands, p)
	}

	// 显式配置的路径同样要能追溯到授权来源，否则一律不认。
	if configured != "" && Authorized(configured, runtimeDirs) {
		add(configured)
	}
	// 用户自己加的搜索目录：目录里可能直接躺着 llama-server.exe，也可能是
	// llama.cpp 的 builds/xxx/bin 这种多层结构，向下找几层但不无限制递归。
	for _, d := range runtimeDirs {
		scanDir(d, add)
	}

	// 逐个起 --version 是串行的，机器上装了几个 backend 就要等几轮，
	// 这里并发跑，单个 5 秒超时也不会把启动拖长。
	var (
		mu  sync.Mutex
		wg  sync.WaitGroup
		out []Runtime
		sem = make(chan struct{}, 8)
	)
	for _, p := range cands {
		if st, err := os.Stat(p); err != nil || st.IsDir() {
			if p == configured && configured != "" {
				out = append(out, Runtime{Path: p, Name: filepath.Base(filepath.Dir(p)), Err: "文件不存在"})
			}
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(p string) {
			defer wg.Done()
			defer func() { <-sem }()
			rt := Probe(p)
			mu.Lock()
			out = append(out, rt)
			mu.Unlock()
		}(p)
	}
	wg.Wait()
	sortRuntimes(out)
	return out
}

// scanDir 在一个搜索目录里找 llama-server：目录自身可能就放着 exe，也可能是
// llama.cpp 的 builds\xxx\bin 这种多层结构，所以向下找三层；单个目录最多收 32 个，
// 避免有人把 C:\ 加进来导致整盘遍历。
func scanDir(root string, add func(string)) {
	root = filepath.Clean(strings.TrimSpace(root))
	if root == "" || root == "." {
		return
	}
	if st, err := os.Stat(root); err != nil || !st.IsDir() {
		return
	}
	exe := "llama-server.exe"
	if runtime.GOOS != "windows" {
		exe = "llama-server"
	}
	count := 0
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		if depth < 0 || count >= 32 {
			return
		}
		if st, err := os.Stat(filepath.Join(dir, exe)); err == nil && !st.IsDir() {
			add(filepath.Join(dir, exe))
			count++
		}
		ents, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range ents {
			if e.IsDir() {
				walk(filepath.Join(dir, e.Name()), depth-1)
			}
		}
	}
	walk(root, 3)
}

// minorOf 取版本号的次版本位，让新引擎在同后端里优先。
func minorOf(version string) int {
	parts := strings.Split(version, ".")
	if len(parts) < 2 {
		return 0
	}
	minor, err := strconv.Atoi(parts[1])
	if err != nil {
		return 0
	}
	return minor
}

func sortRuntimes(list []Runtime) {
	sort.SliceStable(list, func(i, j int) bool { return list[i].Score > list[j].Score })
}

// Probe 用 --version 验证一个可执行文件能不能用，并读出引擎版本。
func Probe(path string) Runtime {
	rt := Runtime{Path: path, Name: filepath.Base(filepath.Dir(path))}
	rt.Backend, rt.Score = classify(filepath.Dir(path))

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--version")
	cmd.SysProcAttr = hideWindow()
	cmd.Dir = filepath.Dir(path)
	out, err := cmd.CombinedOutput()
	text := string(out)
	// 引擎目录名通常带发行版本（2.86.1），比 --version 里的内部版本更有意义。
	if v := dirVersion(filepath.Base(filepath.Dir(path))); v != "" {
		rt.Version = v
	} else if v := versionRe.FindString(text); v != "" {
		rt.Version = v
	}
	if v := minorOf(rt.Version); v > 0 {
		rt.Score += v
	}
	// 不能只看“目录名里有版本号”就判定可用：本机实测 cuda12 那个 backend
	// 缺 DLL，进程直接以 0xC0000135 退出、没有任何输出，但目录名照样带 2.86.1。
	if err != nil && !strings.Contains(strings.ToLower(text), "version") {
		rt.Err = "无法执行: " + strings.TrimSpace(text)
		if rt.Err == "无法执行: " {
			rt.Err = err.Error()
		}
		return rt
	}
	rt.OK = true
	return rt
}

// classify 按目录名判断后端类型并给一个基础优先级分数。
func classify(dir string) (string, int) {
	d := strings.ToLower(dir)
	switch {
	case strings.Contains(d, "cuda13"):
		return "cuda13", 130
	case strings.Contains(d, "cuda12"):
		return "cuda12", 125
	case strings.Contains(d, "cuda"):
		return "cuda", 115
	case strings.Contains(d, "vulkan"):
		return "vulkan", 100
	case strings.Contains(d, "rocm"):
		return "rocm", 95
	case strings.Contains(d, "metal"):
		return "metal", 90
	default:
		return "cpu", 60
	}
}

// Pick 在列表里找配置指定的运行时；找不到或不可用就返回 false。
func Pick(list []Runtime, configured string) (Runtime, bool) {
	if configured == "" {
		return Runtime{}, false
	}
	for _, r := range list {
		if r.OK && samePath(r.Path, configured) {
			return r, true
		}
	}
	return Runtime{}, false
}

// Best 返回排序后第一个可用运行时。
func Best(list []Runtime) (Runtime, bool) {
	for _, r := range list {
		if r.OK {
			return r, true
		}
	}
	return Runtime{}, false
}
