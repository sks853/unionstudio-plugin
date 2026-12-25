package model

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"sync"
)

// 判断两份同名文件是不是同一份模型，用「大小 + 头尾各 1 MiB」的采样哈希。
//
// 为什么不做全文件哈希：模型动辄几十 GB，扫一遍目录就要把几十 GB 读一遍，
// 打开模型库会明显卡。同名文件要回答的问题只是"这是不是同一份权重的副本"，
// 大小相同、头尾内容相同就足以判定；真出现头尾一致而中间不同的两份 GGUF，
// 实际上不会发生（同一份权重复制出来要么完全相同，要么大小就不一样）。
const fpChunk = 1 << 20

var (
	fpMu    sync.RWMutex
	fpCache = map[cacheKey]string{}
)

// Fingerprint 返回文件内容指纹（16 位十六进制）。读不到文件时返回空串，
// 调用方按"无法证明相同"处理，不会把两份不同的东西合并掉。
func Fingerprint(path string, size, mtime int64) string {
	key := cacheKey{path: path, size: size, mtime: mtime}
	fpMu.RLock()
	if v, ok := fpCache[key]; ok {
		fpMu.RUnlock()
		return v
	}
	fpMu.RUnlock()

	v := fingerprint(path)
	fpMu.Lock()
	fpCache[key] = v
	fpMu.Unlock()
	return v
}

func fingerprint(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	// 用真实文件大小而不是模型总大小：分片模型的大小是所有分片之和，
	// 拿它去定位"尾部"会读到文件之外，永远算不出稳定指纹。
	var size int64
	if fi, err := f.Stat(); err == nil {
		size = fi.Size()
	}
	h := sha256.New()
	buf := make([]byte, fpChunk)
	n, err := io.ReadFull(f, buf)
	if n == 0 && err != nil {
		return ""
	}
	h.Write(buf[:n])
	if size > 2*fpChunk {
		if _, err := f.Seek(size-fpChunk, io.SeekStart); err == nil {
			if m, err := io.ReadFull(f, buf); m > 0 && (err == nil || err == io.ErrUnexpectedEOF) {
				h.Write(buf[:m])
			}
		}
	}
	fmt.Fprintf(h, "|%d", size)
	return hex.EncodeToString(h.Sum(nil))[:16]
}
