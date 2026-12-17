package main

import (
	"sync"
	"time"

	"atomgit.com/sensenlin91/engtool/internal/session"
)

// logRing is the in-memory log and recorder used by pages that are not a
// session (the TCP server page): a fixed ring of entries plus optional
// recording to disk, mirroring what session.Session does.
type logRing struct {
	mu       sync.Mutex
	buf      []session.Entry
	head     int
	count    int
	rev      int64
	rec      *session.Recorder
	onChange func()
}

func newLogRing(size int, onChange func()) *logRing {
	if size <= 0 {
		size = 2000
	}
	return &logRing{buf: make([]session.Entry, size), onChange: onChange}
}

func (r *logRing) add(e session.Entry) {
	r.mu.Lock()
	r.buf[r.head] = e
	r.head = (r.head + 1) % len(r.buf)
	if r.count < len(r.buf) {
		r.count++
	}
	r.rev++
	rec := r.rec
	r.mu.Unlock()
	if rec != nil {
		rec.WriteEntry(session.FormatFull(e))
		if e.Dir == "RX" && len(e.Data) > 0 {
			rec.WriteRX(e.Data)
		}
	}
	if r.onChange != nil {
		r.onChange()
	}
}

func (r *logRing) sys(msg string) {
	r.add(session.Entry{Time: time.Now(), Dir: "SYS", Message: msg})
}

func (r *logRing) err(msg string) {
	r.add(session.Entry{Time: time.Now(), Dir: "ERR", Message: msg})
}

func (r *logRing) Revision() int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.rev
}

func (r *logRing) Snapshot() []session.Entry {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]session.Entry, 0, r.count)
	start := (r.head - r.count + len(r.buf)) % len(r.buf)
	for i := 0; i < r.count; i++ {
		out = append(out, r.buf[(start+i)%len(r.buf)])
	}
	return out
}

func (r *logRing) Clear() {
	r.mu.Lock()
	r.head, r.count = 0, 0
	r.rev++
	r.mu.Unlock()
	if r.onChange != nil {
		r.onChange()
	}
}

func (r *logRing) StartRecord(base string) (string, error) {
	rec, err := session.OpenRecorder(base)
	if err != nil {
		return "", err
	}
	r.mu.Lock()
	old := r.rec
	r.rec = rec
	r.mu.Unlock()
	if old != nil {
		old.Close()
	}
	r.sys("开始存盘: " + rec.LogPath() + " , " + rec.RXPath())
	return rec.LogPath(), nil
}

func (r *logRing) StopRecord() {
	r.mu.Lock()
	rec := r.rec
	r.rec = nil
	r.mu.Unlock()
	if rec != nil {
		rec.Close()
		r.sys("已停止存盘: " + rec.LogPath())
	}
}

func (r *logRing) Recording() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.rec != nil
}

func (r *logRing) Close() {
	r.mu.Lock()
	rec := r.rec
	r.rec = nil
	r.mu.Unlock()
	if rec != nil {
		rec.Close()
	}
}
