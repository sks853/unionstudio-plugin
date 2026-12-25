package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// 这一步的验收全靠真进程：宿主通道到底通不通，只有让一个真插件真的去要文件、
// 平台真的把文件写进模型目录，才算数。所以这里编译 packaging/hub-probe，
// 起一个本地 HTTP 服务，走完 probe 动作，再核对落盘结果与日志。
//
// 探针插件不随产品发版，它唯一的用途就是这份测试。

// probeReport 是探针写回来的自检报告。字段含义见 packaging/hub-probe。
type probeReport struct {
	Config          map[string]string `json:"config"`
	Secret          string            `json:"secret"`
	LogOK           bool              `json:"log_ok"`
	ProgressOK      bool              `json:"progress_ok"`
	BadDestCode     string            `json:"bad_dest_code"`
	BadDestMessage  string            `json:"bad_dest_message"`
	UnknownCode     string            `json:"unknown_code"`
	JobID           string            `json:"job_id"`
	JobState        string            `json:"job_state"`
	JobDest         string            `json:"job_dest"`
	JobTotal        int64             `json:"job_total"`
	JobCount        int               `json:"job_count"`
	ResolveURL      string            `json:"resolve_url"`
	FirstEnqueueErr string            `json:"err"`
}

// TestHostChannelProbe 是第一步的核心验收：白名单里的每一项都真跑一遍。
func TestHostChannelProbe(t *testing.T) {
	if testing.Short() {
		t.Skip("要编译探针插件并起子进程，-short 下跳过")
	}
	payload := []byte("hello probe\n")
	fileSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "probe.txt", time.Unix(0, 0), bytes.NewReader(payload))
	}))
	defer fileSrv.Close()

	root := t.TempDir()
	reportPath := filepath.Join(t.TempDir(), "report.json")
	exe := buildProbe(t)

	spec := PluginSpec{
		ID:         "probe",
		Name:       "探针",
		Command:    exe,
		TimeoutSec: 30,
		Token:      "tok-probe-1234",
		Config: map[string]string{
			"token":        "tok-probe-1234",
			"probe_url":    fileSrv.URL + "/probe.txt",
			"probe_report": reportPath,
		},
	}
	dl := NewDownloads(1)
	dl.SetRootDir(root)
	logs := &syncBuf{}
	host := NewHost(dl, spec)
	host.SetLogger(log.New(logs, "", 0))

	src := NewPluginSource(spec)
	src.SetHost(host)

	if err := src.Probe(context.Background()); err != nil {
		t.Fatalf("describe 探测失败：%v", err)
	}
	res, err := src.CallOp(context.Background(), "probe", nil)
	if err != nil {
		t.Fatalf("探针动作失败：%v", err)
	}
	if len(res.Data) == 0 {
		t.Fatalf("探针动作没有返回 data：%s", res.Raw)
	}

	rep := readProbeReport(t, reportPath)
	if rep.FirstEnqueueErr != "" {
		t.Fatalf("探针报告里有通道错误：%s", rep.FirstEnqueueErr)
	}

	// 1. config.get 只返回本插件自己的配置：键必须一模一样，多一个键就是串了别家。
	if len(rep.Config) != len(spec.Config) {
		t.Fatalf("config.get 返回了不属于这个插件的配置：%v", rep.Config)
	}
	for k, want := range spec.Config {
		if got := rep.Config[k]; got != want {
			t.Fatalf("config.get 的 %s 是 %q，期望 %q", k, got, want)
		}
	}

	// 2. secret.get 拿到的是本插件的令牌。
	if rep.Secret != spec.Token {
		t.Fatalf("secret.get 返回 %q，期望 %q", rep.Secret, spec.Token)
	}

	// 3. log.write 进平台日志，并且令牌类字段被打码。
	if !rep.LogOK {
		t.Fatal("log.write 没有成功")
	}
	all := logs.String()
	if !strings.Contains(all, "probe-log-line") {
		t.Fatalf("日志里没有插件写的那一行：\n%s", all)
	}
	if strings.Contains(all, "secret-should-be-masked") {
		t.Fatalf("日志把令牌原样打了出来：\n%s", all)
	}
	if !strings.Contains(all, "***sked") {
		t.Fatalf("日志没有按预期打码：\n%s", all)
	}

	// 4. progress.report 有记录。
	if !rep.ProgressOK {
		t.Fatal("progress.report 没有成功")
	}
	if !strings.Contains(all, "进度 probe 1/3") {
		t.Fatalf("日志里没有进度记录：\n%s", all)
	}

	// 5. dest 越界要被拒，且错误码是 BAD_PARAMS。
	if rep.BadDestCode != CodeBadParams {
		t.Fatalf("dest 传 ../ 的返回码是 %q，期望 %q（%s）", rep.BadDestCode, CodeBadParams, rep.BadDestMessage)
	}
	// 越界的那一份绝不能真的落盘。
	if _, err := os.Stat(filepath.Join(filepath.Dir(root), "escape.txt")); err == nil {
		t.Fatal("dest 越界竟然写到了下载目录外面")
	}

	// 6. 未知 method 回 UNSUPPORTED。
	if rep.UnknownCode != CodeUnsupported {
		t.Fatalf("未知 method 的返回码是 %q，期望 %q", rep.UnknownCode, CodeUnsupported)
	}

	// 7. download.enqueue 真的把文件下到了正确位置。
	wantDest := filepath.Join(root, "a-b", "probe.txt")
	if rep.JobID == "" {
		t.Fatal("download.enqueue 没有返回任务 id")
	}
	if rep.JobState != "done" {
		t.Fatalf("任务最终状态是 %q，期望 done", rep.JobState)
	}
	if !samePath(rep.JobDest, wantDest) {
		t.Fatalf("任务落盘路径是 %q，期望 %q", rep.JobDest, wantDest)
	}
	got, err := os.ReadFile(wantDest)
	if err != nil {
		t.Fatalf("下载目录里没有文件：%v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("落盘内容不对：%q", got)
	}
	if rep.JobTotal != int64(len(payload)) {
		t.Fatalf("任务总长度是 %d，期望 %d", rep.JobTotal, len(payload))
	}
	if rep.JobCount < 1 {
		t.Fatalf("download.list 只看到 %d 条任务", rep.JobCount)
	}
	// 队列里的这份任务归属就是这个插件，界面上的下载面板才认得出它。
	if job, ok := dl.Get(rep.JobID); !ok || job.Source != spec.ID {
		t.Fatalf("任务归属不对：%+v", job)
	}
	if _, err := os.Stat(wantDest + ".part"); err == nil {
		t.Fatal("下载完了还留着 .part 文件")
	}
}

