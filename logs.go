package main

// 日志查看：把桌面端和网关的日志尾巴读到界面里。
//
// 真软件不该让用户去翻 %LOCALAPPDATA%。
// 只读最后 N 行，且限制总字节，避免把几十兆日志塞进内存。
//
// 两条日志：
//   desktop.log  主管动作、启动、异常（我们自己的）
//   gateway.log  rc1 网关的 stdout/stderr（她的）

import (
	"os"
	"path/filepath"
	"strings"
)

const (
	maxLogLines = 400
	maxLogBytes = 256 * 1024
)

type LogView struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	Lines int    `json:"lines"`
	Text  string `json:"text"`
	Error string `json:"error"`
}

func readLogTail(path, name string, want int) LogView {
	v := LogView{Name: name, Path: path}

	f, err := os.Open(path)
	if err != nil {
		v.Error = "还没有这个日志"
		return v
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil {
		v.Error = shortErr(err)
		return v
	}

	size := st.Size()
	readFrom := int64(0)
	if size > maxLogBytes {
		readFrom = size - maxLogBytes
	}
	if _, err := f.Seek(readFrom, 0); err != nil {
		v.Error = shortErr(err)
		return v
	}

	buf := make([]byte, size-readFrom)
	n, _ := f.Read(buf)
	text := string(buf[:n])

	// 从大块读时可能从半行开始，丢掉第一段残行
	if readFrom > 0 {
		if i := strings.IndexByte(text, '\n'); i >= 0 {
			text = text[i+1:]
		}
	}

	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if want <= 0 || want > maxLogLines {
		want = 200
	}
	if len(lines) > want {
		lines = lines[len(lines)-want:]
	}
	v.Lines = len(lines)
	v.Text = strings.Join(lines, "\n")
	return v
}

func (c Config) ReadLog(name string, want int) LogView {
	dir := appDataDir()
	switch name {
	case "gateway":
		return readLogTail(filepath.Join(dir, "gateway.log"), "gateway", want)
	case "day":
		if c.DayRoot != "" {
			return readLogTail(c.Paths().unc(c.DayRoot+"/logs/nyairo-day.log"), "day", want)
		}
		return LogView{Name: "day", Error: "还没有这个日志"}
	default:
		return readLogTail(filepath.Join(dir, "desktop.log"), "desktop", want)
	}
}
