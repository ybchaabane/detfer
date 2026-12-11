package preview

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ybchaabane/detfer/internal/process"
	"github.com/ybchaabane/detfer/internal/protocol"
)

const (
	PageSize = protocol.PreviewPageSize
	MaxBytes = 256 << 20
	Age      = time.Hour
)

var validID = regexp.MustCompile(`^[a-f0-9]{32}$`)

type Service struct {
	Root   string
	Runner process.Runner
	Now    func() time.Time
}

type saved struct {
	Preview protocol.TransferPreview `json:"preview"`
	Count   int                      `json:"count"`
}

func (s Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

type budget struct {
	mu        sync.Mutex
	remaining int64
	overflow  bool
}
type boundedWriter struct {
	target io.Writer
	budget *budget
}

func (w boundedWriter) Write(p []byte) (int, error) {
	w.budget.mu.Lock()
	defer w.budget.mu.Unlock()
	n := len(p)
	if int64(n) > w.budget.remaining {
		n = int(w.budget.remaining)
		w.budget.overflow = true
	}
	if n > 0 {
		written, err := w.target.Write(p[:n])
		if err != nil {
			return written, err
		}
		if written != n {
			return written, io.ErrShortWrite
		}
		w.budget.remaining -= int64(n)
	}
	return len(p), nil // Drain excess output without consuming more disk.
}

func (s Service) Create(ctx context.Context, command process.Command, source, destination string, exists, overwrite, contents, destinationIsDir bool) (protocol.TransferPreview, error) {
	if s.Root == "" {
		return protocol.TransferPreview{}, fmt.Errorf("preview root is required")
	}
	if err := os.MkdirAll(s.Root, 0700); err != nil {
		return protocol.TransferPreview{}, err
	}
	_ = s.Cleanup()
	idBytes := make([]byte, 16)
	if _, err := rand.Read(idBytes); err != nil {
		return protocol.TransferPreview{}, err
	}
	id := hex.EncodeToString(idBytes)
	dir := filepath.Join(s.Root, id)
	if err := os.Mkdir(dir, 0700); err != nil {
		return protocol.TransferPreview{}, err
	}
	keep := false
	defer func() {
		if !keep {
			_ = os.RemoveAll(dir)
		}
	}()
	stdout, err := os.OpenFile(filepath.Join(dir, "stdout"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return protocol.TransferPreview{}, err
	}
	defer stdout.Close()
	stderr, err := os.OpenFile(filepath.Join(dir, "stderr"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return protocol.TransferPreview{}, err
	}
	defer stderr.Close()
	b := &budget{remaining: MaxBytes}
	outWriter := boundedWriter{target: stdout, budget: b}
	errWriter := boundedWriter{target: stderr, budget: b}
	command.StdoutWriter, command.StderrWriter = outWriter, errWriter
	runner := s.Runner
	if runner == nil {
		runner = process.OSRunner{}
	}
	result, runErr := runner.Run(ctx, command)
	// Test runners may return captured output instead of writing to the streams.
	if len(result.Stdout) > 0 {
		if _, err := outWriter.Write(result.Stdout); err != nil {
			return protocol.TransferPreview{}, err
		}
	}
	if len(result.Stderr) > 0 {
		if _, err := errWriter.Write(result.Stderr); err != nil {
			return protocol.TransferPreview{}, err
		}
	}
	if b.overflow {
		return protocol.TransferPreview{}, fmt.Errorf("preview exceeded %d bytes", MaxBytes)
	}
	if _, err := stdout.Seek(0, 0); err != nil {
		return protocol.TransferPreview{}, err
	}
	changes, err := os.OpenFile(filepath.Join(dir, "changes"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return protocol.TransferPreview{}, err
	}
	defer changes.Close()
	index, err := os.OpenFile(filepath.Join(dir, "index"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return protocol.TransferPreview{}, err
	}
	defer index.Close()
	preview := protocol.TransferPreview{Source: source, Destination: destination, DestinationExists: exists, DestinationConflict: exists && !overwrite, PreviewID: id, ExpiresAt: s.now().Add(Age).UTC().Format(time.RFC3339), Changes: []protocol.PreviewChange{}}
	reader := bufio.NewScanner(stdout)
	reader.Buffer(make([]byte, 4096), 1<<20)
	count, unknown := 0, false
	for reader.Scan() {
		line := reader.Text()
		if strings.HasPrefix(line, "created directory ") {
			continue
		}
		change, ok := parse(line, destination, contents, destinationIsDir)
		if !ok {
			unknown = true
			continue
		}
		offset, err := changes.Seek(0, io.SeekCurrent)
		if err != nil {
			return protocol.TransferPreview{}, err
		}
		if err := binary.Write(index, binary.LittleEndian, uint64(offset)); err != nil {
			return protocol.TransferPreview{}, err
		}
		encoded, err := json.Marshal(change)
		if err != nil {
			return protocol.TransferPreview{}, err
		}
		if _, err := changes.Write(append(encoded, '\n')); err != nil {
			return protocol.TransferPreview{}, err
		}
		switch change.Action {
		case "add":
			preview.Counts.Added++
		case "update":
			preview.Counts.Updated++
		case "metadata":
			preview.Counts.Metadata++
		}
		if count < PageSize {
			preview.Changes = append(preview.Changes, change)
		}
		count++
	}
	if err := reader.Err(); err != nil {
		return protocol.TransferPreview{}, fmt.Errorf("parse preview output: %w", err)
	}
	if count > PageSize {
		preview.NextOffset = PageSize
	}
	if _, err := stderr.Seek(0, 0); err != nil {
		return protocol.TransferPreview{}, err
	}
	diagnostic, err := io.ReadAll(io.LimitReader(stderr, 64<<10))
	if err != nil {
		return protocol.TransferPreview{}, err
	}
	preview.Stderr = string(diagnostic)
	preview.ExitCode = result.Code
	if runErr != nil && preview.ExitCode == 0 {
		preview.ExitCode = 1
	}
	preview.Complete = runErr == nil && !unknown
	if unknown && preview.ExitCode == 0 {
		preview.ExitCode = 1
		preview.Stderr += "\npreview contained unrecognized rsync output"
	}
	meta := saved{Preview: preview, Count: count}
	data, err := json.Marshal(meta)
	if err != nil {
		return protocol.TransferPreview{}, err
	}
	if err := os.WriteFile(filepath.Join(dir, "meta.json"), data, 0600); err != nil {
		return protocol.TransferPreview{}, err
	}
	keep = true
	return preview, nil
}

func parse(line, destination string, contents, destinationIsDir bool) (protocol.PreviewChange, bool) {
	if len(line) < 13 || line[11] != ' ' {
		return protocol.PreviewChange{}, false
	}
	item := line[:11]
	if !strings.ContainsAny(item[:1], "<>c.h") || !strings.ContainsAny(item[1:2], "fdLcSbD") {
		return protocol.PreviewChange{}, false
	}
	name := decodeName(line[12:])
	if name == "" || path.IsAbs(name) || name == ".." || strings.HasPrefix(name, "../") || strings.Contains("/"+name+"/", "/../") {
		return protocol.PreviewChange{}, false
	}
	base := destination
	if contents || destinationIsDir || strings.Contains(strings.TrimSuffix(name, "/"), "/") || item[1] == 'd' {
		base = path.Join(destination, name)
	}
	action := "update"
	if strings.Contains(item, "+++++++++") {
		action = "add"
	} else if item[0] == '.' {
		action = "metadata"
	}
	return protocol.PreviewChange{DestinationPath: base, Action: action, Itemize: item, RawLine: line}, true
}

func decodeName(value string) string {
	var out strings.Builder
	for i := 0; i < len(value); i++ {
		if i+4 < len(value) && value[i] == '\\' && value[i+1] == '#' {
			if n, err := strconv.ParseUint(value[i+2:i+5], 8, 8); err == nil {
				out.WriteByte(byte(n))
				i += 4
				continue
			}
		}
		out.WriteByte(value[i])
	}
	return out.String()
}

func (s Service) Page(request protocol.PreviewPageRequest) (protocol.PreviewPage, error) {
	if s.Root == "" {
		return protocol.PreviewPage{}, fmt.Errorf("preview root is required")
	}
	if !validID.MatchString(request.PreviewID) || request.Offset < 0 || request.Limit < 1 || request.Limit > PageSize {
		return protocol.PreviewPage{}, fmt.Errorf("invalid preview page request")
	}
	dir := filepath.Join(s.Root, request.PreviewID)
	data, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	if err != nil {
		return protocol.PreviewPage{}, err
	}
	var meta saved
	if err := json.Unmarshal(data, &meta); err != nil {
		return protocol.PreviewPage{}, err
	}
	expires, err := time.Parse(time.RFC3339, meta.Preview.ExpiresAt)
	if err != nil || !s.now().Before(expires) {
		_ = os.RemoveAll(dir)
		return protocol.PreviewPage{}, fmt.Errorf("preview expired")
	}
	if request.Offset >= meta.Count {
		return protocol.PreviewPage{Changes: []protocol.PreviewChange{}}, nil
	}
	index, err := os.Open(filepath.Join(dir, "index"))
	if err != nil {
		return protocol.PreviewPage{}, err
	}
	defer index.Close()
	changes, err := os.Open(filepath.Join(dir, "changes"))
	if err != nil {
		return protocol.PreviewPage{}, err
	}
	defer changes.Close()
	var offset uint64
	if _, err := index.Seek(int64(request.Offset)*8, 0); err != nil {
		return protocol.PreviewPage{}, err
	}
	if err := binary.Read(index, binary.LittleEndian, &offset); err != nil {
		return protocol.PreviewPage{}, err
	}
	if _, err := changes.Seek(int64(offset), 0); err != nil {
		return protocol.PreviewPage{}, err
	}
	page := protocol.PreviewPage{Changes: []protocol.PreviewChange{}}
	reader := bufio.NewReader(changes)
	for i := request.Offset; i < meta.Count && i < request.Offset+request.Limit; i++ {
		line, err := reader.ReadBytes('\n')
		if err != nil {
			return protocol.PreviewPage{}, err
		}
		var change protocol.PreviewChange
		if err := json.Unmarshal(line, &change); err != nil {
			return protocol.PreviewPage{}, err
		}
		page.Changes = append(page.Changes, change)
	}
	if request.Offset+len(page.Changes) < meta.Count {
		page.NextOffset = request.Offset + len(page.Changes)
	}
	return page, nil
}

func (s Service) Cleanup() error {
	entries, err := os.ReadDir(s.Root)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() || !validID.MatchString(entry.Name()) {
			continue
		}
		metaPath := filepath.Join(s.Root, entry.Name(), "meta.json")
		data, err := os.ReadFile(metaPath)
		if err != nil {
			info, statErr := entry.Info()
			if statErr == nil && s.now().Sub(info.ModTime()) > Age {
				_ = os.RemoveAll(filepath.Join(s.Root, entry.Name()))
			}
			continue
		}
		var meta saved
		if json.Unmarshal(data, &meta) != nil {
			info, statErr := entry.Info()
			if statErr == nil && s.now().Sub(info.ModTime()) > Age {
				_ = os.RemoveAll(filepath.Join(s.Root, entry.Name()))
			}
			continue
		}
		expires, err := time.Parse(time.RFC3339, meta.Preview.ExpiresAt)
		if err == nil && !s.now().Before(expires) {
			_ = os.RemoveAll(filepath.Join(s.Root, entry.Name()))
		}
	}
	return nil
}