// TestHostRejectsForeignJob 确认插件查不到、取消不了别家发起的任务。
func TestHostRejectsForeignJob(t *testing.T) {
	root := t.TempDir()
	dl := NewDownloads(1)
	dl.SetRootDir(root)

	other := &fakeSource{id: "other", url: "http://127.0.0.1:1/x"}
	job, err := dl.Start(other, "a/b", "x.txt", filepath.Join(root, "a-b", "x.txt"))
	if err != nil {
		t.Fatalf("建任务失败：%v", err)
	}

	spec := PluginSpec{ID: "probe"}
	host := NewHost(dl, spec)
	host.bind(&fakeSource{id: "probe"})

	if _, herr := host.Handle(context.Background(), MethodDownloadStatus, jsonArg(t, JobIDParams{ID: job.ID})); herr == nil || herr.Code != CodeNotFound {
		t.Fatalf("查别家的任务应回 NOT_FOUND，实际 %+v", herr)
	}
	if _, herr := host.Handle(context.Background(), MethodDownloadCancel, jsonArg(t, JobIDParams{ID: job.ID})); herr == nil || herr.Code != CodeNotFound {
		t.Fatalf("取消别家的任务应回 NOT_FOUND，实际 %+v", herr)
	}
	list, herr := host.Handle(context.Background(), MethodDownloadList, nil)
	if herr != nil {
		t.Fatalf("download.list 失败：%+v", herr)
	}
	if got := list.(JobListResult).Jobs; len(got) != 0 {
		t.Fatalf("download.list 列出了别家的任务：%+v", got)
	}
}

