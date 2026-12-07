package xlog

import (
	"os"
	"strconv"
	"sync"
	"time"
)

const (
	maxLogSize = 1 << 20
	timeLayout = "2006/01/02 15:04:05 "
)

var (
	mutex   sync.Mutex
	logFile *os.File
)

func Open(path string) {
	if info, err := os.Stat(path); err == nil && info.Size() > maxLogSize {
		_ = os.Rename(path, path+".old")
	}
	logFile, _ = os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
}

func Print(parts ...any) {
	mutex.Lock()
	defer mutex.Unlock()
	if logFile == nil {
		return
	}

	line := time.Now().AppendFormat(nil, timeLayout)
	for _, part := range parts {
		switch value := part.(type) {
		case string:
			line = append(line, value...)
		case int:
			line = strconv.AppendInt(line, int64(value), 10)
		case time.Duration:
			line = append(line, value.Round(time.Millisecond).String()...)
		case error:
			line = append(line, value.Error()...)
		default:
			line = append(line, '?')
		}
	}
	line = append(line, '\n')
	_, _ = logFile.Write(line)
}
