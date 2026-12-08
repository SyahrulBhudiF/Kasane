package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
)

const maxLogBytes = 2 << 20

type eventLog struct {
	mu   sync.Mutex
	path string
}

func newEventLog(path string) *eventLog { return &eventLog{path: path} }

func (l *eventLog) Path() string { return l.path }

func (l *eventLog) Write(level, message string) {
	if l == nil || l.path == "" {
		return
	}
	message = strings.TrimSpace(safeLogText(message))
	if message == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	dir := filepath.Dir(l.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	if info, err := os.Stat(l.path); err == nil && info.Size() > maxLogBytes {
		_ = os.Remove(l.path + ".1")
		_ = os.Rename(l.path, l.path+".1")
	}
	file, err := os.OpenFile(l.path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer file.Close()
	_, _ = fmt.Fprintf(file, "%s %-5s %s\n", time.Now().UTC().Format(time.RFC3339), level, message)
}

func (l *eventLog) Read() ([]byte, error) {
	if l == nil || l.path == "" {
		return nil, errors.New("log is unavailable")
	}
	data, err := os.ReadFile(l.path)
	if errors.Is(err, fs.ErrNotExist) {
		return []byte("No log entries yet.\n"), nil
	}
	if err != nil {
		return nil, err
	}
	if len(data) > maxLogBytes {
		data = data[len(data)-maxLogBytes:]
	}
	return data, nil
}

func safeLogText(text string) string {
	var out strings.Builder
	out.Grow(len(text))
	for i := 0; i < len(text); {
		if strings.HasPrefix(text[i:], "http://") || strings.HasPrefix(text[i:], "https://") {
			j := i
			for j < len(text) && !logSpace(text[j]) {
				j++
			}
			out.WriteString("[url]")
			i = j
			continue
		}
		if strings.HasPrefix(text[i:], "ya29.") || strings.HasPrefix(text[i:], "1//") {
			j := i
			for j < len(text) && !logSpace(text[j]) {
				j++
			}
			out.WriteString("[redacted]")
			i = j
			continue
		}
		if i == 0 || logSpace(text[i-1]) {
			j := i
			for j < len(text) && !logSpace(text[j]) {
				j++
			}
			word := text[i:j]
			if logToken(word) {
				out.WriteString("[redacted]")
			} else {
				out.WriteString(word)
			}
			i = j
			continue
		}
		out.WriteByte(text[i])
		i++
	}
	text = out.String()
	if len(text) > 1200 {
		text = text[:1200] + "…"
	}
	return text
}

func logSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}

func logToken(word string) bool {
	if strings.HasPrefix(word, "ya29.") || strings.HasPrefix(word, "1//") {
		return true
	}
	if len(word) < 40 {
		return false
	}
	for i := 0; i < len(word); i++ {
		c := word[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			c == '.' || c == '_' || c == '~' || c == '-') {
			return false
		}
	}
	return true
}

func (a *app) logInfo(text string) {
	if a.events != nil {
		a.events.Write("info", text)
	}
}

func (a *app) logError(where string, err error) {
	if a.events != nil && err != nil {
		a.events.Write("error", where+": "+err.Error())
	}
}

func (a *app) logErrorText(where, text string) {
	if a.events != nil && text != "" {
		a.events.Write("error", where+": "+text)
	}
}

func (a *app) downloadLog() {
	if a.events == nil {
		a.logErr = "Log is unavailable in this build."
		return
	}
	data, err := a.events.Read()
	if err != nil {
		a.logErr = "Couldn’t read the log file."
		return
	}
	home, _ := os.UserHomeDir()
	if home == "" {
		home = "."
	}
	defaultPath := filepath.Join(home, "kasane-"+time.Now().Format("20060102-150405")+".log")
	go func() {
		destination, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent: a.win, Title: "Save Kasane log", DefaultPath: defaultPath, ButtonLabel: "Save log",
		})
		if err != nil {
			a.publish(func() { a.logErr = "Couldn’t open the save dialog." })
			return
		}
		if destination == "" {
			return
		}
		if err := os.WriteFile(destination, data, 0o600); err != nil {
			a.publish(func() { a.logErr = "Couldn’t save the log file." })
			return
		}
		a.publish(func() {
			a.logErr = ""
			a.logNotice = "Log saved: " + filepath.Base(destination)
		})
	}()
}