// TestHostDestGuard 把 dest 的几种越界写法一次钉住。
func TestHostDestGuard(t *testing.T) {
	root := t.TempDir()
	dl := NewDownloads(1)
	dl.SetRootDir(root)
	host := NewHost(dl, PluginSpec{ID: "probe"})
	host.bind(&fakeSource{id: "probe"})

	cases := []struct {
		name string
		p    EnqueueParams
		code string
	}{
		{"父目录", EnqueueParams{Repo: "a/b", File: "x.gguf", Dest: "../x.gguf"}, CodeBadParams},
		{"中间穿出", EnqueueParams{Repo: "a/b", File: "x.gguf", Dest: "a/../../x.gguf"}, CodeBadParams},
		{"反斜杠穿出", EnqueueParams{Repo: "a/b", File: "x.gguf", Dest: `a\..\..\x.gguf`}, CodeBadParams},
		{"绝对路径", EnqueueParams{Repo: "a/b", File: "x.gguf", Dest: filepath.Join(root, "x.gguf")}, CodeBadParams},
		{"盘符相对", EnqueueParams{Repo: "a/b", File: "x.gguf", Dest: "C:x.gguf"}, CodeBadParams},
		{"备用数据流", EnqueueParams{Repo: "a/b", File: "x.gguf", Dest: "a-b/x.gguf:$DATA"}, CodeBadParams},
		{"空仓库", EnqueueParams{Repo: "", File: "x.gguf", Dest: "a/x.gguf"}, CodeBadParams},
		{"空文件", EnqueueParams{Repo: "a/b", File: "", Dest: "a/x.gguf"}, CodeBadParams},
	}
	for _, c := range cases {
		_, herr := host.Handle(context.Background(), MethodDownloadEnqueue, jsonArg(t, c.p))
		if herr == nil {
			t.Fatalf("%s：本该被拒，却通过了", c.name)
		}
		if herr.Code != c.code {
			t.Fatalf("%s：返回 %q，期望 %q（%s）", c.name, herr.Code, c.code, herr.Message)
		}
	}
	// 文件名里含两个点是合法的，不能被 .. 规则误伤。
	if _, herr := host.Handle(context.Background(), MethodDownloadEnqueue, jsonArg(t, EnqueueParams{
		Repo: "a/b", File: "v1..2.gguf", Dest: "a-b/v1..2.gguf",
	})); herr != nil {
		t.Fatalf("正常文件名被拒了：%+v", herr)
	}
	// 没给 dest 时按仓库名建一层子目录：a/b + x.gguf → a-b/x.gguf。
	res, herr := host.Handle(context.Background(), MethodDownloadEnqueue, jsonArg(t, EnqueueParams{
		Repo: "a/b", File: "x.gguf",
	}))
	if herr != nil {
		t.Fatalf("省略 dest 被拒了：%+v", herr)
	}
	id := res.(EnqueueResult).ID
	job, ok := dl.Get(id)
	if !ok {
		t.Fatalf("任务没有进队列：%s", id)
	}
	if want := filepath.Join(root, "a-b", "x.gguf"); !samePath(job.Dest, want) {
		t.Fatalf("默认 dest 是 %q，期望 %q", job.Dest, want)
	}
	_ = dl.Cancel(id)
}

// TestHostUnknownMethod 确认白名单之外的能力一律 UNSUPPORTED。
func TestHostUnknownMethod(t *testing.T) {
	host := NewHost(NewDownloads(1), PluginSpec{ID: "probe"})
	if _, herr := host.Handle(context.Background(), "download.drop_everything", nil); herr == nil || herr.Code != CodeUnsupported {
		t.Fatalf("未知 method 应回 UNSUPPORTED，实际 %+v", herr)
	}
}

