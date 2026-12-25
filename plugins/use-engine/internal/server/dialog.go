package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sync"
)

// errDialogBusy 表示已经有一个系统选择窗口在等用户操作。
var errDialogBusy = errors.New("已经有一个选择窗口在等操作，先关掉它再点一次")

// 进程退出时用它把还开着的选择器一起收掉，否则 powershell 会变成孤儿进程继续挂着。
var (
	dialogCtxMu  sync.Mutex
	dialogCancel context.CancelFunc
)

// CancelDialogs 结束当前开着的目录选择器，服务退出时调用。
func CancelDialogs() {
	dialogCtxMu.Lock()
	cancel := dialogCancel
	dialogCtxMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// handlePickFolder 弹出系统的目录选择器，把用户选中的绝对路径回给页面。
// 浏览器自身拿不到绝对路径，所以这一步只能由本机的服务进程来做。
func (s *Server) handlePickFolder(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Title   string `json:"title"`
		Initial string `json:"initial"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON："+err.Error())
		return
	}
	path, err := pickFolder(body.Title, body.Initial)
	if err != nil {
		if errors.Is(err, errDialogBusy) {
			writeErr(w, http.StatusConflict, "已经有一个选择窗口在等操作，先处理它")
			return
		}
		writeErr(w, http.StatusInternalServerError, "打开目录选择器失败："+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"path": path})
}
