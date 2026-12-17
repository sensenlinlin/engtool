package session

import (
	"fmt"
	"os"
	"sync"
)

// Recorder writes a session's log to disk: a readable .log with every
// entry (hex and ASCII) and a .rx file with exactly the bytes received.
type Recorder struct {
	mu      sync.Mutex
	logPath string
	rxPath  string
	logFile *os.File
	rxFile  *os.File
	closed  bool
}

// OpenRecorder creates basePath+".log" and basePath+".rx", truncating
// files left by an earlier run with the same base name.
func OpenRecorder(basePath string) (*Recorder, error) {
	logPath := basePath + ".log"
	rxPath := basePath + ".rx"
	lf, err := os.Create(logPath)
	if err != nil {
		return nil, fmt.Errorf("创建日志文件失败: %w", err)
	}
	rf, err := os.Create(rxPath)
	if err != nil {
		_ = lf.Close()
		return nil, fmt.Errorf("创建接收文件失败: %w", err)
	}
	return &Recorder{logPath: logPath, rxPath: rxPath, logFile: lf, rxFile: rf}, nil
}

// LogPath is the readable log file.
func (r *Recorder) LogPath() string { return r.logPath }

// RXPath is the raw received-bytes file.
func (r *Recorder) RXPath() string { return r.rxPath }

// WriteEntry appends one formatted line to the log file.
func (r *Recorder) WriteEntry(line string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.logFile == nil {
		return
	}
	_, _ = r.logFile.WriteString(line)
}

// WriteRX appends raw received bytes to the .rx file.
func (r *Recorder) WriteRX(data []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.rxFile == nil || len(data) == 0 {
		return
	}
	_, _ = r.rxFile.Write(data)
}

// Close flushes and closes both files. It is safe to call twice.
func (r *Recorder) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	r.closed = true
	if r.logFile != nil {
		_ = r.logFile.Sync()
		_ = r.logFile.Close()
	}
	if r.rxFile != nil {
		_ = r.rxFile.Sync()
		_ = r.rxFile.Close()
	}
}