// TestHostNotifyRateLimit 确认通知有频率上限，且拒的时候给了 retry_after。
func TestHostNotifyRateLimit(t *testing.T) {
	host := NewHost(NewDownloads(1), PluginSpec{ID: "probe"})
	host.SetLogger(log.New(&syncBuf{}, "", 0))
	params := jsonArg(t, NotifyParams{Level: "info", Text: "刷屏"})
	for i := 0; i < notifyQuota; i++ {
		if _, herr := host.Handle(context.Background(), MethodNotify, params); herr != nil {
			t.Fatalf("第 %d 条通知就被拒了：%+v", i+1, herr)
		}
	}
	_, herr := host.Handle(context.Background(), MethodNotify, params)
	if herr == nil || herr.Code != CodeRateLimited {
		t.Fatalf("超配额应回 RATE_LIMITED，实际 %+v", herr)
	}
	if herr.RetryAfter <= 0 || !herr.Retry {
		t.Fatalf("RATE_LIMITED 应带 retry 与 retry_after：%+v", herr)
	}
}

// TestPluginBlocked 确认被拦下的插件不会起进程，但原因能传到界面。
func TestPluginBlocked(t *testing.T) {
	src := NewPluginSource(PluginSpec{ID: "custom", Command: filepath.Join(t.TempDir(), "not-exist")})
	src.Block(BlockedCustomUI)
	if err := src.Probe(context.Background()); err == nil {
		t.Fatal("被拦下的插件不该能探测成功")
	}
	info := src.Info()
	if info.Enabled || !strings.Contains(info.Error, BlockedCustomUI) {
		t.Fatalf("被拦下的插件信息不对：%+v", info)
	}
}

// TestMain 兼作「老插件」的假进程：设了环境变量就只扮演插件，不跑测试。
// 用它比另外编译一个夹具更直接——测试二进制本身就是个可执行文件。
func TestMain(m *testing.M) {
	switch os.Getenv("GO_HUB_FAKE_PLUGIN") {
	case "1":
		fakeOldPlugin()
		return
	case "crash":
		// 启动就崩：平台应把 stderr 带进「异常退出」里，而不是只说「没有输出」。
		fmt.Fprintln(os.Stderr, "fake-plugin-crashed")
		os.Exit(3)
	case "hang":
		// 不读请求也不回话：用来确认超时能真的把人放出来。
		time.Sleep(10 * time.Second)
		os.Exit(0)
	}
	code := m.Run()
	// 探针二进制只是测试夹具，进程都退干净之后必须收掉；Windows 上刚执行完的
	// 文件有时还被占着，重试几次比「删不掉就算了」更符合这台机器的规矩。
	cleanupProbe()
	os.Exit(code)
}

