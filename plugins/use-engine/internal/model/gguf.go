package model

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// GGUF 的键值类型编号，见 gguf 规范。
const (
	tUint8   = 0
	tInt8    = 1
	tUint16  = 2
	tInt16   = 3
	tUint32  = 4
	tInt32   = 5
	tFloat32 = 6
	tBool    = 7
	tString  = 8
	tArray   = 9
	tUint64  = 10
	tInt64   = 11
	tFloat64 = 12
)

const (
	maxKVCount    = 200000
	maxStringLen  = 8 << 20
	maxArrayCount = 1 << 24
)

// Meta 是从 GGUF 头里读出来的模型元数据，只取调度和展示需要的部分。
type Meta struct {
	Path        string
	Size        int64
	Arch        string
	Name        string
	FileType    int
	Quant       string
	ContextSize int
	EmbedSize   int
	BlockCount  int
	ExpertCount int
	VocabSize   int
	Shard       int
	Shards      int
	ParseErr    string
}

var shardRe = regexp.MustCompile(`(?i)-(\d{5})-of-(\d{5})\.gguf$`)

// ParseShard 从文件名里解析分片信息，非分片文件返回 1/1。
func ParseShard(base string) (int, int) {
	m := shardRe.FindStringSubmatch(base)
	if m == nil {
		return 1, 1
	}
	cur, err1 := strconv.Atoi(m[1])
	total, err2 := strconv.Atoi(m[2])
	if err1 != nil || err2 != nil || cur < 1 || total < 1 || cur > total {
		return 1, 1
	}
	return cur, total
}

// shardName 按 llama.cpp 的命名规则生成第 i 个分片的文件名。
func shardName(base string, i, total int) string {
	if m := shardRe.FindStringSubmatch(base); m != nil {
		base = base[:len(base)-len(m[0])]
	}
	return fmt.Sprintf("%s-%05d-of-%05d.gguf", base, i, total)
}

// fileTypeName 把 general.file_type 映射成常见的量化标签。
var fileTypeName = map[int]string{
	0: "F32", 1: "F16", 2: "Q4_0", 3: "Q4_1",
	7: "Q8_0", 8: "Q5_0", 9: "Q5_1",
	10: "Q2_K", 11: "Q3_K_S", 12: "Q3_K_M", 13: "Q3_K_L",
	14: "Q4_K_S", 15: "Q4_K_M", 16: "Q5_K_S", 17: "Q5_K_M", 18: "Q6_K",
	19: "IQ2_XXS", 20: "IQ2_XS", 21: "Q2_K_S", 22: "IQ3_XS", 23: "IQ3_XXS",
	24: "IQ1_S", 25: "IQ4_NL", 26: "IQ3_S", 27: "IQ3_M", 28: "IQ2_S", 29: "IQ2_M",
	30: "IQ4_XS", 31: "IQ1_M", 32: "BF16",
}

// ParseFile 读取 GGUF 头。读不懂的种类会被跳过，不会为了元数据把整个文件读一遍。
func ParseFile(path string) (Meta, error) {
	m := Meta{Path: path, Shard: 1, Shards: 1}
	base := filepath.Base(path)
	m.Shard, m.Shards = ParseShard(base)

	st, err := os.Stat(path)
	if err != nil {
		return m, err
	}
	m.Size = st.Size()

	// 分片模型的总大小要把所有分片加起来，否则列表里只显示第一片，容易误判能不能装下。
	if m.Shards > 1 {
		total := int64(0)
		dir := filepath.Dir(path)
		for i := 1; i <= m.Shards; i++ {
			name := shardName(filepath.Base(path), i, m.Shards)
			if si, err := os.Stat(filepath.Join(dir, name)); err == nil {
				total += si.Size()
			}
		}
		if total > 0 {
			m.Size = total
		}
	}

	f, err := os.Open(path)
	if err != nil {
		return m, err
	}
	defer f.Close()

	br := bufio.NewReaderSize(f, 1<<16)
	var magic [4]byte
	if _, err := io.ReadFull(br, magic[:]); err != nil {
		m.ParseErr = "读取文件头失败"
		return m, fmt.Errorf("读取文件头失败: %w", err)
	}
	if string(magic[:]) != "GGUF" {
		m.ParseErr = "不是 GGUF 文件"
		return m, errors.New("不是 GGUF 文件")
	}
	var ver uint32
	if err := binary.Read(br, binary.LittleEndian, &ver); err != nil {
		m.ParseErr = "读取版本失败"
		return m, err
	}
	if ver < 2 || ver > 3 {
		m.ParseErr = fmt.Sprintf("不支持的 GGUF 版本 %d", ver)
		return m, errors.New(m.ParseErr)
	}
	var tensorCount, kvCount uint64
	if err := binary.Read(br, binary.LittleEndian, &tensorCount); err != nil {
		return m, err
	}
	if err := binary.Read(br, binary.LittleEndian, &kvCount); err != nil {
		return m, err
	}
	if kvCount > maxKVCount {
		m.ParseErr = "元数据条目异常"
		return m, errors.New(m.ParseErr)
	}

	strs := make(map[string]string, 32)
	nums := make(map[string]int64, 32)

	for i := uint64(0); i < kvCount; i++ {
		key, err := readString(br)
		if err != nil {
			m.ParseErr = "元数据损坏"
			return m, err
		}
		var typ uint32
		if err := binary.Read(br, binary.LittleEndian, &typ); err != nil {
			m.ParseErr = "元数据损坏"
			return m, err
		}
		if err := readValue(br, typ, key, strs, nums); err != nil {
			m.ParseErr = "元数据损坏"
			return m, err
		}
	}

	m.Arch = strs["general.architecture"]
	m.Name = strs["general.name"]
	if v, ok := nums["general.file_type"]; ok {
		m.FileType = int(v)
		m.Quant = fileTypeName[m.FileType]
	}
	if m.Arch != "" {
		p := m.Arch + "."
		if v, ok := nums[p+"context_length"]; ok {
			m.ContextSize = int(v)
		}
		if v, ok := nums[p+"embedding_length"]; ok {
			m.EmbedSize = int(v)
		}
		if v, ok := nums[p+"block_count"]; ok {
			m.BlockCount = int(v)
		}
		if v, ok := nums[p+"expert_count"]; ok {
			m.ExpertCount = int(v)
		}
		if v, ok := nums[p+"vocab_size"]; ok {
			m.VocabSize = int(v)
		}
	}
	if m.Quant == "" {
		m.Quant = quantFromName(base)
	}
	if m.Name == "" {
		m.Name = strings.TrimSuffix(base, filepath.Ext(base))
	}
	return m, nil
}

