// Package ftpx is a compact pure-Go FTP implementation for bench work:
// a passive-mode server (PASV/EPSV) with a sandboxed root directory and a
// client covering login, directory listing, upload and download.
package ftpx

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Entry is one row of an FTP directory listing.
type Entry struct {
	Name     string
	Size     int64
	Dir      bool
	Modified time.Time
	Mode     string
}

var (
	unixLine = regexp.MustCompile(`^([\-dlbcps])([rwxstST\-]{9})[+@.]?\s+\d+\s+\S+\s+\S+\s+(\d+)\s+([A-Z][a-z]{2})\s+(\d{1,2})\s+(\d{1,2}:\d{2}|\d{4})\s+(.+)$`)
	dosLine  = regexp.MustCompile(`^(\d{2}-\d{2}-\d{2,4})\s+(\d{1,2}:\d{2}(?:AM|PM)?)\s+(<DIR>|\d+)\s+(.+)$`)
)

// ParseListing parses the text of an FTP LIST response. Unix ls -l lines
// (vsftpd, proftpd, pure-ftpd, our own server), DOS/IIS lines and MLSD
// lines are recognised; unknown lines are skipped. "." and ".." are dropped.
func ParseListing(text string) []Entry {
	var out []Entry
	for _, raw := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line := strings.TrimRight(raw, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		e, ok := parseLine(line)
		if !ok {
			continue
		}
		if e.Name == "." || e.Name == ".." || e.Name == "" {
			continue
		}
		out = append(out, e)
	}
	return out
}

func parseLine(line string) (Entry, bool) {
	// MLSD: facts separated by ';', then " name".
	if i := strings.Index(line, "; "); i > 0 && strings.Contains(strings.ToLower(line[:i]), "type=") {
		facts := strings.Split(line[:i+1], ";")
		name := strings.TrimSpace(line[i+2:])
		if name == "" {
			return Entry{}, false
		}
		e := Entry{Name: name}
		for _, f := range facts {
			kv := strings.SplitN(strings.TrimSpace(f), "=", 2)
			if len(kv) != 2 {
				continue
			}
			switch strings.ToLower(kv[0]) {
			case "type":
				e.Dir = strings.EqualFold(kv[1], "dir") || strings.HasPrefix(strings.ToLower(kv[1]), "cdir") || strings.HasPrefix(strings.ToLower(kv[1]), "pdir")
			case "size":
				e.Size, _ = strconv.ParseInt(kv[1], 10, 64)
			case "modify":
				if t, err := time.Parse("20060102150405", kv[1]); err == nil {
					e.Modified = t
				}
			}
		}
		return e, true
	}
	if m := unixLine.FindStringSubmatch(line); m != nil {
		e := Entry{
			Dir:  m[1] == "d",
			Mode: m[2],
			Name: m[7],
		}
		e.Size, _ = strconv.ParseInt(m[3], 10, 64)
		if j := strings.Index(e.Name, " -> "); j > 0 {
			e.Name = e.Name[:j]
		}
		e.Modified = parseUnixTime(m[4], m[5], m[6])
		return e, e.Name != ""
	}
	if m := dosLine.FindStringSubmatch(line); m != nil {
		e := Entry{Name: m[4], Dir: m[3] == "<DIR>"}
		if !e.Dir {
			e.Size, _ = strconv.ParseInt(m[3], 10, 64)
		}
		if t, err := time.Parse("01-02-06 03:04PM", m[1]+" "+m[2]); err == nil {
			e.Modified = t
		} else if t, err := time.Parse("01-02-06 15:04", m[1]+" "+m[2]); err == nil {
			e.Modified = t
		}
		return e, e.Name != ""
	}
	return Entry{}, false
}

func parseUnixTime(mon, day, yearOrHour string) time.Time {
	m, ok := map[string]time.Month{
		"Jan": 1, "Feb": 2, "Mar": 3, "Apr": 4, "May": 5, "Jun": 6,
		"Jul": 7, "Aug": 8, "Sep": 9, "Oct": 10, "Nov": 11, "Dec": 12,
	}[mon]
	if !ok {
		return time.Time{}
	}
	d, _ := strconv.Atoi(day)
	now := time.Now()
	if strings.Contains(yearOrHour, ":") {
		hm := strings.SplitN(yearOrHour, ":", 2)
		h, _ := strconv.Atoi(hm[0])
		mi, _ := strconv.Atoi(hm[1])
		t := time.Date(now.Year(), m, d, h, mi, 0, 0, time.Local)
		if t.After(now.Add(24 * time.Hour)) {
			t = t.AddDate(-1, 0, 0)
		}
		return t
	}
	y, _ := strconv.Atoi(yearOrHour)
	return time.Date(y, m, d, 0, 0, 0, 0, time.Local)
}

// formatListing renders entries as Unix ls -l lines, one per line.
func formatListing(entries []Entry) []byte {
	var b strings.Builder
	for _, e := range entries {
		kind := "-"
		if e.Dir {
			kind = "d"
		}
		mode := e.Mode
		if len(mode) != 9 {
			if e.Dir {
				mode = "rwxr-xr-x"
			} else {
				mode = "rw-r--r--"
			}
		}
		modified := "Jan 01 00:00"
		if !e.Modified.IsZero() {
			modified = e.Modified.Format("Jan 02 15:04")
		}
		size := e.Size
		if e.Dir {
			size = 4096
		}
		b.WriteString(kind)
		b.WriteString(mode)
		b.WriteString(" 1 ftp ftp ")
		b.WriteString(strconv.FormatInt(size, 10))
		b.WriteString(" ")
		b.WriteString(modified)
		b.WriteString(" ")
		b.WriteString(e.Name)
		b.WriteString("\r\n")
	}
	return []byte(b.String())
}