// cleanupProbe 删掉编译出来的探针插件，删不掉就退避重试。
func cleanupProbe() {
	if probeBuildPath == "" {
		return
	}
	for i := 0; i < 5; i++ {
		err := os.Remove(probeBuildPath)
		if err == nil || os.IsNotExist(err) {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// fakeOldPlugin 模拟一个改造前的老插件：先往 stdout 打一行 JSON 日志，
// 再输出没有换行符的最终响应，然后立刻退出。
//
// 这两种写法都真实存在，平台必须照样认：日志行不能被当成结果，
// 少了末尾换行也不能被当成「没有输出」。
func fakeOldPlugin() {
	fmt.Println(`{"level":"info","msg":"starting"}`)
	fmt.Fprint(os.Stdout, `{"ok":true,"name":"老插件","capabilities":["search","files","resolve"]}`)
	os.Exit(0)
}

// TestOldPluginCompatibility 确认老插件（一行请求一行响应、没有 host 帧）行为不变。
func TestOldPluginCompatibility(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("拿不到测试可执行文件：%v", err)
	}
	src := NewPluginSource(PluginSpec{
		ID:         "old",
		Command:    exe,
		Args:       []string{"-test.run=TestNothing"},
		Env:        map[string]string{"GO_HUB_FAKE_PLUGIN": "1"},
		TimeoutSec: 20,
	})
	if err := src.Probe(context.Background()); err != nil {
		t.Fatalf("老插件探测失败：%v", err)
	}
	if !src.capable("search") || !src.capable("resolve") {
		t.Fatalf("老插件的能力没有解析出来：%+v", src.caps)
	}
}

// TestPluginCrashReportsStderr 确认插件自己崩了，用户看到的是 stderr 而不是「没有输出」。
func TestPluginCrashReportsStderr(t *testing.T) {
	src := NewPluginSource(PluginSpec{
		ID:         "crash",
		Command:    selfExe(t),
		Args:       []string{"-test.run=TestNothing"},
		Env:        map[string]string{"GO_HUB_FAKE_PLUGIN": "crash"},
		TimeoutSec: 20,
	})
	err := src.Probe(context.Background())
	if err == nil {
		t.Fatal("崩溃的插件不该探测成功")
	}
	if !strings.Contains(err.Error(), "异常退出") || !strings.Contains(err.Error(), "fake-plugin-crashed") {
		t.Fatalf("错误信息里没有带上 stderr：%v", err)
	}
}

// TestPluginTimeout 确认卡住的插件会被超时放出来，而不是把请求一直挂着。
func TestPluginTimeout(t *testing.T) {
	src := NewPluginSource(PluginSpec{
		ID:         "hang",
		Command:    selfExe(t),
		Args:       []string{"-test.run=TestNothing"},
		Env:        map[string]string{"GO_HUB_FAKE_PLUGIN": "hang"},
		TimeoutSec: 1,
	})
	start := time.Now()
	err := src.Probe(context.Background())
	if err == nil {
		t.Fatal("卡住的插件不该探测成功")
	}
	if !strings.Contains(err.Error(), "超时") {
		t.Fatalf("错误信息里没有说明超时：%v", err)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("超时控制没生效，等了 %s", took)
	}
}

// selfExe 返回测试可执行文件，用来扮演一个假插件进程。
func selfExe(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("拿不到测试可执行文件：%v", err)
	}
	return exe
}

// TestFinalResponseDetection 把「哪一行才算结果」的判据钉住。
func TestFinalResponseDetection(t *testing.T) {
	cases := []struct {
		line string
		want bool
	}{
		{`{"ok":true,"name":"x"}`, true},
		{`{"ok":false,"error":"boom"}`, true},
		{`{"error":"只有错误码的旧写法"}`, true},
		{`{"level":"info","msg":"一行 JSON 日志"}`, false},
		{`{"level":"info","error":"retry 42"}`, false},
		{`{"ts":1,"error":"上游抖动"}`, false},
		{`插件正在启动…`, false},
	}
	for _, c := range cases {
		if got := isFinalResponse(c.line); got != c.want {
			t.Fatalf("%s → %v，期望 %v", c.line, got, c.want)
		}
	}
}

// TestHostSecretLookup 确认 secret.get 认大小写不同的键、也不给撞库的机会。
func TestHostSecretLookup(t *testing.T) {
	spec := PluginSpec{
		ID:     "probe",
		Token:  "tok-fallback",
		Config: map[string]string{"Token": "tok-from-config", "region": "cn"},
	}
	host := NewHost(NewDownloads(1), spec)

	res, herr := host.Handle(context.Background(), MethodSecretGet, jsonArg(t, SecretParams{Key: "token"}))
	if herr != nil {
		t.Fatalf("大小写不同的键应当能查到：%+v", herr)
	}
	if got := res.(SecretResult).Value; got != "tok-from-config" {
		t.Fatalf("取到 %q，期望配置里那份", got)
	}
	if _, herr := host.Handle(context.Background(), MethodSecretGet, jsonArg(t, SecretParams{Key: "nonexistent"})); herr == nil || herr.Code != CodeNotFound {
		t.Fatalf("没声明过的键应回 NOT_FOUND，实际 %+v", herr)
	}
}

// TestSecretFieldNaming 钉住「哪些字段名要打码」，避免误伤普通词。
func TestSecretFieldNaming(t *testing.T) {
	secretKeys := []string{"token", "api_key", "client-secret", "Auth", "password", "accessToken"}
	for _, k := range secretKeys {
		if !isSecretName(k) {
			t.Fatalf("%s 应当按凭据打码", k)
		}
	}
	// 只是含 key 子串的普通字段不能打码，否则日志等于没写。
	for _, k := range []string{"monkey", "keyword", "repo"} {
		if isSecretName(k) {
			t.Fatalf("%s 不该被当成凭据", k)
		}
	}
}

// TestHostConfigGet 确认 config.get 只回本插件自己的配置项。
func TestHostConfigGet(t *testing.T) {
	host := NewHost(NewDownloads(1), PluginSpec{
		ID:     "probe",
		Config: map[string]string{"region": "cn", "token": "t"},
	})
	res, herr := host.Handle(context.Background(), MethodConfigGet, nil)
	if herr != nil {
		t.Fatalf("config.get 失败：%+v", herr)
	}
	got := res.(map[string]string)
	if len(got) != 2 || got["region"] != "cn" {
		t.Fatalf("config.get 返回了不属于这个插件的内容：%v", got)
	}
}

// ---- 测试辅助 ----

// syncBuf 是并发安全的日志缓冲：宿主在别的协程里写日志。
type syncBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

var probeBuildOnce sync.Once
var probeBuildPath string
var probeBuildErr error

// buildProbe 编译探针插件。整个测试进程只编一次。
func buildProbe(t *testing.T) string {
	t.Helper()
	probeBuildOnce.Do(func() {
		// 夹具在包内 testdata/hub-probe。用当前测试文件定位包目录作为构建目录，
		// 不依赖测试进程工作目录，包目录层级调整后也不会错位。
		_, thisFile, _, _ := runtime.Caller(0)
		pkgDir := filepath.Dir(thisFile)
		name := "hub-probe"
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		out := filepath.Join(os.TempDir(), "unionstudio-hub-probe-"+itoa(os.Getpid())+"-"+name)
		// 编译本身也给个上限：构建缓存被别的进程占住时，测试应当失败而不是一直挂着。
		ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "go", "build", "-o", out, "./testdata/hub-probe")
		cmd.Dir = pkgDir
		if b, err := cmd.CombinedOutput(); err != nil {
			probeBuildErr = &buildError{msg: string(b), err: err}
			return
		}
		probeBuildPath = out
	})
	if probeBuildErr != nil {
		t.Fatalf("编译探针插件失败：%v", probeBuildErr)
	}
	t.Cleanup(cleanupProbe)
	return probeBuildPath
}