func readString(br *bufio.Reader) (string, error) {
	var n uint64
	if err := binary.Read(br, binary.LittleEndian, &n); err != nil {
		return "", err
	}
	if n > maxStringLen {
		return "", fmt.Errorf("字符串长度异常: %d", n)
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(br, buf); err != nil {
		return "", err
	}
	return string(buf), nil
}

func readValue(br *bufio.Reader, typ uint32, key string, strs map[string]string, nums map[string]int64) error {
	switch typ {
	case tString:
		s, err := readString(br)
		if err != nil {
			return err
		}
		if strings.HasSuffix(key, ".architecture") || key == "general.name" {
			strs[key] = s
		}
		return nil
	case tUint8, tInt8, tBool:
		var v uint8
		if err := binary.Read(br, binary.LittleEndian, &v); err != nil {
			return err
		}
		nums[key] = int64(v)
		return nil
	case tUint16, tInt16:
		var v uint16
		if err := binary.Read(br, binary.LittleEndian, &v); err != nil {
			return err
		}
		nums[key] = int64(v)
		return nil
	case tUint32, tInt32:
		var v uint32
		if err := binary.Read(br, binary.LittleEndian, &v); err != nil {
			return err
		}
		nums[key] = int64(v)
		return nil
	case tFloat32:
		var v uint32
		if err := binary.Read(br, binary.LittleEndian, &v); err != nil {
			return err
		}
		return nil
	case tUint64, tInt64:
		var v uint64
		if err := binary.Read(br, binary.LittleEndian, &v); err != nil {
			return err
		}
		nums[key] = int64(v)
		return nil
	case tFloat64:
		var v uint64
		if err := binary.Read(br, binary.LittleEndian, &v); err != nil {
			return err
		}
		return nil
	case tArray:
		var elem uint32
		if err := binary.Read(br, binary.LittleEndian, &elem); err != nil {
			return err
		}
		var n uint64
		if err := binary.Read(br, binary.LittleEndian, &n); err != nil {
			return err
		}
		if n > maxArrayCount {
			return fmt.Errorf("数组长度异常: %d", n)
		}
		for i := uint64(0); i < n; i++ {
			if err := skipValue(br, elem); err != nil {
				return err
			}
		}
		return nil
	default:
		return fmt.Errorf("未知的元数据类型 %d", typ)
	}
}

// skipValue 只跳不存，用于数组元素与不关心的标量。
func skipValue(br *bufio.Reader, typ uint32) error {
	switch typ {
	case tUint8, tInt8, tBool:
		_, err := br.Discard(1)
		return err
	case tUint16, tInt16:
		_, err := br.Discard(2)
		return err
	case tUint32, tInt32, tFloat32:
		_, err := br.Discard(4)
		return err
	case tUint64, tInt64, tFloat64:
		_, err := br.Discard(8)
		return err
	case tString:
		_, err := readString(br)
		return err
	case tArray:
		var elem uint32
		if err := binary.Read(br, binary.LittleEndian, &elem); err != nil {
			return err
		}
		var n uint64
		if err := binary.Read(br, binary.LittleEndian, &n); err != nil {
			return err
		}
		if n > maxArrayCount {
			return fmt.Errorf("数组长度异常: %d", n)
		}
		for i := uint64(0); i < n; i++ {
			if err := skipValue(br, elem); err != nil {
				return err
			}
		}
		return nil
	default:
		return fmt.Errorf("未知的元数据类型 %d", typ)
	}
}

var quantRe = regexp.MustCompile(`(?i)(IQ\d+_[A-Z]+|Q\d+_[A-Z0-9_]+|Q\d+_\d|BF16|F16|F32|Q8_0|Q4_0)`)
var quantNorm = strings.NewReplacer("-", "_")

// quantFromName 在缺少 general.file_type 时，从文件名兜底识别量化。
func quantFromName(base string) string {
	s := quantNorm.Replace(strings.ToUpper(base))
	if m := quantRe.FindString(s); m != "" {
		return m
	}
	return ""
}