type buildError struct {
	msg string
	err error
}

func (e *buildError) Error() string { return e.err.Error() + "\n" + e.msg }

func readProbeReport(t *testing.T, path string) probeReport {
	t.Helper()
	var rep probeReport
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("探针没有写出报告：%v", err)
	}
	if err := json.Unmarshal(b, &rep); err != nil {
		t.Fatalf("探针报告不是合法 JSON：%v\n%s", err, b)
	}
	return rep
}

func jsonArg(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("参数不是合法 JSON：%v", err)
	}
	return b
}

// samePath 按平台口径比较路径（Windows 不区分大小写）。
func samePath(a, b string) bool {
	return filepath.Clean(a) == filepath.Clean(b) || strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

func itoa(v int) string {
	var buf [12]byte
	i := len(buf)
	if v == 0 {
		return "0"
	}
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}

// fakeSource 是测试用的来源，只回一个固定直链。
type fakeSource struct {
	id  string
	url string
}

func (f *fakeSource) ID() string   { return f.id }
func (f *fakeSource) Name() string { return f.id }
func (f *fakeSource) Search(context.Context, string, int, int) ([]Model, int64, error) {
	return nil, 0, nil
}
func (f *fakeSource) Files(context.Context, string) ([]File, error) { return nil, nil }
func (f *fakeSource) Resolve(context.Context, string, string) (Link, error) {
	return Link{URL: f.url}, nil
}
func (f *fakeSource) Offline() bool      { return false }
func (f *fakeSource) OfflineMsg() string { return "" }
func (f *fakeSource) NoteNet(error)      {}
func (f *fakeSource) NoteOK()            {}
